package gemini

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandardGeminiImageModelsReturnImagesForGenerationAndEditing(t *testing.T) {
	const body = `{"candidates":[{"content":{"parts":[
		{"thought":true,"inlineData":{"mimeType":"image/png","data":"dGhvdWdodA=="}},
		{"inlineData":{"mimeType":"image/png","data":"ZmluYWw="}},
		{"fileData":{"mimeType":"image/png","fileUri":"gs://example/final.png"}}
	]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`
	models := []string{
		"gemini-2.5-flash-image",
		"gemini-3-pro-image",
		"gemini-3.1-flash-image",
		"gemini-3.1-flash-lite-image",
		"gemini-nano-banana-2.1",
		model_setting.GeminiNanoBanana3Model,
	}
	modes := []struct {
		name string
		mode int
	}{
		{"generate", relayconstant.RelayModeImagesGenerations},
		{"edit", relayconstant.RelayModeImagesEdits},
	}
	for _, model := range models {
		for _, mode := range modes {
			t.Run(model+"/"+mode.name, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				info := geminiImageTestInfo(model)
				info.RelayMode = mode.mode
				response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}

				_, apiErr := (&Adaptor{}).DoResponse(c, response, info)
				require.Nil(t, apiErr)
				var converted dto.ImageResponse
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &converted))
				assert.Equal(t, []dto.ImageData{
					{B64Json: "ZmluYWw=", MimeType: "image/png"},
					{Url: "gs://example/final.png", MimeType: "image/png"},
				}, converted.Data)
			})
		}
	}
}

func TestConfiguredGeminiImageModelKeepsLegacyGenerationResponse(t *testing.T) {
	info := geminiImageTestInfo("gemini-3-pro-image-preview")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`
		{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"ZmluYWw="}}]}}],
		"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`))}

	_, apiErr := (&Adaptor{}).DoResponse(c, response, info)
	require.Nil(t, apiErr)
	var converted dto.ImageResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &converted))
	assert.Equal(t, []dto.ImageData{{B64Json: "ZmluYWw="}}, converted.Data)

	info.RelayMode = relayconstant.RelayModeImagesEdits
	assert.False(t, GeminiUsesImageResponse(info))
}

func TestNanoBanana3ReturnsOrderedImageAssets(t *testing.T) {
	imageWithAlpha := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	imageWithAlpha.SetNRGBA(0, 0, color.NRGBA{R: 123, A: 80})
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, imageWithAlpha))
	pngBase64 := base64.StdEncoding.EncodeToString(pngBytes.Bytes())
	svgBase64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><g id="title"><text>Title</text></g></svg>`))

	tests := []struct {
		name          string
		parts         string
		wantBase64    []string
		wantURI       []string
		wantMIME      []string
		wantFirstName string
		wantReference string
	}{
		{
			name: "inline SVG and alpha PNG preview",
			parts: fmt.Sprintf(`
				{"inlineData":{"mimeType":"image/svg+xml","data":%q,"displayName":"design.svg"},
					"imageMetadata":{"referenceType":"REFERENCE_TYPE_UNSPECIFIED"}},
				{"thought":true,"inlineData":{"mimeType":"image/png","data":"dGhvdWdodA=="}},
				{"inlineData":{"mimeType":"image/png","data":%q}}
			`, svgBase64, pngBase64),
			wantBase64:    []string{svgBase64, pngBase64},
			wantURI:       []string{"", ""},
			wantMIME:      []string{"image/svg+xml", "image/png"},
			wantFirstName: "design.svg",
			wantReference: "REFERENCE_TYPE_UNSPECIFIED",
		},
		{
			name: "raster layers delivered through Cloud Storage",
			parts: `
				{"fileData":{"mimeType":"image/png","fileUri":"gs://example/layers/0.png","displayName":"background.png"}},
				{"fileData":{"mimeType":"image/png","fileUri":"gs://example/layers/1.png"}}
			`,
			wantBase64:    []string{"", ""},
			wantURI:       []string{"gs://example/layers/0.png", "gs://example/layers/1.png"},
			wantMIME:      []string{"image/png", "image/png"},
			wantFirstName: "background.png",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			body := fmt.Sprintf(`{"candidates":[{"content":{"parts":[%s]}}],
				"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4002,"totalTokenCount":4005}}`, tt.parts)
			response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}

			usage, apiErr := GeminiGenerateContentImageHandler(c, geminiImageTestInfo(model_setting.GeminiNanoBanana3Model), response)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 4005, usage.TotalTokens)
			assert.Equal(t, http.StatusOK, recorder.Code)
			var converted dto.ImageResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &converted))
			require.Len(t, converted.Data, 2)
			for index, asset := range converted.Data {
				assert.Equal(t, tt.wantBase64[index], asset.B64Json)
				assert.Equal(t, tt.wantURI[index], asset.Url)
				assert.Equal(t, tt.wantMIME[index], asset.MimeType)
			}
			require.NotNil(t, converted.Data[0].DisplayName)
			assert.Equal(t, tt.wantFirstName, *converted.Data[0].DisplayName)
			if tt.wantReference != "" {
				require.NotNil(t, converted.Data[0].ImageMetadata)
				require.NotNil(t, converted.Data[0].ImageMetadata.ReferenceType)
				assert.Equal(t, tt.wantReference, *converted.Data[0].ImageMetadata.ReferenceType)
			}
		})
	}
}

func TestNanoBanana3ThoughtImageIsNotReturnedAsResult(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	response := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[
			{"thought":true,"inlineData":{"mimeType":"image/png","data":"dGhvdWdodA=="}},
			{"text":"No final output."}
		]}}]}`)),
	}

	usage, apiErr := GeminiGenerateContentImageHandler(c, geminiImageTestInfo(model_setting.GeminiNanoBanana3Model), response)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	assert.Nil(t, usage)
	assert.Empty(t, recorder.Body.String())
}

func TestNanoBanana3ReturnsSafetyErrorWhenNoFinalImageIsAvailable(t *testing.T) {
	const blockedCandidate = `{"finishReason":"IMAGE_SAFETY","content":{"parts":[
		{"thought":true,"inlineData":{"mimeType":"image/png","data":"dGhvdWdodA=="}},
		{"text":"No final output."}
	]}}`
	const finalCandidate = `{"finishReason":"STOP","content":{"parts":[
		{"inlineData":{"mimeType":"image/png","data":"ZmluYWw="}}
	]}}`

	tests := []struct {
		name       string
		candidates string
		wantError  bool
	}{
		{"blocked candidate without final output", blockedCandidate, true},
		{"another candidate contains a final output", blockedCandidate + "," + finalCandidate, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			body := fmt.Sprintf(`{"candidates":[%s],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`, tt.candidates)
			response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}

			usage, apiErr := GeminiGenerateContentImageHandler(c, geminiImageTestInfo(model_setting.GeminiNanoBanana3Model), response)
			if tt.wantError {
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				assert.Equal(t, types.ErrorCodePromptBlocked, apiErr.GetErrorCode())
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Contains(t, apiErr.Error(), "IMAGE_SAFETY")
				assert.Nil(t, usage)
				assert.Empty(t, recorder.Body.String())
				return
			}

			require.Nil(t, apiErr)
			var converted dto.ImageResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &converted))
			assert.Equal(t, []dto.ImageData{{B64Json: "ZmluYWw=", MimeType: "image/png"}}, converted.Data)
		})
	}
}
