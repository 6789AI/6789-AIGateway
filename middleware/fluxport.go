package middleware

import (
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Follow-up buttons belong to the original account. A random channel serving
// the same model may have a different account or even a different protocol.
func fluxPortParentChannel(c *gin.Context, selected *model.Channel, req *ModelRequest) (*model.Channel, error) {
	parent, found, err := model.GetByTaskId(common.GetContextKeyInt(c, constant.ContextKeyUserId), req.ImageParentID)
	if err != nil {
		return nil, errors.New("cannot load parent image task")
	}
	if !found || parent.Platform != constant.TaskPlatformFluxPort {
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

	if _, pinned := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId); pinned {
		if selected == nil || selected.Id != parent.ChannelId {
			return nil, errors.New("use the same channel as the parent image task")
		}
	} else if !model.IsChannelEnabledForGroupModel(parent.Group, req.Model, parent.ChannelId) {
		return nil, errors.New("parent image task channel is unavailable")
	}
	channel, err := model.GetChannelById(parent.ChannelId, true)
	if err != nil || channel.Status != common.ChannelStatusEnabled ||
		model.AsyncImageProvider(channel.GetOtherSettings()) != dto.AsyncImageProviderFluxPort ||
		!model.ChannelSupportsAsyncImage(channel, req.Model) {
		return nil, errors.New("parent image task channel is unavailable")
	}
	common.SetContextKey(c, constant.ContextKeyFluxPortParent, parent)
	return channel, nil
}

func bindFluxPortParentKey(c *gin.Context, channel *model.Channel, parent *model.Task) error {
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
