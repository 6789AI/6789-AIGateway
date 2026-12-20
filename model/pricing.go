package model

import (
	"fmt"
	"strings"

	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
)

type Pricing struct {
	ModelName              string                          `json:"model_name"`
	Description            string                          `json:"description,omitempty"`
	Icon                   string                          `json:"icon,omitempty"`
	Tags                   string                          `json:"tags,omitempty"`
	VendorID               int                             `json:"vendor_id,omitempty"`
	QuotaType              int                             `json:"quota_type"`
	ModelRatio             float64                         `json:"model_ratio"`
	ModelPrice             float64                         `json:"model_price"`
	OwnerBy                string                          `json:"owner_by"`
	CompletionRatio        float64                         `json:"completion_ratio"`
	CacheRatio             *float64                        `json:"cache_ratio,omitempty"`
	CreateCacheRatio       *float64                        `json:"create_cache_ratio,omitempty"`
	ImageRatio             *float64                        `json:"image_ratio,omitempty"`
	AudioRatio             *float64                        `json:"audio_ratio,omitempty"`
	AudioCompletionRatio   *float64                        `json:"audio_completion_ratio,omitempty"`
	EnableGroup            []string                        `json:"enable_groups"`
	SupportedEndpointTypes []constant.EndpointType         `json:"supported_endpoint_types"`
	BillingMode            string                          `json:"billing_mode,omitempty"`
	BillingExpr            string                          `json:"billing_expr,omitempty"`
	BaseModelPrice         *float64                        `json:"base_model_price,omitempty"`
	BaseModelRatio         *float64                        `json:"base_model_ratio,omitempty"`
	ActiveDiscountRate     *float64                        `json:"active_discount_rate,omitempty"`
	ActivePromotion        *billing_setting.ModelPromotion `json:"active_promotion,omitempty"`
	PriceSchedules         []billing_setting.PriceSchedule `json:"price_schedules,omitempty"`
	VideoResolutionPrices  map[string]float64              `json:"video_resolution_prices,omitempty"`
	TaskDurationMultiplier *bool                           `json:"task_duration_multiplier,omitempty"`
	PricingVersion         string                          `json:"pricing_version,omitempty"`
}

type PricingVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

var (
	pricingMap           []Pricing
	vendorsList          []PricingVendor
	supportedEndpointMap map[string]common.EndpointInfo
	lastGetPricingTime   time.Time
	updatePricingLock    sync.Mutex

	// 缓存映射：模型名 -> 启用分组 / 计费类型
	modelEnableGroups     = make(map[string][]string)
	modelQuotaTypeMap     = make(map[string]int)
	modelEnableGroupsLock = sync.RWMutex{}
)

var (
	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	modelSupportEndpointsLock = sync.RWMutex{}
)

func GetPricing() []Pricing {
	if time.Since(lastGetPricingTime) > time.Minute*1 || len(pricingMap) == 0 {
		updatePricingLock.Lock()
		defer updatePricingLock.Unlock()
		// Double check after acquiring the lock
		if time.Since(lastGetPricingTime) > time.Minute*1 || len(pricingMap) == 0 {
			modelSupportEndpointsLock.Lock()
			defer modelSupportEndpointsLock.Unlock()
			updatePricing()
		}
	}
	result := make([]Pricing, len(pricingMap))
	copy(result, pricingMap)
	now := time.Now()
	activePromotions := billing_setting.GetActiveModelPromotions(now)
	taskDurationMultipliers := billing_setting.GetTaskDurationMultiplierCopy()
	videoResolutionPrices := billing_setting.GetVideoResolutionPricesCopy()
	promotionByModel := make(map[string]billing_setting.ModelPromotion, len(activePromotions))
	for _, promotion := range activePromotions {
		promotionByModel[promotion.ModelName] = promotion
	}
	for index := range result {
		if result[index].QuotaType == 1 {
			result[index].VideoResolutionPrices = videoResolutionPrices[result[index].ModelName]
		}
		if multiply, configured := taskDurationMultipliers[result[index].ModelName]; configured {
			multiplyCopy := multiply
			result[index].TaskDurationMultiplier = &multiplyCopy
		}
		if promotion, ok := promotionByModel[result[index].ModelName]; ok {
			promotionCopy := promotion
			result[index].ActivePromotion = &promotionCopy
		}
		schedules := billing_setting.GetPriceSchedules(result[index].ModelName)
		if len(schedules) == 0 {
			continue
		}
		result[index].PriceSchedules = schedules
		if result[index].QuotaType == 1 {
			basePrice := result[index].ModelPrice
			result[index].BaseModelPrice = &basePrice
			if price, matched := billing_setting.GetScheduledPrice(result[index].ModelName, basePrice, now); matched {
				result[index].ModelPrice = price
			}
			continue
		}
		if discountRate, matched := billing_setting.GetScheduledDiscount(result[index].ModelName, now); matched {
			baseRatio := result[index].ModelRatio
			result[index].BaseModelRatio = &baseRatio
			result[index].ActiveDiscountRate = &discountRate
			if result[index].BillingMode != billing_setting.BillingModeTieredExpr {
				result[index].ModelRatio *= discountRate
			}
		}
	}
	return result
}

