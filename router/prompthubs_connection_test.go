package router

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func rotatePromptHubsChannel(t *testing.T, f fluxVideoFixture, endpoint string) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.AuditLog{}))
	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	root := model.User{Username: "operator", AffCode: "oper", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&root).Error)
	body, err := common.Marshal(map[string]any{
		"id": ch.Id, "type": ch.Type, "name": ch.Name, "models": ch.Models, "setting": ch.Setting,
		"base_url": endpoint, "key": "second-account", "header_override": `{"X-Account":"second"}`,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("id", root.Id)
	c.Set("role", root.Role)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/channel", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	controller.UpdateChannel(c)
	require.True(t, gjson.Get(rec.Body.String(), "success").Bool(), rec.Body.String())
}

func TestPromptHubsVideoKeepsOriginalConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setup     func(*testing.T, http.HandlerFunc) fluxVideoFixture
		body      string
		reserve   int
		immediate bool
	}{
		{"muse", setupPromptHubsVideo, `{"model":"muse-alias","prompt":"lake"}`, 500, false},
		{"s25", setupPromptHubsS25, `{"model":"s25-alias","prompt":"lake","resolution":"4k"}`, 250, false},
		{"s20_immediate", setupPromptHubsS20, `{"model":"s20-alias","prompt":"lake","resolution":"4k"}`, 250, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var originalPolls, originalDownloads, newPolls, newDownloads atomic.Int32
			f := tc.setup(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				assert.Equal(t, "first", r.Header.Get("X-Account"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					if tc.immediate {
						fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
						return
					}
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					originalPolls.Add(1)
					fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":4}`)
				case "GET /v1/videos/private-job/content":
					originalDownloads.Add(1)
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, hjmTestMP4)
				default:
					assert.Fail(t, "unexpected original request", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("header_override", `{"X-Account":"first"}`).Error)
			first := f.request(t, "/v1/videos", "first", tc.body, http.StatusOK)
			firstID := gjson.Get(first.Body.String(), "id").String()
			require.NotEmpty(t, firstID)
			f.balance(t, 10000-tc.reserve)

			// A new account may reuse the very same private job number.
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer second-account", r.Header.Get("Authorization"))
				assert.Equal(t, "second", r.Header.Get("X-Account"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					newPolls.Add(1)
					fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
				case "GET /v1/videos/private-job/content":
					newDownloads.Add(1)
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, hjmTestMP4+"second")
				default:
					assert.Fail(t, "unexpected second request", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(second.Close)
			rotatePromptHubsChannel(t, f, second.URL)
			created := f.request(t, "/v1/videos", "second", tc.body, http.StatusOK)
			secondID := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, secondID)
			require.NotEqual(t, firstID, secondID)
			f.balance(t, 10000-2*tc.reserve)

			service.RunTaskPollingOnce(t.Context(), nil)
			expected := 10000 - tc.reserve - 200
			if tc.immediate {
				expected = 10000 - 2*tc.reserve
				assert.Zero(t, originalPolls.Load())
			} else {
				assert.EqualValues(t, 1, originalPolls.Load())
			}
			assert.EqualValues(t, 1, newPolls.Load())
			f.balance(t, expected)
			for id, want := range map[string]string{firstID: hjmTestMP4, secondID: hjmTestMP4 + "second"} {
				status := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
				assert.Equal(t, "completed", gjson.Get(status.Body.String(), "status").String())
				assert.NotContains(t, status.Body.String(), "second-account")
				assert.NotContains(t, status.Body.String(), second.URL)
				for _, path := range []string{"/v1/videos/" + id + "/content", "/v1/tasks/" + id + "/artifacts/video/content"} {
					download := f.request(t, path, "", "", http.StatusOK)
					assert.Equal(t, want, download.Body.String())
				}
			}
			assert.EqualValues(t, 2, originalDownloads.Load())
			assert.EqualValues(t, 2, newDownloads.Load())
			f.balance(t, expected)
		})
	}
}

func TestPromptHubsMuseHostedRedirect(t *testing.T) {
	const signed = "https://cdn.example.org/private-job.mp4?sig=private-link%2Babc"
	const expired = "https://cdn.example.org/private-job.mp4?sig=expired"
	var posts, hosted, downloads atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		assert.Equal(t, "first", r.Header.Get("X-Account"))
		switch r.URL.Path {
		case "/v1/videos":
			posts.Add(1)
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
		case "/v1/videos/private-job":
			fmt.Fprint(w, `{"id":"private-job","status":"completed","outputs":[{"content_url":"https://stale.example.org/v1/videos/private-job/content?sig=expired"}]}`)
		case "/v1/videos/private-job/content":
			if hosted.Add(1) == 1 {
				http.Redirect(w, r, expired, http.StatusTemporaryRedirect)
				return
			}
			http.Redirect(w, r, signed, http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("header_override", `{"X-Account":"first"}`).Error)
	client := service.PublicMediaHTTPClient()
	previous := client.Transport
	t.Cleanup(func() { client.Transport = previous })
	client.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range []string{"Authorization", "Cookie", "Referer", "X-Account", "If-Range"} {
			assert.Empty(t, r.Header.Get(name), name)
		}
		if r.URL.String() == expired {
			w.Header().Set("X-Provider", "private-account")
			http.Error(w, "private-error "+expired, http.StatusForbidden)
			return
		}
		downloads.Add(1)
		assert.Equal(t, signed, r.URL.String())
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Disposition", "attachment; filename=private-job.mp4")
		w.Header().Set("ETag", "private-job")
		w.Header().Set("Content-Location", signed)
		if r.Method == http.MethodHead {
			return
		}
		if r.Header.Get("Range") == "bytes=0-7" {
			w.Header().Set("Content-Range", "bytes 0-7/24")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, hjmTestMP4[:8])
			return
		}
		fmt.Fprint(w, hjmTestMP4)
	})

	created := f.request(t, "/v1/videos", "muse", `{"model":"muse-alias","prompt":"lake"}`, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	service.RunTaskPollingOnce(t.Context(), nil)
	f.balance(t, 9500)
	video := "/v1/videos/" + id + "/content"
	artifact := "/v1/tasks/" + id + "/artifacts/video/content"
	// A failed CDN fetch must stay private and leave the paid job retrievable.
	denied := f.request(t, video, "", "", http.StatusBadGateway)
	assert.Equal(t, "artifact_upstream_auth_failed", gjson.Get(denied.Body.String(), "error.code").String())
	assert.NotContains(t, fmt.Sprint(denied.Header()), "private-")
	assert.NotContains(t, denied.Body.String(), "cdn.example.org")
	f.balance(t, 9500)
	full := f.request(t, video, "", "", http.StatusOK)
	require.Equal(t, hjmTestMP4, full.Body.String())
	assert.NotContains(t, fmt.Sprint(full.Header()), "private-")

	// Older rows identify the plugin via the execution snapshot and retain
	// only the original submission fingerprint for connection verification.
	task, found, err := model.GetByTaskId(f.userID, id)
	require.NoError(t, err)
	require.True(t, found)
	task.PrivateData.PollingConfig = nil
	task.PrivateData.Key = ""
	require.NoError(t, model.DB.Model(task).Updates(map[string]any{"platform": "61", "private_data": task.PrivateData}).Error)
	for _, path := range []string{video, artifact} {
		for _, tc := range []struct {
			method, byteRange string
			code              int
			want              string
		}{
			{http.MethodGet, "", http.StatusOK, hjmTestMP4},
			{http.MethodGet, "bytes=0-7", http.StatusPartialContent, hjmTestMP4[:8]},
			{http.MethodHead, "", http.StatusOK, ""},
		} {
			req := httptest.NewRequest(tc.method, path, nil)
			req.Header.Set("Authorization", "Bearer sk-videotestkey")
			if tc.byteRange != "" {
				req.Header.Set("Range", tc.byteRange)
				req.Header.Set("If-Range", `"old-version"`)
			}
			rec := httptest.NewRecorder()
			f.engine.ServeHTTP(rec, req)
			require.Equal(t, tc.code, rec.Code, path)
			assert.Equal(t, tc.want, rec.Body.String())
			if tc.byteRange != "" {
				assert.Equal(t, "bytes 0-7/24", rec.Header().Get("Content-Range"))
			}
			assert.Equal(t, "video/mp4", rec.Header().Get("Content-Type"))
			assert.NotContains(t, fmt.Sprint(rec.Header()), "private-")
		}
	}
	assert.EqualValues(t, 7, downloads.Load())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9500)
}

