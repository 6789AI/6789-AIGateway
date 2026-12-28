package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func servePromptHubsImageAsset(c *gin.Context, task *model.Task, index uint64) {
	c.Header("Cache-Control", "private, no-store")
	if !middleware.CanReadPromptHubsImage(c, task) || !task.ResultRetrievable() {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	if task.Status != model.TaskStatusSuccess {
		videoProxyError(c, http.StatusConflict, "invalid_request_error", "Task has no completed image")
		return
	}

	images, grid := task.PromptHubsImageAssets()
	var source string
	if c.Param("index") == "grid" {
		source = grid
	} else if index < uint64(len(images)) {
		source = images[index]
	}
	if source == "" {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Image not found")
		return
	}
	if !streamPromptHubsImage(c, source) {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Image unavailable")
	}
}

func servePromptHubsImageArtifact(c *gin.Context, task *model.Task, descriptor *relaychannel.TaskContentRequest) {
	// A capability grants access to exactly one original or the grid, even
	// if the plugin has since been replaced. Never fetch a substituted URL.
	key := c.Param("artifact_key")
	images, grid := task.PromptHubsImageAssets()
	var source string
	if key == "grid" {
		source = grid
	} else {
		for i, image := range images {
			if key == "image_"+strconv.Itoa(i) {
				source = image
				break
			}
		}
	}
	if source == "" || descriptor.URL != source || !descriptor.Credentialless ||
		descriptor.Method != c.Request.Method || len(descriptor.ContentPath) != 0 {
		writeTaskArtifactError(c, http.StatusNotFound, "artifact_not_found", "Task or artifact not found")
		return
	}
	if !streamPromptHubsImage(c, source) {
		writeTaskArtifactError(c, http.StatusBadGateway, "artifact_upstream_error", "Image unavailable")
	}
}

func streamPromptHubsImage(c *gin.Context, source string) bool {
	// Never use the channel transport, its API key, or the caller's headers.
	// Fetch the exact signed URL with public-only DNS pinning on every hop.
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, c.Request.Method, source, nil)
	if err != nil || isSelfTaskMediaURL(c, req.URL) || validateTaskMediaURL(source, "") != nil {
		return false
	}
	client := promptHubsDownloadClient(service.PublicMediaHTTPClient(), c, "")
	guard := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !model.ValidPromptHubsImageURL(next.URL) {
			return errTaskMediaRequestRejected
		}
		return guard(next, via)
	}
	resp, err := doTaskMediaRequest(client, req, taskMediaResponseHeaderTimeout)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || preparePromptHubsFrame(c.Request.Method, resp) != nil {
		return false
	}
	c.Header("X-Content-Type-Options", "nosniff")
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", resp.Header.Get("Content-Type"))
		if resp.ContentLength >= 0 {
			c.Header("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
		}
		c.Status(http.StatusOK)
		return true
	}
	c.DataFromReader(http.StatusOK, resp.ContentLength, resp.Header.Get("Content-Type"), resp.Body, nil)
	return true
}
