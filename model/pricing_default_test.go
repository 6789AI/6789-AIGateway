package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingExplicitVendorWinsOverModelNameAndIcon(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	existing := Vendor{Name: "Custom vendor", Icon: "Custom", Status: 1}
	require.NoError(t, existing.Insert())
	m := Model{ModelName: "gemini-3.1-flash-lite-image", VendorID: existing.Id, Icon: "SandAI", Status: 1}
	require.NoError(t, m.Insert())
	insertPricingEndpointAbility(t, 101, m.ModelName)

	pricing := GetPricing()
	require.Len(t, pricing, 1)
	assert.Equal(t, existing.Id, pricing[0].VendorID)
	assert.Equal(t, "SandAI", pricing[0].Icon)
	assert.Equal(t, []PricingVendor{{ID: existing.Id, Name: existing.Name, Icon: existing.Icon}}, GetVendors())
}

func TestPricingVendorFilterIncludesModelsWithOnlyABuiltInIcon(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	custom := Model{ModelName: "gemini-3.1-flash-lite-image", Icon: "SandAI", Status: 1, Tags: "image"}
	require.NoError(t, custom.Insert())
	insertPricingEndpointAbility(t, 101, custom.ModelName)
	insertPricingEndpointAbility(t, 101, "gemini-nano-banana-2.1")

	prices := GetPricing()
	require.Len(t, prices, 2)
	vendors := make(map[int]PricingVendor)
	for _, v := range GetVendors() {
		vendors[v.ID] = v
	}
	counts := make(map[string]int)
	for _, price := range prices {
		vendor, ok := vendors[price.VendorID]
		require.True(t, ok, "missing vendor for %s", price.ModelName)
		counts[vendor.Name]++
		if price.ModelName == custom.ModelName {
			assert.Equal(t, "三呆科技", vendor.Name)
			assert.Equal(t, "SandAI", vendor.Icon)
			assert.Equal(t, custom.Icon, price.Icon)
			assert.Equal(t, custom.Tags, price.Tags)
		}
	}
	assert.Equal(t, map[string]int{"Google": 1, "三呆科技": 1}, counts)
	require.NoError(t, DB.First(&custom, custom.Id).Error)
	assert.Zero(t, custom.VendorID)
}

func TestPricingVendorFallbackDoesNotCreateVendorsFromArbitraryIcons(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	for _, m := range []Model{
		{ModelName: "gemini-test", Icon: "CustomLogo", Status: 1},
		{ModelName: "unknown-model", Icon: "CustomLogo", Status: 1},
		{ModelName: "disabled-model", Icon: "SandAI", Status: 0},
	} {
		require.NoError(t, m.Insert())
		insertPricingEndpointAbility(t, 101, m.ModelName)
	}

	prices := GetPricing()
	vendors := GetVendors()
	require.Len(t, vendors, 1)
	assert.Equal(t, "Google", vendors[0].Name)
	byModel := make(map[string]int)
	for _, price := range prices {
		assert.Equal(t, "CustomLogo", price.Icon)
		byModel[price.ModelName] = price.VendorID
	}
	assert.Equal(t, map[string]int{"gemini-test": vendors[0].ID, "unknown-model": 0}, byModel)
}

func TestPricingSandAIDefaultVendor(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	magi := []string{"Magi2", "MAGI-2", "magi_2", "sand-ai/MAGI-2-Preview"}
	other := []string{"Magic", "magistral", "magi20", "magi-20", "imagi2"}
	for _, name := range append(magi, other...) {
		insertPricingEndpointAbility(t, 101, name)
	}

	byModel := make(map[string]int)
	for _, pricing := range GetPricing() {
		byModel[pricing.ModelName] = pricing.VendorID
	}
	vendors := GetVendors()
	require.Len(t, vendors, 1)
	assert.Equal(t, "三呆科技", vendors[0].Name)
	assert.Equal(t, "SandAI", vendors[0].Icon)
	require.Negative(t, vendors[0].ID, "inferred vendors are display-only")
	var count int64
	require.NoError(t, DB.Model(&Vendor{}).Count(&count).Error)
	assert.Zero(t, count)
	for _, name := range magi {
		assert.Equal(t, vendors[0].ID, byModel[name], name)
	}
	for _, name := range other {
		require.Contains(t, byModel, name)
		assert.Zero(t, byModel[name], name)
	}
}

func TestPricingSandAIReusesVendorAliases(t *testing.T) {
	for _, name := range []string{"三呆", "三呆科技", "Sand.ai", "SandAI", "Sand AI", "sand-AI"} {
		t.Run(name, func(t *testing.T) {
			resetPricingEndpointTestTables(t)
			insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
			insertPricingEndpointAbility(t, 101, "magi2")
			existing := Vendor{Name: name, Status: 1}
			require.NoError(t, existing.Insert())

			pricing := GetPricing()
			require.Len(t, pricing, 1)
			assert.Equal(t, existing.Id, pricing[0].VendorID)
			assert.Equal(t, []PricingVendor{{ID: existing.Id, Name: name, Icon: "SandAI"}}, GetVendors())
			stored, err := GetVendorByID(existing.Id)
			require.NoError(t, err)
			assert.Empty(t, stored.Icon)
		})
	}
}

