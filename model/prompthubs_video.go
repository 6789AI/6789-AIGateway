package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// TaskChannelFingerprint binds the upstream account and endpoint to one
// submission without storing raw credentials in the idempotency table.
func TaskChannelFingerprint(scope, baseURL, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope+"\x00"+baseURL+"\x00"+key)))
}

// Validate before charging and again before reusing a stored connection.
// The plugin appends /v1/videos and a task ID to the configured base path.
func ValidPromptHubsVideoConnection(meta *relaycommon.ChannelMeta) bool {
	if meta == nil || meta.ChannelType != constant.ChannelTypeTaskPlugin ||
		strings.TrimSpace(meta.ApiKey) == "" || strings.ContainsAny(meta.ApiKey, "\r\n") ||
		meta.ChannelSetting.ValidateHTTPTransport() != nil {
		return false
	}
	u, err := url.Parse(meta.ChannelBaseUrl)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && !strings.Contains(meta.ChannelBaseUrl, "#")
}

// Only persist operator-configured transport options and header templates.
// Never save resolved client headers, request plugin output or the prompt.
func PromptHubsVideoPollingConfig(meta *relaycommon.ChannelMeta) *TaskPollingConfig {
	return &TaskPollingConfig{
		URL:            meta.ChannelBaseUrl,
		HeaderOverride: meta.HeadersOverride,
		Transport: &dto.ChannelSettings{
			Proxy:                 meta.ChannelSetting.Proxy,
			HTTPProtocol:          meta.ChannelSetting.HTTPProtocol,
			HTTP2ConnectionShards: meta.ChannelSetting.HTTP2ConnectionShards,
			TLSInsecureSkipVerify: meta.ChannelSetting.TLSInsecureSkipVerify,
		},
	}
}

// PromptHubsVideoConnection couples the selected account to its original
// endpoint for both polling and authenticated downloads, even within a batch
// of tasks submitted before and after a channel edit.
func (t *Task) PromptHubsVideoConnection() (*relaycommon.ChannelMeta, error) {
	unavailable := errors.New("original video connection unavailable")
	if t.VideoPlatform() != constant.TaskPlatformPromptHubsVideo {
		return nil, unavailable
	}
	meta := &relaycommon.ChannelMeta{ChannelId: t.ChannelId, ChannelType: constant.ChannelTypeTaskPlugin}
	if cfg := t.PrivateData.PollingConfig; cfg != nil {
		if cfg.Transport == nil || t.HasUnsupportedVideoProtocol() {
			return nil, unavailable
		}
		meta.ChannelBaseUrl = cfg.URL
		meta.ApiKey = t.PrivateData.Key
		meta.ChannelSetting = *cfg.Transport
		meta.HeadersOverride = cfg.HeaderOverride
	} else {
		// Older submissions only retained a fingerprint. A new account's
		// 404 cannot tell us whether the original order failed.
		origin, err := CompletedTaskSubmission(t.UserId, t.TaskID)
		if err != nil || origin.ChannelID != t.ChannelId || origin.TokenID != t.PrivateData.TokenId {
			return nil, unavailable
		}
		ch, err := CacheGetChannel(t.ChannelId)
		if err != nil || ch.Type != constant.ChannelTypeTaskPlugin || ch.GetSetting().TaskPluginKey != constant.TaskPlatformPromptHubsVideo {
			return nil, unavailable
		}
		key, err := ch.GetKeyByIndex(origin.ChannelKeyIndex)
		if err != nil || (t.PrivateData.Key != "" && t.PrivateData.Key != key) ||
			origin.ChannelFingerprint != TaskChannelFingerprint(origin.ScopeHash, ch.GetBaseURL(), key) {
			return nil, unavailable
		}
		meta.ChannelBaseUrl = ch.GetBaseURL()
		meta.ApiKey = key
		meta.ChannelSetting = ch.GetSetting()
		meta.HeadersOverride = ch.GetHeaderOverride()
	}
	if !ValidPromptHubsVideoConnection(meta) {
		return nil, unavailable
	}
	return meta, nil
}