func InvalidatePricingCache() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	pricingMap = nil
	vendorsList = nil
	lastGetPricingTime = time.Time{}
}

// GetVendors 返回当前定价接口使用到的供应商信息
func GetVendors() []PricingVendor {
	if time.Since(lastGetPricingTime) > time.Minute*1 || len(pricingMap) == 0 {
		// 保证先刷新一次
		GetPricing()
	}
	return vendorsList
}

func GetModelSupportEndpointTypes(model string) []constant.EndpointType {
	if model == "" {
		return make([]constant.EndpointType, 0)
	}
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	if endpoints, ok := modelSupportEndpointTypes[model]; ok {
		return endpoints
	}
	return make([]constant.EndpointType, 0)
}

type pricingChannelConfig struct {
	advancedCustom *dto.AdvancedCustomConfig
	fluxPort       bool
	fluxPortVideo  bool
	modelMapping   map[string]string
}

func (config pricingChannelConfig) tripo3DEndpoint(model string) constant.EndpointType {
	if !config.fluxPort {
		return ""
	}
	mapped := resolveTaskModelMapping(config.modelMapping, model)
	if mapped == "" {
		return ""
	}
	switch constant.Tripo3DModel(constant.Tripo3DGeneratePath, mapped) {
	case constant.Tripo3DV31, constant.Tripo3DV30:
		return constant.EndpointTypeTripo3DGenerate
	}
	// Mesh requests are routed by path, so a model alias cannot select them.
	if mapped != model {
		return ""
	}
	switch model {
	case constant.Tripo3DModel(constant.Tripo3DSegmentPath, ""):
		return constant.EndpointTypeTripo3DSegment
	case constant.Tripo3DModel(constant.Tripo3DDecimatePath, ""):
		return constant.EndpointTypeTripo3DDecimate
	case constant.Tripo3DModel(constant.Tripo3DImage2DecimatePath, ""):
		return constant.EndpointTypeTripo3DImage2Decimate
	}
	return ""
}

func getPricingEndpointTypesForAbility(ability AbilityWithChannel, config pricingChannelConfig) []constant.EndpointType {
	if config.fluxPortVideo && resolveTaskModelMapping(config.modelMapping, ability.Model) == constant.FluxPortH3Model {
		return []constant.EndpointType{constant.EndpointTypeOpenAIVideo}
	}
	var endpoints []constant.EndpointType
	if endpoint := config.tripo3DEndpoint(ability.Model); endpoint != "" {
		endpoints = append(endpoints, endpoint)
	}
	if ability.ChannelType == constant.ChannelTypeAdvancedCustom && config.advancedCustom != nil {
		return append(endpoints, config.advancedCustom.SupportedEndpointTypesForModel(ability.Model)...)
	}
	if len(endpoints) > 0 {
		return endpoints
	}
	return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
}

// Snapshot only routing fields. GetPricing holds updatePricingLock before taking
// channelSyncLock, so cache writers must release channelSyncLock before invalidation.
// Parse settings once per channel, outside the cache lock; GetOtherSettings can
// write back malformed settings and must not be called on this partial snapshot.
func loadPricingChannelConfigs() map[int]pricingChannelConfig {
	type routingFields struct {
		ID           int
		Type         int
		Settings     string
		ModelMapping *string
	}
	var channels []routingFields
	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		for _, channel := range channelsIDM {
			if channel.Status == common.ChannelStatusEnabled && channel.OtherSettings != "" {
				channels = append(channels, routingFields{
					ID: channel.Id, Type: channel.Type, Settings: channel.OtherSettings, ModelMapping: channel.ModelMapping,
				})
			}
		}
		channelSyncLock.RUnlock()
	} else if err := DB.Model(&Channel{}).Select("id", "type", "settings", "model_mapping").
		Where("status = ? AND settings <> ?", common.ChannelStatusEnabled, "").Find(&channels).Error; err != nil {
		common.SysLog(fmt.Sprintf("load pricing channel settings error: %v", err))
		return nil
	}

	configs := make(map[int]pricingChannelConfig)
	for _, channel := range channels {
		if !ChannelTypeSupportsImageGeneration(channel.Type) {
			continue
		}
		var settings dto.ChannelOtherSettings
		if err := common.UnmarshalJsonStr(channel.Settings, &settings); err != nil {
			continue
		}
		var config pricingChannelConfig
		if channel.Type == constant.ChannelTypeAdvancedCustom {
			config.advancedCustom = settings.AdvancedCustom
		}
		config.fluxPort = settings.AsyncImageEnabled && AsyncImageProvider(settings) == dto.AsyncImageProviderFluxPort
		// Sora already advertises the video endpoint for every model.
		config.fluxPortVideo = IsFluxPortVideoChannel(channel.Type, settings)
		if (config.fluxPort || config.fluxPortVideo) && channel.ModelMapping != nil && *channel.ModelMapping != "" {
			if common.UnmarshalJsonStr(*channel.ModelMapping, &config.modelMapping) != nil {
				config.fluxPort, config.fluxPortVideo = false, false
			}
		}
		if config.fluxPort || config.fluxPortVideo || config.advancedCustom != nil {
			configs[channel.ID] = config
		}
	}
	return configs
}

