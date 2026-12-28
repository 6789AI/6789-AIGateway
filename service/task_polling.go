package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/MoeForge/moego/ojson"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"
)

// TaskPollingAdaptor 定义轮询所需的最小适配器接口，避免 service -> relay 的循环依赖
type TaskPollingAdaptor interface {
	Init(info *relaycommon.RelayInfo)
	FetchTask(baseURL string, key string, task *model.Task, proxy string) (*http.Response, error)
	ParseTaskResult(task *model.Task, resp *http.Response, body []byte) (*relaycommon.TaskInfo, error)
	// AdjustBillingOnComplete 在任务到达终态（成功/失败）时由轮询循环调用。
	// 返回正数触发差额结算（补扣/退还），返回 0 保持预扣费金额不变。
	AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int
}

// TaskBillingAdjuster is the billing subset shared by scheduled polling and
// user-triggered realtime task refreshes.
type TaskBillingAdjuster interface {
	AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int
}

type BatchTaskPollingAdaptor interface {
	TaskPollingAdaptor
	FetchMode() string
	FetchBatchTasks(baseURL, key string, tasks []*model.Task, proxy string) (*http.Response, error)
	ParseBatchResult(tasks []*model.Task, resp *http.Response, body []byte) (map[string]*BatchTaskResult, error)
}

const (
	pollClassOK           = "ok"
	pollClassOtherClient  = "other_client"
	pollClassNotFound     = "not_found"
	pollClassAuth         = "auth"
	pollClassTransient    = "transient"
	pollClassUnrecognized = "unrecognized"
	pollClassHookError    = "hook_error"
	pollClassTransport    = "transport_error"
)

type BatchTaskResult struct {
	TaskInfo   relaycommon.TaskInfo
	Action     string
	SubmitTime int64
	StartTime  int64
	FinishTime int64
	Data       any
}

// GetTaskAdaptorFunc 由 main 包注入，用于获取指定平台的任务适配器。
// 打破 service -> relay -> relay/channel -> service 的循环依赖。
var GetTaskAdaptorFunc func(platform constant.TaskPlatform) TaskPollingAdaptor

// ReportTaskFunc is injected by main: it hands a task that reached its final
// state to the request plugins' report hooks (requestplugin.ReportTask).
var ReportTaskFunc func(task *model.Task)

// reportFinalTask reports a task once, after its final state is stored and
// settled.
func reportFinalTask(task *model.Task) {
	NotifyPromptHubsVideo(task)
	if ReportTaskFunc != nil && task.PrivateData.RequestPlugins != nil {
		ReportTaskFunc(task)
	}
}

// sweepTimedOutTasks 在主轮询之前独立清理超时任务。
// 每次最多处理 100 条，剩余的下个周期继续处理。
// 使用 per-task CAS (UpdateWithStatus) 防止覆盖被正常轮询已推进的任务。
func sweepTimedOutTasks(ctx context.Context) {
	if constant.TaskTimeoutMinutes <= 0 {
		return
	}
	cutoff := time.Now().Unix() - int64(constant.TaskTimeoutMinutes)*60
	tasks := model.GetTimedOutUnfinishedTasks(cutoff, 100)
	if len(tasks) == 0 {
		return
	}

	reason := "Task timed out"
	legacyReason := "Task timed out (a task left by the old system is not refunded; contact the administrator)"
	now := time.Now().Unix()
	timedOutCount := 0

	for _, task := range tasks {
		isLegacy := task.SubmitTime > 0 && task.SubmitTime < model.TaskRefundLegacyCutoff

		oldStatus := task.Status
		task.Status = model.TaskStatusFailure
		task.Progress = "100%"
		task.FinishTime = now
		if isLegacy {
			task.FailReason = legacyReason
			// 旧系统任务明确不退款，随终态 CAS 一并清掉 quota，
			// 避免留下可再次退款的计费状态。
			task.Quota = 0
		} else {
			task.FailReason = reason
		}

		if !isLegacy && (task.Quota != 0 || task.PrivateData.PromotionRequestId != "") {
			task.PendingSettlementQuota = new(int)
		}
		won, err := task.UpdateWithStatus(oldStatus)
		if err != nil {
			logger.LogError(ctx, common.LogText("sweepTimedOutTasks CAS update error for task %s: %v", task.TaskID, err))
			continue
		}
		if !won {
			logger.LogInfo(ctx, common.LogText("sweepTimedOutTasks: task %s already transitioned, skip", task.TaskID))
			continue
		}
		timedOutCount++
		if task.PendingSettlementQuota != nil {
			settleFailedTask(ctx, task, nil)
		}
		reportFinalTask(task)
	}

	if timedOutCount > 0 {
		logger.LogInfo(ctx, common.LogText("sweepTimedOutTasks: timed out %d tasks", timedOutCount))
	}
}

