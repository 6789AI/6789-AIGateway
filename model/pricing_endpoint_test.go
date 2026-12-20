package model

import (
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetPricingEndpointTestTables(t *testing.T) {
	t.Helper()
	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	require.NoError(t, DB.AutoMigrate(&Channel{}, &Ability{}, &Model{}, &Vendor{}, &Option{}))
	for _, table := range []string{"abilities", "channels", "models", "vendors"} {
		require.NoError(t, DB.Exec("DELETE FROM "+table).Error)
	}
	InitChannelCache()
	InvalidatePricingCache()
	t.Cleanup(func() {
		for _, table := range []string{"abilities", "channels", "models", "vendors"} {
			require.NoError(t, DB.Exec("DELETE FROM "+table).Error)
		}
		InitChannelCache()
		InvalidatePricingCache()
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
	})
}

func insertPricingEndpointChannel(t *testing.T, channelID int, channelType int, settings dto.ChannelOtherSettings) {
	t.Helper()
	channel := &Channel{
		Id:     channelID,
		Type:   channelType,
		Key:    fmt.Sprintf("key-%d", channelID),
		Status: common.ChannelStatusEnabled,
		Name:   fmt.Sprintf("channel-%d", channelID),
	}
	if settings.AdvancedCustom != nil || settings.AsyncImageProvider != "" || settings.VideoProtocol != "" {
		channel.SetOtherSettings(settings)
	}
	require.NoError(t, DB.Create(channel).Error)
}

func insertPricingEndpointAbility(t *testing.T, channelID int, modelName string) {
	t.Helper()
	require.NoError(t, DB.Create(&Ability{
		Group:     "default",
		Model:     modelName,
		ChannelId: channelID,
		Enabled:   true,
	}).Error)
}

func pricingEndpointAdvancedCustomConfig(routes ...dto.AdvancedCustomRoute) dto.ChannelOtherSettings {
	return dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{
			Routes: routes,
		},
	}
}

func pricingEndpointTypesByModel(t *testing.T) map[string][]constant.EndpointType {
	t.Helper()
	InitChannelCache()
	return pricingEndpointTypesFromPricing(GetPricing())
}

func pricingEndpointTypesFromPricing(pricings []Pricing) map[string][]constant.EndpointType {
	byModel := make(map[string][]constant.EndpointType)
	for _, pricing := range pricings {
		byModel[pricing.ModelName] = pricing.SupportedEndpointTypes
	}
	return byModel
}

func TestPricingAdvancedCustomUsesConfiguredEndpointTypes(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 101, constant.ChannelTypeAdvancedCustom, pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/chat/completions",
			UpstreamPath: "/v1/chat/completions",
		},
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/responses",
			UpstreamPath: "/v1beta/models/{model}:generateContent",
			Converter:    "openai_responses_to_gemini_generate_content",
			Models:       []string{"re:^gemini-"},
		},
	))
	insertPricingEndpointAbility(t, 101, "gemini-2.5-flash")
	insertPricingEndpointAbility(t, 101, "gpt-4o")

	byModel := pricingEndpointTypesByModel(t)

	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, byModel["gemini-2.5-flash"])
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
	}, byModel["gpt-4o"])
}

func TestPricingModelMetadataEndpointsMergeWithAdvancedCustomInference(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 103, constant.ChannelTypeAdvancedCustom, pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/responses",
			UpstreamPath: "/v1beta/models/{model}:generateContent",
			Converter:    "openai_responses_to_gemini_generate_content",
			Models:       []string{"re:^gemini-"},
		},
	))
	insertPricingEndpointAbility(t, 103, "gemini-2.5-flash")
	require.NoError(t, DB.Create(&Model{
		ModelName: "gemini-2.5-flash",
		Endpoints: `{
			"openai": "/v1/chat/completions"
		}`,
		Status:   1,
		NameRule: NameRuleExact,
	}).Error)

	byModel := pricingEndpointTypesByModel(t)

	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAIResponse,
		constant.EndpointTypeOpenAI,
	}, byModel["gemini-2.5-flash"])
}

func TestPricingModelMetadataEndpointsCanProvideEndpointWithoutChannelInference(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 104, constant.ChannelTypeAdvancedCustom, pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/responses",
			UpstreamPath: "/v1beta/models/{model}:generateContent",
			Converter:    "openai_responses_to_gemini_generate_content",
			Models:       []string{"re:^gemini-"},
		},
	))
	insertPricingEndpointAbility(t, 104, "metadata-only-model")
	require.NoError(t, DB.Create(&Model{
		ModelName: "metadata-only-model",
		Endpoints: `{
			"openai": "/v1/chat/completions"
		}`,
		Status:   1,
		NameRule: NameRuleExact,
	}).Error)

	byModel := pricingEndpointTypesByModel(t)

	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, byModel["metadata-only-model"])
}

func TestPricingAdvancedCustomMissingConfigFallsBackToChannelType(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 102, constant.ChannelTypeAdvancedCustom, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 102, "gpt-4o")

	byModel := pricingEndpointTypesByModel(t)

	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, byModel["gpt-4o"])
}

