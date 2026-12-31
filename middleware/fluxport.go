package middleware

import (
	"errors"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Follow-up buttons belong to the original account. A random channel serving
// the same model may have a different account or even a different protocol.
func imageParentChannel(c *gin.Context, selected *model.Channel, req *ModelRequest) (*model.Channel, error) {
	parentID := req.ImageParentID
	promptHubs := req.ImageTaskID != nil && selected != nil && selected.Type == constant.ChannelTypeTaskPlugin &&
		selected.GetSetting().TaskPluginKey == constant.TaskPlatformPromptHubsImage
	if promptHubs {
		if parentID != "" || common.Unmarshal(req.ImageTaskID, &parentID) != nil || !strings.HasPrefix(parentID, "task_") || len(parentID) > maxOriginTaskIDLen {
			return nil, errors.New("provide the original image task_id")
		}
	} else if parentID == "" {
		// Other image protocols can define task_id independently.
		return selected, nil
	}
	parent, found, err := model.GetByTaskId(common.GetContextKeyInt(c, constant.ContextKeyUserId), parentID)
	if err != nil {
		return nil, errors.New("cannot load parent image task")
	}
	if promptHubs {
		if !found || parent.TaskID != parentID || !CanReadPromptHubsImage(c, parent) ||
			parent.Properties.UpstreamModelName == "" ||
			parent.PrivateData.UpstreamTaskID == "" || parent.PrivateData.UpstreamTaskID == parentID {
			return nil, errors.New("parent image task is not available for this operation")
		}
		if images, _ := parent.PromptHubsImageAssets(); len(images) == 0 {
			return nil, errors.New("parent image task is not available for this operation")
		}
	} else if !found || parent.Platform != constant.TaskPlatformFluxPort {
		// Other image protocols can use their own parent identifiers.
		return selected, nil
	}
	if parent.Status != model.TaskStatusSuccess || parent.Action != constant.TaskActionImageGenerate ||
		parent.Properties.OriginModelName != req.Model || parent.PrivateData.Key == "" {
		return nil, errors.New("parent image task is not available for this operation")
	}

	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if group == "auto" {
		if !slices.Contains(service.GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup)), parent.Group) {
			return nil, errors.New("parent image task group is unavailable")
		}
		common.SetContextKey(c, constant.ContextKeyAutoGroup, parent.Group)
	} else if group != parent.Group {
		return nil, errors.New("use the same group as the parent image task")
	}

	constraints := service.GetChannelConstraints(c)
	_, pinned, _ := constraints.ResolvedPin()
	if pinned && (selected == nil || selected.Id != parent.ChannelId) {
		return nil, errors.New("use the same channel as the parent image task")
	}
	if (promptHubs || !pinned) && !model.IsChannelEnabledForGroupModel(parent.Group, req.Model, parent.ChannelId) {
		return nil, errors.New("parent image task channel is unavailable")
	}
	channel, err := model.GetChannelById(parent.ChannelId, true)
	if err != nil || channel.Status != common.ChannelStatusEnabled || !model.ChannelSupportsAsyncImage(channel, req.Model) {
		return nil, errors.New("parent image task channel is unavailable")
	}
	if promptHubs {
		config := parent.PrivateData.PollingConfig
		matches, _ := model.ChannelSatisfiesFilters(channel, req.Model, constraints.Filters)
		if !matches || channel.Type != constant.ChannelTypeTaskPlugin || channel.GetSetting().TaskPluginKey != constant.TaskPlatformPromptHubsImage ||
			config == nil || config.URL == "" || config.URL != channel.GetBaseURL() {
			return nil, errors.New("parent image task channel is unavailable")
		}
		constraints.AddPin(taskdto.ChannelPin{
			ChannelId: channel.Id,
			Source:    taskdto.PinSourceOriginTask,
			Rank:      taskdto.PinRankOriginTask,
			RetryMode: taskdto.PinRetrySingleAttempt,
		})
		common.SetContextKey(c, constant.ContextKeyPromptHubsImageParent, parent)
		return channel, nil
	}
	if model.AsyncImageProvider(channel.TaskProtocolSettings()) != dto.AsyncImageProviderFluxPort {
		return nil, errors.New("parent image task channel is unavailable")
	}
	common.SetContextKey(c, constant.ContextKeyFluxPortParent, parent)
	return channel, nil
}

func bindImageParentKey(c *gin.Context, channel *model.Channel, parent *model.Task) error {
	index := 0
	if channel.ChannelInfo.IsMultiKey {
		index = slices.Index(channel.GetKeys(), parent.PrivateData.Key)
		if status, ok := channel.ChannelInfo.MultiKeyStatusList[index]; ok && status != common.ChannelStatusEnabled {
			return errors.New("parent image task credential is disabled")
		}
	}
	key, err := channel.GetKeyByIndex(index)
	if err != nil || key != parent.PrivateData.Key {
		return errors.New("parent image task credential is unavailable")
	}
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, index)
	return nil
}
