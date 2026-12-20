package fluxport

import (
	"fmt"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imageContext(t *testing.T, body string) (*gin.Context, *relaycommon.RelayInfo, *TaskAdaptor) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImageSubmit,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://images.example.com/v1/",
			ApiKey:            "submit-key",
			UpstreamModelName: "midjourney-v8.2",
		},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_123"},
	}
	a := &TaskAdaptor{}
	a.Init(info)
	return c, info, a
}

func TestReferenceImagesAndProviderOptions(t *testing.T) {
	for _, tc := range []struct {
		name, request, expected string
	}{
		{"imagine defaults",
			`{"model":"alias","prompt":"a mountain --v 8.2","async":true,"stream":false,"response_format":"url","aspect_ratio":"16:9","options":{"enhance":false,"seed":0}}`,
			`{"model":"midjourney-v8.2","operation":"imagine","speed":"fast","n":1,"prompt":"a mountain --v 8.2","aspect_ratio":"16:9","options":{"enhance":false,"seed":0}}`},
		{"blend",
			`{"model":"alias","operation":"blend","images":[{"image_url":"data:image/jpeg;base64,/9j/"},{"image_url":"data:image/webp;base64,UklGRg=="}],"dimensions":"LANDSCAPE"}`,
			`{"model":"midjourney-v8.2","operation":"blend","speed":"fast","n":1,"images":[{"image_url":"data:image/jpeg;base64,/9j/"},{"image_url":"data:image/webp;base64,UklGRg=="}],"dimensions":"LANDSCAPE"}`},
		{"describe",
			`{"model":"alias","operation":"describe","images":[{"image_url":"data:image/png;base64,iVBORw=="}]}`,
			`{"model":"midjourney-v8.2","operation":"describe","speed":"fast","n":1,"images":[{"image_url":"data:image/png;base64,iVBORw=="}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := imageContext(t, tc.request)
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			body, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			b, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, tc.expected, string(b))
			assert.Equal(t, 1.0, info.Request.GetTokenCountMeta().BillingRatios["n"])
		})
	}
}

func TestInvalidRequestRejectedBeforeBilling(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"missing prompt", `"operation":"imagine"`},
		{"wrong version", `"prompt":"tree --version 7"`},
		{"niji", `"prompt":"tree --niji 6"`},
		{"disabled operation", `"operation":"uploads"`},
		{"bad speed", `"prompt":"tree","speed":"relax"`},
		{"multiple calls", `"prompt":"tree","n":2`},
		{"zero count", `"prompt":"tree","n":0`},
		{"wrapped negative", `"prompt":"tree","n":18446744073686646784`},
		{"unsupported size", `"prompt":"tree","size":"1024x1024"`},
		{"sync", `"prompt":"tree","async":false`},
		{"stream", `"prompt":"tree","stream":true`},
		{"remote URL", `"operation":"describe","images":[{"image_url":"https://example.com/x.png"}]`},
		{"invalid base64", `"prompt":"tree","images":[{"image_url":"data:image/png;base64,???"}]`},
		{"blend needs two", `"operation":"blend","images":[{"image_url":"data:image/png;base64,iVBORw=="}]`},
		{"describe needs one", `"operation":"describe"`},
		{"missing action", `"operation":"pan","parent_task_id":"task_public"`},
		{"missing parent", `"operation":"variation","action_id":"v1"`},
		{"modal missing mask or zoom", `"operation":"modal","parent_task_id":"task_public","action_id":"edit","prompt":"wider"`},
		{"zoom too large", `"operation":"modal","parent_task_id":"task_public","action_id":"edit","prompt":"wider","zoom":2.1`},
		{"invalid mask type", `"operation":"modal","parent_task_id":"task_public","action_id":"edit","prompt":"tree","mask_base64":"data:image/jpeg;base64,/9j/"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := imageContext(t, `{"model":"alias",`+tc.fields+"}")
			taskErr := a.ValidateRequestAndSetAction(c, info)
			require.NotNil(t, taskErr)
			assert.True(t, taskErr.LocalError)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		})
	}
}

func TestModalFollowsOriginalEndpointAndAction(t *testing.T) {
	for _, tc := range []struct{ parent, fields string }{
		{"custom_zoom", `"zoom":1.5`},
		{"inpaint", `"mask_base64":"data:image/png;base64,iVBORw=="`},
	} {
		t.Run(tc.parent, func(t *testing.T) {
			c, info, a := imageContext(t, `{"model":"alias","operation":"modal","parent_task_id":"task_public","action_id":"confirm","prompt":"flowers",`+tc.fields+"}")
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			_, err := a.BuildRequestBody(c, info)
			require.Error(t, err)
			config, err := a.TaskPollingConfig("imgtask_private")
			require.NoError(t, err)
			parent := &model.Task{TaskID: "task_public", Platform: constant.TaskPlatformFluxPort, Status: model.TaskStatusSuccess,
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "imgtask_private", PollingConfig: config},
				Data:        []byte(`{"midjourney":{"operation":"` + tc.parent + `","requires_modal":true,"actions":[{"operation":"modal","action_id":"confirm"}]}}`)}
			original := config.URL
			config.URL = "https://other.example.com/v1/images/tasks/imgtask_private?view=summary"
			require.Error(t, a.BindParent(parent))
			config.URL = original
			require.NoError(t, a.BindParent(parent))
			body, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			b, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, `{"model":"midjourney-v8.2","operation":"modal","parent_task_id":"imgtask_private","action_id":"confirm","prompt":"flowers","n":1,`+tc.fields+"}", string(b))
		})
	}
}

