package model

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	sandAIName  = "三呆科技"
	tripo3DName = "Tripo3D"
)

// 限定模型名边界，允许命名空间和版本后缀，但排除 MAGI-20、tripod 等名称。
var (
	magi2ModelPattern = regexp.MustCompile(`(?:^|[/.:_-])magi[-_ ]?2(?:$|[-_./: ])`)
	tripoModelPattern = regexp.MustCompile(`(?:^|[/.:_-])tripo(?:[ _-]?3d)?(?:$|[-_./: ])`)
	iconVariantSuffix = regexp.MustCompile(`\.(?:color|avatar)(?:\..*)?$`)
)

// 简化的供应商映射规则
var defaultVendorRules = map[string]string{
	"gpt":      "OpenAI",
	"dall-e":   "OpenAI",
	"whisper":  "OpenAI",
	"o1":       "OpenAI",
	"o3":       "OpenAI",
	"claude":   "Anthropic",
	"gemini":   "Google",
	"moonshot": "Moonshot",
	"kimi":     "Moonshot",
	"chatglm":  "智谱",
	"glm-":     "智谱",
	"qwen":     "阿里巴巴",
	"deepseek": "DeepSeek",
	"abab":     "MiniMax",
	"minimax":  "MiniMax",
	"ernie":    "百度",
	"spark":    "讯飞",
	"hunyuan":  "腾讯",
	"command":  "Cohere",
	"@cf/":     "Cloudflare",
	"360":      "360",
	"yi":       "零一万物",
	"jina":     "Jina",
	"mistral":  "Mistral",
	"grok":     "xAI",
	"llama":    "Meta",
	"doubao":   "字节跳动",
	"kling":    "快手",
	"jimeng":   "即梦",
	"vidu":     "Vidu",
}

// Prefer a more specific model family when several patterns match.
var defaultVendorPatterns = slices.SortedFunc(maps.Keys(defaultVendorRules), func(a, b string) int {
	if len(a) != len(b) {
		return len(b) - len(a)
	}
	return strings.Compare(a, b)
})

// 供应商默认图标映射
var defaultVendorIcons = map[string]string{
	"OpenAI":     "OpenAI",
	"Anthropic":  "Claude.Color",
	"Google":     "Gemini.Color",
	"Moonshot":   "Moonshot",
	"智谱":         "Zhipu.Color",
	"阿里巴巴":       "Qwen.Color",
	"DeepSeek":   "DeepSeek.Color",
	"MiniMax":    "Minimax.Color",
	"百度":         "Wenxin.Color",
	"讯飞":         "Spark.Color",
	"腾讯":         "Hunyuan.Color",
	"Cohere":     "Cohere.Color",
	"Cloudflare": "Cloudflare.Color",
	"360":        "Ai360.Color",
	"零一万物":       "Yi.Color",
	"Jina":       "Jina",
	"Mistral":    "Mistral.Color",
	"xAI":        "XAI",
	"Meta":       "Ollama",
	"字节跳动":       "Doubao.Color",
	"快手":         "Kling.Color",
	"即梦":         "Jimeng.Color",
	"Vidu":       "Vidu",
	"微软":         "AzureAI",
	"Microsoft":  "AzureAI",
	"Azure":      "AzureAI",
	sandAIName:   "SandAI",
	tripo3DName:  "Tripo3D",
	"Muse":       "Muse",
	"Sub2API":    "Sub2API",
}

func pricingVendorAlias(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case sandAIName, "三呆", "sand.ai", "sandai", "sand ai", "sand-ai":
		return sandAIName
	case "tripo", "tripo3d", "tripo 3d", "tripo-3d", "tripo_3d":
		return tripo3DName
	}
	return ""
}

