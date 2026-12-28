package service

import (
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptHubsCallbackPrivacy(t *testing.T) {
	configureSSRFTestFetchSetting(t)
	task := &model.Task{
		TaskID: "task_public", Platform: constant.TaskPlatformPromptHubsVideo, Status: model.TaskStatusFailure,
		FailReason: "private-error", Data: []byte(`{"balance":77,"error":"private-error"}`),
		Properties:  model.Properties{OriginModelName: "public", UpstreamModelName: constant.PromptHubsS25Model},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: "private-id", Key: "private-key", PluginState: []byte(`{"callbackUrl":"https://notify.example/complete?secret=X"}`)},
	}
	req := promptHubsCallbackRequest(task)
	require.NotNil(t, req)
	assert.Equal(t, http.MethodPost, req.Method)
	assert.Empty(t, req.Header.Get("Authorization"))
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "task_public")
	assert.Contains(t, string(raw), "video_generation_failed")
	for _, field := range []string{"private-", "balance", "notify.example", "secret", constant.PromptHubsS25Model} {
		assert.NotContains(t, string(raw), field)
	}
	task.Status = model.TaskStatusInProgress
	assert.Nil(t, promptHubsCallbackRequest(task))
	task.Status = model.TaskStatusSuccess
	task.Properties.UpstreamModelName = "muse-video-2-稳定"
	assert.Nil(t, promptHubsCallbackRequest(task))
	task.Properties.UpstreamModelName = constant.PromptHubsS25Model
	task.Platform = "sora"
	assert.Nil(t, promptHubsCallbackRequest(task))
	task.Platform = constant.TaskPlatformPromptHubsVideo
	system_setting.GetFetchSetting().AllowPrivateIp = true
	for _, target := range []string{"http://notify.example/", "https://localhost:9999/", "https://127.0.0.1/", "https://[::1]/", "https://user@notify.example/"} {
		task.PrivateData.PluginState, err = common.Marshal(map[string]string{"callbackUrl": target})
		require.NoError(t, err)
		assert.Nil(t, promptHubsCallbackRequest(task), target)
	}
}
