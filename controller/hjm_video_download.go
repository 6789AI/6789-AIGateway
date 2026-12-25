package controller

import (
	"bytes"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var hjmContentRange = regexp.MustCompile(`^bytes ([0-9]{1,19})-([0-9]{1,19})/([0-9]{1,19}|\*)$`)
var hjmUnsatisfiedRange = regexp.MustCompile(`^bytes \*/[0-9]{1,19}$`)

// Both /videos and /tasks artifact downloads reach this boundary. In
// particular, a successful HTTP status can still carry a provider error page.
// Replace the upstream headers rather than trusting filenames or opaque ETags.
func prepareHJMVideoDownload(method, requestedRange string, resp *http.Response) error {
	raw := resp.Header
	resp.Header = make(http.Header)
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		value := strings.TrimSpace(raw.Get("Retry-After"))
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			resp.Header.Set("Retry-After", strconv.FormatUint(seconds, 10))
		} else if date, err := http.ParseTime(value); err == nil {
			resp.Header.Set("Retry-After", date.UTC().Format(http.TimeFormat))
		}
		return nil
	case http.StatusRequestedRangeNotSatisfiable:
		if value := raw.Get("Content-Range"); hjmUnsatisfiedRange.MatchString(value) {
			resp.Header.Set("Content-Range", value)
		}
		return nil
	case http.StatusOK, http.StatusPartialContent:
	default:
		return nil
	}

	invalid := &taskMediaProxyError{
		status: http.StatusBadGateway, code: "artifact_upstream_error",
		message: "Invalid video content",
	}
	contentType := raw.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil || (media != "video/mp4" && media != "video/webm" && media != "application/octet-stream") {
		return invalid
	}
	var start int64
	if resp.StatusCode == http.StatusPartialContent {
		value := raw.Get("Content-Range")
		parts := hjmContentRange.FindStringSubmatch(value)
		if parts == nil {
			return invalid
		}
		start, err = strconv.ParseInt(parts[1], 10, 64)
		end, endErr := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || endErr != nil || start > end || !matchesHJMVideoRange(requestedRange, start, end, parts[3]) {
			return invalid
		}
		if resp.ContentLength >= 0 && end-start != resp.ContentLength-1 {
			return invalid
		}
		if method != http.MethodHead {
			resp.Body = io.NopCloser(io.LimitReader(resp.Body, end-start+1))
		}
		resp.Header.Set("Content-Range", value)
	}

	// Check only the leading container bytes, then stream without buffering
	// the file. A seek or a short range need not contain a full file header.
	if method != http.MethodHead && start == 0 {
		var prefix [8]byte
		n, err := io.ReadFull(resp.Body, prefix[:])
		if err != nil && (resp.StatusCode != http.StatusPartialContent || err != io.ErrUnexpectedEOF) {
			return invalid
		}
		switch {
		case n == 8 && prefix[0] == 0 && string(prefix[4:]) == "ftyp":
			media = "video/mp4"
		case n >= 4 && string(prefix[:4]) == "\x1a\x45\xdf\xa3":
			media = "video/webm"
		case n < 8 && (prefix[0] == 0 || prefix[0] == 0x1a):
			// Initial byte-range probe from a player.
		default:
			return invalid
		}
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix[:n]), resp.Body))
	}
	resp.Header.Set("Content-Type", media)
	if resp.ContentLength >= 0 {
		resp.Header.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	if strings.EqualFold(raw.Get("Accept-Ranges"), "bytes") {
		resp.Header.Set("Accept-Ranges", "bytes")
	}
	if date, err := http.ParseTime(raw.Get("Last-Modified")); err == nil {
		resp.Header.Set("Last-Modified", date.UTC().Format(http.TimeFormat))
	}
	return nil
}

// A partial response can omit the video header only for a matching seek.
func matchesHJMVideoRange(request string, start, end int64, size string) bool {
	unit, span, ok := strings.Cut(request, "=")
	if !ok || !strings.EqualFold(unit, "bytes") || end-start == math.MaxInt64 {
		return false
	}
	left, right, ok := strings.Cut(span, "-")
	if !ok {
		return false
	}
	total, err := strconv.ParseInt(size, 10, 64)
	if size != "*" && (err != nil || total <= end) {
		return false
	}
	if left == "" {
		suffix, err := strconv.ParseInt(right, 10, 64)
		return err == nil && suffix > 0 && end == total-1 && start == max(0, total-suffix)
	}
	first, err := strconv.ParseInt(left, 10, 64)
	if err != nil || first != start {
		return false
	}
	if right == "" {
		return true
	}
	last, err := strconv.ParseInt(right, 10, 64)
	return err == nil && end <= last
}
