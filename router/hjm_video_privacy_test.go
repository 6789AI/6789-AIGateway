package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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

// A small ISO BMFF file type box exercises the download's container check.
const hjmTestMP4 = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42"

func TestHJMVideoUnavailablePlugin(t *testing.T) {
	f := setupFluxVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		t.Error("disabled plugin must not trigger remote requests")
		w.WriteHeader(http.StatusBadGateway)
	})
	task := &model.Task{
		TaskID: model.GenerateTaskID(), Platform: constant.TaskPlatformHJMKling,
		UserId: f.userID, ChannelId: f.channelID, Status: model.TaskStatusSuccess,
		Action:      constant.TaskActionTextToVideo,
		Properties:  model.Properties{OriginModelName: "public-video", UpstreamModelName: "private-model"},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: "private-job", ResultURL: "data:text/plain,private-link"},
		Data:        []byte(`{"id":"private-job","url":"private-link"}`),
	}
	require.NoError(t, model.DB.Create(task).Error)
	path := "/v1/videos/" + task.TaskID
	query := f.request(t, path, "", "", http.StatusServiceUnavailable)
	assert.NotContains(t, query.Body.String(), "hjm_")
	assert.NotContains(t, query.Body.String(), "channel id")
	legacy := f.request(t, "/v1/video/generations/"+task.TaskID, "", "", http.StatusOK)
	assert.Equal(t, "public-video", gjson.Get(legacy.Body.String(), "data.data.model").String())
	assert.NotContains(t, legacy.Body.String(), "private-model")
	f.request(t, path+"/content", "", "", http.StatusGone)
}