// 未绑定供应商时，只接受模型编辑页的内置图标，再按模型名识别。
func defaultPricingVendorName(modelName string, existing *Model) string {
	if existing != nil {
		icon := strings.ToLower(strings.TrimSpace(existing.Icon))
		switch icon {
		case "muse":
			return "Muse"
		case "sub2api":
			return "Sub2API"
		}
		if name := pricingVendorAlias(iconVariantSuffix.ReplaceAllString(icon, "")); name != "" {
			return name
		}
	}
	modelLower := strings.ToLower(strings.TrimSpace(modelName))
	if magi2ModelPattern.MatchString(modelLower) {
		return sandAIName
	}
	// Tripo3D 含有 o3，必须先于 OpenAI 的子串规则匹配。
	if tripoModelPattern.MatchString(modelLower) {
		return tripo3DName
	}
	for _, pattern := range defaultVendorPatterns {
		if strings.Contains(modelLower, pattern) {
			return defaultVendorRules[pattern]
		}
	}
	return ""
}

// 仅在定价快照中补齐图标。优先复用标准名称，其次选择 ID 最小的别名。
func resolvePricingVendorAliases(vendorMap map[int]*Vendor) map[string]int {
	ids := make(map[string]int)
	for id, vendor := range vendorMap {
		name := pricingVendorAlias(vendor.Name)
		if name == "" {
			continue
		}
		current := ids[name]
		if current == 0 || vendor.Name == name || (id < current && vendorMap[current].Name != name) {
			ids[name] = id
		}
		if strings.TrimSpace(vendor.Icon) == "" {
			snapshot := *vendor
			snapshot.Icon = getDefaultVendorIcon(name)
			vendorMap[id] = &snapshot
		}
	}
	return ids
}

// initDefaultVendorMapping 简化的默认供应商映射
func initDefaultVendorMapping(metaMap map[string]*Model, vendorMap map[int]*Vendor, enableAbilities []AbilityWithChannel) {
	vendorIDs := resolvePricingVendorAliases(vendorMap)
	for _, ability := range enableAbilities {
		modelName := ability.Model
		existing := metaMap[modelName]
		if existing != nil && (existing.VendorID != 0 || existing.Status != 1) {
			continue
		}

		vendorName := defaultPricingVendorName(modelName, existing)
		if vendorName == "" {
			continue
		}

		meta := Model{ModelName: modelName, Status: 1, NameRule: NameRuleExact}
		if existing != nil {
			// 多个模型可共用同一匹配规则，只为当前模型补齐厂商。
			meta = *existing
		}
		meta.VendorID = vendorIDs[vendorName]
		if meta.VendorID == 0 {
			meta.VendorID = getDisplayVendor(vendorName, vendorMap)
			vendorIDs[vendorName] = meta.VendorID
		}
		metaMap[modelName] = &meta
	}
}

// Default vendor entries are presentation data. Reading pricing must never
// recreate a deleted/merged database record.
var defaultVendorDisplayIDs = map[string]int{
	sandAIName:   -1024,
	tripo3DName:  -1025,
	"Muse":       -1026,
	"Sub2API":    -1027,
	"360":        -1001,
	"Anthropic":  -1002,
	"Cloudflare": -1003,
	"Cohere":     -1004,
	"DeepSeek":   -1005,
	"Google":     -1006,
	"Jina":       -1007,
	"Meta":       -1008,
	"MiniMax":    -1009,
	"Mistral":    -1010,
	"Moonshot":   -1011,
	"OpenAI":     -1012,
	"Vidu":       -1013,
	"xAI":        -1014,
	"即梦":         -1015,
	"字节跳动":       -1016,
	"快手":         -1017,
	"智谱":         -1018,
	"百度":         -1019,
	"腾讯":         -1020,
	"讯飞":         -1021,
	"阿里巴巴":       -1022,
	"零一万物":       -1023,
}

func getDisplayVendor(vendorName string, vendorMap map[int]*Vendor) int {
	for id, vendor := range vendorMap {
		if strings.EqualFold(vendor.Name, vendorName) {
			return id
		}
	}
	id := defaultVendorDisplayIDs[vendorName]
	if id == 0 {
		return 0
	}
	vendorMap[id] = &Vendor{Id: id, Name: vendorName, Status: 1, Icon: getDefaultVendorIcon(vendorName)}
	return id
}

// 获取供应商默认图标
func getDefaultVendorIcon(vendorName string) string {
	if icon, exists := defaultVendorIcons[vendorName]; exists {
		return icon
	}
	return ""
}
