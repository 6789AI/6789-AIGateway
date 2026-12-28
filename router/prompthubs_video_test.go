package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func setupPromptHubsVideo(t *testing.T, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, upstream, "prompthubs_video",
		"muse-video-2-稳定,muse-alias", `{"muse-alias":"muse-video-2-稳定"}`)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"muse-video-2-稳定":0.5,"muse-alias":0.5}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.task_duration_multiplier": `{"muse-video-2-稳定":true,"muse-alias":true}`,
		"billing_setting.video_resolution_prices":  `{"muse-video-2-稳定":{"720p":0.06},"muse-alias":{"720p":0.05}}`,
	}))
	return f
}

func TestPromptHubsVideoLifecycle(t *testing.T) {
	const media = `"media_inputs":[
		{"kind":"image","role":"reference","url":"https://example.com/lake.jpg?sig=a%2Fb&v=1&v=2"},
		{"kind":"video","role":"reference","url":"https://example.com/water.mp4"},
		{"kind":"audio","role":"audio_reference","url":"https://example.com/wind.mp3"}]`
	const body = `{"model":"muse-alias","prompt":"lake","duration_seconds":12,"aspect_ratio":"9:16","generate_audio":false,` + media + `}`
	var posts, polls, downloads atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			posts.Add(1)
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"model":"muse-video-2-稳定","version":"video.v1","operation":"video_to_video",
				"prompt":"lake","duration_seconds":12,"resolution":"720p","aspect_ratio":"9:16","generate_audio":false,`+media+`}`, string(raw))
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"id":"private-job","status":"queued","charged_amount":77}`)
		case "GET /v1/videos/private-job":
			if polls.Add(1) == 1 {
				fmt.Fprint(w, `{"id":"private-job","status":"in_progress","progress":42,
					"duration_seconds":5,"url":"https://private-link/file","charged_amount":99}`)
				return
			}
			fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":8,"charged_amount":77,
				"outputs":[{"content_url":"https://private-link/video"}],"model":"muse-video-2-稳定"}`)
		case "GET /v1/videos/private-job/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Disposition", `attachment; filename="private-job.mp4"`)
			if r.Header.Get("Range") == "bytes=0-1" {
				w.Header().Set("Content-Range", "bytes 0-1/24")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, hjmTestMP4[:2])
				return
			}
			fmt.Fprint(w, hjmTestMP4)
		default:
			assert.Fail(t, "unexpected upstream request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	created := f.request(t, "/v1/videos", "muse-key", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	f.balance(t, 9400)
	lookup := f.request(t, videoReceiptPath, "muse-key", "", http.StatusOK)
	assert.Equal(t, id, gjson.Get(lookup.Body.String(), "id").String())
	replay := f.request(t, "/v1/videos", "muse-key", body, http.StatusOK)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
	f.request(t, "/v1/videos", "muse-key", strings.Replace(body, "lake.jpg", "other.jpg", 1), http.StatusConflict)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9400)

	// The shorter output settles at the alias price frozen at submission.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.video_resolution_prices": `{"muse-alias":{"720p":0.50}}`,
	}))
	service.RunTaskPollingOnce(t.Context(), nil)
	pending := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.Equal(t, "in_progress", gjson.Get(pending.Body.String(), "status").String())
	assert.EqualValues(t, 42, gjson.Get(pending.Body.String(), "progress").Int())
	f.balance(t, 9400)
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.EqualValues(t, 2, polls.Load())
	f.balance(t, 9600)
	for _, path := range []string{"/v1/videos/" + id, "/v1/video/generations/" + id, "/v1/tasks/" + id} {
		resp := f.request(t, path, "", "", http.StatusOK)
		text := resp.Body.String()
		assert.Contains(t, text, id)
		assert.NotContains(t, text, "muse-video-2-稳定")
		assert.NotContains(t, text, "prompthubs_video")
		if path == "/v1/videos/"+id {
			assert.Equal(t, "muse-alias", gjson.Get(text, "model").String())
			assert.Equal(t, "completed", gjson.Get(text, "status").String())
		}
	}
	downloadURL := "/v1/videos/" + id + "/content"
	anonymous := httptest.NewRecorder()
	f.engine.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, downloadURL, nil))
	assert.Equal(t, http.StatusUnauthorized, anonymous.Code)
	assert.Zero(t, downloads.Load())
	content := f.request(t, downloadURL, "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, content.Body.String())
	assert.NotContains(t, fmt.Sprint(content.Header()), "private-job")

	req := httptest.NewRequest(http.MethodGet, downloadURL, nil)
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Range", "bytes=0-1")
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "bytes 0-1/24", rec.Header().Get("Content-Range"))
	assert.Equal(t, hjmTestMP4[:2], rec.Body.String())
	assert.EqualValues(t, 2, downloads.Load())
	f.balance(t, 9600)
}

func TestPromptHubsVideoImmediate(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			posts.Add(1)
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"model":"muse-video-2-稳定","version":"video.v1","operation":"text_to_video",
				"prompt":"lake","duration_seconds":12,"resolution":"720p","aspect_ratio":"16:9","generate_audio":true}`, string(raw))
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"task_id":"private-job","status":"completed","duration_seconds":5,"charged_amount":77,
				"outputs":[{"content_url":"https://private-link/video"}]}`)
		case "GET /v1/videos/private-job/content":
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, hjmTestMP4)
		default:
			assert.Fail(t, "immediate result must not require polling", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	const body = `{"model":"muse-video-2-稳定","prompt":"lake","seconds":"12"}`
	created := f.request(t, "/v1/videos", "immediate", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	assert.Equal(t, "completed", gjson.Get(created.Body.String(), "status").String())
	f.balance(t, 9700)
	replay := f.request(t, "/v1/videos", "immediate", body, http.StatusOK)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
	query := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.True(t, gjson.Get(query.Body.String(), "video_available").Bool())
	content := f.request(t, "/v1/videos/"+id+"/content", "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, content.Body.String())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9700)
}

func TestPromptHubsVideoFramesAndRefund(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			posts.Add(1)
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"model":"muse-video-2-稳定","version":"video.v1","operation":"image_to_video",
				"prompt":"lake","duration_seconds":10,"resolution":"720p","aspect_ratio":"16:9","generate_audio":true,
				"media_inputs":[{"kind":"image","role":"first_frame","url":"https://example.com/start.jpg"},
					{"kind":"image","role":"last_frame","url":"https://example.com/end.jpg"}]}`, string(raw))
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
		case "GET /v1/videos/private-job":
			fmt.Fprint(w, `{"id":"private-job","status":"failed","error":{"message":"private-error"},"charged_amount":99}`)
		default:
			assert.Fail(t, "unexpected upstream request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	const body = `{"model":"muse-video-2-稳定","prompt":"lake","first_frame_url":"https://example.com/start.jpg","last_frame_url":"https://example.com/end.jpg"}`
	created := f.request(t, "/v1/videos", "", body, http.StatusOK)
	key := created.Header().Get("Idempotency-Key")
	require.NotEmpty(t, key)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	f.balance(t, 9400)
	service.RunTaskPollingOnce(t.Context(), nil)
	failed := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String())
	f.request(t, "/v1/tasks/"+id, "", "", http.StatusOK)
	replay := f.request(t, "/v1/videos", key, body, http.StatusOK)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
}

