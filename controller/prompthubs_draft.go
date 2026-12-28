package controller

import (
	"errors"
	"math"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// The public task must belong to the same user, model, plugin and channel.
// Claim the preview only after normal client-key replay has had a chance to
// return the existing upgrade, but before pricing or making a provider POST.
func reservePromptHubsDraft(c *gin.Context, info *relaycommon.RelayInfo, channelID int) (*model.TaskSubmission, *dto.TaskError) {
	invalid := service.TaskErrorWrapperLocal(errors.New("a completed 480p draft of this model is required"), "invalid_draft", http.StatusBadRequest)
	tasks, _ := common.GetContextKeyType[[]*model.Task](c, constant.ContextKeyOriginTasks)
	if !info.HasVideoSubmissionReservation() || info.TaskSubmissionLeaseToken == "" ||
		len(tasks) != 1 || len(info.OriginTasks) != 1 || tasks[0] == nil {
		return nil, invalid
	}
	parent := tasks[0]
	execution := parent.PrivateData.Execution
	if !parent.IsPromptHubsS25() || parent.Platform != constant.TaskPlatformPromptHubsVideo ||
		execution == nil || execution.TaskPlugin == nil || execution.TaskPlugin.Key != constant.TaskPlatformPromptHubsVideo ||
		parent.UserId != info.UserId || parent.ChannelId != channelID || parent.ChannelId != common.GetContextKeyInt(c, constant.ContextKeyChannelId) ||
		parent.Properties.OriginModelName != info.OriginModelName || parent.Status != model.TaskStatusSuccess ||
		parent.PrivateData.UpstreamTaskID == "" || !parent.ResultRetrievable() {
		return nil, invalid
	}
	now := common.GetTimestamp()
	if parent.SubmitTime <= 0 || parent.SubmitTime > now {
		return nil, invalid
	}
	expiresAt := parent.SubmitTime + 7*24*60*60
	if now >= expiresAt {
		return nil, service.TaskErrorWrapperLocal(errors.New("this draft has expired"), "draft_expired", http.StatusGone)
	}
	var state struct {
		Draft            bool   `json:"draft"`
		Resolution       string `json:"resolution"`
		RequestedSeconds int    `json:"requestedSeconds"`
		HasVideo         *bool  `json:"hasVideo"`
	}
	if common.Unmarshal(parent.PrivateData.PluginState, &state) != nil || !state.Draft || state.Resolution != "480p" ||
		state.RequestedSeconds < 4 || state.RequestedSeconds > 30 || state.HasVideo == nil {
		return nil, invalid
	}
	var receipt struct {
		Status  string  `json:"status"`
		Seconds float64 `json:"duration_seconds"`
	}
	// Match the plugin's Number.isInteger check, including e.g. 6.0.
	if common.Unmarshal(parent.Data, &receipt) == nil && receipt.Status == "completed" &&
		receipt.Seconds >= 4 && receipt.Seconds < float64(state.RequestedSeconds) && math.Trunc(receipt.Seconds) == receipt.Seconds {
		state.RequestedSeconds = int(receipt.Seconds)
	}

	// A pinned channel can still rotate keys. Recover its original slot and
	// compare the bound fingerprint before sending the private preview ID.
	unavailable := service.TaskErrorWrapperLocal(errors.New("the original draft service is unavailable"), "draft_unavailable", http.StatusServiceUnavailable)
	origin, err := model.CompletedTaskSubmission(parent.UserId, parent.TaskID)
	if err != nil || origin.ChannelID != channelID || origin.TokenID != parent.PrivateData.TokenId {
		return nil, unavailable
	}
	channel, err := model.GetChannelById(channelID, true)
	if err != nil || channel.Status != common.ChannelStatusEnabled || channel.Type != constant.ChannelTypeTaskPlugin {
		return nil, unavailable
	}
	if status, ok := channel.ChannelInfo.MultiKeyStatusList[origin.ChannelKeyIndex]; ok && status != common.ChannelStatusEnabled {
		return nil, unavailable
	}
	key, err := channel.GetKeyByIndex(origin.ChannelKeyIndex)
	if err != nil || key == "" || channel.GetBaseURL() != common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl) ||
		origin.ChannelFingerprint != model.TaskChannelFingerprint(origin.ScopeHash, channel.GetBaseURL(), key) {
		return nil, unavailable
	}

	claim, err := model.ClaimPromptHubsDraft(origin, info.PublicTaskID, info.TaskSubmissionLeaseToken, expiresAt)
	if err != nil {
		return nil, unavailable
	}
	if claim == nil {
		return nil, service.TaskErrorWrapperLocal(errors.New("this draft already has an upgrade submission"), "draft_already_used", http.StatusConflict)
	}
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, origin.ChannelKeyIndex)
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, channel.ChannelInfo.IsMultiKey)
	info.OriginTasks[0].Data = nil
	info.OriginTasks[0].DraftState = map[string]any{
		"draft": true, "resolution": state.Resolution, "requestedSeconds": state.RequestedSeconds, "hasVideo": *state.HasVideo,
	}
	return claim, nil
}

// A timeout, duplicate conflict, malformed success or lost receipt might
// already represent a billable job, even if the local charge is refunded.
func promptHubsDraftRejected(err *dto.TaskError) bool {
	if err == nil || err.NoRetry || err.LocalError || (err.Code != "fail_to_fetch_task" && err.Code != "insufficient_quota") {
		return false
	}
	switch err.StatusCode {
	case 400, 401, 402, 403, 404, 405, 413, 415, 422, 429:
		return true
	}
	return false
}
