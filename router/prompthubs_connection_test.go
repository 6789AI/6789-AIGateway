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
