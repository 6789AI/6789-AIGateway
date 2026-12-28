package router

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Example USD prices for deterministic tests only. The operator sets all six
// prices in one expression, including the final (4k without video) tier.
const promptHubsS25TestExpr = `u("resolution") == "480p" ? tier("480p", u("seconds") * 0.01) :
u("resolution") == "720p" ? tier("720p", u("seconds") * 0.02) :
u("resolution") == "1080p" && u("has_video") == true ? tier("1080p-video", u("seconds") * 0.04) :
u("resolution") == "1080p" && u("has_video") == false ? tier("1080p", u("seconds") * 0.03) :
u("resolution") == "4k" && u("has_video") == true ? tier("4k-video", u("seconds") * 0.06) :
tier("4k", u("seconds") * 0.05)`

func setupPromptHubsS25(t *testing.T, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, upstream, constant.TaskPlatformPromptHubsVideo,
		"S-2.5-官转,s25-alias", `{"s25-alias":"S-2.5-官转"}`)
	expr, err := common.Marshal(map[string]string{"prompthubs_video::S-2.5-官转": promptHubsS25TestExpr})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.plugin_billing_expr": string(expr),
		"billing_setting.billing_expr":        `{}`,
		"billing_setting.billing_mode":        `{}`,
		"billing_setting.price_schedules":     `{}`,
	}))
	return f
}

func TestPromptHubsS25PriceTiers(t *testing.T) {
	for _, tc := range []struct {
		resolution, mode, tier string
		perSecond              int
	}{
		{"480p", "", "480p", 10},
		{"480p", "reference", "480p", 10},
		{"720p", "", "720p", 20},
		{"720p", "reference", "720p", 20},
		{"1080p", "", "1080p", 30},
		{"1080p", "edit", "1080p-video", 40},
		{"4k", "", "4k", 50},
		{"4k", "extend", "4k-video", 60},
	} {
		t.Run(tc.resolution+tc.mode, func(t *testing.T) {
			f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					// Only shorter output duration can lower the frozen charges.
					fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":5,"resolution":"480p","has_video":false,"charged_amount":99}`)
				default:
					assert.Fail(t, "unexpected request", "%s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			req := map[string]any{"model": "s25-alias", "prompt": "lake", "duration_seconds": 8, "resolution": tc.resolution}
			if tc.mode != "" {
				req["media_inputs"] = []map[string]string{{"kind": "video", "role": "reference", "url": "https://example.com/lake.mp4"}}
				req["omni_reference_task_type"] = tc.mode
				req["referenceVideoDurations"] = []int{12}
			}
			body, err := common.Marshal(req)
			require.NoError(t, err)
			created := f.request(t, "/v1/videos", "s25-tier", string(body), http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-8*tc.perSecond)
			task, found, err := model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			require.NotNil(t, task.PrivateData.BillingContext)
			snap := task.PrivateData.BillingContext.TieredSnapshot
			require.NotNil(t, snap)
			assert.Equal(t, tc.tier, snap.EstimatedTier)
			assert.Equal(t, tc.mode != "", snap.UsageFacts["has_video"])
			assert.Equal(t, tc.resolution, snap.UsageFacts["resolution"])
			assert.EqualValues(t, 8, snap.UsageFacts["seconds"])
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.plugin_billing_expr": `{}`}))
			service.RunTaskPollingOnce(t.Context(), nil)
			task, found, err = model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			assert.EqualValues(t, model.TaskStatusSuccess, task.Status)
			assert.Equal(t, 5*tc.perSecond, task.Quota)
			f.balance(t, 10000-5*tc.perSecond)
		})
	}
}

func TestPromptHubsS25PriceRequired(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"s25-alias":0.01}`))
	for _, tc := range []struct{ name, expr string }{
		{"flat-price", ""},
		{"duration-only", `u("seconds") * 0.01`},
		{"no-video-tier", `u("resolution") == "4k" ? u("seconds") * 0.05 : u("seconds") * 0.01`},
		{"no-resolution", `u("has_video") == true ? u("seconds") * 0.06 : u("seconds") * 0.01`},
		{"no-duration", `u("resolution") == "4k" && u("has_video") == true ? 0.06 : 0.01`},
		{"undeclared", `u("resolution") == "480p" ? u("unknown") : ` + promptHubsS25TestExpr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prices := map[string]string{}
			if tc.expr != "" {
				prices["prompthubs_video::S-2.5-官转"] = tc.expr
			}
			raw, err := common.Marshal(prices)
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.plugin_billing_expr": string(raw)}))
			resp := f.request(t, "/v1/videos", tc.name, `{"model":"s25-alias","prompt":"lake","resolution":"4k"}`, http.StatusBadRequest)
			assert.Contains(t, resp.Body.String(), "model_price_error")
			assert.NotContains(t, resp.Body.String(), constant.TaskPlatformPromptHubsVideo)
			assert.NotContains(t, resp.Body.String(), constant.PromptHubsS25Model)
			assert.Zero(t, posts.Load())
			f.balance(t, 10000)
		})
	}
}

func TestPromptHubsS25PriceModelDiscount(t *testing.T) {
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":4}`)
	})
	// Use the same schema checks as a pricing edit in the administration panel.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`}))
	require.NoError(t, model.ValidateModelPricing(constant.PromptHubsS25Model, model.PricingValues{
		billing_setting.PluginBillingExprOption: map[string]any{constant.TaskPlatformPromptHubsVideo: promptHubsS25TestExpr},
	}))
	for _, name := range []string{constant.PromptHubsS25Model, "s25-alias"} {
		require.NoError(t, model.ValidateModelPricing(name, model.PricingValues{
			"billing_setting.billing_mode": billing_setting.BillingModeTieredExpr,
			"billing_setting.billing_expr": promptHubsS25TestExpr,
		}))
	}
	require.NoError(t, model.DB.AutoMigrate(&model.PromotionReservation{}, &model.PromotionUsage{}))
	expr, err := common.Marshal(map[string]string{constant.PromptHubsS25Model: promptHubsS25TestExpr})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":    `{"S-2.5-官转":"tiered_expr"}`,
		"billing_setting.billing_expr":    string(expr),
		"billing_setting.price_schedules": `{"S-2.5-官转":[{"type":"absolute","adjustment_type":"discount","discount_rate":0.5,"start_at":1,"end_at":4102444800}]}`,
	}))
	f.request(t, "/v1/videos", "s25-discount", `{"model":"S-2.5-官转","prompt":"lake","resolution":"4k"}`, http.StatusOK)
	f.balance(t, 10000-4*50/2)
}

func TestPromptHubsS25PriceSettlementLimits(t *testing.T) {
	for _, tc := range []struct {
		status string
		charge int
	}{
		{"completed", 5 * 60},
		{"failed", 0},
	} {
		t.Run(tc.status, func(t *testing.T) {
			var posts atomic.Int32
			f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					posts.Add(1)
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
					return
				}
				fmt.Fprintf(w, `{"id":"private-job","status":"%s","duration_seconds":2147483648,"charged_amount":99}`, tc.status)
			})
			const request = `{"model":"s25-alias","prompt":"lake","resolution":"4k","reference_videos":["https://example.com/lake.mp4"]}`
			created := f.request(t, "/v1/videos", "s25-limit", request, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-5*60)
			service.RunTaskPollingOnce(t.Context(), nil)
			result := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			assert.Equal(t, tc.status, gjson.Get(result.Body.String(), "status").String())
			replay := f.request(t, "/v1/videos", "s25-limit", request, http.StatusOK)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000-tc.charge)
		})
	}
}