// failTaskAndRefund atomically moves an unfinished task to FAILURE and, only
// after winning that status CAS, refunds its pending billing reservation. This
// keeps concurrent pollers from issuing duplicate refunds.
func failTaskAndRefund(ctx context.Context, task *model.Task, reason string) bool {
	if task == nil {
		return false
	}

	oldStatus := task.Status
	isLegacy := task.SubmitTime > 0 && task.SubmitTime < model.TaskRefundLegacyCutoff
	if isLegacy {
		reason = "Task failed"
	}
	now := time.Now().Unix()
	task.Status = model.TaskStatusFailure
	task.Progress = taskcommon.ProgressComplete
	task.FailReason = reason
	if task.FinishTime == 0 {
		task.FinishTime = now
	}
	if isLegacy {
		// Legacy tasks predate the automatic refund rollout. Clear the marker
		// together with the terminal transition so they cannot be refunded later.
		task.Quota = 0
	}

	if !isLegacy && (task.Quota != 0 || task.PrivateData.PromotionRequestId != "") {
		task.PendingSettlementQuota = new(int)
	}
	won, err := task.UpdateWithStatus(oldStatus)
	if err != nil {
		logger.LogError(ctx, common.LogText("failed to mark task %s as failure: %s", task.TaskID, err.Error()))
		return false
	}
	if !won {
		logger.LogInfo(ctx, common.LogText("task %s already transitioned, skip failure refund", task.TaskID))
		return false
	}

	if task.PendingSettlementQuota != nil {
		settleFailedTask(ctx, task, nil)
	}
	reportFinalTask(task)
	return true
}

// TaskPollSummary is the result recorded on an async_task_poll system task row,
// summarizing one polling pass.
type TaskPollSummary struct {
	UnfinishedTasks  int `json:"unfinished_tasks"`
	PlatformsScanned int `json:"platforms_scanned"`
	NullTasksFailed  int `json:"null_tasks_failed"`
}

// RunTaskPollingOnce performs one async-task (Suno/video) polling pass
// synchronously. It honors ctx cancellation (the system-task runner cancels it
// when the lease is lost) and, when report is non-nil, reports progress as
// (processedPlatforms, totalPlatforms). It returns immediately if the task
// adaptor factory has not been wired yet, to avoid a nil call during startup.
func RunTaskPollingOnce(ctx context.Context, report func(processed, total int)) TaskPollSummary {
	summary := TaskPollSummary{}
	if GetTaskAdaptorFunc == nil {
		return summary
	}
	if ctx == nil {
		ctx = context.Background()
	}

	common.SysLog(common.LogText("task progress polling started"))
	pending, err := model.PendingTaskSettlements(constant.TaskQueryLimit)
	if err != nil {
		logger.LogError(ctx, common.LogText("failed to read pending task settlements: %v", err))
	}
	for _, task := range pending {
		if ctx.Err() != nil {
			return summary
		}
		var adjustment *taskQuotaAdjustment
		if target := *task.PendingSettlementQuota; target != 0 {
			adjustment = &taskQuotaAdjustment{quota: target, reason: common.NewMessage("Adjusted by the channel adaptor")}
		}
		settleFailedTask(ctx, task, adjustment)
	}
	sweepTimedOutTasks(ctx)
	allTasks := model.GetAllUnFinishSyncTasks(constant.TaskQueryLimit)
	summary.UnfinishedTasks = len(allTasks)
	platformTask := make(map[constant.TaskPlatform][]*model.Task)
	for _, t := range allTasks {
		platform := t.Platform
		if t.VideoPlatform() == constant.TaskPlatformPromptHubsVideo {
			platform = constant.TaskPlatformPromptHubsVideo
		}
		if t.Action == constant.TaskActionImageGenerate && platform == constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeAli)) {
			platform = constant.TaskPlatformAsyncImageAli
		}
		platformTask[platform] = append(platformTask[platform], t)
	}

	totalPlatforms := len(platformTask)
	processedPlatforms := 0
	for platform, tasks := range platformTask {
		if ctx.Err() != nil {
			break
		}
		if report != nil {
			report(processedPlatforms, totalPlatforms)
		}
		processedPlatforms++
		if len(tasks) == 0 {
			continue
		}
		summary.PlatformsScanned++
		taskChannelM := make(map[int][]string)
		taskM := make(map[string]*model.Task)
		nullTasks := make([]*model.Task, 0)
		for _, task := range tasks {
			upstreamID := task.GetUpstreamTaskID()
			if upstreamID == "" {
				nullTasks = append(nullTasks, task)
				continue
			}
			// Neither provider IDs nor legacy public IDs are globally unique.
			// Only the database key identifies one submission across channels.
			lookupID := strconv.FormatInt(task.ID, 10)
			taskM[lookupID] = task
			taskChannelM[task.ChannelId] = append(taskChannelM[task.ChannelId], lookupID)
		}
		if len(nullTasks) > 0 {
			summary.NullTasksFailed += len(nullTasks)
			for _, task := range nullTasks {
				failTaskAndRefund(ctx, task, "Upstream task not found")
			}
		}
		if len(taskChannelM) == 0 {
			continue
		}

		DispatchPlatformUpdate(ctx, platform, taskChannelM, taskM)
	}
	if report != nil && ctx.Err() == nil {
		report(totalPlatforms, totalPlatforms)
	}
	common.SysLog(common.LogText("task progress polling finished"))
	return summary
}

// DispatchPlatformUpdate 按平台分发轮询更新
func DispatchPlatformUpdate(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) {
	if ctx == nil {
		ctx = context.Background()
	}
	if platform == constant.TaskPlatformMidjourney {
		// MJ 轮询由其自身处理，这里预留入口
		return
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if batchAdaptor, ok := adaptor.(BatchTaskPollingAdaptor); ok && batchAdaptor.FetchMode() == "batch" && platform != constant.TaskPlatformPromptHubsVideo {
		if err := UpdateBatchTasks(ctx, batchAdaptor, taskChannelM, taskM); err != nil {
			common.SysLog(common.LogText("UpdateBatchTasks fail: %s", err))
		}
		return
	}
	if err := UpdateVideoTasks(ctx, platform, taskChannelM, taskM); err != nil {
		common.SysLog(common.LogText("UpdateVideoTasks fail: %s", err))
	}
}

func UpdateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	for channelId, taskIds := range taskChannelM {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := updateBatchTasks(ctx, adaptor, channelId, taskIds, taskM)
		if err != nil {
			logger.LogError(ctx, common.LogText("channel #%d failed to update async tasks: %s", channelId, err.Error()))
		}
	}
	return nil
}

func updateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, common.LogText("channel #%d has %d unfinished tasks", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	ch, err := model.CacheGetChannel(channelId)
	if err != nil {
		common.SysLog(common.LogText("CacheGetChannel: %v", err))
		for _, lookupID := range taskIds {
			if t := taskM[lookupID]; t != nil && t.ChannelId == channelId {
				failTaskAndRefund(ctx, t, "Failed to get the channel information. Please contact the administrator")
			}
		}
		return err
	}
	proxy := ch.GetSetting().Proxy
	baseURL := ch.GetBaseURL()
	if baseURL == "" {
		baseURL = constant.GetChannelBaseURL(ch.Type)
	}
	// The channel type tells plugin adaptors whether the upstream is another
	// New API gateway, the same signal submission derives from the request.
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelType:     ch.Type,
		ChannelId:       ch.Id,
		ChannelBaseUrl:  baseURL,
		ChannelSetting:  ch.GetSetting(),
		HeadersOverride: ch.GetHeaderOverride(),
	}
	info.ApiKey = ch.Key
	adaptor.Init(info)
	// Plugin accounts resolve their current credential from the channel.
	// Static multi-key submissions must use the exact key that submitted them.
	type batchCredential struct{ account, key string }
	var credentials []batchCredential
	batches := make(map[batchCredential][]*model.Task)
	for _, lookupID := range taskIds {
		task := taskM[lookupID]
		if task == nil || task.ChannelId != channelId {
			continue
		}
		credential := batchCredential{account: task.PrivateData.CredentialAccount, key: ch.Key}
		if credential.account == "" && task.PrivateData.Key != "" {
			credential.key = task.PrivateData.Key
		}
		if _, ok := batches[credential]; !ok {
			credentials = append(credentials, credential)
		}
		batches[credential] = append(batches[credential], task)
	}
	var errs []error
	for _, credential := range credentials {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := pollTaskBatch(ctx, adaptor, channelId, baseURL, credential.key, proxy, batches[credential]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// pollTaskBatch sends one batch query for tasks and applies the results it
// returns for them.
func pollTaskBatch(ctx context.Context, adaptor BatchTaskPollingAdaptor, channelId int, baseURL, key, proxy string, tasks []*model.Task) error {
	// The batch protocol identifies each result by provider ID alone. If
	// that ID still collides within a credential, leave both rows pending.
	batch := make(map[string]*model.Task, len(tasks))
	for _, task := range tasks {
		id := task.GetUpstreamTaskID()
		if _, found := batch[id]; found {
			batch[id] = nil
			continue
		}
		batch[id] = task
	}
	if len(batch) != len(tasks) {
		unique := tasks[:0]
		for _, task := range tasks {
			if batch[task.GetUpstreamTaskID()] != nil {
				unique = append(unique, task)
			}
		}
		logger.LogWarn(ctx, common.LogText("channel #%d skipped %d tasks with ambiguous provider IDs", channelId, len(tasks)-len(unique)))
		tasks = unique
		if len(tasks) == 0 {
			return nil
		}
	}
	resp, err := adaptor.FetchBatchTasks(baseURL, key, tasks, proxy)
	if err != nil {
		common.SysLog(common.LogText("Get Task Do req error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		common.SysLog(common.LogText("Get Suno Task parse body error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, resp.StatusCode, err.Error())
	}
	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		for _, task := range tasks {
			if task != nil {
				logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, pollClassNotFound, task.PrivateData.PollFailures, resp.StatusCode, unrecognizedPollDetail("", responseBody)))
			}
		}
		return failTasksFromPoll(ctx, adaptor, tasks, "Upstream task not found")
	case pollClassAuth:
		logger.LogWarn(ctx, common.LogText("task poll auth failure channel_id=%d http=%d", channelId, resp.StatusCode))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransient, resp.StatusCode, "")
	}
	responseItems, err := adaptor.ParseBatchResult(tasks, resp, responseBody)
	if err != nil {
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassHookError, resp.StatusCode, err.Error())
	}
	for upstreamID, responseItem := range responseItems {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		task := batch[upstreamID]
		if task == nil || responseItem == nil || (responseItem.TaskInfo.TaskID != "" && responseItem.TaskInfo.TaskID != upstreamID) {
			logger.LogWarn(ctx, common.LogText("Batch task response ignored: unknown task_id=%s", upstreamID))
			continue
		}
		snap := task.Snapshot()
		httpClass := classifyPollHTTP(resp.StatusCode)
		parsedStatus := model.TaskStatus(responseItem.TaskInfo.Status)
		if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog(common.LogText("UpdateSunoTask task error: %s", err.Error()))
			}
			continue
		}
		if httpClass == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog(common.LogText("UpdateSunoTask task error: %s", err.Error()))
			}
			continue
		}
		if isNonTerminalPollStatus(parsedStatus) {
			task.PrivateData.PollFailures = 0
		}
		if len(responseItem.TaskInfo.PluginState) > 0 {
			task.PrivateData.PluginState = responseItem.TaskInfo.PluginState
		}
		task.Status = lo.If(parsedStatus != "", parsedStatus).Else(task.Status)
		task.FailReason = lo.If(responseItem.TaskInfo.Reason != "", responseItem.TaskInfo.Reason).Else(task.FailReason)
		task.SubmitTime = lo.If(responseItem.SubmitTime != 0, responseItem.SubmitTime).Else(task.SubmitTime)
		task.StartTime = lo.If(responseItem.StartTime != 0, responseItem.StartTime).Else(task.StartTime)
		task.FinishTime = lo.If(responseItem.FinishTime != 0, responseItem.FinishTime).Else(task.FinishTime)
		if responseItem.TaskInfo.Progress != "" {
			task.Progress = responseItem.TaskInfo.Progress
		}
		if responseItem.TaskInfo.Reason != "" || task.Status == model.TaskStatusFailure {
			logger.LogInfo(ctx, common.LogText("%s failed: %s", task.TaskID, task.FailReason))
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
		}
		if responseItem.TaskInfo.Status == model.TaskStatusSuccess {
			task.Progress = "100%"
		}
		MergeTaskBillingRatios(task, responseItem.TaskInfo.BillingRatios)
		if responseItem.Data != nil {
			task.SetData(responseItem.Data)
		} else if task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure {
			logger.LogWarn(ctx, common.LogText(
				"Batch task %s reached terminal status without data; preserving existing task data",
				task.TaskID,
			))
		}
		if responseItem.TaskInfo.Url != "" {
			task.PrivateData.ResultURL = responseItem.TaskInfo.Url
		}

		isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
		terminalTransition := isDone && snap.Status != task.Status
		var adjustment *taskQuotaAdjustment
		if terminalTransition {
			adjustment = planFailedTaskSettlement(adaptor, task, &responseItem.TaskInfo)
		}
		won, updateErr := task.UpdateWithStatus(snap.Status)
		if updateErr != nil {
			common.SysLog(common.LogText("UpdateSunoTask task error: %s", updateErr.Error()))
			continue
		}
		if !won {
			logger.LogWarn(ctx, common.LogText("Batch task %s already transitioned by another process, skip billing", task.TaskID))
			continue
		}
		if terminalTransition {
			finalizePolledTask(ctx, adaptor, task, &responseItem.TaskInfo, adjustment)
		}
	}
	return nil
}

