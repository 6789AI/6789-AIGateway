package router

import (
	"fmt"
	"net/http"
	"path"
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

// Distinct example USD prices let the tests detect selection of the wrong
// model profile even when two models share the same resolution.
const (
	promptHubsS20FastTestExpr = `u("resolution") == "480p" ? tier("480p", u("seconds") * 0.008) :
tier("720p", u("seconds") * 0.015)`
	promptHubsS20MiniTestExpr = `u("resolution") == "480p" ? tier("480p", u("seconds") * 0.005) :
tier("720p", u("seconds") * 0.009)`
)

func setupPromptHubsS20(t *testing.T, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, upstream, constant.TaskPlatformPromptHubsVideo,
		"S-2.0-官转,S-2.0-Fast,S-2.0-Mini,s20-alias,s20-fast,s20-mini",
		`{"s20-alias":"S-2.0-官转","s20-fast":"S-2.0-Fast","s20-mini":"S-2.0-Mini"}`)
	expr, err := common.Marshal(map[string]string{
		"prompthubs_video::S-2.0-官转":   promptHubsS25TestExpr,
		"prompthubs_video::S-2.0-Fast": promptHubsS20FastTestExpr,
		"prompthubs_video::S-2.0-Mini": promptHubsS20MiniTestExpr,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		billing_setting.PluginBillingExprOption: string(expr),
		"billing_setting.billing_expr":          `{}`,
		"billing_setting.billing_mode":          `{}`,
		"billing_setting.price_schedules":       `{}`,
	}))
	return f
}

