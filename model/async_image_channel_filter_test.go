package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	filterdto "github.com/QuantumNous/new-api/dto"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAsyncImageChannelSelectionByEligiblePriority(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))

	oldDB, oldGroupCol, oldCache := DB, commonGroupCol, common.MemoryCacheEnabled
	oldGroups, oldChannels, oldConfigs := group2model2channels, channelsIDM, channel2advancedCustomConfig
	t.Cleanup(func() {
		DB, commonGroupCol, common.MemoryCacheEnabled = oldDB, oldGroupCol, oldCache
		group2model2channels, channelsIDM, channel2advancedCustomConfig = oldGroups, oldChannels, oldConfigs
	})
	DB, commonGroupCol = db, "`group`"

	const name = "midjourney-v8.2"
	for _, fixture := range []struct {
		id       int
		priority int64
		provider string
	}{
		{1, 100, ""},
		{2, 80, dto.AsyncImageProviderFluxPort},
		{3, 60, ""},
		{4, 40, dto.AsyncImageProviderNewAPI},
	} {
		channel := Channel{
			Id: fixture.id, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Group: "default", Models: name, Priority: &fixture.priority,
		}
		if fixture.provider != "" {
			channel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: fixture.provider})
		}
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, channel.AddAbilities(db))
	}

	for _, mode := range []string{"database", "cache"} {
		t.Run(mode, func(t *testing.T) {
			common.MemoryCacheEnabled = mode == "cache"
			if common.MemoryCacheEnabled {
				InitChannelCache()
			}
			for _, tc := range []struct {
				path        string
				retry, want int
			}{
				{relayconstant.AsyncImageGenerationSelectionPath, 0, 2},
				{relayconstant.AsyncImageGenerationSelectionPath, 1, 4},
				{relayconstant.AsyncImageGenerationSelectionPath, 5, 4},
				{"/v1/images/generations", 0, 1},
			} {
				channel, err := GetRandomSatisfiedChannel("default", name, tc.retry, []filterdto.ChannelFilter{{Kind: filterdto.FilterRequestPath, RequestPath: tc.path}})
				require.NoError(t, err)
				if assert.NotNil(t, channel, "%+v", tc) {
					assert.Equal(t, tc.want, channel.Id, "%+v", tc)
				}
			}
		})
	}
}

func TestFilterChannelsForAsyncImageSelection(t *testing.T) {
	oldChannels := channelsIDM
	oldConfigs := channel2advancedCustomConfig
	toSyncModel := `{"image-alias":"qwen-image-plus"}`
	toAsyncModel := `{"image-alias":"wanx-v1"}`
	toFluxPortModel := `{"image-alias":"midjourney-v8.2"}`
	fluxPortBaseURL := "https://api.ai-media.vip"
	channelsIDM = map[int]*Channel{
		1: {Id: 1, Type: constant.ChannelTypeAli, ModelMapping: &toSyncModel},
		2: {Id: 2, Type: constant.ChannelTypeAli, ModelMapping: &toAsyncModel},
		3: {Id: 3, Type: constant.ChannelTypeOpenAI},
		4: {Id: 4, Type: constant.ChannelTypeAdvancedCustom},
		5: {Id: 5, Type: constant.ChannelTypeOpenAI, BaseURL: &fluxPortBaseURL, ModelMapping: &toFluxPortModel},
	}
	channelsIDM[1].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli})
	channelsIDM[2].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli})
	channelsIDM[5].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	channel2advancedCustomConfig = nil
	t.Cleanup(func() {
		channelsIDM = oldChannels
		channel2advancedCustomConfig = oldConfigs
	})

	got, _ := filterCandidateIDs(
		[]int{1, 2, 3, 4, 5, 404},
		"image-alias", []filterdto.ChannelFilter{{Kind: filterdto.FilterRequestPath, RequestPath: relayconstant.AsyncImageGenerationSelectionPath}},
	)
	assert.Equal(t, []int{2, 5}, got)
}

