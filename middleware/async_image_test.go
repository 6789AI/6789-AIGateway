package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	projecti18n "github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newImageGenerationContext(t *testing.T, body string) *gin.Context {
	t.Helper()
	require.NoError(t, projecti18n.Init())
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })
	return ctx
}

func TestGetModelRequestAsyncImageOptIn(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		prefer      string
		wantAsync   bool
		wantMode    int
		wantSelPath string
	}{
		{
			name:     "synchronous by default",
			body:     `{"model":"wanx-v1","prompt":"draw"}`,
			wantMode: relayconstant.RelayModeImagesGenerations,
		},
		{
			name:        "json opt in",
			body:        `{"model":"wanx-v1","prompt":"draw","async":true}`,
			wantAsync:   true,
			wantMode:    relayconstant.RelayModeImageSubmit,
			wantSelPath: relayconstant.AsyncImageGenerationSelectionPath,
		},
		{
			name:        "prefer opt in overrides explicit false",
			body:        `{"model":"wanx-v1","prompt":"draw","async":false}`,
			prefer:      "return=minimal, RESPOND-ASYNC; handling=strict",
			wantAsync:   true,
			wantMode:    relayconstant.RelayModeImageSubmit,
			wantSelPath: relayconstant.AsyncImageGenerationSelectionPath,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := newImageGenerationContext(t, tt.body)
			if tt.prefer != "" {
				ctx.Request.Header.Set("Prefer", tt.prefer)
			}

			request, shouldSelect, err := getModelRequest(ctx)
			require.NoError(t, err)
			require.True(t, shouldSelect)
			assert.Equal(t, "wanx-v1", request.Model)
			assert.Equal(t, tt.wantAsync, common.GetContextKeyBool(ctx, constant.ContextKeyAsyncImageRequest))
			assert.Equal(t, tt.wantSelPath, common.GetContextKeyString(ctx, constant.ContextKeyChannelSelectionPath))
			assert.Equal(t, tt.wantMode, ctx.GetInt("relay_mode"))
		})
	}
}

func TestGetModelRequestRejectsNonBooleanImageAsync(t *testing.T) {
	ctx := newImageGenerationContext(t, `{"model":"wanx-v1","prompt":"draw","async":"true"}`)
	_, _, err := getModelRequest(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "field async must be a boolean")
}

func TestGetModelRequestImageFetchSkipsChannelSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/images/generations/task-123", nil)
	ctx.Params = gin.Params{{Key: "task_id", Value: "task-123"}}

	_, shouldSelect, err := getModelRequest(ctx)
	require.NoError(t, err)
	assert.False(t, shouldSelect)
	assert.Equal(t, relayconstant.RelayModeImageFetch, ctx.GetInt("relay_mode"))
}

func TestChannelSupportsAsyncImageSelectionForConfiguredProtocols(t *testing.T) {
	supportsImagePath := func(ch *model.Channel, path, name string) bool {
		matches, _ := model.ChannelSatisfiesFilters(ch, name, []taskdto.ChannelFilter{{Kind: taskdto.FilterRequestPath, RequestPath: path}})
		return matches
	}
	aliChannel := &model.Channel{Type: constant.ChannelTypeAli}
	aliChannel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderAli})
	assert.True(t, supportsImagePath(
		aliChannel,
		relayconstant.AsyncImageGenerationSelectionPath,
		"wanx-v1",
	))
	fluxPortBaseURL := "https://api.ai-media.vip"
	fluxPortChannel := &model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &fluxPortBaseURL}
	fluxPortChannel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	assert.True(t, supportsImagePath(
		fluxPortChannel,
		relayconstant.AsyncImageGenerationSelectionPath,
		"midjourney-v8.2",
	))
	newAPIChannel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	newAPIChannel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI})
	assert.True(t, supportsImagePath(
		newAPIChannel,
		relayconstant.AsyncImageGenerationSelectionPath,
		"image-model",
	))
	assert.False(t, supportsImagePath(
		&model.Channel{Type: constant.ChannelTypeOpenAI},
		relayconstant.AsyncImageGenerationSelectionPath,
		"wanx-v1",
	))
}

func TestTaskPluginBindingsIsolateImageAndVideoProtocols(t *testing.T) {
	baseURL := "https://api.ai-media.vip"
	for _, tc := range []struct {
		key, path, name string
		want            bool
	}{
		{constant.TaskPlatformFluxPort, relayconstant.AsyncImageGenerationSelectionPath, "midjourney-v8.2", true},
		{constant.TaskPlatformFluxPort, "/v1/images/generations", "midjourney-v8.2", true},
		{constant.TaskPlatformTripo3D, constant.Tripo3DGeneratePath, constant.Tripo3DV31, true},
		{constant.TaskPlatformFluxPort, constant.Tripo3DGeneratePath, constant.Tripo3DV31, false},
		{constant.TaskPlatformTripo3D, relayconstant.AsyncImageGenerationSelectionPath, "midjourney-v8.2", false},
		{constant.TaskPlatformAsyncImageNewAPI, relayconstant.AsyncImageGenerationSelectionPath, "image-model", true},
		{constant.TaskPlatformAsyncImageNewAPI, "/v1/images/generations", "image-model", false},
		{"alibaba", relayconstant.AsyncImageGenerationSelectionPath, "wanx-v1", true},
		{"alibaba", relayconstant.AsyncImageGenerationSelectionPath, "qwen-image-plus", false},
		{"sora", relayconstant.AsyncImageGenerationSelectionPath, "midjourney-v8.2", false},
	} {
		ch := &model.Channel{Type: constant.ChannelTypeTaskPlugin, BaseURL: &baseURL, Key: "test"}
		ch.SetSetting(dto.ChannelSettings{TaskPluginKey: tc.key})
		require.NoError(t, ch.ValidateSettings())
		ok, _ := model.ChannelSatisfiesFilters(ch, tc.name, []taskdto.ChannelFilter{
			{Kind: taskdto.FilterRequestPath, RequestPath: tc.path},
			{Kind: taskdto.FilterTaskPluginIdentity, RequestPath: tc.path},
		})
		assert.Equal(t, tc.want, ok, "%+v", tc)
		if tc.want {
			c := newImageGenerationContext(t, `{}`)
			require.Nil(t, SetupContextForSelectedChannel(c, ch, tc.name))
			effective, ok := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
			require.True(t, ok)
			assert.True(t, effective.AsyncImageEnabled)
			assert.False(t, ch.GetOtherSettings().AsyncImageEnabled)
		}
	}
	for _, typ := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeSora, constant.ChannelTypeTaskPlugin} {
		ch := &model.Channel{Type: typ, BaseURL: &baseURL}
		if typ == constant.ChannelTypeTaskPlugin {
			ch.SetSetting(dto.ChannelSettings{TaskPluginKey: constant.TaskPlatformFluxPortVideo})
		} else {
			filter := []taskdto.ChannelFilter{{Kind: taskdto.FilterTaskPluginIdentity, TaskPluginKey: constant.TaskPlatformFluxPortVideo}}
			matches, _ := model.ChannelSatisfiesFilters(ch, constant.FluxPortH3Model, filter)
			assert.False(t, matches)
			ch.SetOtherSettings(dto.ChannelOtherSettings{VideoProtocol: dto.VideoProtocolFluxPort})
			matches, _ = model.ChannelSatisfiesFilters(ch, constant.FluxPortH3Model, filter)
			assert.True(t, matches)
		}
		require.NoError(t, ch.ValidateSettings())
		assert.True(t, model.IsFluxPortVideoChannel(typ, ch.TaskProtocolSettings()))
	}
}
