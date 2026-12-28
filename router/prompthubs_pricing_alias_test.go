package router

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPromptHubsAliasCatalogMatchesVideoCharge(t *testing.T) {
	const plugin = constant.TaskPlatformPromptHubsVideo
	const target = constant.PromptHubsS25Model
	const alias = "s25-alias"
	halfPrice := strings.Replace(promptHubsS25TestExpr, "0.05)", "0.025)", 1)
	for _, tc := range []struct {
		name                   string
		expressions, overrides map[string]string
		want                   int
	}{
		{"mapped plugin overrides alias", map[string]string{alias: halfPrice}, map[string]string{target: promptHubsS25TestExpr}, 250},
		{"mapped plugin only", nil, map[string]string{target: promptHubsS25TestExpr}, 250},
		{"alias overrides mapped model", map[string]string{alias: halfPrice, target: promptHubsS25TestExpr}, nil, 125},
		{"alias plugin overrides mapped plugin", nil, map[string]string{alias: halfPrice, target: promptHubsS25TestExpr}, 125},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					var body map[string]any
					assert.NoError(t, common.DecodeJson(r.Body, &body))
					assert.Equal(t, target, body["model"])
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
					return
				}
				fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":5}`)
			}, plugin, alias, `{"s25-alias":"internal","internal":"S-2.5-官转"}`)
			require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Vendor{}))
			t.Cleanup(model.InvalidatePricingCache)
			f.engine.GET("/api/pricing", controller.GetPricing)
			modes := map[string]string{}
			overrides := map[string]string{}
			for name := range tc.expressions {
				modes[name] = billing_setting.BillingModeTieredExpr
			}
			for name, expr := range tc.overrides {
				overrides[billing_setting.PluginBillingExprKey(plugin, name)] = expr
			}
			settings := map[string]string{"billing_setting.price_schedules": "{}"}
			for key, values := range map[string]map[string]string{
				"billing_setting.billing_mode":          modes,
				"billing_setting.billing_expr":          tc.expressions,
				billing_setting.PluginBillingExprOption: overrides,
			} {
				raw, err := common.Marshal(values)
				require.NoError(t, err)
				settings[key] = string(raw)
			}
			require.NoError(t, config.GlobalConfig.LoadFromDB(settings))
			model.InvalidatePricingCache()

			catalog := f.request(t, "/api/pricing", "", "", http.StatusOK).Body.String()
			row := gjson.Get(catalog, `data.#(model_name=="s25-alias")`)
			require.True(t, row.Exists(), catalog)
			assert.NotContains(t, catalog, target)
			assert.NotContains(t, catalog, plugin)
			assert.Equal(t, billing_setting.BillingModeTieredExpr, row.Get("billing_mode").String())
			assert.Equal(t, "boolean", row.Get("billing_usage_schema.has_video.type").String())
			expr := row.Get("billing_expr").String()
			require.NotEmpty(t, expr)
			usd, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{}, billingexpr.RequestInput{
				Usage: map[string]any{"resolution": "4k", "seconds": float64(5), "has_video": false},
			})
			require.NoError(t, err)
			assert.InDelta(t, tc.want, usd*common.QuotaPerUnit, 1e-9)

			created := f.request(t, "/v1/videos", "alias-price", `{"model":"s25-alias","prompt":"lake","resolution":"4k","duration_seconds":5}`, http.StatusOK)
			f.balance(t, 10000-tc.want)
			service.RunTaskPollingOnce(t.Context(), nil)
			task, found, err := model.GetByTaskId(f.userID, gjson.Get(created.Body.String(), "id").String())
			require.NoError(t, err)
			require.True(t, found)
			assert.EqualValues(t, model.TaskStatusSuccess, task.Status)
			assert.Equal(t, tc.want, task.Quota)
			f.balance(t, 10000-tc.want)
		})
	}
}

func TestPromptHubsAliasPriceRequiresUnambiguousChannelBinding(t *testing.T) {
	setupPromptHubsS25(t, http.NotFound)
	require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Vendor{}))
	t.Cleanup(model.InvalidatePricingCache)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"ordinary":0.4,"shared":0.5,"ambiguous":0.6}`))
	for _, tc := range []struct {
		channelType, status int
		models, mapping     string
	}{
		{constant.ChannelTypeOpenAI, common.ChannelStatusEnabled, "ordinary,shared", `{"ordinary":"S-2.5-官转","shared":"S-2.5-官转"}`},
		{constant.ChannelTypeTaskPlugin, common.ChannelStatusEnabled, "shared,ambiguous,s25-alias", `{"shared":"S-2.5-官转","ambiguous":"S-2.5-官转","s25-alias":"S-2.5-官转"}`},
		{constant.ChannelTypeTaskPlugin, common.ChannelStatusEnabled, "ambiguous", `{"ambiguous":"S-2.0-官转"}`},
		{constant.ChannelTypeTaskPlugin, common.ChannelStatusManuallyDisabled, "s25-alias,ordinary", `{"s25-alias":"S-2.0-官转","ordinary":"S-2.5-官转"}`},
	} {
		ch := model.Channel{Type: tc.channelType, Name: tc.models, Group: "default", Status: tc.status, Models: tc.models, ModelMapping: &tc.mapping}
		if tc.channelType == constant.ChannelTypeTaskPlugin {
			ch.SetSetting(dto.ChannelSettings{TaskPluginKey: constant.TaskPlatformPromptHubsVideo})
		}
		require.NoError(t, ch.Insert())
	}
	model.InitChannelCache()
	rows := make(map[string]model.Pricing)
	for _, p := range model.GetPricing() {
		rows[p.ModelName] = p
	}
	assert.Equal(t, promptHubsS25TestExpr, rows["s25-alias"].BillingExpr)
	assert.NotEmpty(t, rows["s25-alias"].BillingUsageSchema)
	assert.Empty(t, rows["ordinary"].BillingUsageSchema)
	assert.Empty(t, rows["ordinary"].BillingUsageExamples)
	for name, price := range map[string]float64{"ordinary": 0.4, "shared": 0.5, "ambiguous": 0.6} {
		assert.Equal(t, price, rows[name].ModelPrice, name)
		assert.Empty(t, rows[name].BillingExpr, name)
		assert.Empty(t, rows[name].BillingPluginVariants, name)
	}
}
