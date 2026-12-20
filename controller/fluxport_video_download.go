package controller

import (
	"cmp"
	"mime"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func fluxPortVideoDownloadClient(client *http.Client) *http.Client {
	// The shared client's redirect policy enforces SSRF checks and the redirect limit.
	// net/http alone may forward credentials to subdomains or a different port.
	download := *client
	download.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		origin := via[0].URL
		if client.CheckRedirect == nil || req.URL.User != nil || (origin.Scheme == "https" && req.URL.Scheme != "https") {
			return http.ErrUseLastResponse
		}
		if req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
			req.Header.Del("Authorization")
		}
		req.Header.Del("Referer")
		return client.CheckRedirect(req, via)
	}
	return &download
}

// A file can expire or become unavailable after the last successful poll.
func prepareFluxPortVideoDownload(c *gin.Context, resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusAccepted, http.StatusConflict, http.StatusTooManyRequests:
		c.Header("Retry-After", cmp.Or(resp.Header.Get("Retry-After"), "5"))
		if resp.StatusCode == http.StatusTooManyRequests {
			videoProxyError(c, http.StatusTooManyRequests, "rate_limit_error", "Video download rate limit exceeded")
		} else {
			videoProxyError(c, http.StatusConflict, "video_not_ready", "Video is not ready, retry the same task")
		}
		return false
	case http.StatusGone:
		videoProxyError(c, http.StatusGone, "video_expired", "Video has expired")
		return false
	case http.StatusRequestedRangeNotSatisfiable:
		c.Header("Content-Range", resp.Header.Get("Content-Range"))
		c.Status(resp.StatusCode)
		return false
	case http.StatusOK, http.StatusPartialContent:
		// Only expose media headers from the CDN on this public capability URL.
		contentType := resp.Header.Get("Content-Type")
		if contentType == "" && c.Request.Method == http.MethodHead {
			contentType = "application/octet-stream"
		}
		mediaType, params, err := mime.ParseMediaType(contentType)
		multiRange := resp.StatusCode == http.StatusPartialContent && mediaType == "multipart/byteranges" && params["boundary"] != ""
		if err != nil || (!strings.HasPrefix(mediaType, "video/") && mediaType != "application/octet-stream" && !multiRange) {
			videoProxyError(c, http.StatusBadGateway, "server_error", "Invalid upstream video content")
			return false
		}
		c.Header("Content-Type", contentType)
		c.Header("X-Content-Type-Options", "nosniff")
		for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
			if value := resp.Header.Get(name); value != "" {
				c.Header(name, value)
			}
		}
	}
	return true
}
