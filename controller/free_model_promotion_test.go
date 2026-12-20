package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBannerEffectOptionsPersistIndependently(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "admin"}).Error)
	const (
		globalKey          = "global_banner.effect_enabled"
		globalPreset       = "global_banner.effect_preset"
		globalColor        = "global_banner.effect_color"
		globalHighlight    = "global_banner.effect_highlight_color"
		globalTheme        = "global_banner.effect_emoji_theme"
		globalDensity      = "global_banner.effect_emoji_density"
		promotionKey       = "marketing_banner.effect_enabled"
		promotionPreset    = "marketing_banner.effect_preset"
		promotionColor     = "marketing_banner.effect_color"
		promotionHighlight = "marketing_banner.effect_highlight_color"
		promotionTheme     = "marketing_banner.effect_emoji_theme"
		promotionDensity   = "marketing_banner.effect_emoji_density"
	)
	previousOptions := common.OptionMap
	defaults := map[string]string{
		globalKey:          "false",
		globalPreset:       "glyph-ember",
		globalColor:        "",
		globalHighlight:    "",
		globalTheme:        "funny",
		globalDensity:      "5",
		promotionKey:       "false",
		promotionPreset:    "glyph-ember",
		promotionColor:     "",
		promotionHighlight: "",
		promotionTheme:     "funny",
		promotionDensity:   "5",
	}
	require.Subset(t, config.GlobalConfig.ExportAllConfigs(), defaults)
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		common.OptionMap = previousOptions
		require.NoError(t, config.GlobalConfig.LoadFromDB(defaults))
	})

	for _, tc := range []struct {
		key     string
		value   any
		success bool
	}{
		{globalKey, true, true},
		{globalPreset, "glyph-ember", true},
		{globalPreset, "emoji-pop", true},
		{globalTheme, "funny", true},
		{globalTheme, "pets", true},
		{globalTheme, "robots", true},
		{globalDensity, 1, true},
		{globalPreset, "aurora", true},
		{globalColor, "#aabbcc", true},
		{globalHighlight, "#fF4422", true},
		{promotionKey, "true", true},
		{promotionPreset, "meteors", true},
		{promotionPreset, "emoji-pop", true},
		{promotionTheme, "fruit", true},
		{promotionTheme, "snacks", true},
		{promotionTheme, "space", true},
		{promotionTheme, "mixed", true},
		{promotionDensity, "10", true},
		{promotionPreset, "rising-lines", true},
		{promotionColor, "#3355FF", true},
		{promotionHighlight, "#ABCDEF", true},
		{globalColor, "", true},
		{promotionHighlight, "", true},
		{globalKey, false, true},
		{globalKey, "yes", false},
		{promotionKey, 0, false},
		{globalPreset, "invalid", false},
		{promotionPreset, "", false},
		{globalColor, "var(--foreground)", false},
		{globalHighlight, "#fff", false},
		{promotionColor, "rgba(0,0,0,0)", false},
		{promotionHighlight, "#112233FF", false},
		{globalTheme, "invalid", false},
		{promotionTheme, "", false},
		{globalDensity, 0, false},
		{promotionDensity, 11, false},
		{globalDensity, 4.5, false},
		{promotionDensity, "", false},
	} {
		body, err := common.Marshal(OptionUpdateRequest{Key: tc.key, Value: tc.value})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 1)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/option/", bytes.NewReader(body))
		UpdateOption(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		var update struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &update))
		require.Equal(t, tc.success, update.Success, "%s: %s", body, recorder.Body.String())
	}
	stored, err := model.AllOption()
	require.NoError(t, err)
	assert.ElementsMatch(t, []*model.Option{
		{Key: globalKey, Value: "false"}, {Key: globalPreset, Value: "aurora"},
		{Key: globalColor, Value: ""}, {Key: globalHighlight, Value: "#fF4422"},
		{Key: globalTheme, Value: "robots"}, {Key: globalDensity, Value: "1"},
		{Key: promotionKey, Value: "true"}, {Key: promotionPreset, Value: "rising-lines"},
		{Key: promotionColor, Value: "#3355FF"}, {Key: promotionHighlight, Value: ""},
		{Key: promotionTheme, Value: "mixed"}, {Key: promotionDensity, Value: "10"},
	}, stored)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetFreeModelPromotions(ctx)
	var response struct {
		Data struct {
			Global    map[string]any `json:"global_banner"`
			Promotion map[string]any `json:"free_model_banner"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, false, response.Data.Global["effect_enabled"])
	assert.Equal(t, "aurora", response.Data.Global["effect_preset"])
	assert.Equal(t, "", response.Data.Global["effect_color"])
	assert.Equal(t, "#fF4422", response.Data.Global["effect_highlight_color"])
	assert.Equal(t, "robots", response.Data.Global["effect_emoji_theme"])
	assert.Equal(t, float64(1), response.Data.Global["effect_emoji_density"])
	assert.Equal(t, true, response.Data.Promotion["effect_enabled"])
	assert.Equal(t, "rising-lines", response.Data.Promotion["effect_preset"])
	assert.Equal(t, "#3355FF", response.Data.Promotion["effect_color"])
	assert.Equal(t, "", response.Data.Promotion["effect_highlight_color"])
	assert.Equal(t, "mixed", response.Data.Promotion["effect_emoji_theme"])
	assert.Equal(t, float64(10), response.Data.Promotion["effect_emoji_density"])
}

func TestGetFreeModelPromotionsReturnsPublicCountdownData(t *testing.T) {
	gin.SetMode(gin.TestMode)
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		savedConfig[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
	})

	now := time.Now()
	endAt := now.Add(time.Hour).Unix()
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":              `{"banner-model":"scheduled_price"}`,
		"billing_setting.free_model_banner_enabled": "true",
		"global_banner.enabled":                     "false",
		"global_banner.content":                     "Service update",
		"global_banner.background_color":            "#0EA5E9",
		"global_banner.text_color":                  "#082F49",
		"global_banner.icon":                        "📣 公告",
		"global_banner.countdown_enabled":           "false",
		"global_banner.countdown_end_at":            "0",
		"global_banner.link_url":                    "/pricing",
		"global_banner.button_text":                 "Learn more",
		"global_banner.button_color":                "#FFFFFF",
		"marketing_banner.background_color":         "#123456",
		"marketing_banner.text_color":               "#FEDCBA",
		"marketing_banner.icon":                     "🎉 限时优惠",
		"marketing_banner.link_url":                 "https://example.com/promotion",
		"marketing_banner.button_text":              "View offer",
		"marketing_banner.button_color":             "#ABCDEF",
		"billing_setting.price_schedules": fmt.Sprintf(
			`{"banner-model":[{"type":"absolute","price":0,"start_at":%d,"end_at":%d,"show_banner":true}]}`,
			now.Add(-time.Hour).Unix(), endAt,
		),
	}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)

	GetFreeModelPromotions(context)

	require.Equal(t, 200, recorder.Code)
	assert.Equal(t, "public, max-age=15", recorder.Header().Get("Cache-Control"))
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Active       bool  `json:"active"`
			NextChangeAt int64 `json:"next_change_at"`
			GlobalBanner struct {
				Enabled          bool   `json:"enabled"`
				Content          string `json:"content"`
				BackgroundColor  string `json:"background_color"`
				TextColor        string `json:"text_color"`
				Icon             string `json:"icon"`
				CountdownEnabled bool   `json:"countdown_enabled"`
				CountdownEndAt   int64  `json:"countdown_end_at"`
				LinkURL          string `json:"link_url"`
				ButtonText       string `json:"button_text"`
				ButtonColor      string `json:"button_color"`
			} `json:"global_banner"`
			FreeModelBanner struct {
				BackgroundColor string `json:"background_color"`
				TextColor       string `json:"text_color"`
				Icon            string `json:"icon"`
				LinkURL         string `json:"link_url"`
				ButtonText      string `json:"button_text"`
				ButtonColor     string `json:"button_color"`
			} `json:"free_model_banner"`
			Models []struct {
				ModelName     string   `json:"model_name"`
				PromotionType string   `json:"promotion_type"`
				Price         *float64 `json:"price"`
				DiscountRate  *float64 `json:"discount_rate"`
				EndsAt        int64    `json:"ends_at"`
			} `json:"models"`
			ActiveModels []struct {
				ModelName string `json:"model_name"`
			} `json:"active_models"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.True(t, response.Data.Active)
	require.Len(t, response.Data.Models, 1)
	require.Len(t, response.Data.ActiveModels, 1)
	assert.Equal(t, "banner-model", response.Data.Models[0].ModelName)
	assert.Equal(t, "banner-model", response.Data.ActiveModels[0].ModelName)
	assert.Equal(t, "free", response.Data.Models[0].PromotionType)
	assert.Equal(t, endAt, response.Data.Models[0].EndsAt)
	assert.Equal(t, endAt, response.Data.NextChangeAt)
	assert.False(t, response.Data.GlobalBanner.Enabled)
	assert.Equal(t, "Service update", response.Data.GlobalBanner.Content)
	assert.Equal(t, "#0EA5E9", response.Data.GlobalBanner.BackgroundColor)
	assert.Equal(t, "#082F49", response.Data.GlobalBanner.TextColor)
	assert.Equal(t, "📣 公告", response.Data.GlobalBanner.Icon)
	assert.False(t, response.Data.GlobalBanner.CountdownEnabled)
	assert.Zero(t, response.Data.GlobalBanner.CountdownEndAt)
	assert.Equal(t, "/pricing", response.Data.GlobalBanner.LinkURL)
	assert.Equal(t, "Learn more", response.Data.GlobalBanner.ButtonText)
	assert.Equal(t, "#FFFFFF", response.Data.GlobalBanner.ButtonColor)
	assert.Equal(t, "#123456", response.Data.FreeModelBanner.BackgroundColor)
	assert.Equal(t, "#FEDCBA", response.Data.FreeModelBanner.TextColor)
	assert.Equal(t, "🎉 限时优惠", response.Data.FreeModelBanner.Icon)
	assert.Equal(t, "https://example.com/promotion", response.Data.FreeModelBanner.LinkURL)
	assert.Equal(t, "View offer", response.Data.FreeModelBanner.ButtonText)
	assert.Equal(t, "#ABCDEF", response.Data.FreeModelBanner.ButtonColor)
}

func TestGetFreeModelPromotionsReturnsDiscountActivities(t *testing.T) {
	gin.SetMode(gin.TestMode)
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		savedConfig[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
	})

	now := time.Now()
	endAt := now.Add(time.Hour).Unix()
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":              `{}`,
		"billing_setting.free_model_banner_enabled": "true",
		"billing_setting.price_schedules": fmt.Sprintf(
			`{"discount-model":[{"type":"absolute","adjustment_type":"discount","discount_rate":0.8,"start_at":%d,"end_at":%d,"show_banner":true}]}`,
			now.Add(-time.Hour).Unix(), endAt,
		),
	}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	GetFreeModelPromotions(context)

	var response struct {
		Data struct {
			Active bool `json:"active"`
			Models []struct {
				ModelName     string   `json:"model_name"`
				PromotionType string   `json:"promotion_type"`
				DiscountRate  *float64 `json:"discount_rate"`
				EndsAt        int64    `json:"ends_at"`
			} `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Data.Active)
	require.Len(t, response.Data.Models, 1)
	assert.Equal(t, "discount-model", response.Data.Models[0].ModelName)
	assert.Equal(t, "discount", response.Data.Models[0].PromotionType)
	require.NotNil(t, response.Data.Models[0].DiscountRate)
	assert.InDelta(t, 0.8, *response.Data.Models[0].DiscountRate, 1e-12)
	assert.Equal(t, endAt, response.Data.Models[0].EndsAt)
}

func TestGetFreeModelPromotionsReturnsActivitiesForCardsWhenBannerDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		savedConfig[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
	})

	now := time.Now()
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.free_model_banner_enabled": "false",
		"billing_setting.price_schedules": fmt.Sprintf(
			`{"discount-model":[{"type":"absolute","adjustment_type":"discount","discount_rate":0.8,"start_at":%d,"end_at":%d,"show_banner":true}]}`,
			now.Add(-time.Hour).Unix(), now.Add(time.Hour).Unix(),
		),
	}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	GetFreeModelPromotions(context)

	var response struct {
		Data struct {
			Active       bool       `json:"active"`
			Models       []struct{} `json:"models"`
			ActiveModels []struct {
				ModelName string `json:"model_name"`
			} `json:"active_models"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Data.Active)
	assert.NotNil(t, response.Data.Models)
	assert.Empty(t, response.Data.Models)
	assert.NotNil(t, response.Data.ActiveModels)
	require.Len(t, response.Data.ActiveModels, 1)
	assert.Equal(t, "discount-model", response.Data.ActiveModels[0].ModelName)
}

func TestGetFreeModelPromotionsIgnoresLegacyMarketingCountdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		savedConfig[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
	})
	now := time.Now()
	modelEndAt := now.Add(time.Hour).Unix()
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":              `{"banner-model":"scheduled_price"}`,
		"billing_setting.free_model_banner_enabled": "true",
		"marketing_banner.enabled":                  "true",
		"marketing_banner.content":                  "Legacy campaign",
		"marketing_banner.countdown_enabled":        "true",
		"marketing_banner.countdown_end_at":         fmt.Sprintf("%d", now.Add(time.Minute).Unix()),
		"billing_setting.price_schedules": fmt.Sprintf(
			`{"banner-model":[{"type":"absolute","price":0,"start_at":%d,"end_at":%d,"show_banner":true}]}`,
			now.Add(-time.Hour).Unix(), modelEndAt,
		),
	}))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)

	GetFreeModelPromotions(context)

	var response struct {
		Data struct {
			NextChangeAt int64 `json:"next_change_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, modelEndAt, response.Data.NextChangeAt)
	assert.NotContains(t, recorder.Body.String(), `"marketing_banner"`)
	assert.NotContains(t, recorder.Body.String(), "Legacy campaign")
}
