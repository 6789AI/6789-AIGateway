package controller

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

// Tripo3DUpload stages one file without creating a billable generation task.
func Tripo3DUpload(c *gin.Context) {
	// Distribution already parsed the bounded form to select a channel.
	form := c.Request.MultipartForm
	if form == nil || len(form.File) != 1 || len(form.File["file"]) != 1 {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Expected one multipart file named file")
		return
	}
	for name, values := range form.Value {
		if name != "model" || len(values) != 1 {
			videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Only one optional model field is supported")
			return
		}
	}
	file := form.File["file"][0]
	if file.Size == 0 {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "The uploaded file is empty")
		return
	}
	if file.Size > 50<<20 {
		videoProxyError(c, http.StatusRequestEntityTooLarge, "invalid_request_error", "The uploaded file exceeds 50 MiB")
		return
	}

	info := &relaycommon.RelayInfo{OriginModelName: common.GetContextKeyString(c, constant.ContextKeyOriginalModel)}
	info.InitChannelMeta(c)
	if !info.ChannelOtherSettings.AsyncImageEnabled || model.AsyncImageProvider(info.ChannelOtherSettings) != dto.AsyncImageProviderFluxPort || info.ApiKey == "" {
		videoProxyError(c, http.StatusServiceUnavailable, "server_error", "No eligible FluxPort upload channel")
		return
	}
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Invalid Tripo3D model mapping")
		return
	}
	upstreamModel := constant.Tripo3DModel(constant.Tripo3DUploadPath, info.UpstreamModelName)
	if upstreamModel != constant.Tripo3DV31 && upstreamModel != constant.Tripo3DV30 {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "Unsupported Tripo3D upload model")
		return
	}
	base, err := fluxport.Tripo3DBaseURL(info.ChannelBaseUrl)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Invalid Tripo3D channel URL")
		return
	}
	src, err := file.Open()
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to read uploaded file")
		return
	}
	defer src.Close()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	req, err := newTripo3DUploadRequest(ctx, base, upstreamModel, file, src)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to prepare upload")
		return
	}
	req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	resp, err := fluxport.DoTripoRequest(req, info.ChannelSetting)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "server_error", "Failed to upload file to FluxPort")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		videoProxyError(c, status, "upstream_error", "FluxPort rejected the upload")
		return
	}

	var result struct {
		URL string `json:"url"`
	}
	if err := common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &result); err != nil || !fluxport.ValidTripoURL(result.URL) {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Invalid FluxPort upload URL")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, result)
}

// Buffer only the multipart framing so large files stream from the original
// form's temporary file with a known Content-Length.
func newTripo3DUploadRequest(ctx context.Context, base, modelName string, file *multipart.FileHeader, src io.Reader) (*http.Request, error) {
	var framing bytes.Buffer
	writer := multipart.NewWriter(&framing)
	if err := writer.WriteField("model", strings.TrimPrefix(modelName, "tripo3d-")); err != nil {
		return nil, err
	}
	contentType := file.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Type", contentType)
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": file.Filename}))
	if _, err := writer.CreatePart(header); err != nil {
		return nil, err
	}
	start := framing.Len()
	if err := writer.Close(); err != nil {
		return nil, err
	}
	body := io.MultiReader(bytes.NewReader(framing.Bytes()[:start]), src, bytes.NewReader(framing.Bytes()[start:]))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+constant.Tripo3DUploadPath, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(framing.Len()) + file.Size
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req, nil
}
