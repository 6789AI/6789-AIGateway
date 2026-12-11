package model_setting

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	GeminiNanoBananaModel      = "gemini-2.5-flash-image"
	GeminiNanoBananaProModel   = "gemini-3-pro-image"
	GeminiNanoBanana2Model     = "gemini-3.1-flash-image"
	GeminiNanoBanana2LiteModel = "gemini-3.1-flash-lite-image"
	GeminiNanoBanana21Model    = "gemini-nano-banana-2.1"
	GeminiNanoBanana3Model     = "gemini-nano-banana-3"
	defaultGeminiSafetySetting = "OFF"
)

var validGeminiSafetySettings = map[string]struct{}{
	"OFF":                              {},
	"BLOCK_NONE":                       {},
	"BLOCK_ONLY_HIGH":                  {},
	"BLOCK_MEDIUM_AND_ABOVE":           {},
	"BLOCK_LOW_AND_ABOVE":              {},
	"HARM_BLOCK_THRESHOLD_UNSPECIFIED": {},
}

// GeminiSettings defines Gemini model configuration. 注意bool要以enabled结尾才可以生效编辑
type GeminiSettings struct {
	SafetySettings                        map[string]string `json:"safety_settings"`
	VersionSettings                       map[string]string `json:"version_settings"`
	SupportedImagineModels                []string          `json:"supported_imagine_models"`
	ThinkingAdapterEnabled                bool              `json:"thinking_adapter_enabled"`
	ThinkingAdapterBudgetTokensPercentage float64           `json:"thinking_adapter_budget_tokens_percentage"`
	FunctionCallThoughtSignatureEnabled   bool              `json:"function_call_thought_signature_enabled"`
	RemoveFunctionResponseIdEnabled       bool              `json:"remove_function_response_id_enabled"`
}

// 默认配置
var defaultGeminiSettings = GeminiSettings{
	SafetySettings: map[string]string{
		"default": defaultGeminiSafetySetting,
	},
	VersionSettings: map[string]string{
		"default":        "v1beta",
		"gemini-1.0-pro": "v1",
	},
	SupportedImagineModels: []string{
		"gemini-2.0-flash-exp-image-generation",
		"gemini-2.0-flash-exp",
		"gemini-3-pro-image-preview",
		GeminiNanoBananaProModel,
		GeminiNanoBananaModel,
		GeminiNanoBanana2Model,
		"gemini-3.1-flash-image-preview",
		"nano-banana-pro-preview",
		GeminiNanoBanana2LiteModel,
		GeminiNanoBanana21Model,
		GeminiNanoBanana3Model,
	},
	ThinkingAdapterEnabled:                false,
	ThinkingAdapterBudgetTokensPercentage: 0.6,
	FunctionCallThoughtSignatureEnabled:   true,
	RemoveFunctionResponseIdEnabled:       true,
}

// 全局实例
var geminiSettings = defaultGeminiSettings

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("gemini", &geminiSettings)
}

// GetGeminiSettings 获取Gemini配置
func GetGeminiSettings() *GeminiSettings {
	return &geminiSettings
}

// GetGeminiSafetySetting 获取安全设置
func GetGeminiSafetySetting(key string) string {
	settings := geminiSettings.SafetySettings
	if value := settings[key]; value != "" {
		return value
	}
	if value := settings["default"]; value != "" {
		return value
	}
	return defaultGeminiSafetySetting
}

// ValidateGeminiSafetySettings validates the JSON persisted by the option API.
// Empty values remain valid because read-time fallback returns the default.
func ValidateGeminiSafetySettings(value string) error {
	var settings map[string]string
	if err := common.UnmarshalJsonStr(value, &settings); err != nil {
		return fmt.Errorf("Gemini safety settings must be a JSON string map: %w", err)
	}
	if settings == nil {
		return fmt.Errorf("Gemini safety settings must be a JSON string map")
	}
	for category, threshold := range settings {
		if threshold == "" {
			continue
		}
		if _, ok := validGeminiSafetySettings[threshold]; !ok {
			return fmt.Errorf("invalid Gemini safety threshold %q for %q", threshold, category)
		}
	}
	return nil
}

// GetGeminiVersionSetting 获取版本设置
func GetGeminiVersionSetting(key string) string {
	if value, ok := geminiSettings.VersionSettings[key]; ok {
		return value
	}
	switch key {
	case GeminiNanoBanana2LiteModel, GeminiNanoBanana21Model, GeminiNanoBanana3Model:
		return "v1beta"
	}
	return geminiSettings.VersionSettings["default"]
}

// IsStandardGeminiImageModel reports whether the gateway has a model-specific
// OpenAI Images adapter for this Gemini model.
func IsStandardGeminiImageModel(model string) bool {
	switch strings.TrimSpace(model) {
	case GeminiNanoBananaModel, GeminiNanoBananaProModel, GeminiNanoBanana2Model,
		GeminiNanoBanana2LiteModel, GeminiNanoBanana21Model, GeminiNanoBanana3Model:
		return true
	}
	return false
}

func IsGeminiModelSupportImagine(model string) bool {
	// Older installations may have a saved list that predates these models.
	if IsStandardGeminiImageModel(model) {
		return true
	}
	for _, v := range geminiSettings.SupportedImagineModels {
		if v == model {
			return true
		}
	}
	return false
}