// UpdateVideoTasks 按渠道更新所有视频任务
func UpdateVideoTasks(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	channelIDs := make([]int, 0, len(taskChannelM))
	for channelID := range taskChannelM {
		channelIDs = append(channelIDs, channelID)
	}
	sort.Ints(channelIDs)

	var wg sync.WaitGroup
	for _, channelId := range channelIDs {
		taskIds := taskChannelM[channelId]
		if len(taskIds) == 0 {
			continue
		}
		taskIds = append([]string(nil), taskIds...)

		wg.Add(1)
		gopool.Go(func() {
			defer wg.Done()
			if err := updateVideoTasks(ctx, platform, channelId, taskIds, taskM); err != nil {
				logger.LogError(ctx, common.LogText("Channel #%d failed to update video async tasks: %s", channelId, err.Error()))
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func updateVideoTasks(ctx context.Context, platform constant.TaskPlatform, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, common.LogText("Channel #%d pending video tasks: %d", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	cacheGetChannel, err := model.CacheGetChannel(channelId)
	if err != nil && platform == constant.TaskPlatformPromptHubsVideo {
		// Only the polling pace is channel-wide. A channel cache miss must
		// not refund an accepted video or override its saved connection.
		cacheGetChannel = &model.Channel{Id: channelId, Type: constant.ChannelTypeTaskPlugin}
	} else if err != nil {
		if platform.UsesPollSchedule() {
			// A cache miss or temporary database error says nothing about
			// upstream completion. Retry later with the channel's proxy policy.
			return fmt.Errorf("%s channel temporarily unavailable: %w", platform, err)
		}
		reason := "Failed to get the channel information. Please contact the administrator"
		for _, lookupID := range taskIds {
			task := taskM[lookupID]
			if task == nil || task.ChannelId != channelId {
				continue
			}
			failTaskAndRefund(ctx, task, reason)
		}
		return fmt.Errorf("CacheGetChannel failed: %w", err)
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if adaptor == nil {
		return fmt.Errorf("video adaptor not found")
	}
	channelOtherSettings := cacheGetChannel.GetOtherSettings()
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelType:          cacheGetChannel.Type,
		ChannelId:            cacheGetChannel.Id,
		ChannelBaseUrl:       cacheGetChannel.GetBaseURL(),
		ChannelSetting:       cacheGetChannel.GetSetting(),
		HeadersOverride:      cacheGetChannel.GetHeaderOverride(),
		ChannelOtherSettings: channelOtherSettings,
	}
	info.ApiKey = cacheGetChannel.Key
	disablePollingSleep := channelOtherSettings.DisableTaskPollingSleep
	for i, taskId := range taskIds {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		taskOtherSettings := channelOtherSettings
		task := taskM[taskId]
		if task == nil || task.ChannelId != channelId {
			continue
		}
		if platform != constant.TaskPlatformPromptHubsVideo && task.Action != constant.TaskActionImageGenerate && platform != constant.TaskPlatformTripo3D {
			if cfg := task.PrivateData.PollingConfig; cfg != nil && cfg.VideoProtocol != "" {
				taskOtherSettings.VideoProtocol = cfg.VideoProtocol
			}
			if !model.IsSupportedVideoProtocol(taskOtherSettings.VideoProtocol) {
				logger.LogError(ctx, common.LogText("Skipping task %s on channel #%d with unsupported video protocol", task.TaskID, channelId))
				continue
			}
		}
		if platform != constant.TaskPlatformPromptHubsVideo {
			info.ChannelOtherSettings = taskOtherSettings
			adaptor.Init(info)
		}
		if err := updateVideoSingleTask(ctx, adaptor, cacheGetChannel, taskId, taskM); err != nil {
			logger.LogError(ctx, common.LogText("Failed to update video task %s: %s", taskId, err.Error()))
		}
		if disablePollingSleep || i == len(taskIds)-1 {
			continue
		}

		// sleep 1 second between tasks for this channel only.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return nil
}

const maxPollDelaySeconds = 7 * 24 * 60 * 60

// Tripo3DPollDelay accepts both forms of HTTP Retry-After. The provider
// recommends five seconds between polls and retains tasks for a week.
func Tripo3DPollDelay(header string, now time.Time) int64 {
	return fluxPortRetryAfter(header, now)
}

func fluxPortRetryAfter(header string, now time.Time) int64 {
	seconds, err := strconv.ParseInt(strings.TrimSpace(header), 10, 64)
	if err != nil {
		seconds = 0
		if date, parseErr := http.ParseTime(header); parseErr == nil {
			seconds = date.Unix() - now.Unix()
		}
	}
	return min(max(seconds, 5), maxPollDelaySeconds)
}

// NextTaskPollAt respects both forms of HTTP Retry-After and the longer
// FluxPort video hint. Deadlines are stored as whole Unix seconds.
func NextTaskPollAt(platform constant.TaskPlatform, header string, body []byte, now time.Time) int64 {
	seconds := fluxPortRetryAfter(header, now)
	if platform != constant.TaskPlatformFluxPortVideo {
		return now.Unix() + seconds
	}
	var hint struct {
		PollAfterMS int64 `json:"poll_after_ms"`
	}
	if len(body) > 0 && common.Unmarshal(body, &hint) == nil && hint.PollAfterMS > 0 {
		millis := min(hint.PollAfterMS, int64(maxPollDelaySeconds*1000))
		seconds = max(seconds, (millis+999)/1000)
	}
	// Do not truncate a fractional second and query earlier than allowed.
	return now.Add(time.Second-time.Nanosecond).Unix() + seconds
}

func updateVideoSingleTask(ctx context.Context, adaptor TaskPollingAdaptor, ch *model.Channel, taskId string, taskM map[string]*model.Task) (pollErr error) {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	baseURL := constant.GetChannelBaseURL(ch.Type)
	if ch.GetBaseURL() != "" {
		baseURL = ch.GetBaseURL()
	}
	proxy := ch.GetSetting().Proxy

	task := taskM[taskId]
	if task == nil {
		logger.LogError(ctx, common.LogText("Task %s not found in taskM", taskId))
		return fmt.Errorf("task %s not found", taskId)
	}
	key := ch.Key

	privateData := task.PrivateData
	if task.Platform == constant.TaskPlatformPromptHubsImage {
		if privateData.PollingConfig == nil || privateData.PollingConfig.URL == "" || privateData.Key == "" {
			return errors.New("image task has no saved connection")
		}
		baseURL = privateData.PollingConfig.URL
	}
	if privateData.Key != "" {
		key = privateData.Key
	}
	if task.VideoPlatform() == constant.TaskPlatformPromptHubsVideo {
		meta, err := task.PromptHubsVideoConnection()
		if err != nil {
			return err
		}
		adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: meta})
		baseURL, key, proxy = meta.ChannelBaseUrl, meta.ApiKey, meta.ChannelSetting.Proxy
	}
	snap := task.Snapshot()
	nextPollAt := snap.NextPollAt
	if task.Platform.UsesPollSchedule() {
		// A transport error, malformed reply or mismatched ID must back off
		// without replacing the last valid receipt or changing billing.
		defer func() {
			if pollErr != nil {
				if nextPollAt == snap.NextPollAt {
					nextPollAt = NextTaskPollAt(task.Platform, "", nil, time.Now())
				}
				task.NextPollAt = nextPollAt
				if err := task.ReschedulePoll(snap); err != nil {
					pollErr = errors.Join(pollErr, err)
				}
			}
		}()
	}
	resp, err := adaptor.FetchTask(baseURL, key, task, proxy)
	if err != nil {
		if task.Platform.UsesPollSchedule() {
			return fmt.Errorf("fetch task %s: %w", task.TaskID, err)
		}
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		if task.Platform.UsesPollSchedule() {
			nextPollAt = NextTaskPollAt(task.Platform, resp.Header.Get("Retry-After"), nil, time.Now())
			return fmt.Errorf("read task %s response: %w", task.TaskID, err)
		}
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, resp.StatusCode, err.Error())
	}

	if task.Platform.UsesPollSchedule() {
		nextPollAt = NextTaskPollAt(task.Platform, resp.Header.Get("Retry-After"), responseBody, time.Now())
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			// A failed lookup does not imply that generation itself failed.
			return fmt.Errorf("%s query returned HTTP %d for task %s", task.Platform, resp.StatusCode, taskId)
		}
	}
	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, pollClassNotFound, task.PrivateData.PollFailures, resp.StatusCode, unrecognizedPollDetail("", responseBody)))
		return failTaskFromPoll(ctx, adaptor, task, snap.Status, "Upstream task not found")
	case pollClassAuth:
		logger.LogWarn(ctx, common.LogText("task poll auth failure channel_id=%d task=%s http=%d", ch.Id, task.TaskID, resp.StatusCode))
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransient, resp.StatusCode, "")
	}

	taskResult := &relaycommon.TaskInfo{}
	// try parse as New API response format
	var responseItems taskdto.TaskResponse[model.Task]
	if !task.Platform.IsFluxPort() && task.Platform != constant.TaskPlatformPromptHubsImage && common.Unmarshal(responseBody, &responseItems) == nil && responseItems.IsSuccess() {
		t := responseItems.Data
		// A wrapped receipt skips the plugin's native task ID check. Never
		// settle or refund a PromptHubs video from another order's status.
		if task.VideoPlatform() == constant.TaskPlatformPromptHubsVideo && (t.TaskID == "" || t.TaskID != task.GetUpstreamTaskID()) {
			return fmt.Errorf("unverified video receipt for task %s", task.TaskID)
		}
		taskResult.TaskID = t.TaskID
		taskResult.Status = string(t.Status)
		taskResult.Url = t.GetResultURL()
		taskResult.Progress = t.Progress
		taskResult.Reason = t.FailReason
	} else if taskResult, err = adaptor.ParseTaskResult(task, resp, responseBody); err != nil {
		if task.Platform.UsesPollSchedule() {
			return fmt.Errorf("parse task %s: %w", task.TaskID, err)
		}
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassHookError, resp.StatusCode, err.Error())
	}
	if taskResult == nil {
		if task.Platform.UsesPollSchedule() {
			return fmt.Errorf("no result for task %s", task.TaskID)
		}
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail("", responseBody))
	}
	verifyID := task.Platform.IsFluxPort() && (task.Platform == constant.TaskPlatformFluxPort || taskResult.TaskID != "")
	if verifyID && taskResult.TaskID != task.GetUpstreamTaskID() {
		return fmt.Errorf("FluxPort returned an unexpected task ID for task %s", task.TaskID)
	}

	parsedStatus := model.TaskStatus(taskResult.Status)
	if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
		if task.Platform.UsesPollSchedule() {
			return fmt.Errorf("unrecognized status for task %s", task.TaskID)
		}
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}
	if classifyPollHTTP(resp.StatusCode) == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}

	return ApplyVideoTaskResult(ctx, adaptor, task, taskResult, responseBody, nextPollAt)
}