func TestFilterAbilitiesForAsyncImageSelection(t *testing.T) {
	oldDB := DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Channel{}))
	DB = db
	t.Cleanup(func() { DB = oldDB })

	toSyncModel := `{"image-alias":"qwen-image-plus"}`
	toAsyncModel := `{"image-alias":"wanx-v1"}`
	toFluxPortModel := `{"image-alias":"midjourney-v8.2"}`
	fluxPortBaseURL := "https://api.ai-media.vip"
	channels := []Channel{
		{Id: 11, Type: constant.ChannelTypeAli, Key: "ali-sync", ModelMapping: &toSyncModel},
		{Id: 12, Type: constant.ChannelTypeAli, Key: "ali-async", ModelMapping: &toAsyncModel},
		{Id: 13, Type: constant.ChannelTypeOpenAI, Key: "openai"},
		{Id: 14, Type: constant.ChannelTypeOpenAI, Key: "fluxport", BaseURL: &fluxPortBaseURL, ModelMapping: &toFluxPortModel},
		{Id: 15, Type: constant.ChannelTypeNewAPI, Key: "new-api-disabled"},
		{Id: 16, Type: constant.ChannelTypeNewAPI, Key: "new-api-enabled"},
	}
	channels[0].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli})
	channels[1].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli})
	channels[3].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	channels[5].SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI})
	require.NoError(t, DB.Create(&channels).Error)

	abilities := []Ability{{ChannelId: 11}, {ChannelId: 12}, {ChannelId: 13}, {ChannelId: 14}, {ChannelId: 15}, {ChannelId: 16}, {ChannelId: 404}}
	got := filterAbilitiesByConstraints(
		abilities,
		"image-alias", []filterdto.ChannelFilter{{Kind: filterdto.FilterRequestPath, RequestPath: relayconstant.AsyncImageGenerationSelectionPath}},
	)
	require.Len(t, got, 3)
	assert.Equal(t, 12, got[0].ChannelId)
	assert.Equal(t, 14, got[1].ChannelId)
	assert.Equal(t, 16, got[2].ChannelId)
}

func TestChannelSupportsAsyncImageModelMapping(t *testing.T) {
	tests := []struct {
		name         string
		channelType  int
		model        string
		modelMapping string
		settings     dto.ChannelOtherSettings
		want         bool
	}{
		{
			name:        "ali async model without mapping",
			channelType: constant.ChannelTypeAli,
			model:       "wanx-v1",
			settings:    dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:        true,
		},
		{
			name:         "alias mapped to synchronous model",
			channelType:  constant.ChannelTypeAli,
			model:        "image-alias",
			modelMapping: `{"image-alias":"qwen-image-plus"}`,
			settings:     dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:         false,
		},
		{
			name:         "alias mapped to asynchronous model",
			channelType:  constant.ChannelTypeAli,
			model:        "image-alias",
			modelMapping: `{"image-alias":"wanx-v1"}`,
			settings:     dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:         true,
		},
		{
			name:         "chain mapped to asynchronous model",
			channelType:  constant.ChannelTypeAli,
			model:        "image-alias",
			modelMapping: `{"image-alias":"image-v2","image-v2":"wanx-v1"}`,
			settings:     dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:         true,
		},
		{
			name:         "mapping cycle",
			channelType:  constant.ChannelTypeAli,
			model:        "image-alias",
			modelMapping: `{"image-alias":"image-v2","image-v2":"image-alias"}`,
			settings:     dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:         false,
		},
		{
			name:         "invalid mapping json",
			channelType:  constant.ChannelTypeAli,
			model:        "image-alias",
			modelMapping: `{`,
			settings:     dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli},
			want:         false,
		},
		{
			name:        "disabled channel",
			channelType: constant.ChannelTypeOpenAI,
			model:       "wanx-v1",
			want:        false,
		},
		{
			name:        "new api protocol accepts configured model",
			channelType: constant.ChannelTypeOpenAI,
			model:       "image-model",
			settings:    dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI},
			want:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{Type: tt.channelType}
			channel.SetOtherSettings(tt.settings)
			if tt.modelMapping != "" {
				channel.ModelMapping = &tt.modelMapping
			}
			assert.Equal(t, tt.want, ChannelSupportsAsyncImage(channel, tt.model))
		})
	}
}

func TestChannelSupportsFluxPortAsyncImage(t *testing.T) {
	publicBaseURL := "https://api.ai-media.vip"
	mappedModel := `{"image-alias":"midjourney-v8.2"}`
	publicChannel := &Channel{
		Type:         constant.ChannelTypeGemini,
		BaseURL:      &publicBaseURL,
		ModelMapping: &mappedModel,
	}
	assert.False(t, ChannelSupportsAsyncImage(publicChannel, "image-alias"))
	publicChannel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	assert.True(t, ChannelSupportsAsyncImage(publicChannel, "image-alias"))
	assert.False(t, ChannelSupportsAsyncImage(publicChannel, "imagen-4.0-generate-001"))

	ordinaryGeminiURL := "https://generativelanguage.googleapis.com"
	ordinaryGemini := &Channel{Type: constant.ChannelTypeGemini, BaseURL: &ordinaryGeminiURL}
	assert.False(t, ChannelSupportsAsyncImage(ordinaryGemini, "midjourney-v8.2"))

	proxyURL := "https://images.example.com"
	proxiedFluxPort := &Channel{Type: constant.ChannelTypeGemini, BaseURL: &proxyURL}
	proxiedFluxPort.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	assert.True(t, ChannelSupportsAsyncImage(proxiedFluxPort, "midjourney-v8.2"))
}
