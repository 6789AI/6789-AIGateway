package gemini

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	channeltype "github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNanoBanana3ImageGenerationUsesNativeOutputOptions(t *testing.T) {
	for _, tc := range []struct {
		name           string
		channelType    int
		body           string
		imageConfig    string
		responseFormat string
		outputConfig   string
	}{
		{
			name:        "Developer API transparent 8K",
			channelType: channeltype.ChannelTypeGemini,
			body: `{
				"prompt":"Extract the chair on a transparent background",
				"background":"transparent",
				"output_format":"png",
				"size":"8k",
				"extra_body":{"google":{"image_config":{"aspect_ratio":"3:2"}}}
			}`,
			imageConfig:    `{"aspectRatio":"3:2","background":"TRANSPARENT","imageSize":"8K"}`,
			responseFormat: `{"image":{"mimeType":"IMAGE_PNG"}}`,
		},
		{
			name:        "Vertex custom dimensions and Cloud Storage layers",
			channelType: channeltype.ChannelTypeVertexAi,
			body: `{
				"prompt":"Decompose the supplied image into PNG layers",
				"size":"1536x1024",
				"response_format":"url",
				"extra_body":{"google":{
					"image_config":{"image_output_options":{"mime_type":"image/png"}},
					"output_config":{"output_uri_prefix":"gs://example/layers/"},
					"thinking_config":{"thinking_level":"HIGH"}
				}}
			}`,
			imageConfig:  `{"imageSize":"1536x1024","imageOutputOptions":{"mimeType":"image/png"}}`,
			outputConfig: `{"outputUriPrefix":"gs://example/layers/"}`,
		},
		{
			name:        "Developer API direct layered SVG task",
			channelType: channeltype.ChannelTypeGemini,
			body:        `{"prompt":"Create an editable layered poster","task":"svg_layering","image_config":{"image_size":"2K"}}`,
			imageConfig: `{"task":"SVG_LAYERING","imageSize":"2K"}`,
		},
		{
			name:           "Developer options from flattened SDK extra body",
			channelType:    channeltype.ChannelTypeGemini,
			body:           `{"prompt":"Generate a poster","google":{"imageConfig":{"imageOutputOptions":{"mime_type":"image/png"}}}}`,
			imageConfig:    "",
			responseFormat: `{"image":{"mimeType":"IMAGE_PNG"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tc.body), &request))
			info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
			info.ChannelType = tc.channelType
			converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, request)
			require.NoError(t, err)
			native := converted.(*dto.GeminiChatRequest)
			assert.Equal(t, []string{"TEXT", "IMAGE"}, native.GenerationConfig.ResponseModalities)
			for _, check := range []struct{ expected, actual string }{
				{tc.imageConfig, string(native.GenerationConfig.ImageConfig)},
				{tc.responseFormat, string(native.GenerationConfig.ResponseFormat)},
				{tc.outputConfig, string(native.OutputConfig)},
			} {
				if check.expected == "" {
					assert.Empty(t, check.actual)
				} else {
					assert.JSONEq(t, check.expected, check.actual)
				}
			}
			if tc.channelType == channeltype.ChannelTypeVertexAi {
				require.NotNil(t, native.GenerationConfig.ThinkingConfig)
				assert.Equal(t, "HIGH", native.GenerationConfig.ThinkingConfig.ThinkingLevel)
			}
		})
	}
}

func TestNanoBanana3EditConvertsAlphaMaskAndKeepsReferenceOrder(t *testing.T) {
	base := image.NewGray(image.Rect(0, 0, 3, 1))
	base.SetGray(1, 0, color.Gray{Y: 200})
	baseBytes := imagePNG(t, base)
	mask := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	mask.SetNRGBA(1, 0, color.NRGBA{A: 255})
	mask.SetNRGBA(2, 0, color.NRGBA{A: 1})
	maskBytes := imagePNG(t, mask)
	reference := imagePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	pngURL := func(content []byte) string {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(content)
	}
	for _, multipartInput := range []bool{false, true} {
		name := "JSON"
		if multipartInput {
			name = "multipart"
		}
		t.Run(name, func(t *testing.T) {
			info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
			info.RelayMode = relayconstant.RelayModeImagesEdits
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			var body bytes.Buffer
			contentType := "application/json"
			if multipartInput {
				writer := multipart.NewWriter(&body)
				require.NoError(t, writer.WriteField("model", model_setting.GeminiNanoBanana3Model))
				require.NoError(t, writer.WriteField("prompt", "Recolor only the marked pixels"))
				require.NoError(t, writer.WriteField("output_format", "png"))
				require.NoError(t, writer.WriteField("watermark_enabled", "true"))
				for _, file := range []struct {
					field string
					data  []byte
				}{
					{"image[1]", reference},
					{"mask", maskBytes},
					{"image[0]", baseBytes},
				} {
					part, err := writer.CreateFormFile(file.field, "fixture.png")
					require.NoError(t, err)
					_, err = part.Write(file.data)
					require.NoError(t, err)
				}
				require.NoError(t, writer.Close())
				contentType = writer.FormDataContentType()
			} else {
				data, err := common.Marshal(map[string]any{
					"model":         model_setting.GeminiNanoBanana3Model,
					"images":        []map[string]string{{"image_url": pngURL(baseBytes)}, {"image_url": pngURL(reference)}},
					"mask":          map[string]string{"image_url": pngURL(maskBytes)},
					"output_format": "png",
					"prompt":        "Recolor only the marked pixels",
				})
				require.NoError(t, err)
				_, err = body.Write(data)
				require.NoError(t, err)
			}
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
			c.Request.Header.Set("Content-Type", contentType)
			t.Cleanup(func() {
				if c.Request.MultipartForm != nil {
					require.NoError(t, c.Request.MultipartForm.RemoveAll())
				}
				common.CleanupBodyStorage(c)
			})
			request, err := helper.GetAndValidOpenAIImageRequest(c, info.RelayMode)
			require.NoError(t, err)
			converted, err := (&Adaptor{}).ConvertImageRequest(c, info, *request)
			require.NoError(t, err)
			native := converted.(*dto.GeminiChatRequest)
			assert.JSONEq(t, `{"image":{"mimeType":"IMAGE_PNG"}}`, string(native.GenerationConfig.ResponseFormat))
			parts := native.Contents[0].Parts
			require.Len(t, parts, 4)
			require.NotNil(t, parts[0].ImageMetadata)
			require.NotNil(t, parts[1].ImageMetadata)
			assert.Equal(t, "BASE_IMAGE", *parts[0].ImageMetadata.ReferenceType)
			assert.Equal(t, "MASK", *parts[1].ImageMetadata.ReferenceType)
			assert.Equal(t, base64.StdEncoding.EncodeToString(baseBytes), parts[0].InlineData.Data)
			assert.Equal(t, base64.StdEncoding.EncodeToString(reference), parts[2].InlineData.Data)
			assert.Nil(t, parts[2].ImageMetadata)
			assert.Equal(t, "Recolor only the marked pixels", parts[3].Text)
			rawMask, err := base64.StdEncoding.DecodeString(parts[1].InlineData.Data)
			require.NoError(t, err)
			convertedMask, err := png.Decode(bytes.NewReader(rawMask))
			require.NoError(t, err)
			for x, want := range []uint8{255, 0, 0} {
				assert.Equal(t, color.Gray{Y: want}, convertedMask.At(x, 0))
			}
		})
	}
}

func TestNanoBanana3MaskDimensionsMustMatchBaseImage(t *testing.T) {
	info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
	info.RelayMode = relayconstant.RelayModeImagesEdits
	mask := image.NewGray(image.Rect(0, 0, 3, 2))
	mask.SetGray(0, 0, color.Gray{Y: 255})
	maskData, err := common.Marshal("data:image/png;base64," + base64.StdEncoding.EncodeToString(imagePNG(t, mask)))
	require.NoError(t, err)
	for _, bounds := range []image.Rectangle{image.Rect(0, 0, 4, 2), image.Rect(0, 0, 3, 1)} {
		base := imagePNG(t, image.NewGray(bounds))
		baseData, err := common.Marshal("data:image/png;base64," + base64.StdEncoding.EncodeToString(base))
		require.NoError(t, err)
		_, err = (&Adaptor{}).ConvertImageRequest(nil, info, dto.ImageRequest{
			Prompt: "Replace the marked region", Image: baseData, Mask: maskData,
		})
		require.ErrorContains(t, err, "mask dimensions must match the base image")
	}
	_, err = (&Adaptor{}).ConvertImageRequest(nil, info, dto.ImageRequest{
		Prompt: "Replace the marked region", Image: []byte(`"data:image/png;base64,AA=="`), Mask: maskData,
	})
	require.ErrorContains(t, err, "cannot read base image dimensions")

	converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, dto.ImageRequest{
		Prompt: "Replace the marked region", Image: []byte(`{"file_uri":"gs://input/base.png","mime_type":"image/png"}`), Mask: maskData,
	})
	require.NoError(t, err)
	parts := converted.(*dto.GeminiChatRequest).Contents[0].Parts
	require.Len(t, parts, 3)
	require.NotNil(t, parts[0].FileData)
	assert.Equal(t, "gs://input/base.png", parts[0].FileData.FileUri)
	require.NotNil(t, parts[1].ImageMetadata)
	assert.Equal(t, "MASK", *parts[1].ImageMetadata.ReferenceType)
}

func TestNanoBanana3MaskEditRejectsAmbiguousMultipartBase(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", model_setting.GeminiNanoBanana3Model))
	require.NoError(t, writer.WriteField("prompt", "Edit the masked area"))
	asset := imagePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	for _, field := range []string{"image[]", "image", "mask"} {
		part, err := writer.CreateFormFile(field, "fixture.png")
		require.NoError(t, err)
		_, err = part.Write(asset)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
	info.RelayMode = relayconstant.RelayModeImagesEdits
	request, err := helper.GetAndValidOpenAIImageRequest(c, info.RelayMode)
	require.NoError(t, err)
	_, err = (&Adaptor{}).ConvertImageRequest(c, info, *request)
	require.ErrorContains(t, err, "single multipart image field format")
}

func TestNanoBanana3BinaryMaskKeepsGooglePolarity(t *testing.T) {
	for _, gray := range []uint8{255, 130} {
		mask := image.NewGray(image.Rect(0, 0, 2, 1))
		mask.SetGray(1, 0, color.Gray{Y: gray})
		encoded := base64.StdEncoding.EncodeToString(imagePNG(t, mask))
		converted, err := nanoBananaBinaryMask(&dto.GeminiInlineData{MimeType: "image/png", Data: encoded}, nil)
		require.NoError(t, err)
		if gray == 255 {
			assert.Equal(t, encoded, converted)
		}
		raw, err := base64.StdEncoding.DecodeString(converted)
		require.NoError(t, err)
		decoded, err := png.Decode(bytes.NewReader(raw))
		require.NoError(t, err)
		assert.Equal(t, color.Gray{Y: 0}, decoded.At(0, 0))
		assert.Equal(t, color.Gray{Y: 255}, decoded.At(1, 0))
	}
}

func TestNanoBanana3RejectsUnsupportedImageOutput(t *testing.T) {
	for _, tc := range []struct{ body, expected string }{
		{`{"prompt":"Create an icon","background":"transparent","output_format":"jpeg"}`, "transparent output requires PNG"},
		{`{"prompt":"Create an icon","output_format":"webp"}`, "unsupported image output format"},
		{`{"prompt":"Create an icon","response_format":"url"}`, "requires a Google image URI delivery option"},
	} {
		var request dto.ImageRequest
		require.NoError(t, common.Unmarshal([]byte(tc.body), &request))
		_, err := (&Adaptor{}).ConvertImageRequest(nil, geminiImageTestInfo(model_setting.GeminiNanoBanana3Model), request)
		require.ErrorContains(t, err, tc.expected)
	}
}

func TestNanoBanana3UpscaleUsesAnImageOnlyUpstreamRequest(t *testing.T) {
	var request dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{
		"image":{"file_uri":"gs://input/source.png","mime_type":"image/png"},
		"task":"upscale","image_size":"4K"
	}`), &request))
	info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
	info.ChannelType = channeltype.ChannelTypeVertexAi
	converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, request)
	require.NoError(t, err)
	native := converted.(*dto.GeminiChatRequest)
	assert.Equal(t, []string{"IMAGE"}, native.GenerationConfig.ResponseModalities)
	assert.JSONEq(t, `{"task":"UPSCALE","imageSize":"4K"}`, string(native.GenerationConfig.ImageConfig))
	require.Len(t, native.Contents[0].Parts, 1)
	require.NotNil(t, native.Contents[0].Parts[0].FileData)
	assert.Equal(t, "gs://input/source.png", native.Contents[0].Parts[0].FileData.FileUri)
}