// ApplyVideoTaskResult gives realtime and scheduled queries one state
// transition and settlement path. Only the writer winning the status CAS
// can finalize billing. A later query cannot reopen a settled task.
func ApplyVideoTaskResult(ctx context.Context, adaptor TaskBillingAdjuster, task *model.Task, taskResult *relaycommon.TaskInfo, responseBody []byte, nextPollAt int64) error {
	if task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure {
		return nil
	}
	parsedStatus := model.TaskStatus(taskResult.Status)
	if !knownPollStatus(parsedStatus) {
		return fmt.Errorf("unrecognized status for task %s", task.TaskID)
	}
	snap := task.Snapshot()
	task.NextPollAt = nextPollAt
	if task.Platform == constant.TaskPlatformPromptHubsImage {
		// The plugin stores originals only in private state. A provider poll
		// can contain signed URLs, account information and unrelated usage.
		task.Data = nil
	} else {
		MergeTaskBillingRatios(task, taskResult.BillingRatios)
		task.Data = redactVideoResponseBody(responseBody)
	}
	if len(taskResult.PluginState) > 0 {
		task.PrivateData.PluginState = taskResult.PluginState
	}
	if isNonTerminalPollStatus(parsedStatus) {
		task.PrivateData.PollFailures = 0
	}

	now := time.Now().Unix()
	shouldFinalizeBilling := false

	task.Status = parsedStatus
	switch parsedStatus {
	case model.TaskStatusSubmitted:
		task.Progress = taskcommon.ProgressSubmitted
	case model.TaskStatusQueued:
		task.Progress = taskcommon.ProgressQueued
	case model.TaskStatusInProgress:
		task.Progress = taskcommon.ProgressInProgress
		if task.StartTime == 0 {
			task.StartTime = now
		}
	case model.TaskStatusSuccess:
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		if strings.HasPrefix(taskResult.Url, "data:") {
			// data: URI (e.g. Vertex base64 encoded video) — keep in Data, not in ResultURL
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		} else if taskResult.Url != "" {
			// Direct upstream URL (e.g. Kling, Ali, Doubao, etc.)
			task.PrivateData.ResultURL = taskResult.Url
		} else if task.Action == constant.TaskActionImageGenerate || task.Platform == constant.TaskPlatformTripo3D {
			// Image tasks keep their full ordered result set in Data. They do not
			// use the video content proxy fallback.
			task.PrivateData.ResultURL = ""
		} else {
			// No URL from adaptor — construct proxy URL using public task ID
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
		shouldFinalizeBilling = true
	case model.TaskStatusFailure:
		task.Status = model.TaskStatusFailure
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		task.FailReason = taskResult.Reason
		logger.LogInfo(ctx, common.LogText("Task %s failed: %s", task.TaskID, task.FailReason))
		taskResult.Progress = taskcommon.ProgressComplete
		shouldFinalizeBilling = true
	}
	if taskResult.Progress != "" {
		task.Progress = taskResult.Progress
	}

	isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
	var adjustment *taskQuotaAdjustment
	if isDone && snap.Status != task.Status {
		adjustment = planFailedTaskSettlement(adaptor, task, taskResult)
		won, err := task.UpdateFromSnapshot(snap)
		if err != nil {
			logger.LogError(ctx, common.LogText("UpdateWithStatus failed for task %s: %s", task.TaskID, err.Error()))
			shouldFinalizeBilling = false
		} else if !won {
			logger.LogWarn(ctx, common.LogText("Task %s CAS lost or no-op update, skip billing", task.TaskID))
			shouldFinalizeBilling = false
		}
	} else if !snap.Equal(task.Snapshot()) {
		if _, err := task.UpdateFromSnapshot(snap); err != nil {
			logger.LogError(ctx, common.LogText("Failed to update task %s: %s", task.TaskID, err.Error()))
		}
	} else {
		// No changes, skip update
		logger.LogDebug(ctx, "No update needed for task %s", task.TaskID)
	}

	if shouldFinalizeBilling {
		finalizePolledTask(ctx, adaptor, task, taskResult, adjustment)
	}

	return nil
}

// FinalizeTaskTerminalState also supports callers that already hold the
// terminal task. Pollers prepare the decision before their status CAS.
func FinalizeTaskTerminalState(ctx context.Context, adaptor TaskBillingAdjuster, task *model.Task, taskResult *relaycommon.TaskInfo) {
	finalizePolledTask(ctx, adaptor, task, taskResult, failedTaskAdjustment(adaptor, task, taskResult))
}

func finalizePolledTask(ctx context.Context, adaptor TaskBillingAdjuster, task *model.Task, taskResult *relaycommon.TaskInfo, adjustment *taskQuotaAdjustment) {
	perfmetrics.RecordTaskResult(task, taskResult)
	switch task.Status {
	case model.TaskStatusSuccess:
		settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)
		commitTaskPromotionUse(ctx, task)
	case model.TaskStatusFailure:
		settleFailedTask(ctx, task, adjustment)
	}
	reportFinalTask(task)
}

