package controller

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFluxPortAssetURLRestrictsCredentialDestination(t *testing.T) {
	const origin = "https://api.example.com"
	const taskPath = "/v1/images/tasks/imgtask_42"
	const assetPath = taskPath + "/assets/result.png?download=1"
	const pollURL = origin + taskPath + "?view=summary"
	for _, raw := range []string{
		origin + ".invalid" + assetPath,
		origin + ":8443" + assetPath,
		"http://api.example.com" + assetPath,
		"https://user@api.example.com" + assetPath,
		"//other.example.com" + assetPath,
		"/v1/images/tasks/imgtask_43/assets/result.png",
		taskPath + "/assets/",
		taskPath + "/assets/../other",
		taskPath + "/assets/%2e%2e",
		taskPath + "/assets/..%2fother",
		taskPath + "/assets/..%255cother",
		taskPath + "/assets/..\\other",
	} {
		_, ok := fluxPortAssetURL(pollURL, "imgtask_42", raw)
		assert.False(t, ok, raw)
	}
	_, ok := fluxPortAssetURL(pollURL, "imgtask_wrong", assetPath)
	assert.False(t, ok)
	for _, raw := range []string{assetPath, origin + assetPath} {
		got, ok := fluxPortAssetURL(pollURL, "imgtask_42", raw)
		require.True(t, ok)
		assert.Equal(t, origin+assetPath, got)
	}
}

func TestFluxPortAsset(t *testing.T) {
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	var calls atomic.Int32
	const assets = "/v1/images/tasks/imgtask_42/assets/"
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "provider.invalid", r.Host)
		assert.Equal(t, "Bearer submission-key", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Cookie"))
		assert.Empty(t, r.Header.Get("X-Private"))
		w.Header().Set("Set-Cookie", "unsafe=1")
		switch r.URL.RequestURI() {
		case "/gateway" + assets + "first.png", "/gateway" + assets + "second.png?download=1":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, err := w.Write(original.Bytes())
			assert.NoError(t, err)
		case "/gateway" + assets + "redirect.png":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "/gateway" + assets + "html.png":
			w.Header().Set("Content-Type", "image/png")
			_, err := w.Write([]byte("<script>unsafe()</script>"))
			assert.NoError(t, err)
		default:
			t.Errorf("unexpected upstream request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(proxy.Close)
	t.Cleanup(func() { service.InvalidateProxyClient(proxy.URL) })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.Channel{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	previousDB, previousCache := model.DB, common.MemoryCacheEnabled
	model.DB, common.MemoryCacheEnabled = db, false
	t.Cleanup(func() {
		model.DB, common.MemoryCacheEnabled = previousDB, previousCache
		assert.NoError(t, sqlDB.Close())
	})
	channel := &model.Channel{Key: "rotated-key", BaseURL: common.GetPointer("http://other.invalid")}
	channel.SetSetting(dto.ChannelSettings{Proxy: proxy.URL})
	require.NoError(t, db.Create(channel).Error)
	task := model.Task{
		TaskID: "task_public", UserId: 7, ChannelId: channel.Id,
		Platform: constant.TaskPlatformFluxPort, Action: constant.TaskActionImageGenerate, Status: model.TaskStatusSuccess,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "imgtask_42",
			PollingConfig: &model.TaskPollingConfig{
				URL: "http://provider.invalid/gateway/v1/images/tasks/imgtask_42?view=summary",
				Headers: http.Header{
					"Authorization": {"Bearer submission-key"},
					"X-Private":     {"poll-only"},
				},
			},
		},
	}
	task.SetData(gin.H{"assets": []gin.H{
		{"url": assets + "first.png"},
		{"url": assets + "preview.png", "download_url": assets + "second.png?download=1"},
		{"url": assets + "redirect.png"},
		{"url": assets + "html.png"},
		{"url": "http://other.invalid" + assets + "stolen.png"},
	}})
	pending, other, missingAuth := task, task, task
	pending.TaskID, pending.Status = "task_pending", model.TaskStatusInProgress
	other.TaskID, other.Platform = "task_other", constant.TaskPlatformAsyncImageNewAPI
	missingAuth.TaskID, missingAuth.PrivateData.PollingConfig = "task_missing_auth", nil
	require.NoError(t, db.Create([]model.Task{task, pending, other, missingAuth}).Error)

	for _, tc := range []struct {
		name, id, index string
		user, status    int
		requests        int32
	}{
		{"first asset via url", task.TaskID, "0", 7, http.StatusOK, 1},
		{"prefer original download", task.TaskID, "1", 7, http.StatusOK, 1},
		{"reject redirect", task.TaskID, "2", 7, http.StatusBadGateway, 1},
		{"reject mislabeled HTML", task.TaskID, "3", 7, http.StatusBadGateway, 1},
		{"reject another origin", task.TaskID, "4", 7, http.StatusBadGateway, 0},
		{"missing asset", task.TaskID, "5", 7, http.StatusNotFound, 0},
		{"negative index", task.TaskID, "-1", 7, http.StatusBadRequest, 0},
		{"no credentials", task.TaskID, "0", 0, http.StatusUnauthorized, 0},
		{"another user", task.TaskID, "0", 8, http.StatusNotFound, 0},
		{"unfinished task", pending.TaskID, "0", 7, http.StatusConflict, 0},
		{"different provider", other.TaskID, "0", 7, http.StatusNotFound, 0},
		{"no snapshot", missingAuth.TaskID, "0", 7, http.StatusInternalServerError, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/generations/"+tc.id+"/assets/"+tc.index+"?url=http://other.invalid", nil)
			c.Request.Header.Set("Authorization", "Bearer customer-key")
			c.Request.Header.Set("Cookie", "client=1")
			c.Params = gin.Params{{Key: "task_id", Value: tc.id}, {Key: "index", Value: tc.index}}
			c.Set("id", tc.user)
			FluxPortAsset(c)
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.requests, calls.Load()-before)
			assert.Empty(t, w.Header().Get("Set-Cookie"))
			assert.Empty(t, w.Header().Get("Location"))
			if tc.status == http.StatusOK {
				assert.Equal(t, original.Bytes(), w.Body.Bytes())
				assert.Equal(t, "image/png", w.Header().Get("Content-Type"))
				assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
				assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			} else {
				assert.NotContains(t, w.Body.String(), "submission-key")
				assert.NotContains(t, w.Body.String(), "<script>")
			}
		})
	}
}