func TestNanoBanana3RejectsConflictingImageOperations(t *testing.T) {
	for _, tc := range []struct{ body, expected string }{
		{`{"task":"UPSCALE","prompt":"Make it sharper"}`, "does not accept prompt or aspect_ratio"},
		{`{"task":"UPSCALE","aspect_ratio":"2:3"}`, "does not accept prompt or aspect_ratio"},
		{`{"task":"UPSCALE","size":"1K"}`, "supports only 2K, 4K, or 8K"},
		{`{"task":"UPSCALE"}`, "requires an input image"},
		{`{"task":"UPSCALE","image":{"file_uri":"gs://input/source.png","mime_type":"image/png"},"mask":"data:image/png;base64,AA=="}`, "cannot be combined with a hard mask"},
		{`{"task":"SVG_LAYERING","image":{"file_uri":"gs://input/source.png","mime_type":"image/png"},"mask":"data:image/png;base64,AA=="}`, "cannot be combined with a hard mask"},
		{`{"size":"8K","image":{"file_uri":"gs://input/source.png","mime_type":"image/png"},"mask":"data:image/png;base64,AA=="}`, "hard-mask edits preserve input dimensions"},
		{`{"task":"SVG_LAYERING","image":{"file_uri":"gs://input/source.heic","mime_type":"image/heic"}}`, "SVG layering requires PNG, JPEG, or WebP input"},
	} {
		t.Run(tc.expected, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tc.body), &request))
			info := geminiImageTestInfo(model_setting.GeminiNanoBanana3Model)
			info.ChannelType = channeltype.ChannelTypeVertexAi
			_, err := (&Adaptor{}).ConvertImageRequest(nil, info, request)
			require.ErrorContains(t, err, tc.expected)
		})
	}
}