func failedTaskAdjustment(adaptor TaskBillingAdjuster, task *model.Task, result *relaycommon.TaskInfo) *taskQuotaAdjustment {
	if task.Status != model.TaskStatusFailure {
		return nil
	}
	if bc := task.PrivateData.BillingContext; bc != nil && (bc.TieredSnapshot != nil || bc.PerCallBilling) {
		return nil
	}
	return taskUsageAdjustment(adaptor, task, result)
}

// Failure is not always free. Freeze any billable usage before the terminal
// CAS so retries never call a plugin again or reprice against newer settings.
func planFailedTaskSettlement(adaptor TaskBillingAdjuster, task *model.Task, result *relaycommon.TaskInfo) *taskQuotaAdjustment {
	if task.Status != model.TaskStatusFailure {
		return nil
	}
	adjustment := failedTaskAdjustment(adaptor, task, result)
	target := 0
	if adjustment != nil {
		target = adjustment.quota
	}
	if task.Quota != target || task.PrivateData.PromotionRequestId != "" {
		task.PendingSettlementQuota = &target
	}
	return adjustment
}

func settleFailedTask(ctx context.Context, task *model.Task, adjustment *taskQuotaAdjustment) {
	done := false
	if adjustment == nil {
		done = RefundTaskQuota(ctx, task, task.FailReason)
	} else if refundTaskPromotionUse(ctx, task) {
		err := recalculateTaskQuota(ctx, task, adjustment.quota, adjustment.reason, adjustment.clamp)
		if err != nil {
			logger.LogError(ctx, common.LogText("task %s settlement pending: %v", task.TaskID, err))
		}
		done = err == nil
	}
	if err := task.FinishSettlement(done); err != nil {
		logger.LogError(ctx, common.LogText("failed to acknowledge task %s settlement: %v", task.TaskID, err))
	}
}

