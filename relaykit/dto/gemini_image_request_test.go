package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiRequestPreservesImageEditingFields(t *testing.T) {
	const canonical = `{
		"contents":[{"role":"user","parts":[
			{"fileData":{"mimeType":"image/png","fileUri":"gs://input/base.png","displayName":"base.png"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},
			{"inlineData":{"mimeType":"image/png","data":"AA==","displayName":"mask.png"},"imageMetadata":{"referenceType":"MASK"}},
			{"text":"Edit the marked region."}
		]}],
		"generationConfig":{
			"responseModalities":["IMAGE"],
			"imageConfig":{"background":"TRANSPARENT","imageSize":"2K","imageOutputOptions":{"mimeType":"image/png"}},
			"responseFormat":{"image":{"mimeType":"IMAGE_PNG"}}
		},
		"outputConfig":{"outputUriPrefix":"gs://output/layers/"}
	}`

	tests := []struct{ name, input string }{
		{name: "camelCase", input: canonical},
		{name: "snake_case aliases", input: `{
			"contents":[{"role":"user","parts":[
				{"file_data":{"mime_type":"image/png","file_uri":"gs://input/base.png","display_name":"base.png"},"image_metadata":{"reference_type":"BASE_IMAGE"}},
				{"inline_data":{"mime_type":"image/png","data":"AA==","display_name":"mask.png"},"image_metadata":{"reference_type":"MASK"}},
				{"text":"Edit the marked region."}
			]}],
			"generation_config":{
				"response_modalities":["IMAGE"],
				"image_config":{"background":"TRANSPARENT","imageSize":"2K","imageOutputOptions":{"mimeType":"image/png"}},
				"response_format":{"image":{"mimeType":"IMAGE_PNG"}}
			},
			"output_config":{"outputUriPrefix":"gs://output/layers/"}
		}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req GeminiChatRequest
			require.NoError(t, kitutil.Unmarshal([]byte(tt.input), &req))
			encoded, err := kitutil.Marshal(req)
			require.NoError(t, err)
			assert.JSONEq(t, canonical, string(encoded))
		})
	}
}

func TestGeminiRequestPreservesExplicitEmptyImageMetadataScalars(t *testing.T) {
	const input = `{
		"contents":[{"parts":[
			{"inlineData":{"mimeType":"image/png","data":"AA==","displayName":""},"imageMetadata":{"referenceType":""}}
		]}],
		"generationConfig":{}
	}`
	var req GeminiChatRequest
	require.NoError(t, kitutil.Unmarshal([]byte(input), &req))
	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, input, string(encoded))
}

func TestGeminiRequestRejectsAmbiguousImageConfigAliases(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"generationConfig", `{"generationConfig":{"responseModalities":["IMAGE"]},"generation_config":{"image_config":{"imageSize":"2K"}}}`},
		{"outputConfig", `{"outputConfig":{"outputUriPrefix":"gs://first/"},"output_config":{"outputUriPrefix":"gs://second/"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req GeminiChatRequest
			require.ErrorContains(t, kitutil.Unmarshal([]byte(tc.input), &req), tc.name)
		})
	}
}
