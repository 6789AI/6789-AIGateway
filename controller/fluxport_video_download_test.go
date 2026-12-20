package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVideoProxyFluxPortSnapshotAndRange(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	settings := system_setting.GetFetchSetting()
	prevSettings, prevCache := *settings, common.MemoryCacheEnabled
	t.Cleanup(func() {
		*settings, common.MemoryCacheEnabled = prevSettings, prevCache
	})
	common.MemoryCacheEnabled = false
	*settings = system_setting.FetchSetting{EnableSSRFProtection: true, AllowPrivateIp: true}
	if service.GetSSRFProtectedHTTPClient() == nil {
		service.InitHttpClient()
	}

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Referer"))
		assert.Equal(t, "bytes=2-4", r.Header.Get("Range"))
		assert.Equal(t, `"v1"`, r.Header.Get("If-Range"))
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 2-4/8")
		w.Header().Set("Content-Length", "3")
		w.Header().Set("Set-Cookie", "cdn-secret=value")
		w.WriteHeader(http.StatusPartialContent)
		if r.Method != http.MethodHead {
			_, err := w.Write([]byte("234"))
			assert.NoError(t, err)
		}
	}))
	t.Cleanup(cdn.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/changed/v1/videos/legacy/content" {
			assert.Equal(t, "Bearer legacy-key", r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "video/mp4")
			_, err := w.Write([]byte("legacy video"))
			assert.NoError(t, err)
			return
		}
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("X-Extra"))
		if r.URL.Path == "/proxy/v1/videos/expired/content" {
			http.Error(w, "private provider details", http.StatusGone)
			return
		}
		assert.Equal(t, "/proxy/v1/videos/job_42/content", r.URL.Path)
		if r.Header.Get("Range") == "bytes=9-" {
			w.Header().Set("Content-Range", "bytes */8")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		http.Redirect(w, r, cdn.URL+"/signed.mp4", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(upstream.Close)

	changedURL := upstream.URL + "/changed"
	ch := &model.Channel{
		Type: constant.ChannelTypeSora, BaseURL: &changedURL, Key: "rotated-a\nrotated-b",
		OtherSettings: `{"video_protocol":"openai"}`,
	}
	require.NoError(t, model.DB.Create(ch).Error)
	task := &model.Task{
		TaskID: "public", Platform: constant.TaskPlatformFluxPortVideo, Status: model.TaskStatusSuccess,
		ChannelId: ch.Id, Data: []byte(`{"id":"job_42","status":"completed","video_available":true}`),
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "job_42",
			PollingConfig: &model.TaskPollingConfig{
				URL: upstream.URL + "/proxy/v1/videos/job_42", VideoProtocol: dto.VideoProtocolFluxPort,
				Headers: http.Header{"Authorization": {"Bearer original-key"}, "X-Extra": {"private"}},
			},
		},
	}
	require.NoError(t, task.Insert())

	router := gin.New()
	router.GET("/v1/videos/:task_id/content", VideoProxy)
	router.HEAD("/v1/videos/:task_id/content", VideoProxy)
	request := func(method, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/videos/public/content", nil)
		req.Header.Set("Authorization", "Bearer downstream-key")
		req.Header.Set("Range", byteRange)
		req.Header.Set("If-Range", `"v1"`)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := request(method, "bytes=2-4")
		require.Equal(t, http.StatusPartialContent, rec.Code, rec.Body.String())
		assert.Equal(t, "bytes 2-4/8", rec.Header().Get("Content-Range"))
		assert.Equal(t, "3", rec.Header().Get("Content-Length"))
		assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		assert.Empty(t, rec.Header().Get("Set-Cookie"))
		if method == http.MethodHead {
			assert.Empty(t, rec.Body.String())
		} else {
			assert.Equal(t, "234", rec.Body.String())
		}
	}
	rec := request(http.MethodGet, "bytes=9-")
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, rec.Code)
	assert.Equal(t, "bytes */8", rec.Header().Get("Content-Range"))

	// Legacy Sora tasks retain their previous download contract, even after opting in.
	ch.Key, ch.OtherSettings = "legacy-key", `{"video_protocol":"fluxport"}`
	require.NoError(t, model.DB.Save(ch).Error)
	legacy := &model.Task{
		TaskID: "legacy", Platform: constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora)),
		ChannelId: ch.Id, Status: model.TaskStatusSuccess,
	}
	require.NoError(t, legacy.Insert())
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/videos/legacy/content", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "legacy video", rec.Body.String())

	// An allowed origin must not be able to redirect into a blocked port.
	origin, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	settings.AllowedPorts = []string{origin.Port()}
	assert.Equal(t, http.StatusBadGateway, request(http.MethodGet, "bytes=2-4").Code)
	settings.AllowPrivateIp = false
	assert.Equal(t, http.StatusForbidden, request(http.MethodGet, "bytes=2-4").Code)

	settings.AllowPrivateIp = true
	task.PrivateData.UpstreamTaskID = "expired"
	task.PrivateData.PollingConfig.URL = upstream.URL + "/proxy/v1/videos/expired"
	require.NoError(t, model.DB.Save(task).Error)
	rec = request(http.MethodGet, "")
	assert.Equal(t, http.StatusGone, rec.Code)
	assert.Contains(t, rec.Body.String(), "video_expired")
	assert.NotContains(t, rec.Body.String(), "private provider details")

	task.PrivateData.UpstreamTaskID = "other_job"
	require.NoError(t, model.DB.Save(task).Error)
	assert.Equal(t, http.StatusBadGateway, request(http.MethodGet, "bytes=2-4").Code)
	task.PrivateData.PollingConfig = nil
	require.NoError(t, model.DB.Save(task).Error)
	assert.Equal(t, http.StatusBadGateway, request(http.MethodGet, "bytes=2-4").Code)
}

