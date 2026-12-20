package vertex

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiImageModelUsesSupportedVertexEndpoint(t *testing.T) {
	for _, test := range []struct {
		model  string
		region string
		url    string
	}{
		{model_setting.GeminiNanoBanana3Model, "us-east1", "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/publishers/google/models/gemini-nano-banana-3:generateContent"},
		{model_setting.GeminiNanoBanana21Model, "eu", "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/publishers/google/models/gemini-nano-banana-2.1:generateContent"},
		{model_setting.GeminiNanoBanana2LiteModel, "us-central1", "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/publishers/google/models/gemini-3.1-flash-lite-image:generateContent"},
		{model_setting.GeminiNanoBananaProModel, "us-east1", "https://aiplatform.googleapis.com/v1/projects/test-project/locations/global/publishers/google/models/gemini-3-pro-image:generateContent"},
		{model_setting.GeminiNanoBanana2Model, "eu", "https://aiplatform.eu.rep.googleapis.com/v1/projects/test-project/locations/eu/publishers/google/models/gemini-3.1-flash-image:generateContent"},
		{model_setting.GeminiNanoBanana2Model, "us", "https://aiplatform.us.rep.googleapis.com/v1/projects/test-project/locations/us/publishers/google/models/gemini-3.1-flash-image:generateContent"},
		{model_setting.GeminiNanoBananaModel, "us-east1", "https://us-east1-aiplatform.googleapis.com/v1/projects/test-project/locations/us-east1/publishers/google/models/gemini-2.5-flash-image:generateContent"},
	} {
		t.Run(test.model+"/"+test.region, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				OriginModelName: "local-image-model",
				RelayMode:       relayconstant.RelayModeImagesGenerations,
				ChannelMeta: &relaycommon.ChannelMeta{
					ApiKey:            `{"project_id":"test-project"}`,
					ApiVersion:        `{"local-image-model":"` + test.region + `"}`,
					UpstreamModelName: test.model,
				},
			}
			adaptor := &Adaptor{}
			adaptor.Init(info)
			requestURL, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, test.url, requestURL)
		})
	}
}

func TestGeminiImageModelUsesVertexExpressModeSupport(t *testing.T) {
	info := &relaycommon.RelayInfo{
		OriginModelName: "local-image-model",
		RelayMode:       relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey:               "mock-key",
			ApiVersion:           "eu",
			UpstreamModelName:    model_setting.GeminiNanoBanana2Model,
			ChannelOtherSettings: dto.ChannelOtherSettings{VertexKeyType: dto.VertexKeyTypeAPIKey},
		},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)
	requestURL, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-3.1-flash-image:generateContent?key=mock-key", requestURL)

	info.UpstreamModelName = model_setting.GeminiNanoBanana21Model
	_, err = adaptor.GetRequestURL(info)
	require.ErrorContains(t, err, "does not support Express Mode API keys")
}

func TestConvertOpenAIRequestPreservesImagenImageConfig(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	model := "imagen-4.0-generate-001"
	info := &relaycommon.RelayInfo{
		OriginModelName: model,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: model},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)

	extraBody, err := common.Marshal(map[string]any{
		"google": map[string]any{
			"image_config": map[string]string{
				"aspect_ratio": "16:9",
				"image_size":   "4K",
			},
		},
	})
	require.NoError(t, err)

	converted, err := adaptor.ConvertOpenAIRequest(c, info, &dto.GeneralOpenAIRequest{
		Model: model,
		Messages: []dto.Message{{
			Role:    "user",
			Content: "a cinematic landscape",
		}},
		ExtraBody: extraBody,
	})
	require.NoError(t, err)

	request, ok := converted.(dto.GeminiImageRequest)
	require.True(t, ok)
	assert.Equal(t, "16:9", request.Parameters.AspectRatio)
	assert.Equal(t, "4K", request.Parameters.ImageSize)
}