func TestPromptHubsS20PriceTiers(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
		case http.MethodGet:
			// Only the shorter output time can change the amount. Ignore
			// mismatched tiers, input durations and provider cost fields.
			fmt.Fprintf(w, `{"id":%q,"status":"completed","duration_seconds":5,"resolution":"480p","has_video":false,"charged_amount":99}`, path.Base(r.URL.Path))
		default:
			assert.Fail(t, "unexpected method", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	// Queue the three models together, then change the live price table
	// before polling. Each job must retain its own meter and frozen price.
	byID := map[string]int{}
	totalRate := 0
	for _, tc := range []struct {
		alias, resolution string
		withVideo         bool
		tier              string
		rate              int
	}{
		{"s20-alias", "480p", false, "480p", 10},
		{"s20-alias", "480p", true, "480p", 10},
		{"s20-alias", "720p", false, "720p", 20},
		{"s20-alias", "720p", true, "720p", 20},
		{"s20-alias", "1080p", false, "1080p", 30},
		{"s20-alias", "1080p", true, "1080p-video", 40},
		{"s20-alias", "4k", false, "4k", 50},
		{"s20-alias", "4k", true, "4k-video", 60},
		{"s20-fast", "480p", false, "480p", 8},
		{"s20-fast", "480p", true, "480p", 8},
		{"s20-fast", "720p", false, "720p", 15},
		{"s20-fast", "720p", true, "720p", 15},
		{"s20-mini", "480p", false, "480p", 5},
		{"s20-mini", "480p", true, "480p", 5},
		{"s20-mini", "720p", false, "720p", 9},
		{"s20-mini", "720p", true, "720p", 9},
	} {
		key := fmt.Sprintf("%s-%s-%t", tc.alias, tc.resolution, tc.withVideo)
		req := map[string]any{"model": tc.alias, "prompt": "lake", "resolution": tc.resolution, "duration_seconds": 8,
			"images": []string{"https://media.example/shores.png"}}
		if tc.withVideo {
			req["reference_videos"] = []string{"https://media.example/one.mp4", "https://media.example/two.mp4"}
			req["referenceVideoDurations"] = []int{7, 8}
		}
		body, err := common.Marshal(req)
		require.NoError(t, err)
		created := f.request(t, "/v1/videos", key, string(body), http.StatusOK)
		id := gjson.Get(created.Body.String(), "id").String()
		require.NotEmpty(t, id, key)
		require.NotContains(t, byID, id, key)
		byID[id] = tc.rate
		totalRate += tc.rate
		f.balance(t, 10000-8*totalRate)
		task, found, err := model.GetByTaskId(f.userID, id)
		require.NoError(t, err)
		require.True(t, found)
		require.NotNil(t, task.PrivateData.BillingContext)
		snap := task.PrivateData.BillingContext.TieredSnapshot
		require.NotNil(t, snap)
		assert.Equal(t, tc.tier, snap.EstimatedTier, key)
		assert.EqualValues(t, 8, snap.UsageFacts["seconds"], key)
		assert.Equal(t, tc.resolution, snap.UsageFacts["resolution"], key)
		if tc.alias == "s20-alias" {
			assert.Equal(t, tc.withVideo, snap.UsageFacts["has_video"], key)
		} else {
			assert.NotContains(t, snap.UsageFacts, "has_video", key)
		}
	}
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`}))
	previousLimit := constant.TaskQueryLimit
	t.Cleanup(func() { constant.TaskQueryLimit = previousLimit })
	constant.TaskQueryLimit = len(byID)
	service.RunTaskPollingOnce(t.Context(), nil)
	for id, rate := range byID {
		task, found, err := model.GetByTaskId(f.userID, id)
		require.NoError(t, err)
		require.True(t, found)
		assert.EqualValues(t, model.TaskStatusSuccess, task.Status, id)
		assert.Equal(t, 5*rate, task.Quota, id)
	}
	assert.EqualValues(t, len(byID), posts.Load())
	f.balance(t, 10000-5*totalRate)
}

func TestPromptHubsS20PriceRequired(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"s20-alias":0.1,"s20-fast":0.1,"s20-mini":0.1}`))
	for _, tc := range []struct {
		name, alias, price string
	}{
		{"flat-price", "s20-alias", ""},
		{"no-video-tier", "s20-alias", promptHubsS20FastTestExpr},
		{"no-resolution", "s20-fast", `u("seconds") * 0.01`},
		{"no-seconds", "s20-mini", `u("resolution") == "480p" ? 0.01 : 0.02`},
		{"unexpected-video-tier", "s20-fast", promptHubsS25TestExpr},
		{"undeclared-meter", "s20-mini", `u("resolution") == "480p" ? u("undeclared") : u("seconds") * 0.01`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prices := map[string]string{}
			if tc.price != "" {
				prices["prompthubs_video::"+tc.alias] = tc.price
			}
			data, err := common.Marshal(prices)
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(data)}))
			resp := f.request(t, "/v1/videos", tc.name, `{"model":"`+tc.alias+`","prompt":"lake"}`, http.StatusBadRequest)
			assert.Contains(t, resp.Body.String(), "model_price_error")
			assert.NotContains(t, resp.Body.String(), constant.TaskPlatformPromptHubsVideo)
			assert.NotContains(t, resp.Body.String(), "S-2.0-")
			assert.Zero(t, posts.Load())
			f.balance(t, 10000)
		})
	}
}

func TestPromptHubsS20PricingProfiles(t *testing.T) {
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":4,"charged_amount":99}`)
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`}))
	for _, tc := range []struct {
		target, alias, expression string
	}{
		{constant.PromptHubsS20Model, "s20-alias", promptHubsS25TestExpr},
		{constant.PromptHubsS20FastModel, "s20-fast", promptHubsS20FastTestExpr},
		{constant.PromptHubsS20MiniModel, "s20-mini", promptHubsS20MiniTestExpr},
	} {
		require.NoError(t, model.ValidateModelPricing(tc.target, model.PricingValues{
			billing_setting.PluginBillingExprOption: map[string]any{constant.TaskPlatformPromptHubsVideo: tc.expression},
		}))
		require.NoError(t, model.ValidateModelPricing(tc.alias, model.PricingValues{
			"billing_setting.billing_mode": billing_setting.BillingModeTieredExpr,
			"billing_setting.billing_expr": tc.expression,
		}))
	}
	expr, err := common.Marshal(map[string]string{"s20-fast": promptHubsS20FastTestExpr})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_expr": string(expr),
		"billing_setting.billing_mode": `{"s20-fast":"tiered_expr"}`,
	}))
	f.request(t, "/v1/videos", "price-by-alias", `{"model":"s20-fast","prompt":"lake","videos":["https://media.example/lake.mp4"],"referenceVideoDurations":[15]}`, http.StatusOK)
	f.balance(t, 10000-4*15)
}