func TestPromptHubsVideoExhaustedToken(t *testing.T) {
	for _, tc := range []struct{ name, usage string }{
		{"duration unavailable", ""},
		{"longer than reserved", `,"duration_seconds":15`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var downloads atomic.Int32
			f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					fmt.Fprint(w, `{"id":"private-job","status":"completed","video_available":true`+tc.usage+`}`)
				case "GET /v1/videos/private-job/content":
					downloads.Add(1)
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, hjmTestMP4)
				default:
					assert.Fail(t, "unexpected upstream request", "%s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Updates(map[string]any{
				"remain_quota": 500, "model_limits_enabled": true, "model_limits": "muse-alias",
			}).Error)
			created := f.request(t, "/v1/videos", "last", `{"model":"muse-alias","prompt":"lake"}`, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			_, err := model.ValidateUserToken("videotestkey")
			require.ErrorIs(t, err, model.ErrTokenInvalid)
			service.RunTaskPollingOnce(t.Context(), nil)
			query := "/v1/videos/" + id
			done := f.request(t, query, "", "", http.StatusOK)
			assert.Equal(t, "completed", gjson.Get(done.Body.String(), "status").String())
			content := f.request(t, query+"/content", "", "", http.StatusOK)
			assert.Equal(t, hjmTestMP4, content.Body.String())
			token, err := model.ValidateTaskQueryToken("videotestkey")
			require.NoError(t, err)
			assert.Zero(t, token.RemainQuota)
			assert.Equal(t, 500, token.UsedQuota)
			token.ModelLimits = "different-model"
			require.NoError(t, token.Update())
			f.request(t, query, "", "", http.StatusUnauthorized)
			f.request(t, query+"/content", "", "", http.StatusUnauthorized)
			assert.EqualValues(t, 1, downloads.Load())
		})
	}
}

func TestPromptHubsVideoInvalidRequestsNeverCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, tc := range []struct{ name, fields string }{
		{"short", `"duration_seconds":3`},
		{"fraction", `"duration_seconds":10.5`},
		{"long", `"duration_seconds":31`},
		{"duration mismatch", `"seconds":5,"duration_seconds":6`},
		{"multiple outputs", `"n":2`},
		{"video with frame", `"media_inputs":[{"kind":"image","role":"first_frame","url":"https://example.com/start.jpg"},
			{"kind":"video","role":"reference","url":"https://example.com/lake.mp4"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", "invalid", `{"model":"muse-alias","prompt":"lake",`+tc.fields+`}`, http.StatusBadRequest)
			f.balance(t, 10000)
		})
	}
	assert.Zero(t, posts.Load())
}

func TestPromptHubsVideoRejectedReceiptIsPrivate(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusGatewayTimeout} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var posts atomic.Int32
			f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				fmt.Fprint(w, `{"error":{"message":"private-error https://private-link/file"},"charged_amount":99}`)
			})
			const body = `{"model":"muse-alias","prompt":"lake"}`
			f.request(t, "/v1/videos", "rejected", body, code)
			f.request(t, "/v1/videos", "rejected", body, http.StatusConflict)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000)
		})
	}
}
