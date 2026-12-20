package fluxport

import (
	"context"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tripoContext(t *testing.T, route, body, upstream string) (*gin.Context, *relaycommon.RelayInfo, *TripoAdaptor) {
	t.Helper()
	previous := constant.UpdateTask
	constant.UpdateTask = true
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", gin.MIMEJSON)
	t.Cleanup(func() { common.CleanupBodyStorage(c); constant.UpdateTask = previous })
	info := &relaycommon.RelayInfo{
		RelayMode:     relayconstant.RelayModeTripo3DSubmit,
		ChannelMeta:   &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example.com/prefix/v1/tripo3d/", ApiKey: "original-key", UpstreamModelName: upstream},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{UpstreamIdempotencyKey: "c52e3871-1bc3-4287-a315-0453b868ed5c"},
	}
	a := &TripoAdaptor{}
	a.Init(info)
	return c, info, a
}

func TestTripo3DNativeRequests(t *testing.T) {
	for _, tc := range []struct{ name, route, upstream, input, want string }{
		{"explicit false", constant.Tripo3DGeneratePath, constant.Tripo3DV31,
			`{"model":"alias","prompt":"猫头鹰","faceCount":2000000,"enableTexture":true,"textureOptions":{"texRes":"8K","removeLighting":false}}`,
			`{"model":"v3.1-20260211","prompt":"猫头鹰","faceCount":2000000,"enableTexture":true,"textureOptions":{"texRes":"8K","removeLighting":false}}`},
		{"single image", constant.Tripo3DGeneratePath, constant.Tripo3DV30,
			`{"imageUrl":"https://cdn.example.com/front?sig=a%2Bb","faceCount":1,"enableTexture":false}`,
			`{"model":"v3.0-20250812","imageUrl":"https://cdn.example.com/front?sig=a%2Bb","faceCount":1,"enableTexture":false}`},
		{"views stay aligned", constant.Tripo3DGeneratePath, constant.Tripo3DV30,
			`{"imageList":["https://cdn.example.com/r","https://cdn.example.com/f"],"imageTagList":["rearView","frontView"],"textureOptions":{"texRes":"4K"}}`,
			`{"model":"v3.0-20250812","imageList":["https://cdn.example.com/r","https://cdn.example.com/f"],"imageTagList":["rearView","frontView"],"textureOptions":{"texRes":"4K"}}`},
		{"segment", constant.Tripo3DSegmentPath, "tripo3d-segment",
			`{"model":"tripo3d-segment","glbUrl":"https://cdn.example.com/model.glb"}`,
			`{"glbUrl":"https://cdn.example.com/model.glb"}`},
		{"decimate", constant.Tripo3DDecimatePath, "tripo3d-decimate",
			`{"fbxUrl":"https://cdn.example.com/file.fbx","polygonType":"quadrilateral","numOfFaces":100}`,
			`{"fbxUrl":"https://cdn.example.com/file.fbx","polygonType":"quadrilateral","numOfFaces":100}`},
		{"image to mesh", constant.Tripo3DImage2DecimatePath, "tripo3d-image2decimate",
			`{"imageUrl":"https://cdn.example.com/front","numOfFaces":60000,"modelVersion":"v3.0"}`,
			`{"imageUrl":"https://cdn.example.com/front","numOfFaces":60000,"modelVersion":"v3.0"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := tripoContext(t, tc.route, tc.input, tc.upstream)
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			require.Nil(t, a.ValidateMappedTaskRequest(c, info))
			endpoint, err := a.BuildRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, "https://provider.example.com/prefix"+tc.route, endpoint)
			body, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			b, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(b))
		})
	}
}

func TestTripo3DValidationBeforeBilling(t *testing.T) {
	for _, tc := range []struct{ name, route, body string }{
		{"no input", constant.Tripo3DGeneratePath, `{}`},
		{"multiple inputs", constant.Tripo3DGeneratePath, `{"prompt":"owl","imageUrl":"https://img.example.com/1"}`},
		{"length in characters", constant.Tripo3DGeneratePath, `{"prompt":"` + strings.Repeat("鸟", 2001) + `"}`},
		{"unexpected tokens", constant.Tripo3DGeneratePath, `{"prompt":"bird","max_tokens":-1}`},
		{"count bypass", constant.Tripo3DGeneratePath, `{"prompt":"owl","n":3}`},
		{"unknown nested parameter", constant.Tripo3DGeneratePath, `{"prompt":"owl","textureOptions":{"resolution":"2K"}}`},
		{"disabled texture with options", constant.Tripo3DGeneratePath, `{"prompt":"owl","enableTexture":false,"textureOptions":{"texRes":"4K"}}`},
		{"zero face count", constant.Tripo3DGeneratePath, `{"prompt":"owl","faceCount":0}`},
		{"large face count", constant.Tripo3DGeneratePath, `{"prompt":"owl","faceCount":2000001}`},
		{"fraction", constant.Tripo3DGeneratePath, `{"prompt":"owl","faceCount":1.5}`},
		{"invalid image", constant.Tripo3DGeneratePath, `{"imageUrl":"file:///front.png"}`},
		{"single view", constant.Tripo3DGeneratePath, `{"imageList":["https://cdn.example.com/f"],"imageTagList":["frontView"]}`},
		{"missing tag", constant.Tripo3DGeneratePath, `{"imageList":["https://cdn.example.com/r","https://cdn.example.com/f"],"imageTagList":["frontView"]}`},
		{"unknown tag", constant.Tripo3DGeneratePath, `{"imageList":["https://cdn.example.com/r","https://cdn.example.com/f"],"imageTagList":["unknownView","frontView"]}`},
		{"no front", constant.Tripo3DGeneratePath, `{"imageList":["https://cdn.example.com/r","https://cdn.example.com/l"],"imageTagList":["rearView","leftView"]}`},
		{"duplicate tag", constant.Tripo3DGeneratePath, `{"imageList":["https://cdn.example.com/r","https://cdn.example.com/f"],"imageTagList":["frontView","frontView"]}`},
		{"wrong model", constant.Tripo3DSegmentPath, `{"glbUrl":"https://cdn.example.com/model.glb","model":"tripo3d-decimate"}`},
		{"wrong file", constant.Tripo3DSegmentPath, `{"fbxUrl":"https://cdn.example.com/file.fbx"}`},
		{"missing count", constant.Tripo3DDecimatePath, `{"fbxUrl":"https://cdn.example.com/model.fbx"}`},
		{"small count", constant.Tripo3DDecimatePath, `{"fbxUrl":"https://cdn.example.com/model.fbx","numOfFaces":99}`},
		{"large count", constant.Tripo3DImage2DecimatePath, `{"imageUrl":"https://cdn.example.com/front","numOfFaces":60001}`},
		{"polygon", constant.Tripo3DDecimatePath, `{"fbxUrl":"https://cdn.example.com/model.fbx","numOfFaces":6000,"polygonType":"square"}`},
		{"model version", constant.Tripo3DImage2DecimatePath, `{"imageUrl":"https://cdn.example.com/front","numOfFaces":8000,"modelVersion":"v3.1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := tripoContext(t, tc.route, tc.body, "")
			taskErr := a.ValidateRequestAndSetAction(c, info)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.True(t, taskErr.LocalError)
		})
	}
	c, info, a := tripoContext(t, constant.Tripo3DGeneratePath, `{"prompt":"owl","model":"alias","textureOptions":{"texRes":"8K"}}`, constant.Tripo3DV30)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	taskErr := a.ValidateMappedTaskRequest(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Contains(t, taskErr.Message, "8K")
}

func TestTripo3DSubmissionDisconnect(t *testing.T) {
	c, info, a := tripoContext(t, constant.Tripo3DGeneratePath, `{"prompt":"owl"}`, constant.Tripo3DV31)
	ctx, disconnect := context.WithCancel(c.Request.Context())
	t.Cleanup(disconnect)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		disconnect()
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"creationsId":"accepted"}`)
	}))
	t.Cleanup(server.Close)
	info.ChannelBaseUrl = server.URL
	a.Init(info)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.Nil(t, a.ValidateMappedTaskRequest(c, info))
	body, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)

	// Do not start a new charge for a caller who has already gone away.
	aborted, cancel := context.WithCancel(ctx)
	cancel()
	c.Request = c.Request.WithContext(aborted)
	_, err = a.DoRequest(c, info, body)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, ctx.Err())

	// Once sent, recover the receipt for durable idempotency despite disconnect.
	c.Request = c.Request.WithContext(ctx)
	resp, err := a.DoRequest(c, info, body)
	require.NoError(t, err)
	_, bounded := resp.Request.Context().Deadline()
	assert.True(t, bounded)
	assert.ErrorIs(t, ctx.Err(), context.Canceled)
	id, _, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "accepted", id)
}

func TestTripo3DPollingUsesOriginalKeyAndRejectsRedirects(t *testing.T) {
	const segment = `{"glbUrl":"https://cdn.example.com/test.glb"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/tripo3d/mesh/segment":
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "c52e3871-1bc3-4287-a315-0453b868ed5c", r.Header.Get("Idempotency-Key"))
			w.Header().Set("Retry-After", "14")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"worksId":9007199254740993,"query":"https://external.example.com/works/9007199254740993"}`))
		case "/v1/tripo3d/works/9007199254740993":
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Empty(t, r.Header.Get("Idempotency-Key"))
			http.Redirect(w, r, "/leak", http.StatusTemporaryRedirect)
		case "/v1/tripo3d/generate":
			http.Redirect(w, r, "/leak", http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	c, info, a := tripoContext(t, constant.Tripo3DSegmentPath, segment, "tripo3d-segment")
	info.ChannelBaseUrl = server.URL + "/v1"
	a.Init(info)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.Nil(t, a.ValidateMappedTaskRequest(c, info))
	body, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	resp, err := a.DoRequest(c, info, body)
	require.NoError(t, err)
	id, _, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "14", c.Writer.Header().Get("Retry-After"))
	assert.Equal(t, "9007199254740993", id)
	cfg, err := a.TaskPollingConfig(id)
	require.NoError(t, err)
	assert.Equal(t, server.URL+"/v1/tripo3d/works/9007199254740993", cfg.URL)
	resp, err = (&TripoAdaptor{}).FetchTask("https://other.example.com", "changed-key", map[string]any{"task_id": id, "action": info.Action, "polling_config": cfg}, "")
	require.NoError(t, err)
	_, bounded := resp.Request.Context().Deadline()
	assert.True(t, bounded)
	resp.Body.Close()
	assert.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)

	c, info, a = tripoContext(t, constant.Tripo3DGeneratePath, `{"prompt":"owl"}`, constant.Tripo3DV31)
	info.ChannelBaseUrl = server.URL
	a.Init(info)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.Nil(t, a.ValidateMappedTaskRequest(c, info))
	body, err = a.BuildRequestBody(c, info)
	require.NoError(t, err)
	client, err := service.GetHttpClientWithProxySettings("", info.ChannelSetting)
	require.NoError(t, err)
	previous := client.Timeout
	t.Cleanup(func() { client.Timeout = previous })
	client.Timeout = 10 * time.Second
	resp, err = a.DoRequest(c, info, body)
	require.NoError(t, err)
	deadline, bounded := resp.Request.Context().Deadline()
	assert.True(t, bounded)
	assert.LessOrEqual(t, time.Until(deadline), client.Timeout)
	_, _, taskErr = a.DoResponse(c, resp, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
}

func TestTripo3DPublicResponseAndSettlement(t *testing.T) {
	plugin, ok := jsplugin.DefaultRegistry.Get("tripo3d")
	require.True(t, ok)
	poll := taskcommon.PluginPoll{Plugin: plugin}

	a := &TripoAdaptor{}
	for _, body := range []string{
		`{"status":"success","files":{}}`,
		`{"status":"success","files":{"glb":"javascript:alert(0)"}}`,
		`{"id":"first","creationsId":"second","status":"failed"}`,
	} {
		_, err := a.ParseTaskResult(poll, []byte(body))
		require.Error(t, err)
	}
	for _, status := range []string{"uncertain", "submitting", "retryable", "running"} {
		body := []byte(`{"id":"private","status":"` + status + `","retry_same_request":false,"charged_amount":123,"query":"https://provider.example.com/private"}`)
		result, err := a.ParseTaskResult(poll, body)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusInProgress, result.Status)
		b, err := Tripo3DResponse(&model.Task{Action: constant.TaskActionTripo3DGenerate, TaskID: "task_public", Status: model.TaskStatusInProgress, Data: body})
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"task_public","creationsId":"task_public","query":"/v1/tripo3d/query/task_public","status":"`+status+`","retry_same_request":false}`, string(b))
	}
	body := []byte(`{"status":"success","worksId":"private","charged_amount":12,"files":{"glb":"https://assets.example.com/owl.glb?signature=123","fbx":"https://assets.example.com/owl.fbx","obj":"https://assets.example.com/owl.obj","private":"https://provider.example.com/private"}}`)
	result, err := a.ParseTaskResult(poll, body)
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusSuccess, result.Status)
	assert.Equal(t, "private", result.TaskID)
	b, err := Tripo3DResponse(&model.Task{Action: constant.TaskActionTripo3DDecimate, TaskID: "task_public", Status: model.TaskStatusSuccess, Data: body})
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"task_public","worksId":"task_public","query":"/v1/tripo3d/works/task_public","status":"success","files":{"glb":"https://assets.example.com/owl.glb?signature=123","fbx":"https://assets.example.com/owl.fbx","obj":"https://assets.example.com/owl.obj"}}`, string(b))
}
