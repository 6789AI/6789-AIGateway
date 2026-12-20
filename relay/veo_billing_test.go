package relay

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	taskjs "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func veoVideoEndpoint(t *testing.T, key string) pluginruntime.PinnedEndpoint {
	t.Helper()
	source, err := plugins.Source(key)
	require.NoError(t, err)
	registry := pluginruntime.NewRegistry()
	_, err = registry.Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	binding, ok := registry.Generation().LookupEndpoint(http.MethodPost, "/v1/videos", "veo-3.1-generate-preview")
	require.True(t, ok)
	return pluginruntime.PinnedEndpoint{
		Generation: registry.Generation(), Plugin: binding.Plugin, Protocol: binding.Protocol, Model: binding.Model, Operation: binding.Operation,
	}
}

func TestVeoRejectsInvalidBillingParametersBeforeSubmission(t *testing.T) {
	for _, key := range []string{"google", "vertex-ai"} {
		endpoint := veoVideoEndpoint(t, key)
		for _, tc := range []struct {
			name, fields string
		}{
			{"zero", `"metadata":{"durationSeconds":0}`},
			{"negative", `"metadata":{"durationSeconds":-4}`},
			{"fractional", `"metadata":{"durationSeconds":4.5}`},
			{"unsupported length", `"metadata":{"durationSeconds":5}`},
			{"oversized metadata", `"seconds":4,"metadata":{"durationSeconds":"18446744073709551615"}`},
			{"array", `"metadata":{"durationSeconds":[4]}`},
			{"invalid lower priority duration", `"duration":3601,"metadata":{"durationSeconds":4}`},
			{"invalid lower priority seconds", `"seconds":0,"duration":6`},
			{"invalid metadata resolution", `"resolution":"720p","metadata":{"resolution":"2k"}`},
			{"invalid top level resolution", `"resolution":"360p","metadata":{"resolution":"720p"}`},
		} {
			t.Run(key+"/"+tc.name, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"`+endpoint.Model+`","prompt":"clouds",`+tc.fields+`}`))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Set(pluginruntime.ContextKeyPinnedEndpoint, endpoint)
				middleware.PrepareTaskPluginEndpoint()(c)
				require.True(t, c.IsAborted())
				assert.Equal(t, http.StatusBadRequest, c.Writer.Status())
			})
		}
	}
}

func TestVeoLegacyRouteRejectsInvalidDurationsInsteadOfUsingDefault(t *testing.T) {
	for _, fields := range []string{
		`"duration":0`,
		`"duration":4.5`,
		`"duration":"18446744073709551615","metadata":{"durationSeconds":4}`,
		`"seconds":[4]`,
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(`{"model":"alias","prompt":"clouds",`+fields+`}`))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			ChannelMeta:   &relaycommon.ChannelMeta{UpstreamModelName: "veo-3.1-generate-preview"},
		}
		taskErr := relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionTextToVideo)
		require.NotNil(t, taskErr, fields)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode, fields)
		assert.Equal(t, "invalid_seconds", taskErr.Code, fields)
	}
}

func TestVeoVideoBilling(t *testing.T) {
	service.InitHttpClient()
	saveBillingConfig(t)
	previousPrice, previousUnit := ratio_setting.ModelPrice2JSONString(), common.QuotaPerUnit
	t.Cleanup(func() {
		common.QuotaPerUnit = previousUnit
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrice))
	})
	common.QuotaPerUnit = 500000
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"veo-3.1-generate-preview":0.11}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":             "{}",
		"billing_setting.billing_expr":             "{}",
		billing_setting.PluginBillingExprOption:    "{}",
		"billing_setting.price_schedules":          "{}",
		"billing_setting.task_duration_multiplier": `{"veo-3.1-generate-preview":true}`,
		"billing_setting.video_resolution_prices":  `{"veo-3.1-generate-preview":{"1080p":0.20}}`,
		"group_ratio_setting.group_ratio":          `{"default":1}`,
	}))

	for _, key := range []string{"google", "vertex-ai"} {
		endpoint := veoVideoEndpoint(t, key)
		for _, tc := range []struct {
			name, fields, resolution string
			seconds, quota           int
			expression, legacy, form bool
		}{
			{name: "metadata duration", fields: `"metadata":{"durationSeconds":4}`, resolution: "720p", seconds: 4, quota: 220000},
			{name: "explicit resolution", fields: `"seconds":"4","resolution":"1080P","size":"1280x720"`, resolution: "1080p", seconds: 4, quota: 400000},
			{name: "metadata overrides top level", fields: `"seconds":8,"duration":6,"resolution":"720p","metadata":{"durationSeconds":"4","resolution":"1080P"}`, resolution: "1080p", seconds: 4, quota: 400000},
			{name: "duration overrides seconds", fields: `"seconds":8,"duration":"6","size":"1080x1920"`, resolution: "1080p", seconds: 6, quota: 600000},
			{name: "defaults", fields: `"metadata":{}`, resolution: "720p", seconds: 8, quota: 440000},
			{name: "legacy video route", fields: `"seconds":4,"resolution":"1080p"`, resolution: "1080p", seconds: 4, quota: 400000, legacy: true},
			{name: "multipart metadata", fields: `{"durationSeconds":6}`, resolution: "1080p", seconds: 6, quota: 600000, form: true},
			{name: "frozen expression", fields: `"resolution":"1080p","metadata":{"durationSeconds":4}`, resolution: "1080p", seconds: 4, quota: 500000, expression: true},
		} {
			t.Run(key+"/"+tc.name, func(t *testing.T) {
				if tc.expression {
					saveBillingConfig(t)
					require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
						"billing_setting.billing_mode": `{"veo-3.1-generate-preview":"tiered_expr"}`,
						"billing_setting.billing_expr": `{"veo-3.1-generate-preview":"u(\"resolution\") == \"1080p\" ? tier(\"HD\", u(\"seconds\") * 0.25) : tier(\"base\", u(\"seconds\") * 0.1)"}`,
					}))
				}
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var request struct {
						Parameters struct {
							DurationSeconds int
							Resolution      string
						}
					}
					assert.NoError(t, common.DecodeJson(r.Body, &request))
					assert.Equal(t, tc.seconds, request.Parameters.DurationSeconds)
					assert.Equal(t, tc.resolution, request.Parameters.Resolution)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"name":"models/veo-3.1-generate-preview/operations/test"}`))
				}))
				defer upstream.Close()
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				if tc.form {
					var body bytes.Buffer
					form := multipart.NewWriter(&body)
					require.NoError(t, form.WriteField("model", endpoint.Model))
					require.NoError(t, form.WriteField("prompt", "clouds"))
					require.NoError(t, form.WriteField("seconds", "8"))
					require.NoError(t, form.WriteField("resolution", "1080p"))
					require.NoError(t, form.WriteField("metadata", tc.fields))
					require.NoError(t, form.Close())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", &body)
					c.Request.Header.Set("Content-Type", form.FormDataContentType())
				} else {
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"`+endpoint.Model+`","prompt":"clouds",`+tc.fields+`}`))
					c.Request.Header.Set("Content-Type", "application/json")
				}
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
				common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
				common.SetContextKey(c, constant.ContextKeyOriginalModel, endpoint.Model)
				if tc.legacy {
					c.Request.URL.Path = "/v1/video/generations"
					c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: endpoint.Generation, Plugin: endpoint.Plugin})
				} else {
					c.Set(pluginruntime.ContextKeyPinnedEndpoint, endpoint)
					middleware.PrepareTaskPluginEndpoint()(c)
					require.False(t, c.IsAborted())
				}
				billing := &imageReservation{limit: 1000000}
				info := &relaycommon.RelayInfo{
					TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: endpoint.Model,
					RelayMode: relayconstant.RelayModeVideoSubmit, Billing: billing, UserGroup: "default", UsingGroup: "default",
				}
				result, taskErr := RelayTaskSubmit(c, info)
				require.Nil(t, taskErr, "%+v", taskErr)
				require.NotNil(t, result)
				assert.Equal(t, tc.quota, billing.held)
				assert.Equal(t, tc.quota, result.Quota)

				// Veo operations do not report new usage. A successful poll should
				// retain the submission's seconds and resolution in either mode.
				adaptor := taskjs.New(endpoint.Plugin)
				adaptor.Init(info)
				task := &model.Task{
					Properties: model.Properties{OriginModelName: endpoint.Model, UpstreamModelName: info.UpstreamModelName},
					PrivateData: model.TaskPrivateData{UpstreamTaskID: result.UpstreamTaskID, BillingContext: &model.TaskBillingContext{
						PerCallBilling: info.PriceData.UsePrice, OtherRatios: info.PriceData.OtherRatios(), TieredSnapshot: info.TieredBillingSnapshot,
					}},
				}
				completed, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, []byte(`{"name":"models/veo-3.1-generate-preview/operations/test","done":true}`))
				require.NoError(t, err)
				require.Equal(t, "SUCCESS", completed.Status)
				assert.Empty(t, completed.BillingRatios)
				if tc.expression {
					require.NotNil(t, info.TieredBillingSnapshot)
					settled, usage, err := service.EvaluateTaskCompletionUsage(info.TieredBillingSnapshot, completed.UsageFacts)
					require.NoError(t, err)
					assert.Equal(t, tc.quota, settled.ActualQuotaAfterGroup)
					assert.Equal(t, float64(tc.seconds), usage["seconds"])
					assert.Equal(t, tc.resolution, usage["resolution"])
					return
				}
				assert.Equal(t, tc.resolution, info.TaskVideoResolution)
				assert.Equal(t, float64(tc.seconds), info.PriceData.OtherRatios()["seconds"])
			})
		}
	}
}
