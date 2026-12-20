package system_setting

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	GlobalBannerOptionPrefix    = "global_banner."
	MarketingBannerOptionPrefix = "marketing_banner."
	bannerEffectGlyphEmber      = "glyph-ember"
	bannerEmojiThemeFunny       = "funny"
	defaultBannerEmojiDensity   = 5
	maxMarketingBannerRunes     = 300
	maxMarketingBannerIconRunes = 100
	maxBannerButtonTextRunes    = 50
	maxMarketingBannerLinkRunes = 2048
	maxMarketingBannerTimestamp = 253402300799
)

var hexColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type BannerSettings struct {
	Enabled              bool   `json:"enabled"`
	Content              string `json:"content"`
	BackgroundColor      string `json:"background_color"`
	EffectEnabled        bool   `json:"effect_enabled"`
	EffectPreset         string `json:"effect_preset"`
	EffectColor          string `json:"effect_color"`
	EffectHighlightColor string `json:"effect_highlight_color"`
	EffectEmojiTheme     string `json:"effect_emoji_theme"`
	EffectEmojiDensity   int    `json:"effect_emoji_density"`
	TextColor            string `json:"text_color"`
	Icon                 string `json:"icon"`
	CountdownEnabled     bool   `json:"countdown_enabled"`
	CountdownEndAt       int64  `json:"countdown_end_at"`
	LinkURL              string `json:"link_url"`
	ButtonText           string `json:"button_text"`
	ButtonColor          string `json:"button_color"`
}

var defaultGlobalBannerSettings = BannerSettings{
	Enabled:              false,
	Content:              "",
	BackgroundColor:      "#0EA5E9",
	EffectEnabled:        false,
	EffectPreset:         bannerEffectGlyphEmber,
	EffectColor:          "",
	EffectHighlightColor: "",
	EffectEmojiTheme:     bannerEmojiThemeFunny,
	EffectEmojiDensity:   defaultBannerEmojiDensity,
	TextColor:            "#082F49",
	Icon:                 "gift",
	CountdownEnabled:     false,
	CountdownEndAt:       0,
	LinkURL:              "/pricing",
	ButtonText:           "",
	ButtonColor:          "#FFFFFF",
}

var defaultMarketingBannerSettings = BannerSettings{
	Enabled:              false,
	Content:              "",
	BackgroundColor:      "#A3E635",
	EffectEnabled:        false,
	EffectPreset:         bannerEffectGlyphEmber,
	EffectColor:          "",
	EffectHighlightColor: "",
	EffectEmojiTheme:     bannerEmojiThemeFunny,
	EffectEmojiDensity:   defaultBannerEmojiDensity,
	TextColor:            "#1A2E05",
	Icon:                 "megaphone",
	CountdownEnabled:     false,
	CountdownEndAt:       0,
	LinkURL:              "",
	ButtonText:           "",
	ButtonColor:          "#FFFFFF",
}

func init() {
	config.GlobalConfig.Register("global_banner", &defaultGlobalBannerSettings)
	config.GlobalConfig.Register("marketing_banner", &defaultMarketingBannerSettings)
}

func GetGlobalBannerSettings() BannerSettings {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return defaultGlobalBannerSettings
}

func GetMarketingBannerSettings() BannerSettings {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return defaultMarketingBannerSettings
}

func ValidateBannerOption(key string, value string) error {
	field, validPrefix := strings.CutPrefix(key, GlobalBannerOptionPrefix)
	if !validPrefix {
		field, validPrefix = strings.CutPrefix(key, MarketingBannerOptionPrefix)
	}
	if !validPrefix {
		return errors.New("unknown banner option")
	}

	switch field {
	case "enabled", "effect_enabled", "countdown_enabled":
		if value != "true" && value != "false" {
			return errors.New(field + " must be true or false")
		}
	case "effect_preset":
		switch value {
		case bannerEffectGlyphEmber, "aurora", "meteors", "rising-lines", "emoji-pop":
			return nil
		}
		return errors.New("unsupported banner effect preset")
	case "effect_emoji_theme":
		switch value {
		case bannerEmojiThemeFunny, "pets", "robots", "fruit", "snacks", "space", "mixed":
			return nil
		}
		return errors.New("unsupported banner emoji theme")
	case "effect_emoji_density":
		density, err := strconv.Atoi(value)
		if err != nil || density < 1 || density > 10 {
			return errors.New("effect_emoji_density must be an integer between 1 and 10")
		}
	case "effect_color", "effect_highlight_color":
		if value != "" && !hexColorPattern.MatchString(value) {
			return errors.New("effect color must be empty or a 6-digit hex value")
		}
	case "content":
		if utf8.RuneCountInString(strings.TrimSpace(value)) > maxMarketingBannerRunes {
			return errors.New("content must not exceed 300 characters")
		}
	case "button_text":
		if utf8.RuneCountInString(strings.TrimSpace(value)) > maxBannerButtonTextRunes {
			return errors.New("button_text must not exceed 50 characters")
		}
	case "background_color", "text_color", "button_color":
		if !hexColorPattern.MatchString(value) {
			return errors.New("color must be a 6-digit hex value")
		}
	case "icon":
		if utf8.RuneCountInString(strings.TrimSpace(value)) > maxMarketingBannerIconRunes {
			return errors.New("icon must not exceed 100 characters")
		}
	case "countdown_end_at":
		timestamp, err := strconv.ParseInt(value, 10, 64)
		if err != nil || timestamp < 0 || timestamp > maxMarketingBannerTimestamp {
			return errors.New("countdown_end_at must be a valid Unix timestamp")
		}
	case "link_url":
		trimmed := strings.TrimSpace(value)
		if utf8.RuneCountInString(trimmed) > maxMarketingBannerLinkRunes {
			return errors.New("link_url must not exceed 2048 characters")
		}
		if trimmed == "" {
			return nil
		}
		if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
			return nil
		}
		parsed, err := url.ParseRequestURI(trimmed)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return errors.New("link_url must be an HTTP(S) URL or a site path starting with /")
		}
	}
	return nil
}

func ValidateMarketingBannerOption(key string, value string) error {
	return ValidateBannerOption(key, value)
}