func TestGeminiJSONInlineImageLimitCountsAllImagesAndMask(t *testing.T) {
	png := imagePNG(t, image.NewGray(image.Rect(0, 0, 2, 2)))
	encoded := base64.StdEncoding.EncodeToString(png)
	inline, err := common.Marshal("data:image/png;base64," + encoded)
	require.NoError(t, err)
	capabilities := nanoBananaCapabilities(model_setting.GeminiNanoBanana3Model, false)

	t.Run("stops at the first oversize aggregate", func(t *testing.T) {
		request := dto.ImageRequest{Images: []byte("[" + string(inline) + "," + string(inline) + ",true]")}
		budget := nanoBananaInlineImageBudget(2*len(encoded) - 1)
		_, _, err := nanoBananaJSONImages(nil, request, capabilities, &budget)
		require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)
	})

	t.Run("counts mask after reference and ignores provider URI", func(t *testing.T) {
		request := dto.ImageRequest{
			Image:  inline,
			Images: []byte(`{"file_uri":"https://generativelanguage.googleapis.com/v1beta/files/example","mime_type":"image/png"}`),
			Mask:   inline,
		}
		budget := nanoBananaInlineImageBudget(2*len(encoded) - 1)
		_, _, err := nanoBananaJSONImages(nil, request, capabilities, &budget)
		require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)
		require.ErrorContains(t, err, "invalid mask")

		budget = nanoBananaInlineImageBudget(2 * len(encoded))
		images, mask, err := nanoBananaJSONImages(nil, request, capabilities, &budget)
		require.NoError(t, err)
		require.Len(t, images, 2)
		assert.Equal(t, encoded, mask.InlineData.Data)
	})
}

