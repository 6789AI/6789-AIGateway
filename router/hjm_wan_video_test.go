package router

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the same upload and version handlers as the admin console. The
// plugin must work without registration as an embedded factory plugin.
func postHJMPluginCommand(t *testing.T, f fluxVideoFixture, path string, payload map[string]string) gjson.Result {
	t.Helper()
	data, err := common.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/plugin/task"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	result := gjson.Parse(rec.Body.String())
	require.True(t, result.Get("success").Bool(), result.Get("message").String())
	return result.Get("data")
}

func setupUploadedHJMVideo(t *testing.T, channelType int, upstream http.HandlerFunc, pluginKey, models, mapping string) fluxVideoFixture {
	t.Helper()
	allowLegacySoraTestUpstream(t)
	f := setupFluxVideo(t, channelType, upstream)
	SetTaskRouter(f.engine)
	require.NoError(t, model.DB.AutoMigrate(&model.TaskPlugin{}, &model.Option{}, &model.SystemTask{}))
	f.engine.POST("/api/plugin/task", controller.UploadTaskPlugin)
	f.engine.POST("/api/plugin/task/:key/activate", controller.ActivateTaskPlugin)
	previous := slices.Collect(maps.Values(jsplugin.DefaultRegistry.OverridePlugins()))
	t.Cleanup(func() { assert.NoError(t, jsplugin.DefaultRegistry.ReplaceOverrides(previous)) })
	source, err := os.ReadFile("../plugins/custom/" + pluginKey + "/plugin.js")
	require.NoError(t, err)
	installed := postHJMPluginCommand(t, f, "", map[string]string{"source": string(source)})
	require.True(t, installed.Get("plugin.active").Bool())

	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	ch.Models = models
	ch.ModelMapping = common.GetPointer(mapping)
	ch.SetOtherSettings(dto.ChannelOtherSettings{DisableTaskPollingSleep: true})
	if channelType == constant.ChannelTypeNewAPI {
		ch.BaseURL = common.GetPointer(ch.GetBaseURL() + "/v1/")
		ch.SetSetting(dto.ChannelSettings{TaskExtendPluginKeys: []string{pluginKey}})
	} else {
		ch.SetSetting(dto.ChannelSettings{TaskPluginKey: pluginKey})
	}
	require.NoError(t, model.DB.Save(&ch).Error)
	require.NoError(t, ch.UpdateAbilities(nil))
	model.InitChannelCache()
	return f
}

