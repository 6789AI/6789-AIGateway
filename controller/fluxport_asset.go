package controller

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func validFluxPortPathSegment(segment string) bool {
	// url.Parse has decoded the path once. A remaining percent sign could
	// introduce a second encoded separator or traversal on the upstream.
	return segment != "" && segment != "." && segment != ".." && !strings.ContainsAny(segment, "/\\%")
}

// FluxPort asset URLs require the original channel credential. Restrict its
// destination to a single file under the snapshotted task's assets directory.
func fluxPortAssetURL(pollURL, taskID, assetURL string) (string, bool) {
	poll, err := url.Parse(pollURL)
	if err != nil || (poll.Scheme != "https" && poll.Scheme != "http") || poll.Hostname() == "" || poll.User != nil {
		return "", false
	}
	taskPath := "/v1/images/tasks/" + taskID
	if !validFluxPortPathSegment(taskID) || !strings.HasSuffix(poll.Path, taskPath) {
		return "", false
	}
	asset, err := url.Parse(assetURL)
	if err != nil || asset.User != nil || asset.Opaque != "" || asset.Fragment != "" {
		return "", false
	}
	if asset.Scheme != "" || asset.Host != "" {
		if asset.Scheme != poll.Scheme || !strings.EqualFold(asset.Host, poll.Host) {
			return "", false
		}
	}
	// A reverse proxy may add a base path before /v1 on the channel URL.
	name, ok := strings.CutPrefix(asset.Path, poll.Path+"/assets/")
	if !ok {
		name, ok = strings.CutPrefix(asset.Path, taskPath+"/assets/")
	}
	if !ok || !validFluxPortPathSegment(name) {
		return "", false
	}
	poll.Path += "/assets/" + name
	poll.RawPath = ""
	poll.RawQuery = asset.RawQuery
	return poll.String(), true
}

func FluxPortAsset(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		videoProxyError(c, http.StatusUnauthorized, "authentication_error", "Authentication required")
		return
	}
	index, indexErr := strconv.ParseUint(c.Param("index"), 10, 64)
	if indexErr != nil && c.Param("index") != "grid" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Invalid asset index")
		return
	}
	task, exists, err := model.GetByTaskId(userID, c.Param("task_id"))
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to query task")
		return
	}
	if exists && task.Platform == constant.TaskPlatformPromptHubsImage {
		servePromptHubsImageAsset(c, task, index)
		return
	}
	if !exists || task.Platform != constant.TaskPlatformFluxPort || task.Action != constant.TaskActionImageGenerate {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	if indexErr != nil {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Invalid asset index")
		return
	}
	if task.Status != model.TaskStatusSuccess {
		videoProxyError(c, http.StatusConflict, "invalid_request_error", "Task has no completed image")
		return
	}
	var result struct {
		Assets []fluxport.Asset `json:"assets"`
	}
	if err := common.Unmarshal(task.Data, &result); err != nil || index >= uint64(len(result.Assets)) {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Image not found")
		return
	}
	asset := result.Assets[index]
	assetURL := strings.TrimSpace(asset.DownloadURL)
	if assetURL == "" {
		assetURL = strings.TrimSpace(asset.URL)
	}
	config := task.PrivateData.PollingConfig
	if config == nil || http.Header(config.Headers).Get("Authorization") == "" {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Missing task credentials")
		return
	}
	target, ok := fluxPortAssetURL(config.URL, task.PrivateData.UpstreamTaskID, assetURL)
	if !ok {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Invalid upstream image URL")
		return
	}
	channel, err := model.CacheGetChannel(task.ChannelId)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to retrieve channel")
		return
	}
	settings := channel.GetSetting()
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to create proxy client")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Invalid upstream image URL")
		return
	}
	req.Header.Set("Authorization", http.Header(config.Headers).Get("Authorization"))
	downloadClient := *client
	downloadClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := downloadClient.Do(req)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Failed to fetch image")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Failed to fetch image")
		return
	}

	// Downloads may use application/octet-stream. Inspect the bytes and serve
	// only raster images, without forwarding upstream cookies or other headers.
	body := bufio.NewReader(resp.Body)
	head, err := body.Peek(512)
	if err != nil && err != io.EOF {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Failed to read image")
		return
	}
	contentType := http.DetectContentType(head)
	switch contentType {
	case "image/png", "image/jpeg", "image/webp":
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.DataFromReader(http.StatusOK, resp.ContentLength, contentType, body, nil)
	default:
		videoProxyError(c, http.StatusBadGateway, "server_error", "Invalid upstream image")
	}
}