func TestGeminiMultipartInlineImageLimitIncludesMask(t *testing.T) {
	png := imagePNG(t, image.NewGray(image.Rect(0, 0, 2, 2)))
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, name := range []string{"image", "mask"} {
		part, err := writer.CreateFormFile(name, name+".png")
		require.NoError(t, err)
		_, err = part.Write(png)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	require.NoError(t, c.Request.ParseMultipartForm(1024))
	t.Cleanup(func() { assert.NoError(t, c.Request.MultipartForm.RemoveAll()) })
	capabilities := nanoBananaCapabilities(model_setting.GeminiNanoBanana3Model, false)

	budget := nanoBananaInlineImageBudget(2*base64.StdEncoding.EncodedLen(len(png)) - 1)
	_, _, err := nanoBananaMultipartImages(c, capabilities, &budget)
	require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)
	require.ErrorContains(t, err, "invalid mask")

	budget = nanoBananaInlineImageBudget(2 * base64.StdEncoding.EncodedLen(len(png)))
	images, mask, err := nanoBananaMultipartImages(c, capabilities, &budget)
	require.NoError(t, err)
	require.Len(t, images, 1)
	assert.Equal(t, images[0].InlineData.Data, mask.InlineData.Data)
}

func imagePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buffer bytes.Buffer
	require.NoError(t, png.Encode(&buffer, img))
	return buffer.Bytes()
}
