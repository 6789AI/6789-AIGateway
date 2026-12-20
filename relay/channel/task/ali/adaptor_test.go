package ali

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsynchronousAlibabaImages(t *testing.T) {
	oldUpdateTask := constant.UpdateTask
	constant.UpdateTask = true
	t.Cleanup(func() { constant.UpdateTask = oldUpdateTask })
	source, err := plugins.Source("alibaba")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	for _, tc := range []struct {
		name, upstream, extra string
		n                     int
	}{
		{"legacy", "wanx-v1", `"n":3`, 3},
		{"mapped", "wanx2.1-t2i-turbo", `"parameters":{"n":2,"prompt_extend":true}`, 2},
		{"synchronous", "qwen-image-plus", `"n":1`, 0},
		{"video", "wan2.6-t2v", `"n":1`, 0},
		{"invalid count", "wanx-v1", `"parameters":{"n":9999}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"customer-image","prompt":"draw","async":true,"watermark":false,"seed":0,`+tc.extra+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeImageSubmit, OriginModelName: "customer-image", TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAli, UpstreamModelName: tc.upstream, ChannelBaseUrl: "https://example.invalid", ApiKey: "test"}}
			a := New(plugin)
			a.Init(info)
			taskErr := a.ValidateRequestAndSetAction(c, info)
			if taskErr == nil {
				taskErr = a.ValidateMappedTaskRequest(c, info)
			}
			if tc.n == 0 {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				return
			}
			require.Nil(t, taskErr)
			assert.Equal(t, constant.TaskActionImageGenerate, info.Action)
			require.IsType(t, &dto.ImageRequest{}, info.Request)
			ratios, err := a.EstimateBillingValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, map[string]float64{"n": float64(tc.n)}, ratios)
			facts, err := a.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, float64(tc.n), facts["image_count"])
			body, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var payload struct {
				Model      string         `json:"model"`
				Parameters map[string]any `json:"parameters"`
			}
			require.NoError(t, common.DecodeJson(body, &payload))
			assert.Equal(t, tc.upstream, payload.Model)
			assert.Equal(t, float64(tc.n), payload.Parameters["n"])
			assert.Equal(t, float64(0), payload.Parameters["seed"])
			assert.Equal(t, false, payload.Parameters["watermark"])
			api, err := a.BuildRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, "https://example.invalid/api/v1/services/aigc/text2image/image-synthesis", api)
			resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"output":{"task_id":"private","task_status":"PENDING"}}`))}
			submitted, taskErr := a.ParseResponse(c, resp, info)
			require.Nil(t, taskErr)
			assert.Equal(t, "private", submitted.UpstreamTaskID)
			assert.Empty(t, recorder.Body.String())
			cfg, err := a.TaskPollingConfig(submitted.UpstreamTaskID)
			require.NoError(t, err)
			assert.Equal(t, "https://example.invalid/api/v1/tasks/private", cfg.URL)
			resp.Body = io.NopCloser(strings.NewReader(`{"code":"InvalidParameter","message":"invalid"}`))
			_, taskErr = a.ParseResponse(c, resp, info)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
		})
	}
	t.Run("polling and presentation", func(t *testing.T) {
		a := New(plugin)
		task := &model.Task{TaskID: "public", Status: model.TaskStatusSuccess, CreatedAt: 10, FinishTime: 20, Properties: model.Properties{OriginModelName: "alias", UpstreamModelName: "wanx-v1"}, Data: []byte(`{"output":{"task_status":"SUCCEEDED","task_id":"private","results":[{"url":"https://example.invalid/1"},{"url":"https://example.invalid/2"}]},"usage":{"image_count":2}}`)}
		result, err := a.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, task.Data)
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusSuccess), result.Status)
		assert.Equal(t, "https://example.invalid/1", result.Url)
		assert.Equal(t, map[string]float64{"n": 2}, result.BillingRatios)
		data, err := a.ConvertToOpenAIImageTask(task)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "private")
		var out dto.ImageTaskResponse
		require.NoError(t, common.Unmarshal(data, &out))
		assert.Equal(t, "public", out.ID)
		assert.Equal(t, "alias", out.Model)
		assert.Equal(t, int64(20), out.CompletedAt)
		assert.Equal(t, 100, out.Progress)
		require.Len(t, out.Data, 2)
		assert.Equal(t, "https://example.invalid/2", out.Data[1].Url)
		// Invalid counts keep the reservation, as on the synchronous plugin path.
		result, err = a.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, []byte(strings.ReplaceAll(string(task.Data), `"image_count":2`, `"image_count":999999`)))
		require.NoError(t, err)
		assert.Empty(t, result.BillingRatios)
		result, err = a.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, []byte(`{"code":"InvalidParameter","message":"invalid"}`))
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusFailure), result.Status)
		task.Status = model.TaskStatusFailure
		task.FailReason = "prompt rejected"
		task.Data = []byte(`{"output":{"task_status":"FAILED","code":"DataInspectionFailed"}}`)
		data, err = a.ConvertToOpenAIImageTask(task)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(data, &out))
		require.NotNil(t, out.Error)
		assert.Equal(t, task.FailReason, out.Error.Message)
		assert.Equal(t, "DataInspectionFailed", out.Error.Code)
	})
}