func TestPricingNativeChannelEndpointTypesUnchanged(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 201, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	insertPricingEndpointChannel(t, 202, constant.ChannelTypeGemini, dto.ChannelOtherSettings{})
	insertPricingEndpointChannel(t, 203, constant.ChannelTypeAnthropic, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 201, "gpt-4o")
	insertPricingEndpointAbility(t, 202, "gemini-2.5-flash")
	insertPricingEndpointAbility(t, 203, "claude-3-5-sonnet")

	byModel := pricingEndpointTypesByModel(t)

	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, byModel["gpt-4o"])
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI}, byModel["gemini-2.5-flash"])
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI}, byModel["claude-3-5-sonnet"])
}

func TestPricingFluxPortTripo3DEndpoints(t *testing.T) {
	for _, cache := range []bool{true, false} {
		t.Run(fmt.Sprintf("cache=%t", cache), func(t *testing.T) {
			resetPricingEndpointTestTables(t)
			common.MemoryCacheEnabled = cache
			insertPricingEndpointChannel(t, 211, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{
				AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort,
			})
			require.NoError(t, DB.Model(&Channel{}).Where("id = ?", 211).Update("model_mapping",
				`{"alias":"version","version":"v3.0-20250812","bad":"cycle","cycle":"bad","mesh-alias":"tripo3d-segment"}`).Error)
			paths := map[string]string{
				"tripo3d-v3.1-20260211":  "/v1/tripo3d/generate",
				"tripo3d-v3.0-20250812":  "/v1/tripo3d/generate",
				"alias":                  "/v1/tripo3d/generate",
				"tripo3d-segment":        "/v1/tripo3d/mesh/segment",
				"tripo3d-decimate":       "/v1/tripo3d/mesh/decimate",
				"tripo3d-image2decimate": "/v1/tripo3d/mesh/image2decimate",
				"gpt-4o":                 "/v1/chat/completions",
				"bad":                    "/v1/chat/completions",
				"mesh-alias":             "/v1/chat/completions",
			}
			for modelName := range paths {
				insertPricingEndpointAbility(t, 211, modelName)
			}

			byModel := pricingEndpointTypesByModel(t)
			endpoints := GetSupportedEndpointMap()
			for modelName, path := range paths {
				require.Len(t, byModel[modelName], 1, modelName)
				assert.Equal(t, common.EndpointInfo{Path: path, Method: "POST"}, endpoints[string(byModel[modelName][0])], modelName)
			}
		})
	}
}

func TestPricingTripo3DRequiresEnabledFluxPort(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 212, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{
		AsyncImageProvider: dto.AsyncImageProviderFluxPort,
	})
	insertPricingEndpointChannel(t, 213, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{
		AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI,
	})
	insertPricingEndpointAbility(t, 212, constant.Tripo3DV31)
	insertPricingEndpointAbility(t, 213, "tripo3d-segment")
	byModel := pricingEndpointTypesByModel(t)
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, byModel[constant.Tripo3DV31])
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, byModel["tripo3d-segment"])
}

func TestPricingTripo3DIncludesConfiguredAndManualEndpoints(t *testing.T) {
	resetPricingEndpointTestTables(t)
	settings := pricingEndpointAdvancedCustomConfig(dto.AdvancedCustomRoute{
		IncomingPath: "/v1/responses",
		UpstreamPath: "/v1/responses",
	})
	settings.AsyncImageEnabled = true
	settings.AsyncImageProvider = dto.AsyncImageProviderFluxPort
	insertPricingEndpointChannel(t, 214, constant.ChannelTypeAdvancedCustom, settings)
	insertPricingEndpointAbility(t, 214, constant.Tripo3DV31)
	require.NoError(t, DB.Create(&Model{
		ModelName: constant.Tripo3DV31,
		Endpoints: `{"custom":"/extra"}`,
		Status:    1,
		NameRule:  NameRuleExact,
	}).Error)

	byModel := pricingEndpointTypesByModel(t)
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeTripo3DGenerate, constant.EndpointTypeOpenAIResponse, "custom",
	}, byModel[constant.Tripo3DV31])
	assert.Equal(t, common.EndpointInfo{Path: "/extra", Method: "POST"}, GetSupportedEndpointMap()["custom"])
}

func TestInitChannelCacheInvalidatesPricingCache(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 301, constant.ChannelTypeAdvancedCustom, pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/chat/completions",
			UpstreamPath: "/v1/chat/completions",
		},
	))
	insertPricingEndpointAbility(t, 301, "gemini-3.5-flash")
	InitChannelCache()

	initial := pricingEndpointTypesByModel(t)
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, initial["gemini-3.5-flash"])

	var channel Channel
	require.NoError(t, DB.First(&channel, "id = ?", 301).Error)
	channel.SetOtherSettings(pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/chat/completions",
			UpstreamPath: "/v1/chat/completions",
		},
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/responses",
			UpstreamPath: "/v1beta/models/{model}:generateContent",
			Converter:    "openai_responses_to_gemini_generate_content",
			Models:       []string{"re:^gemini-"},
		},
	))
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", 301).Update("settings", channel.OtherSettings).Error)
	InitChannelCache()

	updated := pricingEndpointTypesByModel(t)
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, updated["gemini-3.5-flash"])
}

