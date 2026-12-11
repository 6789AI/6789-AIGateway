package gemini

import (
	"encoding/base64"
	"image"
	"testing"

	"github.com/QuantumNous/new-api/common"
	channeltype "github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandardGeminiImageModelsPassEditImageAndSupportedSize(t *testing.T) {
	input := base64.StdEncoding.EncodeToString(imagePNG(t, image.NewGray(image.Rect(0, 0, 2, 2))))
	for _, tc := range []struct {
		model, size, aspectRatio, config string
		vertex                           bool
	}{
		{model_setting.GeminiNanoBananaModel, "1K", "4:3", `{"aspectRatio":"4:3"}`, false},
		{model_setting.GeminiNanoBanana2Model, "0.5K", "8:1", `{"aspectRatio":"8:1","imageSize":"512"}`, false},
		{model_setting.GeminiNanoBanana2LiteModel, "1K", "1:4", `{"aspectRatio":"1:4","imageSize":"1K"}`, false},
		{model_setting.GeminiNanoBanana21Model, "4K", "4:1", `{"aspectRatio":"4:1","imageSize":"4K"}`, false},
		{model_setting.GeminiNanoBananaProModel, "2K", "3:2", `{"aspectRatio":"3:2","imageSize":"2K"}`, false},
		{model_setting.GeminiNanoBananaProModel, "2K", "4:1", `{"aspectRatio":"4:1","imageSize":"2K"}`, true},
		{model_setting.GeminiNanoBanana3Model, "8K", "1:8", `{"aspectRatio":"1:8","imageSize":"8K"}`, false},
	} {
		t.Run(tc.model+"_"+tc.aspectRatio, func(t *testing.T) {
			info := geminiImageTestInfo(tc.model)
			info.RelayMode = relayconstant.RelayModeImagesEdits
			if tc.vertex {
				info.ChannelType = channeltype.ChannelTypeVertexAi
			}
			data, err := common.Marshal(map[string]any{
				"prompt":       "Make the wall blue",
				"image":        "data:image/png;base64," + input,
				"size":         tc.size,
				"aspect_ratio": tc.aspectRatio,
			})
			require.NoError(t, err)
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal(data, &request))
			converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, request)
			require.NoError(t, err)
			native := converted.(*dto.GeminiChatRequest)
			require.Len(t, native.Contents, 1)
			require.Len(t, native.Contents[0].Parts, 2)
			assert.Equal(t, input, native.Contents[0].Parts[0].InlineData.Data)
			assert.Equal(t, "Make the wall blue", native.Contents[0].Parts[1].Text)
			assert.JSONEq(t, tc.config, string(native.GenerationConfig.ImageConfig))
		})
	}
}

func TestGeminiImageCapabilitiesRejectUnsupportedOptions(t *testing.T) {
	for _, tc := range []struct {
		model, body, errorText string
		vertex                 bool
	}{
		{model_setting.GeminiNanoBananaModel, `{"prompt":"Draw a shoe","images":["image-1","image-2","image-3","image-4"]}`, "accepts up to 3 input images", false},
		{model_setting.GeminiNanoBanana2LiteModel, `{"prompt":"Draw a shoe","size":"4K"}`, "does not support adjustable image size 4K", false},
		{model_setting.GeminiNanoBanana21Model, `{"prompt":"Draw a shoe","size":"512x512"}`, "does not support adjustable image size 512", false},
		{model_setting.GeminiNanoBananaProModel, `{"prompt":"Draw a shoe","aspect_ratio":"4:1"}`, "does not support aspect ratio 4:1", false},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","size":"1512x900"}`, "cannot represent custom size", false},
		{model_setting.GeminiNanoBanana21Model, `{"prompt":"Draw a shoe","mask":"unvalidated"}`, "does not support hard masks", false},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","background":"transparent"}`, "does not support setting background transparency", false},
		{model_setting.GeminiNanoBananaProModel, `{"prompt":"Draw a shoe","image_config":{"task":"SVG_LAYERING"}}`, "does not support image task SVG_LAYERING", true},
		{model_setting.GeminiNanoBanana2LiteModel, `{"prompt":"Draw a shoe","google":{"thinking_config":{"thinking_level":"medium"}}}`, "supports thinking levels MINIMAL, HIGH", true},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","input_fidelity":"high"}`, "does not support input_fidelity", false},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","enable_mask":true}`, "unsupported Gemini image request field", false},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","image[0]":"ignored"}`, `unsupported Gemini image request field "image[0]"`, false},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","extra_body":{"image_config":{"task":"UPSCALE"}}}`, "unsupported Gemini image option extra_body.image_config", false},
		{model_setting.GeminiNanoBananaModel, `{"prompt":"Draw a shoe","output_config":{"output_uri_prefix":"gs://example/images/"}}`, "requires Cloud Storage output support", true},
		{model_setting.GeminiNanoBanana2Model, `{"prompt":"Draw a shoe","response_format":"b64_json","output_config":{"output_uri_prefix":"gs://example/images/"}}`, "cannot be combined with Google image URI delivery", true},
		{model_setting.GeminiNanoBanana2LiteModel, `{"prompt":"Draw a shoe","google":{"response_format":{"image":{"image_size":"IMAGE_SIZE_FOUR_K"}}}}`, "does not support adjustable image size 4K", false},
		{model_setting.GeminiNanoBanana3Model, `{"prompt":"Draw a shoe","size":"4096x1"}`, "invalid custom image size", true},
		{model_setting.GeminiNanoBanana3Model, `{"prompt":"Draw a shoe","image_size":"1536x1024","aspect_ratio":"3:2"}`, "custom image size cannot be combined", true},
	} {
		t.Run(tc.model+"_"+tc.errorText, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tc.body), &request))
			info := geminiImageTestInfo(tc.model)
			if tc.vertex {
				info.ChannelType = channeltype.ChannelTypeVertexAi
			}
			_, err := (&Adaptor{}).ConvertImageRequest(nil, info, request)
			require.ErrorContains(t, err, tc.errorText)
		})
	}
}