func setupHJMVideo(t *testing.T, channelType int, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, channelType, upstream, "hjm_wan", "wan4.0,wan4.0-clip,wan-alias", `{"wan-alias":"wan4.0"}`)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"wan4.0":0.5,"wan4.0-clip":0.5,"wan-alias":0.5}`))
	// Leave the duration switch at its default, including for the per-clip
	// model. Its billable quantity is one clip, never the requested seconds.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.task_duration_multiplier": `{}`,
		"billing_setting.video_resolution_prices": `{
			"wan4.0":{"480p":0.03,"720p":0.06,"1080p":0.10},
			"wan-alias":{"480p":0.03,"720p":0.06,"1080p":0.10},
			"wan4.0-clip":{"720p":0.22,"1080p":0.33}
		}`,
	}))
	return f
}

func TestHJMVideoMediaAndBilling(t *testing.T) {
	const image = `"https://example.com/scene.png?sig=a%2Fb&v=2"`
	const audio = `"https://example.com/audio.mp3"`
	const imageRef = `{"type":"image","role":"reference","source":` + image + `}`
	const audioRef = `{"type":"audio","role":"reference","source":` + audio + `}`
	const mixed = `"references":[` + imageRef + "," + audioRef + "," + imageRef + `]`
	maxRefs := `"references":[` + strings.Repeat(imageRef+",", 50) + strings.Repeat(audioRef+",", 9) + audioRef + `]`
	const frames = `"first_frame_image":` + image + `,"last_frame_image":"https://example.com/tail.jpg"`
	const clipFrames = `"first_frame":` + image + `,"last_frame":"https://example.com/tail.jpg"`
	for _, tc := range []struct {
		name, model, upstream, options, want string
		channel, debit                       int
	}{
		{"defaults", "wan4.0", "wan4.0", "", `"seconds":5,"resolution":"720p","aspect_ratio":"16:9"`, constant.ChannelTypeTaskPlugin, 300},
		{"audio only", "wan4.0", "wan4.0", `,"audios":[` + audio + `]`,
			`"seconds":5,"resolution":"720p","aspect_ratio":"16:9","references":[` + audioRef + `]`, constant.ChannelTypeTaskPlugin, 300},
		{"alias with ordered references", "wan-alias", "wan4.0", `,"seconds":2,"resolution":"480p","aspect_ratio":"21:9",` + mixed,
			`"seconds":2,"resolution":"480p","aspect_ratio":"21:9",` + mixed, constant.ChannelTypeTaskPlugin, 60},
		{"new api gateway with frames", "wan4.0", "wan4.0", `,"seconds":10,"resolution":"1080p",` + frames,
			`"seconds":10,"resolution":"1080p","aspect_ratio":"16:9",` + frames, constant.ChannelTypeNewAPI, 1000},
		{"clip with reference audio", "wan4.0-clip", "wan4.0-clip", `,"seconds":4,"images":[` + image + `],"audios":[` + audio + `]`,
			`"seconds":4,"resolution":"720p","aspect_ratio":"16:9","references":[` + imageRef + "," + audioRef + `]`, constant.ChannelTypeTaskPlugin, 220},
		{"clip at API reference limit", "wan4.0-clip", "wan4.0-clip", "," + maxRefs,
			`"seconds":5,"resolution":"720p","aspect_ratio":"16:9",` + maxRefs, constant.ChannelTypeTaskPlugin, 220},
		{"long clip with frames", "wan4.0-clip", "wan4.0-clip", `,"seconds":45,"resolution":"1080p","aspect_ratio":"9:16",` + clipFrames,
			`"seconds":45,"resolution":"1080p","aspect_ratio":"9:16",` + clipFrames, constant.ChannelTypeTaskPlugin, 330},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, polls atomic.Int32
			f := setupHJMVideo(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					assert.Empty(t, r.Header.Get("Idempotency-Key"))
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"model":"`+tc.upstream+`","prompt":"lake","n":1,`+tc.want+`}`, string(raw))
					fmt.Fprint(w, `{"id":"private-job","status":"queued","charged_amount":98}`)
				case "GET /v1/videos/private-job":
					polls.Add(1)
					// The supplier charges requested duration, not measured output.
					fmt.Fprint(w, `{"id":"private-job","status":"completed","seconds":7,"charged_amount":98,"url":"https://private-link/file"}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			body := `{"model":"` + tc.model + `","prompt":"lake"` + tc.options + `}`
			created := f.request(t, "/v1/videos", "wan-key", body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-tc.debit)
			service.RunTaskPollingOnce(t.Context(), nil)
			result := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			assert.Equal(t, tc.model, gjson.Get(result.Body.String(), "model").String())
			assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
			legacy := f.request(t, "/v1/video/generations/"+id, "", "", http.StatusOK)
			assert.Equal(t, id, gjson.Get(legacy.Body.String(), "data.task_id").String())
			assert.EqualValues(t, 1, posts.Load())
			assert.EqualValues(t, 1, polls.Load())
			f.balance(t, 10000-tc.debit)
		})
	}
}

func TestHJMVideoInvalidRequestsNeverCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	const img = `"https://example.com/img.jpg"`
	const audioRef = `{"type":"audio","role":"reference","source":"https://example.com/a.mp3"}`
	for _, tc := range []struct{ name, model, fields string }{
		{"fraction", "wan4.0", `"seconds":5.5`},
		{"too long", "wan4.0", `"seconds":46`},
		{"unpriced count", "wan4.0", `"n":2`},
		{"reference video", "wan4.0", `"references":[{"type":"video","role":"reference","source":"https://example.com/a.mp4"}]`},
		{"duplicate formats", "wan4.0", `"images":[` + img + `],"references":[{"type":"image","role":"reference","source":` + img + `}]`},
		{"too many images", "wan4.0", `"images":[` + strings.Repeat(img+",", 50) + img + `]`},
		{"too many audio files", "wan4.0", `"references":[` + strings.Repeat(audioRef+",", 10) + audioRef + `]`},
		{"insecure image", "wan4.0", `"images":["http://example.com/a.png"]`},
		{"tail only", "wan-alias", `"last_frame_image":` + img},
		{"mixed modes", "wan4.0", `"first_frame_image":` + img + `,"images":[` + img + `]`},
		{"unsupported quality", "wan4.0-clip", `"resolution":"480p"`},
		{"short clip", "wan4.0-clip", `"seconds":3`},
		{"square clip", "wan4.0-clip", `"aspect_ratio":"1:1"`},
		{"audio without image", "wan4.0-clip", `"references":[` + audioRef + `]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", "invalid", `{"model":"`+tc.model+`","prompt":"lake",`+tc.fields+`}`, http.StatusBadRequest)
		})
	}
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}