func TestVideoProxyFluxPortAssetAvailability(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	router := gin.New()
	router.GET("/v1/videos/:task_id/content", VideoProxy)
	for _, tc := range []struct {
		id       string
		platform constant.TaskPlatform
		status   model.TaskStatus
		data     string
		code     int
		message  string
	}{
		{"saving", constant.TaskPlatformFluxPortVideo, model.TaskStatusInProgress, `{"status":"completed","asset_state":"saving"}`, http.StatusConflict, "video_not_ready"},
		{"waiting", constant.TaskPlatformFluxPortVideo, model.TaskStatusSuccess, `{"status":"completed","video_available":false}`, http.StatusConflict, "video_not_ready"},
		{"expired", constant.TaskPlatformFluxPortVideo, model.TaskStatusSuccess, `{"status":"completed","video_expired":true}`, http.StatusGone, "video_expired"},
		{"images", constant.TaskPlatformFluxPort, model.TaskStatusSuccess, `{}`, http.StatusNotFound, "Task not found"},
		{"tripo", constant.TaskPlatformTripo3D, model.TaskStatusSuccess, `{}`, http.StatusNotFound, "Task not found"},
		{"ali_image", constant.TaskPlatformAsyncImageAli, model.TaskStatusSuccess, `{}`, http.StatusNotFound, "Task not found"},
		{"new_api_image", constant.TaskPlatformAsyncImageNewAPI, model.TaskStatusSuccess, `{}`, http.StatusNotFound, "Task not found"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			task := &model.Task{TaskID: tc.id, Platform: tc.platform, Status: tc.status, Data: []byte(tc.data)}
			require.NoError(t, task.Insert())
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/videos/"+tc.id+"/content", nil))
			assert.Equal(t, tc.code, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.message)
			if tc.code == http.StatusConflict {
				assert.Equal(t, "5", rec.Header().Get("Retry-After"))
			}
		})
	}
}
