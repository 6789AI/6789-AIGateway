package system_setting

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
)

var sidebarLinkKey = regexp.MustCompile(`^custom-[a-zA-Z0-9-]{1,64}$`)

var sidebarModuleLabelKeys = map[string][]string{
	"chat":     {"title", "playground", "chat"},
	"console":  {"title", "overview", "detail", "token", "log", "audit", "troubleshooting", "midjourney", "task"},
	"personal": {"title", "topup", "redemptionTopup", "personal", "security"},
	"admin":    {"title", "channel", "models", "redemption", "user", "setting", "subscription", "systemInfo"},
}

// ValidateSidebarModules leaves legacy sections and visibility switches intact.
func ValidateSidebarModules(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var modules map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(value, &modules); err != nil || modules == nil {
		return errors.New("侧边栏模块配置格式无效")
	}
	if raw, exists := modules["moduleLabels"]; exists {
		if err := validateSidebarModuleLabels(raw); err != nil {
			return err
		}
	}
	if raw, exists := modules["customLinks"]; exists {
		return validateSidebarLinks(raw)
	}
	return nil
}

func validateSidebarModuleLabels(raw json.RawMessage) error {
	var labels map[string]map[string]*string
	if err := common.Unmarshal(raw, &labels); err != nil || labels == nil {
		return errors.New("侧边栏模块名称格式无效")
	}
	for section, names := range labels {
		keys, ok := sidebarModuleLabelKeys[section]
		if !ok || names == nil {
			return errors.New("侧边栏模块名称分组无效")
		}
		for key, name := range names {
			if !slices.Contains(keys, key) {
				return errors.New("侧边栏模块标识无效")
			}
			// An empty override restores the localized default.
			if name == nil || utf16Length(strings.TrimSpace(*name)) > 40 {
				return errors.New("侧边栏模块名称必须是最多 40 个字符的字符串")
			}
		}
	}
	return nil
}

func validateSidebarLinks(raw json.RawMessage) error {
	var sections map[string][]map[string]any
	if err := common.Unmarshal(raw, &sections); err != nil || sections == nil {
		return errors.New("自定义侧边栏链接格式无效")
	}
	for section, links := range sections {
		if _, ok := sidebarModuleLabelKeys[section]; !ok {
			return errors.New("自定义链接的侧边栏分组无效")
		}
		if links == nil || len(links) > 20 {
			return errors.New("每个侧边栏分组的自定义链接必须是最多 20 项的列表")
		}
		seen := make(map[string]bool, len(links))
		for _, link := range links {
			key, _ := link["key"].(string)
			if !sidebarLinkKey.MatchString(key) || seen[key] {
				return errors.New("侧边栏链接标识无效或重复")
			}
			seen[key] = true
			label, _ := link["label"].(string)
			label = strings.TrimSpace(label)
			if label == "" || utf16Length(label) > 40 {
				return errors.New("侧边栏按钮文字不能为空，且最多 40 个字符")
			}
			href, _ := link["href"].(string)
			if !validSidebarHref(strings.TrimSpace(href)) {
				return errors.New("侧边栏链接必须是有效的 HTTP(S) 网址或以 / 开头的站内路径")
			}
			if enabled, exists := link["enabled"]; exists {
				if _, ok := enabled.(bool); !ok {
					return errors.New("侧边栏链接的可见性必须为布尔值")
				}
			}
		}
	}
	return nil
}

func validSidebarHref(href string) bool {
	if href == "" || utf16Length(href) > 2048 {
		return false
	}
	for _, char := range href {
		if char == '\\' || char == '\ufeff' || unicode.IsSpace(char) || unicode.IsControl(char) {
			return false
		}
	}
	if strings.HasPrefix(href, "/") {
		return !strings.HasPrefix(href, "//")
	}
	parsed, err := url.Parse(href)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if port := parsed.Port(); port != "" {
		_, err = strconv.ParseUint(port, 10, 16)
		return err == nil
	}
	return true
}

// Match JavaScript string.length for non-BMP characters such as emoji.
func utf16Length(value string) int {
	length := 0
	for _, char := range value {
		length += utf16.RuneLen(char)
	}
	return length
}