func redactVideoResponseBody(body []byte) []byte {
	// Only the redacted members change; the rest keeps the upstream bytes.
	if !ojson.ValidBytes(body) || !ojson.GetBytesNoCopy(body, "@this").IsObject() {
		return body
	}
	doc := ojson.NewDoc(body)
	if resp := ojson.GetBytesNoCopy(body, "response"); resp.IsObject() {
		_ = doc.Delete("response.bytesBase64Encoded")
		if video := resp.Get("video"); video.Type == ojson.String {
			_ = doc.Set("response.video", truncateBase64(video.Str))
		}
		if videos := resp.Get("videos"); videos.IsArray() {
			for i, video := range videos.Array() {
				if video.IsObject() {
					_ = doc.Delete(fmt.Sprintf("response.videos.%d.bytesBase64Encoded", i))
				}
			}
		}
	}
	if steps := ojson.GetBytesNoCopy(body, "steps"); steps.IsArray() {
		for i, step := range steps.Array() {
			parts := step.Get("content")
			if !parts.IsArray() {
				continue
			}
			for j, part := range parts.Array() {
				if part.Get("type").String() == "video" {
					_ = doc.Delete(fmt.Sprintf("steps.%d.content.%d.data", i, j))
				}
			}
		}
	}
	return doc.Bytes()
}

func truncateBase64(s string) string {
	const maxKeep = 256
	if len(s) <= maxKeep {
		return s
	}
	return s[:maxKeep] + "..."
}

