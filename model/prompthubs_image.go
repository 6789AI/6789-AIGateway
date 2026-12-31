package model

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

// ValidPromptHubsImageURL checks a signed CDN link without fetching it or
// resolving DNS. The public media transport validates and pins IPs on dial.
func ValidPromptHubsImageURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
		u.Opaque != "" || strings.HasSuffix(u.Host, ":") || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	policy := common.SSRFProtection{DomainList: []string{"*.localhost", "*.local", "*.internal", "*.lan", "*.home"}}
	return strings.Contains(host, ".") && !strings.Contains(host, "%") && policy.ValidateNetworkTarget(host, 443) == nil
}

// PromptHubsImageAssets returns private sources only for a completed image
// task. Never drop an entry and silently renumber subsequent originals.
func (t *Task) PromptHubsImageAssets() (images []string, grid string) {
	if t.Platform != constant.TaskPlatformPromptHubsImage || t.Action != constant.TaskActionImageGenerate ||
		t.Status != TaskStatusSuccess || !t.ResultRetrievable() {
		return nil, ""
	}
	var state struct {
		Action string   `json:"action"`
		Images []string `json:"images"`
		Grid   string   `json:"grid"`
	}
	if common.Unmarshal(t.PrivateData.PluginState, &state) != nil || len(state.Images) < 1 || len(state.Images) > 4 {
		return nil, ""
	}
	if state.Action == "describe" {
		return nil, ""
	}
	sources := state.Images
	if state.Grid != "" {
		sources = append(sources, state.Grid)
	}
	for _, source := range sources {
		if len(source) > 16<<10 || strings.ContainsAny(source, " #\\") {
			return nil, ""
		}
		u, err := url.Parse(source)
		if err != nil || !ValidPromptHubsImageURL(u) {
			return nil, ""
		}
	}
	return state.Images, state.Grid
}

// PublicPromptHubsImageAssets exposes only authenticated gateway paths. A
// preview grid, when available, never counts as an additional original.
func (t *Task) PublicPromptHubsImageAssets() (images []string, grid string) {
	sources, preview := t.PromptHubsImageAssets()
	if len(sources) == 0 || t.TaskID == "" {
		return nil, ""
	}
	base := "/v1/images/generations/" + url.PathEscape(t.TaskID) + "/assets/"
	images = make([]string, len(sources))
	for i := range images {
		images[i] = base + strconv.Itoa(i)
	}
	if preview != "" {
		grid = base + "grid"
	}
	return images, grid
}

// Keep this in sync with completedDescriptions in the standalone plugin so
// unsafe output fails during settlement, before any public read.
var privateMJDescription = regexp.MustCompile(`(?i)https?:|www\.|://|//[a-z0-9]|data:image/|\b[a-z0-9-]+\.[a-z]{2,63}\b|\b(?:\d{1,3}\.){3}\d{1,3}\b|` +
	`prompt[-_ ]?hubs|mj-v8\.2|卡藏|余额|额度|balance|quota|charged_amount|api[_ -]?key|bearer\s|sk-|task[_-]|(?:token|authorization)["']?\s*[=:]|上游|upstream`)

// PublicPromptHubsImageDescriptions rechecks persisted plugin output, including
// tasks written by older plugin versions. Reject the whole batch on any leak.
func (t *Task) PublicPromptHubsImageDescriptions() []string {
	if t.Platform != constant.TaskPlatformPromptHubsImage || t.Action != constant.TaskActionImageGenerate ||
		t.Status != TaskStatusSuccess || !t.ResultRetrievable() || t.Properties.UpstreamModelName == "" ||
		!strings.HasSuffix(strings.ToLower(t.Properties.OriginModelName), "-describe") {
		return nil
	}
	var state struct {
		Action string   `json:"action"`
		Texts  []string `json:"texts"`
	}
	if common.Unmarshal(t.PrivateData.PluginState, &state) != nil || state.Action != "describe" || len(state.Texts) < 1 || len(state.Texts) > 4 {
		return nil
	}
	for _, text := range state.Texts {
		if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 8000 || privateMJDescription.MatchString(text) ||
			strings.Contains(strings.ToLower(text), strings.ToLower(t.Properties.UpstreamModelName)) ||
			(t.PrivateData.Key != "" && strings.Contains(text, t.PrivateData.Key)) ||
			(t.PrivateData.UpstreamTaskID != "" && strings.Contains(text, t.PrivateData.UpstreamTaskID)) {
			return nil
		}
	}
	return state.Texts
}
