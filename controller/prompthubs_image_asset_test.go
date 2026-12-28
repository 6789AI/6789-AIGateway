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
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type promptHubsImageCDN http.HandlerFunc

func (cdn promptHubsImageCDN) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	cdn(recorder, r)
	resp := recorder.Result()
	resp.Request = r
	return resp, nil
}

func TestPromptHubsImageAsset(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	const source = "https://cdn.example.org/original?sig=a%2Bb%2Fc&n=1&n=2"
	const grid = "https://cdn.example.org/preview?sig=secret"
	state, err := common.Marshal(gin.H{"images": []string{
		source, "https://cdn.example.org/html", "https://cdn.example.org/private", "https://cdn.example.org/error",
	}, "grid": grid})
	require.NoError(t, err)
	task := model.Task{
		TaskID: "task_public", Platform: constant.TaskPlatformPromptHubsImage, UserId: 7,
		Action: constant.TaskActionImageGenerate, Status: model.TaskStatusSuccess,
		Properties: model.Properties{OriginModelName: "public-alias"},
		PrivateData: model.TaskPrivateData{
			Key: "private-credential", TokenId: 17, UpstreamTaskID: "secret-job", PluginState: state,
		},
	}
	task.SetData(gin.H{"data": []gin.H{{"url": "https://untrusted.example.com/never-use"}}})
	pending, discarded, invalid, noGrid, restricted := task, task, task, task, task
	restricted.TaskID, restricted.Properties.OriginModelName = "task_restricted", "other-model"
	pending.TaskID, pending.Status = "task_pending", model.TaskStatusInProgress
	discarded.TaskID, discarded.PrivateData.ResultDiscarded = "task_discarded", true
	invalid.TaskID = "task_invalid"
	invalid.PrivateData.PluginState = []byte(`{"images":["https://localhost/secrets"]}`)
	noGrid.TaskID = "task_no_grid"
	noGrid.PrivateData.PluginState = []byte(`{"images":["https://cdn.example.org/original"]}`)
	require.NoError(t, model.DB.Create([]model.Task{task, pending, discarded, invalid, noGrid, restricted}).Error)

	// Even an installation with relaxed general-purpose fetch settings must
	// not trust private addresses or pass client/channel headers to a CDN.
	client := service.PublicMediaHTTPClient()
	before := client.Transport
	fetch := system_setting.GetFetchSetting()
	previous := *fetch
	*fetch = system_setting.FetchSetting{AllowPrivateIp: true}
	t.Cleanup(func() {
		client.Transport = before
		*fetch = previous
	})
	var calls atomic.Int32
	client.Transport = promptHubsImageCDN(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Empty(t, r.Header)
		w.Header().Set("Content-Disposition", "attachment; filename=secret-job.png")
		w.Header().Set("Set-Cookie", "secret=1")
		w.Header().Set("ETag", "secret-job")
		switch r.URL.String() {
		case source:
			http.Redirect(w, r, "/hop?sig=secret", http.StatusTemporaryRedirect)
		case "https://cdn.example.org/hop?sig=secret":
			http.Redirect(w, r, "https://images.example.org/private-job?sig=x%2Fy", http.StatusFound)
		case "https://images.example.org/private-job?sig=x%2Fy":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(original.Bytes())
		case "https://cdn.example.org/html":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<html>secret account error</html>"))
		case "https://cdn.example.org/private":
			http.Redirect(w, r, "https://127.0.0.1/secret", http.StatusFound)
		case "https://cdn.example.org/error":
			http.Error(w, "secret account error", http.StatusUnauthorized)
		case grid:
			http.Redirect(w, r, "http://images.example.org/secret", http.StatusFound)
		default:
			t.Errorf("unexpected CDN fetch %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	for _, tc := range []struct {
		name, id, key string
		user, token   int
		status        int
		requests      int32
	}{
		{"signed original through redirects", task.TaskID, "0", 7, 17, http.StatusOK, 3},
		{"HTML labeled as PNG", task.TaskID, "1", 7, 17, http.StatusBadGateway, 1},
		{"redirect to private address", task.TaskID, "2", 7, 17, http.StatusBadGateway, 1},
		{"upstream error", task.TaskID, "3", 7, 17, http.StatusBadGateway, 1},
		{"grid refuses HTTP downgrade", task.TaskID, "grid", 7, 17, http.StatusBadGateway, 1},
		{"grid is not a fifth original", task.TaskID, "4", 7, 17, http.StatusNotFound, 0},
		{"no implicit grid", noGrid.TaskID, "grid", 7, 17, http.StatusNotFound, 0},
		{"other token", task.TaskID, "0", 7, 18, http.StatusNotFound, 0},
		{"no token", task.TaskID, "0", 7, 0, http.StatusNotFound, 0},
		{"other user", task.TaskID, "grid", 8, 17, http.StatusNotFound, 0},
		{"pending", pending.TaskID, "0", 7, 17, http.StatusConflict, 0},
		{"discarded", discarded.TaskID, "0", 7, 17, http.StatusNotFound, 0},
		{"private origin", invalid.TaskID, "0", 7, 17, http.StatusNotFound, 0},
		{"disallowed alias", restricted.TaskID, "0", 7, 17, http.StatusNotFound, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := calls.Load()
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/generations/"+tc.id+"/assets/"+tc.key+"?url=https://other.example.com", nil)
			c.Request.Header.Set("Authorization", "Bearer customer")
			c.Request.Header.Set("Range", "bytes=0-14")
			c.Request.Header.Set("Cookie", "session=customer")
			c.Params = gin.Params{{Key: "task_id", Value: tc.id}, {Key: "index", Value: tc.key}}
			c.Set("id", tc.user)
			c.Set("token_id", tc.token)
			common.SetContextKey(c, constant.ContextKeyTokenModelLimitEnabled, true)
			common.SetContextKey(c, constant.ContextKeyTokenModelLimit, map[string]bool{"public-alias": true})
			FluxPortAsset(c)
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.requests, calls.Load()-initial)
			assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			for _, header := range []string{"Content-Disposition", "Location", "Set-Cookie", "ETag"} {
				assert.Empty(t, w.Header().Get(header))
			}
			if tc.status == http.StatusOK {
				assert.Equal(t, original.Bytes(), w.Body.Bytes())
				assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
				assert.Equal(t, "image/png", w.Header().Get("Content-Type"))
				return
			}
			assert.NotContains(t, w.Body.String(), "secret")
			assert.NotContains(t, w.Body.String(), "example.org")
		})
	}
}