func TestInitChannelCacheInvalidatesStartupPricingBuiltBeforeChannelCache(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 302, constant.ChannelTypeAdvancedCustom, pricingEndpointAdvancedCustomConfig(
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/chat/completions",
			UpstreamPath: "/v1/chat/completions",
		},
		dto.AdvancedCustomRoute{
			IncomingPath: "/v1/responses",
			UpstreamPath: "/v1beta/models/{model}:generateContent",
			Converter:    "openai_responses_to_gemini_generate_content",
			Models:       []string{"re:^gemini-"},
		},
	))
	insertPricingEndpointAbility(t, 302, "gemini-3.5-flash")

	staleByModel := pricingEndpointTypesFromPricing(GetPricing())
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, staleByModel["gemini-3.5-flash"])

	InitChannelCache()

	rebuiltByModel := pricingEndpointTypesFromPricing(GetPricing())
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, rebuiltByModel["gemini-3.5-flash"])
}

func TestCacheUpdateChannelSyncsAdvancedCustomConfig(t *testing.T) {
	resetPricingEndpointTestTables(t)

	channel := &Channel{
		Id:     401,
		Type:   constant.ChannelTypeAdvancedCustom,
		Key:    "key-401",
		Status: common.ChannelStatusEnabled,
		Name:   "channel-401",
	}
	channel.SetOtherSettings(pricingEndpointAdvancedCustomConfig(dto.AdvancedCustomRoute{
		IncomingPath: "/v1/responses",
		UpstreamPath: "/v1beta/models/{model}:generateContent",
		Converter:    "openai_responses_to_gemini_generate_content",
	}))
	CacheUpdateChannel(channel)

	require.NotNil(t, channel2advancedCustomConfig[401])
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIResponse}, channel2advancedCustomConfig[401].SupportedEndpointTypesForModel("gemini-3.5-flash"))

	channel.SetOtherSettings(pricingEndpointAdvancedCustomConfig(dto.AdvancedCustomRoute{
		IncomingPath: "/v1/chat/completions",
		UpstreamPath: "/v1/chat/completions",
	}))
	CacheUpdateChannel(channel)

	require.NotNil(t, channel2advancedCustomConfig[401])
	assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, channel2advancedCustomConfig[401].SupportedEndpointTypesForModel("gemini-3.5-flash"))

	channel.Type = constant.ChannelTypeOpenAI
	CacheUpdateChannel(channel)

	assert.Nil(t, channel2advancedCustomConfig[401])
}

func TestPricingFluxPortVideoEndpointRequiresMappedH3(t *testing.T) {
	for _, cache := range []bool{true, false} {
		t.Run(fmt.Sprintf("cache=%t", cache), func(t *testing.T) {
			resetPricingEndpointTestTables(t)
			common.MemoryCacheEnabled = cache
			insertPricingEndpointChannel(t, 215, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{VideoProtocol: dto.VideoProtocolFluxPort})
			insertPricingEndpointChannel(t, 216, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{VideoProtocol: dto.VideoProtocolOpenAI})
			for _, id := range []int{215, 216} {
				require.NoError(t, DB.Model(&Channel{}).Where("id = ?", id).Update("model_mapping", `{"video-alias":"minimax-h3-满血","other-alias":"minimax-h3-满血"}`).Error)
			}
			insertPricingEndpointAbility(t, 215, constant.FluxPortH3Model)
			insertPricingEndpointAbility(t, 215, "video-alias")
			insertPricingEndpointAbility(t, 215, "gpt-4o")
			insertPricingEndpointAbility(t, 216, "other-alias")
			endpoints := pricingEndpointTypesByModel(t)
			assert.Equal(t, common.EndpointInfo{Path: "/v1/videos", Method: "POST"}, GetSupportedEndpointMap()[string(constant.EndpointTypeOpenAIVideo)])
			assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, endpoints[constant.FluxPortH3Model])
			assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, endpoints["video-alias"])
			assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, endpoints["gpt-4o"])
			assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, endpoints["other-alias"])
		})
	}
}

func TestPricingCatalogConcurrentRefresh(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 501, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 501, "gpt-4o")
	InitChannelCache()
	expectedPrices := GetPricing()
	expectedVendors := GetVendors()
	expectedEndpoints := GetSupportedEndpointMap()
	require.Len(t, expectedPrices, 1)
	require.NotEmpty(t, expectedVendors)
	require.NotEmpty(t, expectedEndpoints)

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		<-start
		InvalidatePricingCache()
		RefreshPricing()
	})
	wg.Go(func() {
		<-start
		assert.Equal(t, expectedPrices, GetPricing())
		assert.Equal(t, expectedVendors, GetVendors())
		assert.Equal(t, expectedEndpoints, GetSupportedEndpointMap())
	})
	close(start)
	wg.Wait()
}