func appendPricingEndpoint(endpoints []string, endpoint string) []string {
	if endpoint == "" || common.StringsContains(endpoints, endpoint) {
		return endpoints
	}
	return append(endpoints, endpoint)
}

func updatePricing() {
	//modelRatios := common.GetModelRatios()
	enableAbilities, err := GetAllEnableAbilityWithChannels()
	if err != nil {
		common.SysLog(fmt.Sprintf("GetAllEnableAbilityWithChannels error: %v", err))
		return
	}
	// 预加载模型元数据与供应商一次，避免循环查询
	var allMeta []Model
	_ = DB.Find(&allMeta).Error
	metaMap := make(map[string]*Model)
	prefixList := make([]*Model, 0)
	suffixList := make([]*Model, 0)
	containsList := make([]*Model, 0)
	for i := range allMeta {
		m := &allMeta[i]
		if m.NameRule == NameRuleExact {
			metaMap[m.ModelName] = m
		} else {
			switch m.NameRule {
			case NameRulePrefix:
				prefixList = append(prefixList, m)
			case NameRuleSuffix:
				suffixList = append(suffixList, m)
			case NameRuleContains:
				containsList = append(containsList, m)
			}
		}
	}

	// 将非精确规则模型匹配到 metaMap
	for _, m := range prefixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasPrefix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range suffixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasSuffix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range containsList {
		for _, pricingModel := range enableAbilities {
			if strings.Contains(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}

	// 预加载供应商
	var vendors []Vendor
	_ = DB.Find(&vendors).Error
	vendorMap := make(map[int]*Vendor)
	for i := range vendors {
		vendorMap[vendors[i].Id] = &vendors[i]
	}

	// 初始化默认供应商映射
	initDefaultVendorMapping(metaMap, vendorMap, enableAbilities)

	// 构建对前端友好的供应商列表
	vendorsList = make([]PricingVendor, 0, len(vendorMap))
	for _, v := range vendorMap {
		vendorsList = append(vendorsList, PricingVendor{
			ID:          v.Id,
			Name:        v.Name,
			Description: v.Description,
			Icon:        v.Icon,
		})
	}

	modelGroupsMap := make(map[string]*types.Set[string])

	for _, ability := range enableAbilities {
		groups, ok := modelGroupsMap[ability.Model]
		if !ok {
			groups = types.NewSet[string]()
			modelGroupsMap[ability.Model] = groups
		}
		groups.Add(ability.Group)
	}

	//这里使用切片而不是Set，因为一个模型可能支持多个端点类型，并且第一个端点是优先使用端点
	modelSupportEndpointsStr := make(map[string][]string)
	channelConfigs := loadPricingChannelConfigs()

	// 先根据已有能力填充原生端点
	for _, ability := range enableAbilities {
		endpoints := modelSupportEndpointsStr[ability.Model]
		channelTypes := getPricingEndpointTypesForAbility(ability, channelConfigs[ability.ChannelId])
		for _, channelType := range channelTypes {
			if !common.StringsContains(endpoints, string(channelType)) {
				endpoints = append(endpoints, string(channelType))
			}
		}
		modelSupportEndpointsStr[ability.Model] = endpoints
	}

	// 再补充模型自定义端点：若配置有效则追加到已有推断，不再裁剪渠道真实能力
	for modelName, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			endpoints := modelSupportEndpointsStr[modelName]
			for k, v := range raw {
				switch v.(type) {
				case string, map[string]interface{}:
					endpoints = appendPricingEndpoint(endpoints, k)
				}
			}
			if len(endpoints) > 0 {
				modelSupportEndpointsStr[modelName] = endpoints
			}
		}
	}

	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	for model, endpoints := range modelSupportEndpointsStr {
		supportedEndpoints := make([]constant.EndpointType, 0)
		for _, endpointStr := range endpoints {
			endpointType := constant.EndpointType(endpointStr)
			supportedEndpoints = append(supportedEndpoints, endpointType)
		}
		modelSupportEndpointTypes[model] = supportedEndpoints
	}

	// 构建全局 supportedEndpointMap（默认 + 自定义覆盖）
	supportedEndpointMap = make(map[string]common.EndpointInfo)
	// 1. 默认端点
	for _, endpoints := range modelSupportEndpointTypes {
		for _, et := range endpoints {
			if info, ok := common.GetDefaultEndpointInfo(et); ok {
				if _, exists := supportedEndpointMap[string(et)]; !exists {
					supportedEndpointMap[string(et)] = info
				}
			}
		}
	}
	// 2. 自定义端点（models 表）覆盖默认
	for _, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					supportedEndpointMap[k] = common.EndpointInfo{Path: val, Method: "POST"}
				case map[string]interface{}:
					ep := common.EndpointInfo{Method: "POST"}
					if p, ok := val["path"].(string); ok {
						ep.Path = p
					}
					if m, ok := val["method"].(string); ok {
						ep.Method = strings.ToUpper(m)
					}
					supportedEndpointMap[k] = ep
				default:
					// ignore unsupported types
				}
			}
		}
	}

	pricingMap = make([]Pricing, 0)
	for model, groups := range modelGroupsMap {
		pricing := Pricing{
			ModelName:              model,
			EnableGroup:            groups.Items(),
			SupportedEndpointTypes: modelSupportEndpointTypes[model],
		}

		// 补充模型元数据（描述、标签、供应商、状态）
		if meta, ok := metaMap[model]; ok {
			// 若模型被禁用(status!=1)，则直接跳过，不返回给前端
			if meta.Status != 1 {
				continue
			}
			pricing.Description = meta.Description
			pricing.Icon = meta.Icon
			pricing.Tags = meta.Tags
			pricing.VendorID = meta.VendorID
		}
		modelPrice, findPrice := ratio_setting.GetModelPrice(model, false)
		if findPrice {
			pricing.ModelPrice = modelPrice
			pricing.QuotaType = 1
		} else {
			modelRatio, _, _ := ratio_setting.GetModelRatio(model)
			pricing.ModelRatio = modelRatio
			pricing.CompletionRatio = ratio_setting.GetCompletionRatio(model)
			pricing.QuotaType = 0
		}
		if cacheRatio, ok := ratio_setting.GetCacheRatio(model); ok {
			pricing.CacheRatio = &cacheRatio
		}
		if createCacheRatio, ok := ratio_setting.GetCreateCacheRatio(model); ok {
			pricing.CreateCacheRatio = &createCacheRatio
		}
		if imageRatio, ok := ratio_setting.GetImageRatio(model); ok {
			pricing.ImageRatio = &imageRatio
		}
		if ratio_setting.ContainsAudioRatio(model) {
			audioRatio := ratio_setting.GetAudioRatio(model)
			pricing.AudioRatio = &audioRatio
		}
		if ratio_setting.ContainsAudioCompletionRatio(model) {
			audioCompletionRatio := ratio_setting.GetAudioCompletionRatio(model)
			pricing.AudioCompletionRatio = &audioCompletionRatio
		}
		if billingMode := billing_setting.GetBillingMode(model); billingMode == billing_setting.BillingModeTieredExpr {
			if expr, ok := billing_setting.GetBillingExpr(model); ok && strings.TrimSpace(expr) != "" {
				pricing.BillingMode = billingMode
				pricing.BillingExpr = expr
			}
		} else if billingMode == billing_setting.BillingModeScheduled && findPrice && len(billing_setting.GetPriceSchedules(model)) > 0 {
			pricing.BillingMode = billingMode
		}
		pricingMap = append(pricingMap, pricing)
	}

	// 防止大更新后数据不通用
	if len(pricingMap) > 0 {
		pricingMap[0].PricingVersion = "5a90f2b86c08bd983a9a2e6d66c255f4eaef9c4bc934386d2b6ae84ef0ff1f1f"
	}

	// 刷新缓存映射，供高并发快速查询
	modelEnableGroupsLock.Lock()
	modelEnableGroups = make(map[string][]string)
	modelQuotaTypeMap = make(map[string]int)
	for _, p := range pricingMap {
		modelEnableGroups[p.ModelName] = p.EnableGroup
		modelQuotaTypeMap[p.ModelName] = p.QuotaType
	}
	modelEnableGroupsLock.Unlock()

	lastGetPricingTime = time.Now()
}

// GetSupportedEndpointMap 返回全局端点到路径的映射
func GetSupportedEndpointMap() map[string]common.EndpointInfo {
	return supportedEndpointMap
}