func TestGeminiImageEditRejectsLegacyImagen(t *testing.T) {
	info := geminiImageTestInfo("imagen-4.0-generate-001")
	info.RelayMode = relayconstant.RelayModeImagesEdits
	_, err := (&Adaptor{}).ConvertImageRequest(nil, info, dto.ImageRequest{Prompt: "Edit the picture"})
	require.ErrorContains(t, err, "Imagen models do not support image edits")
}

func TestGeminiImageConfigMergesNonconflictingParameterSources(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		conflicting bool
	}{
		{
			name: "different fields",
			body: `{
				"prompt":"Draw a shoe",
				"extra_body":{"google":{"image_config":{"imageSize":"2K"}}},
				"google":{"imageConfig":{"aspectRatio":"1:1"}}
			}`,
		},
		{
			name: "conflicting values",
			body: `{
				"prompt":"Draw a shoe",
				"extra_body":{"google":{"image_config":{"imageSize":"2K"}}},
				"google":{"imageConfig":{"image_size":"4K"}}
			}`,
			conflicting: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tc.body), &request))
			converted, err := (&Adaptor{}).ConvertImageRequest(nil, geminiImageTestInfo(model_setting.GeminiNanoBanana2Model), request)
			if tc.conflicting {
				require.ErrorContains(t, err, `conflicting Gemini image option "imageSize"`)
				return
			}
			require.NoError(t, err)
			assert.JSONEq(t, `{"imageSize":"2K","aspectRatio":"1:1"}`, string(converted.(*dto.GeminiChatRequest).GenerationConfig.ImageConfig))
		})
	}
}

func TestStandardGeminiImageRequestUsesConfiguredSafetySettings(t *testing.T) {
	settings := model_setting.GetGeminiSettings()
	previous := settings.SafetySettings
	defer func() { settings.SafetySettings = previous }()
	settings.SafetySettings = map[string]string{
		"default":                         "BLOCK_MEDIUM_AND_ABOVE",
		"HARM_CATEGORY_DANGEROUS_CONTENT": "BLOCK_LOW_AND_ABOVE",
	}

	info := geminiImageTestInfo(model_setting.GeminiNanoBanana2Model)
	converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, dto.ImageRequest{Prompt: "Draw a shoe"})
	require.NoError(t, err)
	request := converted.(*dto.GeminiChatRequest)
	assert.ElementsMatch(t, []dto.GeminiChatSafetySettings{
		{Category: "HARM_CATEGORY_DANGEROUS_CONTENT", Threshold: "BLOCK_LOW_AND_ABOVE"},
		{Category: "HARM_CATEGORY_HARASSMENT", Threshold: "BLOCK_MEDIUM_AND_ABOVE"},
		{Category: "HARM_CATEGORY_HATE_SPEECH", Threshold: "BLOCK_MEDIUM_AND_ABOVE"},
		{Category: "HARM_CATEGORY_SEXUALLY_EXPLICIT", Threshold: "BLOCK_MEDIUM_AND_ABOVE"},
	}, request.SafetySettings)
}