func TestPricingSandAIPreservesExplicitAssignments(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 101, "magi2")
	insertPricingEndpointAbility(t, 101, "sand-ai/magi-2-preview")
	insertPricingEndpointAbility(t, 101, "sand-ai/other")
	alias := Vendor{Name: "Sand.ai", Icon: "Custom", Status: 1}
	require.NoError(t, alias.Insert())
	canonical := Vendor{Name: "三呆科技", Status: 1}
	require.NoError(t, canonical.Insert())
	require.NoError(t, DB.Create(&Model{
		ModelName: "magi2", VendorID: alias.Id, Icon: "MyModel", Status: 1, NameRule: NameRuleExact,
	}).Error)
	prefix := Model{ModelName: "sand-ai/", Icon: "Shared", Status: 1, NameRule: NameRulePrefix}
	require.NoError(t, DB.Create(&prefix).Error)
	// Vendor.Insert cached the catalog before the direct fixture inserts.
	InvalidatePricingCache()

	byModel := make(map[string]Pricing)
	for _, pricing := range GetPricing() {
		byModel[pricing.ModelName] = pricing
	}
	assert.Equal(t, alias.Id, byModel["magi2"].VendorID)
	assert.Equal(t, "MyModel", byModel["magi2"].Icon)
	assert.Equal(t, canonical.Id, byModel["sand-ai/magi-2-preview"].VendorID)
	assert.Equal(t, "Shared", byModel["sand-ai/magi-2-preview"].Icon)
	assert.Equal(t, "Shared", byModel["sand-ai/other"].Icon)
	assert.Zero(t, byModel["sand-ai/other"].VendorID)
	require.NoError(t, DB.First(&prefix, prefix.Id).Error)
	assert.Zero(t, prefix.VendorID)
	assert.Contains(t, GetVendors(), PricingVendor{ID: alias.Id, Name: alias.Name, Icon: alias.Icon})
}

func TestPricingTripo3DVendorFilter(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	custom := Model{ModelName: "gemini-custom", Icon: "Tripo3D", Status: 1}
	require.NoError(t, custom.Insert())
	tripo := []string{custom.ModelName, "tripo-v2.5", "Tripo3D/image-to-3d", "provider/TRIPO-v3.0"}
	other := []string{"tripod", "tripoli", "nottripo", "image-to-3d"}
	for _, name := range append(tripo, other...) {
		insertPricingEndpointAbility(t, 101, name)
	}

	byModel := make(map[string]int)
	for _, price := range GetPricing() {
		byModel[price.ModelName] = price.VendorID
	}
	vendors := GetVendors()
	require.Len(t, vendors, 1)
	require.Negative(t, vendors[0].ID, "inferred vendors are display-only")
	assert.Equal(t, "Tripo3D", vendors[0].Name)
	assert.Equal(t, "Tripo3D", vendors[0].Icon)
	for _, name := range tripo {
		assert.Equal(t, vendors[0].ID, byModel[name], name)
	}
	for _, name := range other {
		require.Contains(t, byModel, name)
		assert.Zero(t, byModel[name], name)
	}
}

func TestPricingTripo3DReusesAliasesAndRespectsOverrides(t *testing.T) {
	resetPricingEndpointTestTables(t)
	insertPricingEndpointChannel(t, 101, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	alias := Vendor{Name: "Tripo", Status: 1}
	require.NoError(t, alias.Insert())
	manual := Vendor{Name: "Custom", Icon: "CustomLogo", Status: 1}
	require.NoError(t, manual.Insert())
	for _, m := range []Model{
		{ModelName: "studio", Icon: "Tripo.Color", Status: 1},
		{ModelName: "tripo-custom", VendorID: manual.Id, Icon: "MyModel", Status: 1},
	} {
		require.NoError(t, m.Insert())
		insertPricingEndpointAbility(t, 101, m.ModelName)
	}

	byModel := make(map[string]Pricing)
	for _, price := range GetPricing() {
		byModel[price.ModelName] = price
	}
	assert.Equal(t, alias.Id, byModel["studio"].VendorID)
	assert.Equal(t, "Tripo.Color", byModel["studio"].Icon)
	assert.Equal(t, manual.Id, byModel["tripo-custom"].VendorID)
	assert.Equal(t, "MyModel", byModel["tripo-custom"].Icon)
	assert.ElementsMatch(t, []PricingVendor{
		{ID: alias.Id, Name: alias.Name, Icon: "Tripo3D"},
		{ID: manual.Id, Name: manual.Name, Icon: manual.Icon},
	}, GetVendors())
}