func TestPromptHubsVideoLegacyConnectionRequiresMatchingSubmission(t *testing.T) {
	var polls, wrongAccount atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
			return
		}
		polls.Add(1)
		fmt.Fprint(w, `{"id":"private-job","status":"in_progress","progress":45}`)
	})
	created := f.request(t, "/v1/videos", "legacy", `{"model":"muse-alias","prompt":"lake"}`, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	task, found, err := model.GetByTaskId(f.userID, id)
	require.NoError(t, err)
	require.True(t, found)
	task.PrivateData.PollingConfig = nil
	task.PrivateData.Key = ""
	require.NoError(t, model.DB.Model(task).Update("private_data", task.PrivateData).Error)
	service.RunTaskPollingOnce(t.Context(), nil)
	require.EqualValues(t, 1, polls.Load())

	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrongAccount.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(second.Close)
	rotatePromptHubsChannel(t, f, second.URL)
	service.RunTaskPollingOnce(t.Context(), nil)
	status := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.Equal(t, "in_progress", gjson.Get(status.Body.String(), "status").String())
	assert.EqualValues(t, 45, gjson.Get(status.Body.String(), "progress").Int())
	assert.Zero(t, wrongAccount.Load())
	assert.EqualValues(t, 1, polls.Load())
	f.balance(t, 9500)
}

