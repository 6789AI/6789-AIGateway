package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const promptHubsDraft = `{"model":"s25-alias","prompt":"lake","draft":true}`
const promptHubsUpgrade = `{"model":"s25-alias","draft_task_id":"%s","resolution":"4k"}`

func TestPromptHubsDraftUpgrade(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			assert.Equal(t, "/v1/videos/private-job", r.URL.Path)
			fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":6.0,"resolution":"720p","has_video":false,"charged_amount":99}`)
			return
		}
		if posts.Add(1) == 1 {
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
			return
		}
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"model":"S-2.5-官转","draft_task_id":"private-job","resolution":"4k"}`, string(raw))
		fmt.Fprint(w, `{"id":"private-job-upgrade","status":"completed"}`)
	})
	body := `{"model":"s25-alias","prompt":"lake","duration_seconds":8,"draft":true,"reference_videos":["https://example.com/lake.mp4"]}`
	created := f.request(t, "/v1/videos", "preview", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	upgrade := fmt.Sprintf(promptHubsUpgrade, id)
	f.request(t, "/v1/videos", "upgrade", upgrade, http.StatusBadRequest)
	f.balance(t, 9920)
	service.RunTaskPollingOnce(t.Context(), nil)
	f.balance(t, 9940)
	result := f.request(t, "/v1/videos", "upgrade", upgrade, http.StatusOK)
	newID := gjson.Get(result.Body.String(), "id").String()
	require.NotEmpty(t, newID)
	assert.NotEqual(t, id, newID)
	// The same client key replays the public receipt. New keys cannot
	// purchase a second upgrade, even for a different output resolution.
	replay := f.request(t, "/v1/videos", "upgrade", upgrade, http.StatusOK)
	assert.Equal(t, newID, gjson.Get(replay.Body.String(), "id").String())
	f.request(t, "/v1/videos", "", strings.Replace(upgrade, "4k", "1080p", 1), http.StatusConflict)
	f.request(t, "/v1/videos", "another", fmt.Sprintf(promptHubsUpgrade, newID), http.StatusBadRequest)
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9580)
}

func TestPromptHubsDraftReservation(t *testing.T) {
	var posts atomic.Int32
	entered := make(chan struct{})
	resume := make(chan struct{})
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch posts.Add(1) {
		case 1:
			fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
		case 2:
			close(entered)
			<-resume
			fmt.Fprint(w, `{"id":"private-job-upgrade","status":"queued"}`)
		default:
			assert.Fail(t, "unexpected duplicate POST")
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	require.NoError(t, model.DB.Create(&model.Token{UserId: f.userID, Name: "other", Key: "secondkey", RemainQuota: 10000, Status: common.TokenStatusEnabled}).Error)
	created := f.request(t, "/v1/videos", "preview", promptHubsDraft, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	body := fmt.Sprintf(promptHubsUpgrade, id)
	send := func(token, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-"+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		return rec
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- send("videotestkey", "first") }()
	select {
	case <-entered:
	case early := <-first:
		require.FailNow(t, "upgrade did not reach provider", early.Body.String())
	}
	second := send("secondkey", "other")
	close(resume)
	initial := <-first
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	assert.Equal(t, http.StatusConflict, second.Code, second.Body.String())
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9700)
}

func TestPromptHubsDraftInvalidOrigin(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
	})
	created := f.request(t, "/v1/videos", "preview", promptHubsDraft, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	body := fmt.Sprintf(promptHubsUpgrade, id)
	f.request(t, "/v1/videos", "upgrade", strings.Replace(body, "s25-alias", constant.PromptHubsS25Model, 1), http.StatusBadRequest)
	original, found, err := model.GetByTaskId(f.userID, id)
	require.NoError(t, err)
	require.True(t, found)
	for _, tc := range []struct {
		name   string
		change func(task *model.Task)
		status int
	}{
		{"foreign user", func(task *model.Task) { task.UserId++ }, http.StatusBadRequest},
		{"other platform", func(task *model.Task) { task.Platform = "sora" }, http.StatusBadRequest},
		{"other plugin", func(task *model.Task) { task.PrivateData.Execution.TaskPlugin.Key = "sora" }, http.StatusBadRequest},
		{"different model", func(task *model.Task) { task.Properties.UpstreamModelName = "muse-video-2-稳定" }, http.StatusBadRequest},
		{"another channel", func(task *model.Task) { task.ChannelId++ }, http.StatusBadRequest},
		{"expired", func(task *model.Task) { task.SubmitTime = common.GetTimestamp() - 7*24*60*60 }, http.StatusGone},
		{"ordinary 480p", func(task *model.Task) {
			task.PrivateData.PluginState = []byte(`{"draft":false,"resolution":"480p","requestedSeconds":5,"hasVideo":false}`)
		}, http.StatusBadRequest},
		{"missing video fact", func(task *model.Task) {
			task.PrivateData.PluginState = []byte(`{"draft":true,"resolution":"480p","requestedSeconds":5}`)
		}, http.StatusBadRequest},
		{"corrupt seconds", func(task *model.Task) {
			task.PrivateData.PluginState = []byte(`{"draft":true,"resolution":"480p","requestedSeconds":999999999,"hasVideo":false}`)
		}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task, found, err := model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			t.Cleanup(func() { require.NoError(t, model.DB.Save(original).Error) })
			tc.change(task)
			require.NoError(t, model.DB.Save(task).Error)
			f.request(t, "/v1/videos", "upgrade", body, tc.status)
		})
	}
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("key", "rotated-secret").Error)
	model.InitChannelCache()
	f.request(t, "/v1/videos", "upgrade", body, http.StatusServiceUnavailable)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9950)
}

func TestPromptHubsDraftFailedSubmissions(t *testing.T) {
	for _, tc := range []struct {
		name               string
		provider, expected int
		released           bool
	}{
		{"validation rejection", http.StatusUnprocessableEntity, http.StatusUnprocessableEntity, true},
		{"ambiguous timeout", http.StatusRequestTimeout, http.StatusRequestTimeout, false},
		{"conflict", http.StatusConflict, http.StatusConflict, false},
		{"gateway failure", http.StatusBadGateway, http.StatusBadGateway, false},
		{"unreadable receipt", http.StatusOK, http.StatusBadGateway, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch posts.Add(1) {
				case 1:
					fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":4}`)
				case 2:
					w.WriteHeader(tc.provider)
					fmt.Fprint(w, `{"error":{"message":"private-error https://private-link/file"}}`)
				default:
					fmt.Fprint(w, `{"id":"private-job-upgrade","status":"completed"}`)
				}
			})
			created := f.request(t, "/v1/videos", "preview", promptHubsDraft, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			body := strings.Replace(fmt.Sprintf(promptHubsUpgrade, id), "4k", "1080p", 1)
			f.request(t, "/v1/videos", "upgrade", body, tc.expected)
			f.balance(t, 9960)
			if tc.released {
				f.request(t, "/v1/videos", "retry", body, http.StatusOK)
				assert.EqualValues(t, 3, posts.Load())
				f.balance(t, 9840)
				return
			}
			f.request(t, "/v1/videos", "retry", body, http.StatusConflict)
			assert.EqualValues(t, 2, posts.Load())
			f.balance(t, 9960)
		})
	}
}