func TestHJMVideoHotUpdateWithOutstandingTask(t *testing.T) {
	var posts, downloads atomic.Int32
	f := setupHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
		case "GET /v1/videos/private-job-1":
			fmt.Fprint(w, `{"id":"private-job-1","status":"failed","error":{"message":"private-error"},"charged_amount":15}`)
		case "GET /v1/videos/private-job-2":
			fmt.Fprint(w, `{"id":"private-job-2","status":"completed","video_available":true,"url":"https://private-link/file"}`)
		case "GET /v1/videos/private-job-2/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, hjmTestMP4)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	const body = `{"model":"wan4.0","prompt":"lake"}`
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 300).Error)
	first := f.request(t, "/v1/videos", "", body, http.StatusOK)
	key := first.Header().Get("Idempotency-Key")
	require.NotEmpty(t, key)
	firstID := gjson.Get(first.Body.String(), "id").String()
	require.NotEmpty(t, firstID)
	_, err := model.ValidateUserToken("videotestkey")
	require.ErrorIs(t, err, model.ErrTokenInvalid)
	f.request(t, "/v1/videos", "new", body, http.StatusUnauthorized)

	// Upload a compatible replacement while a task is still pending. An
	// upload stages the new version until the administrator activates it.
	current, err := model.GetTaskPluginVersion("hjm_wan", "")
	require.NoError(t, err)
	const nextVersion = "99.0.0"
	next := postHJMPluginCommand(t, f, "", map[string]string{
		"source": string(current.Source) + "\nmeta.version = '" + nextVersion + "';\n",
	})
	require.False(t, next.Get("plugin.active").Bool())
	postHJMPluginCommand(t, f, "/hjm_wan/activate", map[string]string{"version": nextVersion})
	lookup := f.request(t, videoReceiptPath, key, "", http.StatusOK)
	assert.Equal(t, firstID, gjson.Get(lookup.Body.String(), "id").String())
	replay := f.request(t, "/v1/videos", key, body, http.StatusOK)
	assert.Equal(t, firstID, gjson.Get(replay.Body.String(), "id").String())
	service.RunTaskPollingOnce(t.Context(), nil)
	failed := f.request(t, "/v1/videos/"+firstID, "", "", http.StatusOK)
	assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String())
	f.request(t, "/v1/video/generations/"+firstID, "", "", http.StatusOK)
	owner, err := model.ValidateUserToken("videotestkey")
	require.NoError(t, err)
	assert.Equal(t, 300, owner.RemainQuota)
	replay = f.request(t, "/v1/videos", key, body, http.StatusOK)
	assert.Equal(t, firstID, gjson.Get(replay.Body.String(), "id").String())
	require.EqualValues(t, 1, posts.Load())

	// A deliberate new operation now uses the activated version. The same
	// exhausted token retains authenticated access to its paid result.
	second := f.request(t, "/v1/videos", "new", body, http.StatusOK)
	secondID := gjson.Get(second.Body.String(), "id").String()
	require.NotEmpty(t, secondID)
	require.NotEqual(t, firstID, secondID)
	for taskID, version := range map[string]string{firstID: current.Version, secondID: nextVersion} {
		task, found, err := model.GetByTaskId(f.userID, taskID)
		require.NoError(t, err)
		require.True(t, found)
		require.NotNil(t, task.PrivateData.Execution)
		require.NotNil(t, task.PrivateData.Execution.TaskPlugin)
		assert.Equal(t, version, task.PrivateData.Execution.TaskPlugin.Version)
	}
	_, err = model.ValidateUserToken("videotestkey")
	require.ErrorIs(t, err, model.ErrTokenInvalid)
	// Rolling back during the second job must not require a fresh submission.
	postHJMPluginCommand(t, f, "/hjm_wan/activate", map[string]string{"version": current.Version})
	rolledBack, err := model.GetTaskPluginVersion("hjm_wan", "")
	require.NoError(t, err)
	require.Equal(t, current.Version, rolledBack.Version)
	service.RunTaskPollingOnce(t.Context(), nil)
	result := f.request(t, "/v1/videos/"+secondID, "", "", http.StatusOK)
	assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
	anonymous := httptest.NewRecorder()
	f.engine.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/v1/videos/"+secondID+"/content", nil))
	assert.Equal(t, http.StatusUnauthorized, anonymous.Code)
	assert.Zero(t, downloads.Load())
	content := f.request(t, "/v1/videos/"+secondID+"/content", "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, content.Body.String())
	assert.EqualValues(t, 1, downloads.Load())
	assert.EqualValues(t, 2, posts.Load())
	var user model.User
	require.NoError(t, model.DB.First(&user, f.userID).Error)
	assert.Equal(t, 9700, user.Quota)
}
