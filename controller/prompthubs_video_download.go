package controller

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Only the initial video request may use the channel's private transport.
// Signed image requests and every redirect use the public-only media client.
type promptHubsDownloadTransport struct {
	initial http.RoundTripper
}

func (t promptHubsDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response != nil {
		return service.PublicMediaHTTPClient().Transport.RoundTrip(req)
	}
	return t.initial.RoundTrip(req)
}

func promptHubsDownloadClient(base *http.Client, c *gin.Context, requestedRange string) *http.Client {
	client := taskMediaRedirectClient(base, "", c, nil, true, nil)
	guard := client.CheckRedirect
	client.Jar = nil
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = promptHubsDownloadTransport{initial: transport}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL == nil || req.URL.Scheme != "https" || len(req.URL.String()) > 64<<10 {
			return errTaskMediaRequestRejected
		}
		if err := guard(req, via); err != nil {
			return err
		}
		// Clear credentials, channel overrides and the signed Referer even on
		// same-origin redirects. Video seeking only needs the byte range.
		req.Header = make(http.Header)
		req.Body, req.GetBody, req.ContentLength = http.NoBody, nil, 0
		if requestedRange != "" {
			req.Header.Set("Range", requestedRange)
		}
		return nil
	}
	return client
}

// A CDN can return an error page with status 200. Check both the declared
// format and file signature before streaming, never forwarding opaque headers.
func preparePromptHubsFrame(method string, resp *http.Response) error {
	invalid := &taskMediaProxyError{
		status: http.StatusBadGateway, code: "artifact_upstream_error", message: "Invalid image content",
	}
	if resp.StatusCode == http.StatusPartialContent {
		return invalid
	}
	if resp.StatusCode != http.StatusOK {
		return prepareProtectedVideoDownload(method, "", resp)
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil && resp.Header.Get("Content-Type") != "" {
		return invalid
	}
	if method != http.MethodHead {
		// WebP detection needs the VP chunk prefix after RIFF and WEBP.
		var prefix [14]byte
		if _, err := io.ReadFull(resp.Body, prefix[:]); err != nil {
			return invalid
		}
		detected := http.DetectContentType(prefix[:])
		if media != "" && media != "application/octet-stream" && media != detected {
			return invalid
		}
		media = detected
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix[:]), resp.Body))
	}
	if media != "image/png" && media != "image/jpeg" && media != "image/webp" {
		return invalid
	}
	resp.Header = make(http.Header)
	resp.Header.Set("Content-Type", media)
	if resp.ContentLength >= 0 {
		resp.Header.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	return nil
}
