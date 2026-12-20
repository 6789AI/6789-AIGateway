package taskcommon

import (
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"golang.org/x/net/http/httpguts"
)

// IsLegacySora identifies videos submitted before the task plugin migration.
func IsLegacySora(task *model.Task) bool {
	return task != nil && task.IsLegacyVideo() && (string(task.Platform) == strconv.Itoa(constant.ChannelTypeOpenAI) ||
		string(task.Platform) == strconv.Itoa(constant.ChannelTypeSora))
}

// LegacySoraPolling keeps the original credential and URL together. A result
// URL may point at this gateway or an unrelated CDN and is never trusted here.
func LegacySoraPolling(task *model.Task, baseURL, channelKey string) (target, key string, err error) {
	id := task.GetUpstreamTaskID()
	if strings.TrimSpace(id) == "" || strings.ContainsAny(id, "\r\n\\") || slices.Contains(strings.Split(id, "/"), "..") || id == "." {
		return "", "", errors.New("invalid Sora task ID")
	}
	suffix := "/v1/videos/" + url.PathEscape(id)
	key = task.PrivateData.Key
	if cfg := task.PrivateData.PollingConfig; cfg != nil {
		if protocol := strings.TrimSpace(cfg.VideoProtocol); protocol != "" && !strings.EqualFold(protocol, dto.VideoProtocolOpenAI) {
			return "", "", errors.New("invalid Sora video protocol")
		}
		auth := http.Header(cfg.Headers).Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			return "", "", errors.New("invalid Sora polling authorization")
		}
		saved := strings.TrimPrefix(auth[0], "Bearer ")
		if key != "" && key != saved {
			return "", "", errors.New("inconsistent Sora polling authorization")
		}
		target, key = cfg.URL, saved
	} else {
		// Before snapshots, a selected multi-key line is safe to use only if
		// this channel still has that key. Never forward an orphaned key.
		if key == "" {
			key = channelKey
		} else if !slices.Contains(strings.Split(channelKey, "\n"), key) {
			return "", "", errors.New("Sora polling key is no longer configured")
		}
		target = strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1") + suffix
	}
	if key == "" || strings.ContainsAny(key, " \t") || !httpguts.ValidHeaderFieldValue(key) {
		return "", "", errors.New("invalid Sora polling key")
	}
	u, parseErr := url.Parse(target)
	if parseErr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(target, "#") || !strings.HasSuffix(u.EscapedPath(), suffix) {
		return "", "", errors.New("invalid Sora polling URL")
	}
	prefix := strings.TrimSuffix(u.Path, "/v1/videos/"+id)
	if prefix != "" && (path.Clean(prefix) != prefix || strings.ContainsAny(prefix, "%\\")) {
		return "", "", errors.New("invalid Sora polling path")
	}
	if gateway, err := url.Parse(system_setting.ServerAddress); err == nil && strings.EqualFold(gateway.Host, u.Host) &&
		strings.TrimRight(gateway.Path, "/") == prefix {
		return "", "", errors.New("Sora task cannot poll this gateway")
	}
	return target, key, nil
}