func TestPollUsesOriginalCredentialsAndIgnoresRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/prefix/v1/images/tasks/imgtask_a?view=summary", r.URL.RequestURI())
		assert.Equal(t, "Bearer submit-key", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Idempotency-Key"))
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	c, info, a := imageContext(t, "")
	info.ChannelBaseUrl = server.URL + "/prefix/v1/"
	a.Init(info)
	endpoint, err := a.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, server.URL+"/prefix/v1/images/generations", endpoint)
	accepted := httptest.NewRecorder()
	accepted.WriteHeader(http.StatusAccepted)
	_, _ = accepted.WriteString(`{"task_id":"imgtask_a","status_url":"https://other.example.com/secret","status":"queued"}`)
	id, _, taskErr := a.DoResponse(c, accepted.Result(), info)
	require.Nil(t, taskErr)
	config, err := a.TaskPollingConfig(id)
	require.NoError(t, err)
	resp, err := a.FetchTask("https://changed.example.com", "changed-key", map[string]any{"task_id": id, "polling_config": config}, "")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
}

func TestFluxPortPollingStates(t *testing.T) {
	plugin, ok := jsplugin.DefaultRegistry.Get("fluxport")
	require.True(t, ok)
	poll := taskcommon.PluginPoll{Plugin: plugin}

	_, err := (&TaskAdaptor{}).ParseTaskResult(poll, []byte(`{"status":"success","assets":[]}`))
	require.Error(t, err, "an empty result must not trigger settlement")
	for _, tc := range []struct{ status, want, reason string }{
		{"queued", model.TaskStatusQueued, ""},
		{"dispatching", model.TaskStatusInProgress, ""},
		{"running", model.TaskStatusInProgress, ""},
		{"paused", model.TaskStatusInProgress, ""},
		{"uncertain", model.TaskStatusInProgress, ""},
		{"failed", model.TaskStatusFailure, "provider reason"},
		{"canceled", model.TaskStatusFailure, "provider reason"},
		{"client_disconnected", model.TaskStatusFailure, "provider reason"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"task_id":"imgtask_1","status":"%s","error":"provider reason"}`, tc.status))
			result, err := (&TaskAdaptor{}).ParseTaskResult(poll, body)
			require.NoError(t, err)
			assert.Equal(t, tc.want, result.Status)
			assert.Equal(t, tc.reason, result.Reason)
		})
	}
}

func TestSuccessfulOperationsExposeOnlyLocalResults(t *testing.T) {
	plugin, ok := jsplugin.DefaultRegistry.Get("fluxport")
	require.True(t, ok)
	poll := taskcommon.PluginPoll{Plugin: plugin}

	for _, tc := range []struct{ name, fields, expected string }{
		{"images",
			`"assets":[{"url":"/private/preview.png","download_url":"/private/file.png","width":1024},{"download_url":"/private/file2.png"}],
			"midjourney":{"operation":"imagine","actions":[{"operation":"upscale","label":"U1","action_id":"choice","requires_mask":false}]}`,
			`"data":[
				{"url":"/v1/images/generations/task_public/assets/0","b64_json":"","revised_prompt":""},
				{"url":"/v1/images/generations/task_public/assets/1","b64_json":"","revised_prompt":""}
			],"assets":[
				{"url":"/v1/images/generations/task_public/assets/0","download_url":"/v1/images/generations/task_public/assets/0","width":1024},
				{"url":"/v1/images/generations/task_public/assets/1","download_url":"/v1/images/generations/task_public/assets/1"}
			],"midjourney":{"operation":"imagine","actions":[{"operation":"upscale","label":"U1","action_id":"choice","requires_mask":false}]}`},
		{"description",
			`"midjourney":{"operation":"describe","text":"一棵树","texts":["一棵树"],"actions":[]}`,
			`"assets":[],"midjourney":{"operation":"describe","text":"一棵树","texts":["一棵树"],"actions":[]}`},
		{"modal",
			`"requires_modal":true,"midjourney":{"operation":"inpaint","parent_task_id":"imgtask_private","actions":[{"operation":"modal","action_id":"confirm","requires_mask":true}]}`,
			`"assets":[],"requires_modal":true,"midjourney":{"operation":"inpaint","actions":[{"operation":"modal","action_id":"confirm","requires_mask":true}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &TaskAdaptor{}
			body := []byte(`{"task_id":"imgtask_private","status":"success","charged_amount":0.4,"status_url":"/private",` + tc.fields + "}")
			result, err := a.ParseTaskResult(poll, body)
			require.NoError(t, err)
			require.Equal(t, model.TaskStatusSuccess, result.Status)
			assert.Empty(t, result.Url)
			assert.Empty(t, result.BillingRatios)
			task := &model.Task{
				TaskID: "task_public", Status: model.TaskStatusSuccess,
				Properties: model.Properties{OriginModelName: "alias"},
				SubmitTime: 10, FinishTime: 20, Data: body,
			}
			out, err := a.ConvertToOpenAIImageTask(task)
			require.NoError(t, err)
			assert.JSONEq(t, `{
				"id":"task_public","task_id":"task_public","object":"image.generation.task","model":"alias",
				"created_at":10,"completed_at":20,"status":"completed","upstream_status":"success","progress":100,
			`+tc.expected+"}", string(out))
		})
	}
}
