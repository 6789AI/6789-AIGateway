package model

import (
	"net/url"
	"strconv"
	"strings"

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
		Images []string `json:"images"`
		Grid   string   `json:"grid"`
	}
	if common.Unmarshal(t.PrivateData.PluginState, &state) != nil || len(state.Images) < 1 || len(state.Images) > 4 {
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
