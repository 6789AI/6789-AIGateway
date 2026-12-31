package model

import (
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
)

// TaskProtocolSettings projects an explicit plugin binding onto the legacy
// image and video switches, without mutating the saved channel. A stale
// switch on a channel converted to a plugin never changes its protocol.
func (channel *Channel) TaskProtocolSettings() dto.ChannelOtherSettings {
	settings := channel.GetOtherSettings()
	if channel.Type != constant.ChannelTypeTaskPlugin {
		return settings
	}
	settings.AsyncImageEnabled = false
	settings.AsyncImageProvider = ""
	settings.VideoProtocol = ""
	switch channel.GetSetting().TaskPluginKey {
	case constant.TaskPlatformFluxPort, constant.TaskPlatformTripo3D:
		settings.AsyncImageProvider = dto.AsyncImageProviderFluxPort
	case constant.TaskPlatformPromptHubsImage:
		settings.AsyncImageProvider = constant.TaskPlatformPromptHubsImage
	case constant.TaskPlatformAsyncImageNewAPI:
		settings.AsyncImageProvider = dto.AsyncImageProviderNewAPI
	case "alibaba":
		settings.AsyncImageProvider = dto.AsyncImageProviderAli
	case constant.TaskPlatformFluxPortVideo:
		settings.VideoProtocol = dto.VideoProtocolFluxPort
	}
	settings.AsyncImageEnabled = settings.AsyncImageProvider != ""
	return settings
}

func ChannelSupportsAsyncImage(channel *Channel, modelName string) bool {
	mapped := channelMappedTaskModel(channel, modelName)
	if mapped == "" {
		return false
	}
	if channel.Type == constant.ChannelTypeTaskPlugin && channel.GetSetting().TaskPluginKey == constant.TaskPlatformTripo3D {
		return false
	}
	return ChannelMetadataSupportsAsyncImage(channel.Type, channel.GetBaseURL(), channel.TaskProtocolSettings(), mapped)
}

// Tripo3D shares FluxPort's channel setting but has its own native routes.
// Do not select an ordinary image channel even if it lists the same model.
func ChannelSupportsTripo3D(channel *Channel, path, modelName string) bool {
	mapped := channelMappedTaskModel(channel, modelName)
	if mapped == "" || !ChannelTypeSupportsImageGeneration(channel.Type) {
		return false
	}
	if channel.Type == constant.ChannelTypeTaskPlugin && channel.GetSetting().TaskPluginKey != constant.TaskPlatformTripo3D {
		return false
	}
	settings := channel.TaskProtocolSettings()
	if !settings.AsyncImageEnabled || AsyncImageProvider(settings) != dto.AsyncImageProviderFluxPort {
		return false
	}
	if path == constant.Tripo3DGeneratePath || path == constant.Tripo3DUploadPath {
		version := constant.Tripo3DModel(path, mapped)
		return version == constant.Tripo3DV31 || version == constant.Tripo3DV30
	}
	return mapped == constant.Tripo3DModel(path, "")
}

func channelMappedTaskModel(channel *Channel, modelName string) string {
	if channel == nil {
		return ""
	}

	mappingJSON := channel.GetModelMapping()
	if mappingJSON == "" || mappingJSON == "{}" {
		return modelName
	}
	modelMap := make(map[string]string)
	if err := common.UnmarshalJsonStr(mappingJSON, &modelMap); err != nil {
		return ""
	}
	return resolveTaskModelMapping(modelMap, modelName)
}

func resolveTaskModelMapping(modelMap map[string]string, modelName string) string {
	currentModel := modelName
	visited := map[string]bool{currentModel: true}
	for {
		mappedModel, ok := modelMap[currentModel]
		if !ok || mappedModel == "" || mappedModel == currentModel {
			break
		}
		if visited[mappedModel] {
			return ""
		}
		visited[mappedModel] = true
		currentModel = mappedModel
	}
	return currentModel
}

// ChannelMetadataSupportsAsyncImage reports whether this channel is explicitly
// enabled for the selected asynchronous image protocol and upstream model.
func ChannelMetadataSupportsAsyncImage(channelType int, _ string, settings dto.ChannelOtherSettings, upstreamModel string) bool {
	if !ChannelTypeSupportsImageGeneration(channelType) || !settings.AsyncImageEnabled {
		return false
	}
	switch AsyncImageProvider(settings) {
	case dto.AsyncImageProviderAli:
		return !model_setting.IsSyncImageModel(upstreamModel)
	case dto.AsyncImageProviderFluxPort:
		return upstreamModel == "midjourney-v8.2"
	case constant.TaskPlatformPromptHubsImage:
		if channelType != constant.ChannelTypeTaskPlugin {
			return false
		}
		plugin, _ := jsplugin.DefaultRegistry.Get(constant.TaskPlatformPromptHubsImage)
		return PromptHubsImageModelDeclared(plugin, upstreamModel)
	case dto.AsyncImageProviderNewAPI:
		return true
	default:
		return false
	}
}

// PromptHubsImageModelDeclared checks the mapped name on the bound driver.
// Routing uses the live registry, submission the version pinned to the request.
func PromptHubsImageModelDeclared(plugin *jsplugin.LoadedPlugin, upstreamModel string) bool {
	return plugin != nil && plugin.Meta.Key == constant.TaskPlatformPromptHubsImage && plugin.Meta.HasTaskPart() &&
		slices.Contains(plugin.Meta.Models, upstreamModel)
}

func AsyncImageProvider(settings dto.ChannelOtherSettings) string {
	return strings.ToLower(strings.TrimSpace(settings.AsyncImageProvider))
}

func ChannelTypeSupportsImageGeneration(channelType int) bool {
	switch channelType {
	case constant.ChannelTypeOpenAI,
		constant.ChannelTypeAzure,
		constant.ChannelTypeOhMyGPT,
		constant.ChannelTypeCustom,
		constant.ChannelTypeAli,
		constant.ChannelType360,
		constant.ChannelTypeOpenRouter,
		constant.ChannelTypeFastGPT,
		constant.ChannelTypeGemini,
		constant.ChannelTypeZhipu_v4,
		constant.ChannelTypeLingYiWanWu,
		constant.ChannelTypeMiniMax,
		constant.ChannelTypeSiliconFlow,
		constant.ChannelTypeVertexAi,
		constant.ChannelTypeVolcEngine,
		constant.ChannelTypeXinference,
		constant.ChannelTypeXai,
		constant.ChannelTypeJimeng,
		constant.ChannelTypeReplicate,
		constant.ChannelTypeAdvancedCustom,
		constant.ChannelTypeSub2API,
		constant.ChannelTypeNewAPI, constant.ChannelTypeTaskPlugin:
		return true
	default:
		return false
	}
}
