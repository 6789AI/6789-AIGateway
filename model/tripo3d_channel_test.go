package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	filterdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/glebarez/sqlite"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTripo3DChannelSelectionByEligiblePriority(t *testing.T) {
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

	for _, fixture := range []struct {
		id       int
		priority int64
		fluxPort bool
		mapping  string
	}{
		{1, 100, false, ""},
		{2, 80, true, `{"tripo3d-v3.1-20260211":"midjourney-v8.2"}`},
		{3, 60, true, ""},
		{4, 30, true, `{"mesh-alias":"tripo3d-segment"}`},
	} {
		channel := Channel{
			Id: fixture.id, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Group: "default", Models: constant.Tripo3DV31 + ",mesh-alias",
			Priority: lo.ToPtr(fixture.priority), ModelMapping: lo.ToPtr(fixture.mapping),
		}
		if fixture.fluxPort {
			channel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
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
				path, model string
				retry, want int
			}{
				{constant.Tripo3DGeneratePath, constant.Tripo3DV31, 0, 3},
				{constant.Tripo3DUploadPath, constant.Tripo3DV31, 0, 3},
				{constant.Tripo3DGeneratePath, constant.Tripo3DV31, 1, 4},
				{constant.Tripo3DGeneratePath, constant.Tripo3DV31, 5, 4},
				{constant.Tripo3DSegmentPath, "mesh-alias", 0, 4},
				{constant.Tripo3DGeneratePath, "mesh-alias", 0, 0},
				{"/v1/chat/completions", constant.Tripo3DV31, 0, 1},
			} {
				channel, err := GetRandomSatisfiedChannel("default", tc.model, tc.retry, []filterdto.ChannelFilter{{Kind: filterdto.FilterRequestPath, RequestPath: tc.path}})
				require.NoError(t, err)
				if tc.want == 0 {
					assert.Nil(t, channel, "%+v", tc)
					continue
				}
				if assert.NotNil(t, channel, "%+v", tc) {
					assert.Equal(t, tc.want, channel.Id, "%+v", tc)
				}
			}
		})
	}
}