func TestPromptHubsDraftKeepsOriginalAccountAfterPreflightFailure(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer first-account", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"private-job-%d","status":"completed"}`, posts.Add(1))
	})
	channel, err := model.GetChannelById(f.channelID, true)
	require.NoError(t, err)
	channel.Key = "first-account\nsecond-account"
	channel.ChannelInfo = model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}
	require.NoError(t, model.DB.Save(channel).Error)
	model.InitChannelCache()
	created := f.request(t, "/v1/videos", "preview", promptHubsDraft, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	body := fmt.Sprintf(promptHubsUpgrade, id)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.plugin_billing_expr": `{}`}))
	rejected := f.request(t, "/v1/videos", "upgrade", body, http.StatusBadRequest)
	assert.Contains(t, rejected.Body.String(), "model_price_error")
	f.balance(t, 9950)

	// Fix pricing and rotate the key selector. Both reservations must have
	// been released locally, and the provider must still see account one.
	expr, err := common.Marshal(map[string]string{"prompthubs_video::S-2.5-官转": promptHubsS25TestExpr})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.plugin_billing_expr": string(expr)}))
	channel.ChannelInfo.MultiKeyPollingIndex = 1
	require.NoError(t, channel.SaveChannelInfo())
	model.InitChannelCache()
	f.request(t, "/v1/videos", "upgrade", body, http.StatusOK)
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9700)
}

func TestPromptHubsDraftRequiresProtectedCreation(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
	})
	for _, body := range []string{promptHubsDraft, fmt.Sprintf(promptHubsUpgrade, "task_missing")} {
		resp := f.request(t, "/v1/tasks/prompthubs_video", "preview", strings.Replace(body, "s25-alias", constant.PromptHubsS25Model, 1), http.StatusBadRequest)
		assert.Contains(t, resp.Body.String(), "POST /v1/videos")
		for _, private := range []string{constant.PromptHubsS25Model, constant.TaskPlatformPromptHubsVideo, "prompt-hubs", "buildSubmitRequest", "task_missing"} {
			assert.NotContains(t, resp.Body.String(), private)
		}
	}
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}