func TestPromptHubsVideoOriginalProxyAndDamagedConnection(t *testing.T) {
	var direct, proxied atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	originalURL := ch.GetBaseURL()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		assert.Equal(t, originalURL+r.URL.Path, r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
		case "GET /v1/videos/private-job":
			fmt.Fprint(w, `{"id":"private-job","status":"completed"}`)
		case "GET /v1/videos/private-job/content":
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, hjmTestMP4)
		default:
			assert.Fail(t, "unexpected proxy request", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(proxy.Close)
	t.Cleanup(func() { service.InvalidateProxyClient(proxy.URL) })
	settings := ch.GetSetting()
	settings.Proxy = proxy.URL
	ch.SetSetting(settings)
	require.NoError(t, model.DB.Save(&ch).Error)
	created := f.request(t, "/v1/videos", "proxy", `{"model":"muse-alias","prompt":"lake"}`, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	settings.Proxy = ""
	ch.SetSetting(settings)
	ch.Key = "replacement-key"
	require.NoError(t, model.DB.Save(&ch).Error)
	service.RunTaskPollingOnce(t.Context(), nil)
	path := "/v1/videos/" + id + "/content"
	download := f.request(t, path, "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, download.Body.String())

	task, found, err := model.GetByTaskId(f.userID, id)
	require.NoError(t, err)
	require.True(t, found)
	task.PrivateData.Key = ""
	require.NoError(t, model.DB.Model(task).Update("private_data", task.PrivateData).Error)
	f.request(t, path, "", "", http.StatusGone)
	assert.EqualValues(t, 3, proxied.Load())
	assert.Zero(t, direct.Load())
	f.balance(t, 9500)
}

func TestPromptHubsVideoInvalidBaseURLRejectedBeforeSubmit(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	require.NoError(t, model.DB.Model(&ch).Update("base_url", ch.GetBaseURL()+"?signature=private-link").Error)
	f.request(t, "/v1/videos", "invalid-endpoint", `{"model":"muse-alias","prompt":"lake"}`, http.StatusServiceUnavailable)
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}

func TestPromptHubsVideoPollChecksWrappedTaskIDBeforeSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, data string
	}{
		{"different successful task", `{"task_id":"other-job","status":"SUCCESS"}`},
		{"different failed task", `{"task_id":"other-job","status":"FAILURE"}`},
		{"missing identity", `{"status":"SUCCESS"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls atomic.Int32
			f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					fmt.Fprint(w, `{"id":"original-job","status":"queued"}`)
					return
				}
				assert.Equal(t, "/v1/videos/original-job", r.URL.Path)
				if polls.Add(1) == 1 {
					fmt.Fprintf(w, `{"code":"success","data":%s}`, tc.data)
					return
				}
				fmt.Fprint(w, `{"id":"original-job","status":"completed","duration_seconds":8}`)
			})
			receipt := f.request(t, "/v1/videos", "original", `{"model":"muse-alias","prompt":"lake"}`, http.StatusOK)
			id := gjson.Get(receipt.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 9500)
			service.RunTaskPollingOnce(t.Context(), nil)
			pending := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			require.Equal(t, "queued", gjson.Get(pending.Body.String(), "status").String())
			f.balance(t, 9500)
			service.RunTaskPollingOnce(t.Context(), nil)
			completed := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			assert.Equal(t, "completed", gjson.Get(completed.Body.String(), "status").String())
			assert.EqualValues(t, 2, polls.Load())
			f.balance(t, 9600)
		})
	}
}