func TestHJMVideoPricingError(t *testing.T) {
	f := setupHJMC19(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid pricing must not reach upstream")
		w.WriteHeader(http.StatusBadGateway)
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"c19-alias":"tiered_expr"}`,
		"billing_setting.billing_expr": `{}`,
	}))
	resp := f.request(t, "/v1/videos", "missing-price", `{"model":"c19-alias","prompt":"lake"}`, http.StatusBadRequest)
	assert.Contains(t, resp.Body.String(), "Pricing")
	assert.NotContains(t, resp.Body.String(), "seedance2.5-C19")
	assert.NotContains(t, resp.Body.String(), "hjm_c19")
	f.balance(t, 10000)
}

func TestHJMVideoPrivateReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, body, alias, upstream, pending string
		setup                                func(*testing.T, int, http.HandlerFunc) fluxVideoFixture
	}{
		{"Kling", `{"model":"kling-4.5（线路1）","prompt":"lake","first_frame":"https://example.com/start"}`, "kling-4.5（线路1）", "kling-4.5-clip-xm", "pending_confirmation", setupHJMKling},
		{"C19", `{"model":"c19-alias","prompt":"lake"}`, "c19-alias", "seedance2.5-C19", "unknown", setupHJMC19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls, posts atomic.Int32
			const extra = `"id":"private-job","charged_amount":17,"references":["https://private-link/ref"],"url":"https://private-link/file","account":"private-account","seconds":19,"resolution":"480p"`
			f := tc.setup(t, constant.ChannelTypeNewAPI, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					fmt.Fprint(w, `{"status":"queued",`+extra+`}`)
				case "GET /v1/videos/private-job":
					switch polls.Add(1) {
					case 1:
						fmt.Fprint(w, `{"status":"`+tc.pending+`","metadata":{"diagnostic":"private-error"},`+extra+`}`)
					case 2:
						fmt.Fprint(w, `{"status":"processing","progress":47,"metadata":{"reconciliation_required":true,"details":"private-error"},`+extra+`}`)
					default:
						fmt.Fprint(w, `{"status":"completed","video_available":true,`+extra+`}`)
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			common.LogConsumeEnabled = true
			created := f.request(t, "/v1/videos", "public-key", tc.body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			for _, finished := range []bool{false, false, true} {
				service.RunTaskPollingOnce(t.Context(), nil)
				for _, route := range []struct{ path, prefix string }{
					{"/v1/videos/" + id, ""},
					{"/v1/video/generations/" + id, "data.data."},
				} {
					reply := f.request(t, route.path, "", "", http.StatusOK)
					assert.Equal(t, "private, no-store", reply.Header().Get("Cache-Control"))
					text := reply.Body.String()
					for _, detail := range []string{"private-", tc.upstream, "hjm_", "references", "seconds", "resolution"} {
						assert.NotContains(t, text, detail)
					}
					result := gjson.Parse(text)
					assert.Equal(t, id, result.Get(route.prefix+"id").String())
					assert.Equal(t, tc.alias, result.Get(route.prefix+"model").String())
					assert.Equal(t, finished, result.Get(route.prefix+"video_available").Bool())
					if finished {
						assert.False(t, result.Get(route.prefix+"metadata").Exists())
						if route.prefix != "" {
							assert.Contains(t, result.Get("data.result_url").String(), "/v1/videos/"+id+"/content")
						}
					} else {
						assert.JSONEq(t, `{"reconciliation_required":true}`, result.Get(route.prefix+"metadata").Raw)
						assert.False(t, result.Get("data.result_url").Exists())
					}
				}
			}

			artifact := f.request(t, "/v1/tasks/"+id+"/artifacts", "", "", http.StatusOK)
			assert.Contains(t, artifact.Body.String(), "/v1/tasks/"+id+"/artifacts/video/content")
			replay := f.request(t, "/v1/videos", "public-key", tc.body, http.StatusOK)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
			assert.EqualValues(t, 1, posts.Load())
			logs, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
			require.NoError(t, err)
			require.Len(t, logs, 1)
			assert.NotContains(t, logs[0].Other, tc.upstream)
			assert.Equal(t, tc.alias, logs[0].ModelName)
			assert.Equal(t, id, gjson.Get(logs[0].Other, "task_id").String())
			task, found, err := model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			assert.Contains(t, string(task.Data), "private-account")
			assert.Equal(t, "private-job", task.PrivateData.UpstreamTaskID)
		})
	}
}

func TestHJMVideoPrivateDownloads(t *testing.T) {
	const webm = "\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01"
	f := setupHJMKling(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/videos":
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
		case "/v1/videos/private-job":
			fmt.Fprint(w, `{"id":"private-job","status":"completed","video_available":true}`)
		case "/v1/videos/private-job/content":
			w.Header().Set("Content-Disposition", "attachment; filename=private-job.mp4")
			w.Header().Set("ETag", `"private-job"`)
			w.Header().Set("Last-Modified", "private-name")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Type", "video/mp4; name=private-job")
			w.Header().Set("X-Provider", "private-account")
			switch r.Header.Get("Range") {
			case "bytes=0-1":
				w.Header().Set("Content-Range", "bytes 0-1/24")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, hjmTestMP4[:2])
			case "bytes=-3":
				w.Header().Set("Content-Range", "bytes 7-9/10")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, "789")
			case "bytes=0-19", "bytes=10-19":
				w.Header().Set("Content-Range", "bytes 2-14/50")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, "private-error")
			case "bytes=1-13":
				w.Header().Set("Content-Range", "bytes 1-13/10")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, "private-error")
			case "bytes=1-3":
				w.Header().Set("Content-Range", "bytes 1-3/10")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, "123")
			case "bytes=20-":
				w.Header().Set("Content-Range", "bytes */10")
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				fmt.Fprint(w, "private-error")
			case "bytes=0-5":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"error":"private-error"}`)
			case "bytes=0-6":
				fmt.Fprint(w, `{"error":"private-error"}`)
			case "bytes=0-7":
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, "<html>private-error</html>")
			case "bytes=0-8":
				w.Header().Set("Retry-After", "private-error")
				w.WriteHeader(http.StatusTooManyRequests)
			case "bytes=0-9":
				w.Header().Set("Retry-After", "15")
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "application/octet-stream")
					fmt.Fprint(w, webm)
				}
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	created := f.request(t, "/v1/videos", "download", `{"model":"kling-4.5","prompt":"lake"}`, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	service.RunTaskPollingOnce(t.Context(), nil)
	for _, path := range []string{"/v1/videos/" + id + "/content", "/v1/tasks/" + id + "/artifacts/video/content"} {
		for _, tc := range []struct {
			method, requested                string
			status                           int
			body, media, contentRange, retry string
		}{
			{"GET", "", 200, webm, "video/webm", "", ""},
			{"HEAD", "", 200, "", "video/mp4", "", ""},
			{"GET", "bytes=0-1", 206, hjmTestMP4[:2], "video/mp4", "bytes 0-1/24", ""},
			{"GET", "bytes=-3", 206, "789", "video/mp4", "bytes 7-9/10", ""},
			{"GET", "bytes=0-1,4-7", 200, webm, "video/webm", "", ""},
			{"GET", "bytes=0-19", 502, "", "", "", ""},
			{"GET", "bytes=10-19", 502, "", "", "", ""},
			{"GET", "bytes=1-13", 502, "", "", "", ""},
			{"GET", "bytes=1-3", 206, "123", "video/mp4", "bytes 1-3/10", ""},
			{"GET", "bytes=20-", 416, "", "", "bytes */10", ""},
			{"GET", "bytes=0-5", 502, "", "", "", ""},
			{"GET", "bytes=0-6", 502, "", "", "", ""},
			{"GET", "bytes=0-7", 502, "", "", "", ""},
			{"GET", "bytes=0-8", 503, "", "", "", ""},
			{"GET", "bytes=0-9", 503, "", "", "", "15"},
		} {
			req := httptest.NewRequest(tc.method, path, nil)
			req.Header.Set("Authorization", "Bearer sk-videotestkey")
			req.Header.Set("Range", tc.requested)
			rec := httptest.NewRecorder()
			f.engine.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, "%s %s %s", path, tc.requested, rec.Body.String())
			assert.NotContains(t, fmt.Sprint(rec.Header()), "private-")
			assert.NotContains(t, rec.Body.String(), "private-")
			assert.Equal(t, tc.contentRange, rec.Header().Get("Content-Range"))
			assert.Equal(t, tc.retry, rec.Header().Get("Retry-After"))
			if tc.media != "" {
				assert.Equal(t, tc.media, rec.Header().Get("Content-Type"))
				assert.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))
			}
			if tc.status < 500 {
				assert.Equal(t, tc.body, rec.Body.String())
			}
		}
	}
	f.balance(t, 9650)
}
