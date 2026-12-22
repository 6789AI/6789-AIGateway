package router

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type fluxVideoFixture struct {
	engine    *gin.Engine
	userID    int
	channelID int
}

func setupFluxVideo(t *testing.T, channelType int, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	require.NoError(t, i18n.Init())
	setupFluxPortTaskDB(t)
	oldRetry := common.RetryTimes
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(k, v string) error { saved[k] = v; return nil }))
	t.Cleanup(func() {
		common.RetryTimes = oldRetry
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
	common.RetryTimes = 3
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.video_resolution_prices":  `{"video-alias":{"768p":0.08,"1080p":0.11}}`,
		"billing_setting.task_duration_multiplier": `{"video-alias":true}`,
		"group_ratio_setting.group_ratio":          `{"default":1}`,
		// A background metrics writer must not race the fixture restoring Redis.
		"perf_metrics_setting.enabled": "false",
	}))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"video-alias":0.5}`))
	user := model.User{Username: "video-owner", Quota: 10000, Group: "default", Status: common.UserStatusEnabled}
	// No asynchronous balance notifications may outlive this in-memory DB.
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only", QuotaWarningEnabled: common.GetPointer(false)})
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Name: "video", Key: "videotestkey", RemainQuota: 10000, Status: common.TokenStatusEnabled}).Error)
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	ch := model.Channel{Type: channelType, Name: "FluxPort video", Key: "original-secret", BaseURL: &server.URL,
		Group: "default", Status: common.ChannelStatusEnabled, Models: "video-alias",
		ModelMapping: common.GetPointer(`{"video-alias":"minimax-h3-满血"}`)}
	ch.SetOtherSettings(dto.ChannelOtherSettings{VideoProtocol: dto.VideoProtocolFluxPort, DisableTaskPollingSleep: true})
	require.NoError(t, ch.Insert())
	engine := gin.New()
	SetVideoRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	return fluxVideoFixture{engine, user.Id, ch.Id}
}

func (f fluxVideoFixture) request(t *testing.T, path, key, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	method := http.MethodPost
	if body == "" {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, status, rec.Code, rec.Body.String())
	for _, secret := range []string{"private-job", "original-secret", "private-error", "private-link", "charged_amount"} {
		assert.NotContains(t, rec.Body.String(), secret)
	}
	return rec
}

func (f fluxVideoFixture) balance(t *testing.T, want int) {
	t.Helper()
	var user model.User
	var token model.Token
	require.NoError(t, model.DB.First(&user, f.userID).Error)
	require.NoError(t, model.DB.Where("user_id = ?", f.userID).First(&token).Error)
	assert.Equal(t, want, user.Quota)
	assert.Equal(t, want, token.RemainQuota)
}

func pollFluxVideo(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.Model(&model.Task{}).Where("platform = ?", constant.TaskPlatformFluxPortVideo).UpdateColumn("next_poll_at", 0).Error)
	service.RunTaskPollingOnce(context.Background(), nil)
}

func TestFluxPortVideoLifecycle(t *testing.T) {
	const body = `{"model":"video-alias","prompt":"海边","seconds":8,"resolution":"1080p","aspect_ratio":"1:1","reference_images":["https://example.com/b.png","https://example.com/a.png"],"reference_audios":["https://example.com/a.mp3"]}`
	var posts, polls atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			assert.Equal(t, "/v1/videos", r.URL.Path)
			assert.Empty(t, r.Header.Get("Idempotency-Key"))
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, strings.Replace(body, "video-alias", constant.FluxPortH3Model, 1), string(raw))
			w.Header().Set("Retry-After", "6")
			w.WriteHeader(202)
			fmt.Fprint(w, `{"id":"private-job","status":"queued","poll_after_ms":12001,"charged_amount":99}`)
			return
		}
		assert.Equal(t, "/v1/videos/private-job", r.URL.Path)
		switch polls.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			fmt.Fprint(w, `{"id":"private-job","status":"paused"}`)
		case 3:
			fmt.Fprint(w, `{"id":"private-job","status":"pending_confirmation","poll_after_ms":21001}`)
		case 4:
			fmt.Fprint(w, `{"id":"private-job","status":"completed","asset_state":"saving","video_available":false}`)
		case 5:
			fmt.Fprint(w, `{"id":"wrong-job","status":"failed"}`)
		default:
			fmt.Fprint(w, `{"id":"private-job","status":"completed","video_available":true,"url":"https://private-link"}`)
		}
	})
	const create = "/v1/videos"
	f.request(t, create, "h3", strings.Replace(body, "1080p", "720p", 1), 400)
	f.balance(t, 10000)
	assert.Zero(t, posts.Load())
	started := time.Now().Unix()
	receipt := f.request(t, create, "h3", body, 202)
	id := gjson.Get(receipt.Body.String(), "id").String()
	require.NotEmpty(t, id)
	path := create + "/" + id
	assert.Equal(t, path, receipt.Header().Get("Location"))
	assert.Equal(t, "queued", gjson.Get(receipt.Body.String(), "status").String())
	assert.Equal(t, "video-alias", gjson.Get(receipt.Body.String(), "model").String())
	wait := gjson.Get(receipt.Body.String(), "poll_after_ms").Int()
	assert.GreaterOrEqual(t, time.Now().Unix()+wait/1000, started+13)
	assert.Equal(t, path, f.request(t, create, "h3", body, 202).Header().Get("Location"))
	f.request(t, create, "h3", strings.Replace(body, "海边", "山间", 1), 409)
	f.request(t, path+"/remix", "", "{}", 400)
	f.balance(t, 9120)
	service.RunTaskPollingOnce(context.Background(), nil)
	assert.Zero(t, polls.Load())
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(&model.Channel{Key: "rotated", BaseURL: common.GetPointer("https://changed.invalid"), OtherSettings: `{"video_protocol":"openai"}`}).Error)
	f.request(t, create, "h3", body, 409)
	for i, expected := range []string{"queued", "paused", "pending_confirmation", "in_progress", "in_progress", "completed"} {
		start := time.Now().Unix()
		pollFluxVideo(t)
		response := f.request(t, path, "", "", 200)
		res := gjson.Parse(response.Body.String())
		assert.Equal(t, expected, res.Get("status").String(), res.Raw)
		assert.Equal(t, i == 5, res.Get("video_available").Bool())
		assert.EqualValues(t, i+1, polls.Load())
		task, ok, err := model.GetByTaskId(f.userID, id)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, constant.TaskPlatform(constant.TaskPlatformFluxPortVideo), task.Platform)
		public := relay.TaskModel2Dto(task, false)
		assert.NotContains(t, string(public.Data), "private-")
		if i < 5 {
			assert.Empty(t, public.ResultURL)
			assert.NotEmpty(t, response.Header().Get("Retry-After"))
			assert.GreaterOrEqual(t, task.NextPollAt, start+[]int64{45, 5, 22, 5, 5}[i])
		} else {
			assert.Empty(t, response.Header().Get("Retry-After"))
			assert.Contains(t, task.GetResultURL(), path+"/content")
			assert.Equal(t, task.GetResultURL(), public.ResultURL)
		}
		f.balance(t, 9120)
	}
	f.request(t, "/v1/video/generations/"+id, "", "", 200)
	pollFluxVideo(t)
	assert.EqualValues(t, 6, polls.Load())
	assert.EqualValues(t, 1, posts.Load())
}

func TestFluxPortVideoSubmissionUncertainAndCanceled(t *testing.T) {
	var posts atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			assert.Equal(t, "/v1/videos", r.URL.Path)
			switch posts.Add(1) {
			case 1:
				w.WriteHeader(http.StatusGatewayTimeout)
			case 2:
				fmt.Fprint(w, `{"status":"queued"}`)
			default:
				fmt.Fprint(w, `{"id":"private-job"}`)
			}
			return
		}
		fmt.Fprint(w, `{"id":"private-job","status":"canceled","error":{"message":"private-error"}}`)
	})
	const create = "/v1/video/generations"
	const text = `{"model":"video-alias","prompt":"sky","seconds":30,"resolution":"768p","aspect_ratio":"6:9"}`
	for i, code := range []int{504, 502} {
		key := fmt.Sprintf("uncertain-%d", i)
		f.request(t, create, key, text, code)
		result := f.request(t, create, key, text, 409)
		assert.Contains(t, result.Body.String(), "idempotency_uncertain")
		assert.EqualValues(t, i+1, posts.Load())
	}
	receipt := f.request(t, create, "", text, 202)
	assert.NotEmpty(t, receipt.Header().Get("Idempotency-Key"))
	f.balance(t, 7600)
	pollFluxVideo(t)
	response := f.request(t, receipt.Header().Get("Location"), "", "", 200)
	assert.Equal(t, "canceled", gjson.Get(response.Body.String(), "status").String())
	pollFluxVideo(t)
	f.balance(t, 10000)
	assert.EqualValues(t, 3, posts.Load())
}

func TestFluxPortVideoQueryAfterFinalQuotaReservation(t *testing.T) {
	f := setupFluxVideo(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
	})
	const text = `{"model":"video-alias","prompt":"sky","seconds":3,"resolution":"768p","aspect_ratio":"9:16"}`
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 240).Error)
	receipt := f.request(t, "/v1/videos", "last", text, 202)
	query := receipt.Header().Get("Location")
	f.request(t, query, "", "", 200)
	f.request(t, "/v1/videos", "again", text, 401)
	f.request(t, query, "", "", 200)
	require.NoError(t, model.DB.Create(&model.Task{TaskID: "another-video", Platform: "55", UserId: f.userID}).Error)
	f.request(t, "/v1/videos/another-video", "", "", 401)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("status", common.TokenStatusDisabled).Error)
	f.request(t, query, "", "", 401)
}

func TestGatewayTaskPluginBindings(t *testing.T) {
	for _, tc := range []struct {
		key, model, endpoint, body, receipt, poll, query string
		wantBalance                                      int
	}{
		{constant.TaskPlatformFluxPortVideo, constant.FluxPortH3Model, "/v1/videos",
			`{"model":"minimax-h3-满血","prompt":"sky","seconds":3,"resolution":"768p","aspect_ratio":"9:16"}`,
			`{"id":"private-job","status":"queued"}`, `{"id":"private-job","status":"completed","video_available":true}`, "/v1/videos/private-job", 8500},
		{constant.TaskPlatformFluxPort, "midjourney-v8.2", "/v1/images/generations",
			`{"model":"midjourney-v8.2","prompt":"mountain","async":true}`,
			`{"task_id":"private-job","status":"queued"}`, `{"task_id":"private-job","status":"success","assets":[{"url":"/v1/images/tasks/private-job/assets/1.png"}]}`, "/v1/images/tasks/private-job?view=summary", 9500},
	} {
		t.Run(tc.key, func(t *testing.T) {
			var posts atomic.Int32
			f := setupFluxVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					posts.Add(1)
					assert.Equal(t, tc.endpoint, r.URL.Path)
					w.WriteHeader(http.StatusAccepted)
					fmt.Fprint(w, tc.receipt)
					return
				}
				assert.Equal(t, tc.query, r.URL.RequestURI())
				fmt.Fprint(w, tc.poll)
			})
			var ch model.Channel
			require.NoError(t, model.DB.First(&ch, f.channelID).Error)
			ch.SetSetting(dto.ChannelSettings{TaskPluginKey: tc.key})
			ch.SetOtherSettings(dto.ChannelOtherSettings{DisableTaskPollingSleep: true})
			ch.Models = tc.model
			ch.ModelMapping = nil
			require.NoError(t, model.DB.Save(&ch).Error)
			require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", ch.Id).Update("model", tc.model).Error)
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"`+tc.model+`":0.5}`))
			if tc.key == constant.TaskPlatformFluxPortVideo {
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.task_duration_multiplier": `{"minimax-h3-满血":true}`}))
			}
			SetRelayRouter(f.engine)
			receipt := f.request(t, tc.endpoint, "submit", tc.body, 202)
			location := receipt.Header().Get("Location")
			require.NotEmpty(t, location)
			assert.Equal(t, location, f.request(t, tc.endpoint, "submit", tc.body, 202).Header().Get("Location"))
			assert.EqualValues(t, 1, posts.Load())
			var task model.Task
			require.NoError(t, model.DB.First(&task).Error)
			require.NotNil(t, task.PrivateData.Execution)
			require.NotNil(t, task.PrivateData.Execution.TaskPlugin)
			assert.Equal(t, tc.key, task.PrivateData.Execution.TaskPlugin.Key)
			assert.Equal(t, tc.key, string(task.Platform))
			pollFluxVideo(t)
			query := f.request(t, location, "", "", 200)
			assert.Equal(t, "completed", gjson.Get(query.Body.String(), "status").String())
			f.balance(t, tc.wantBalance)
		})
	}
}