// settleTaskBillingOnComplete 任务完成时的统一计费调整。
// 返回 true 表示用量结算路径已接管最终计费；失败任务仅在返回 false 时补做全额退款。
// 优先级：1. tiered snapshot → 2. adaptor 调整 → 3. token 重算。
//
// 表达式求值失败会保留预扣额度，因此也视为已接管，避免错误全退。
func settleTaskBillingOnComplete(ctx context.Context, adaptor TaskBillingAdjuster, task *model.Task, taskResult *relaycommon.TaskInfo) bool {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
		// 用量表达式结算只适用于成功任务；失败任务由调用方全额退款。
		if task.Status == model.TaskStatusFailure {
			return false
		}
		result, usageFacts, err := EvaluateTaskCompletionUsage(bc.TieredSnapshot, taskResult.UsageFacts)
		if err != nil {
			logger.LogWarn(ctx, common.LogText("task %s expression settlement failed, keeping the pre-consumed quota: %v", task.TaskID, err))
			return true
		}
		if result.Clamp != nil {
			logger.LogWarn(ctx, common.LogText("task %s expression settlement quota was clamped: %+v", task.TaskID, result.Clamp))
		}
		bc.TieredSnapshot.UsageFacts = usageFacts
		bc.TieredSnapshot.EstimatedTier = result.MatchedTier
		RecalculateTaskQuota(ctx, task, result.ActualQuotaAfterGroup, common.NewMessage("Settled by the task usage expression"), result.Clamp)
		return true
	}
	// 按次计费的成功任务保持预扣；失败任务由调用方全额退款。
	if bc := task.PrivateData.BillingContext; bc != nil && bc.PerCallBilling {
		if task.Status != model.TaskStatusFailure && len(taskBillingRatiosForContext(bc, taskResult.BillingRatios)) > 0 {
			multiplier := 1.0
			if priceData := taskBillingContextPriceData(bc); priceData != nil {
				multiplier = priceData.OtherRatioMultiplier()
			}
			actualQuota, clamp := common.QuotaFromFloatChecked(bc.ModelPrice * common.QuotaPerUnit * bc.GroupRatio * multiplier)
			RecalculateTaskQuota(ctx, task, actualQuota, common.NewMessage("Adjusted by the channel adaptor"), clamp)
			return true
		}
		logger.LogInfo(ctx, common.LogText("task %s is billed per request, skipping difference settlement", task.TaskID))
		return false
	}
	adjustment := taskUsageAdjustment(adaptor, task, taskResult)
	if adjustment == nil {
		return false
	}
	RecalculateTaskQuota(ctx, task, adjustment.quota, adjustment.reason, adjustment.clamp)
	return true
}

func taskUsageAdjustment(adaptor TaskBillingAdjuster, task *model.Task, taskResult *relaycommon.TaskInfo) *taskQuotaAdjustment {
	if actualQuota := adaptor.AdjustBillingOnComplete(task, taskResult); actualQuota > 0 {
		return &taskQuotaAdjustment{quota: actualQuota, reason: common.NewMessage("Adjusted by the channel adaptor")}
	}
	tokens := taskResult.TotalTokens
	if tokens == 0 {
		tokens = taskResult.CompletionTokens
	}
	return taskTokenAdjustment(task, tokens)
}

func classifyPollHTTP(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return pollClassOK
	case statusCode == http.StatusNotFound || statusCode == http.StatusGone:
		return pollClassNotFound
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return pollClassAuth
	case statusCode == http.StatusTooManyRequests || statusCode >= 500:
		return pollClassTransient
	case statusCode >= 400 && statusCode < 500:
		return pollClassOtherClient
	default:
		return pollClassTransient
	}
}

func knownPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress, model.TaskStatusSuccess, model.TaskStatusFailure:
		return true
	default:
		return false
	}
}

func isNonTerminalPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress:
		return true
	default:
		return false
	}
}

// unrecognizedPollDetail pairs the plugin's reason with a bounded copy of the
// upstream body so the WARN line is enough to diagnose a parser gap.
func unrecognizedPollDetail(reason string, body []byte) string {
	const maxBodyChars = 512
	redacted := string(redactVideoResponseBody(body))
	if len(redacted) > maxBodyChars {
		redacted = redacted[:maxBodyChars] + "…"
	}
	if strings.TrimSpace(reason) == "" {
		return "body=" + redacted
	}
	return reason + "; body=" + redacted
}

func recordPollFailure(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, class string, statusCode int, detail string) error {
	task.PrivateData.PollFailures++
	// TASK_POLL_MAX_FAILURES <= 0 disables the consecutive-failure cutoff, matching
	// TASK_TIMEOUT_MINUTES semantics; the 72h sweep (TASK_TIMEOUT_MINUTES default
	// 4320) remains the only backstop.
	giveUp := constant.TaskPollMaxFailures > 0 && task.PrivateData.PollFailures >= constant.TaskPollMaxFailures
	if giveUp || class == pollClassUnrecognized || class == pollClassHookError {
		// The redacted body is intentionally not persisted to Task.Data on these
		// paths, and the fail reason of a task that is given up is a fixed
		// sentence, so the WARN line is the only operator-visible copy of the
		// class, the status and what the plugin could not interpret.
		logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, class, task.PrivateData.PollFailures, statusCode, detail))
	}
	if giveUp {
		return failTaskFromPoll(ctx, adaptor, task, fromStatus, "Failed to query the upstream task status")
	}
	if _, err := task.UpdateWithStatus(fromStatus); err != nil {
		return err
	}
	return nil
}

func recordPollFailureForTasks(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, class string, statusCode int, detail string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := recordPollFailure(ctx, adaptor, task, task.Status, class, statusCode, detail); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func failTaskFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, reason string) error {
	now := time.Now().Unix()
	task.Status = model.TaskStatusFailure
	task.Progress = taskcommon.ProgressComplete
	if task.FinishTime == 0 {
		task.FinishTime = now
	}
	task.FailReason = reason
	result := relaycommon.FailTaskInfo(reason)
	adjustment := planFailedTaskSettlement(adaptor, task, result)
	won, err := task.UpdateWithStatus(fromStatus)
	if err != nil {
		return err
	}
	if !won {
		return nil
	}
	finalizePolledTask(ctx, adaptor, task, result, adjustment)
	return nil
}

func failTasksFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, reason string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := failTaskFromPoll(ctx, adaptor, task, task.Status, reason); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
