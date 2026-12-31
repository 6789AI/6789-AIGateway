package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDistributePromptHubsImageParentAccount(t *testing.T) {
	setupChannelRoutingTestDB(t, "sqlite")
	common.MemoryCacheEnabled = false
	source, err := os.ReadFile("../plugins/custom/prompthubs_image/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: constant.TaskPlatformPromptHubsImage})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key)) })

	channel := model.Channel{
		Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled,
		Key: "other-key\nparent-key", BaseURL: common.GetPointer("https://original.example.org"),
		ChannelInfo:  model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
		ModelMapping: common.GetPointer(`{"alias":"mj-v8.2"}`),
	}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: constant.TaskPlatformPromptHubsImage})
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Model: "alias", Group: "default", ChannelId: channel.Id, Enabled: true}).Error)
	parent := model.Task{
		TaskID: "task_parent", Platform: constant.TaskPlatformPromptHubsImage, Action: constant.TaskActionImageGenerate,
		Status: model.TaskStatusSuccess, UserId: 8, Group: "default", ChannelId: channel.Id,
		Properties: model.Properties{OriginModelName: "alias", UpstreamModelName: "mj-v8.2"},
		PrivateData: model.TaskPrivateData{
			TokenId: 44, UpstreamTaskID: "private-id", Key: "parent-key",
			PollingConfig: &model.TaskPollingConfig{URL: channel.GetBaseURL()},
			PluginState:   []byte(`{"images":["https://cdn.example.org/image.png"]}`),
		},
	}
	require.NoError(t, model.DB.Create(&parent).Error)
	alternate := channel
	alternate.Id = 0
	alternate.Key = "alternate"
	alternate.ChannelInfo = model.ChannelInfo{}
	require.NoError(t, model.DB.Create(&alternate).Error)

	distribute := func(selected *model.Channel, group string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(
			`{"model":"alias","task_id":"task_parent","action":"upscale","index":1}`))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyUserId, 8)
		common.SetContextKey(c, constant.ContextKeyTokenId, 44)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		c.Set(contextKeyTaskPluginEndpointSelection, taskPluginEndpointSelection{Channel: selected, Model: "alias"})
		Distribute()(c)
		return c
	}

	// Same alias on another protocol: task_id belongs to that protocol.
	ordinary := &model.Channel{Id: 50, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "ordinary"}
	c := distribute(ordinary, "default")
	require.False(t, c.IsAborted())
	assert.Equal(t, ordinary.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
	assert.Equal(t, ordinary.Key, common.GetContextKeyString(c, constant.ContextKeyChannelKey))
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyAsyncImageRequest))

	// A second Prompt Hubs channel can win selection, but the follow-up
	// must be billed and submitted on the original channel and key.
	c = distribute(&alternate, "default")
	require.False(t, c.IsAborted())
	assert.Equal(t, channel.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
	assert.Equal(t, "parent-key", common.GetContextKeyString(c, constant.ContextKeyChannelKey))
	assert.Equal(t, 1, common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex))
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyAsyncImageRequest))

	assert.Equal(t, http.StatusBadRequest, distribute(&alternate, "other").Writer.Status())
	channel.ChannelInfo.MultiKeyStatusList = map[int]int{1: common.ChannelStatusManuallyDisabled}
	require.NoError(t, model.DB.Save(&channel).Error)
	assert.Equal(t, http.StatusBadRequest, distribute(&alternate, "default").Writer.Status())
	channel.ChannelInfo.MultiKeyStatusList = nil
	channel.BaseURL = common.GetPointer("https://changed.example.org")
	require.NoError(t, model.DB.Save(&channel).Error)
	assert.Equal(t, http.StatusBadRequest, distribute(&alternate, "default").Writer.Status())
}
