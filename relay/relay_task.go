package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	Platform       constant.TaskPlatform
	Quota          int
	ClientResponse *TaskClientResponse
	PollingConfig  *model.TaskPollingConfig
	//PerCallPrice   types.PriceData
}

type TaskClientResponse struct {
	StatusCode int
	Header     http.Header
}

// ResolveOriginTask 处理基于已有任务的提交（remix / continuation）：
// 查找原始任务、从中提取模型名称、将渠道锁定到原始任务的渠道
// （通过 info.LockedChannel，重试时复用同一渠道并轮换 key），
// 以及提取 OtherRatios（时长、分辨率）。
// 该函数在控制器的重试循环之前调用一次，其结果通过 info 字段和上下文持久化。
func ResolveOriginTask(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	// 检测 remix action
	path := c.Request.URL.Path
	if strings.Contains(path, "/v1/videos/") && strings.HasSuffix(path, "/remix") {
		info.Action = constant.TaskActionRemix
	}

	// 提取 remix 任务的 video_id
	if info.Action == constant.TaskActionRemix {
		videoID := c.Param("video_id")
		if strings.TrimSpace(videoID) == "" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("video_id is required"), "invalid_request", http.StatusBadRequest)
		}
		info.OriginTaskID = videoID
	}

	if info.OriginTaskID == "" {
		return nil
	}

	// 查找原始任务
	originTask, exist, err := model.GetByTaskId(info.UserId, info.OriginTaskID)
	if err != nil {
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError)
	}
	if !exist || originTask.Platform.IsFluxPort() {
		return service.TaskErrorWrapperLocal(errors.New("task_origin_not_exist"), "task_not_exist", http.StatusBadRequest)
	}

	if originTask.HasUnsupportedVideoProtocol() {
		return service.TaskErrorWrapperLocal(errors.New("video protocol is no longer supported"), "unsupported_video_protocol", http.StatusGone)
	}

	// 从原始任务推导模型名称
	if info.OriginModelName == "" {
		if originTask.Properties.OriginModelName != "" {
			info.OriginModelName = originTask.Properties.OriginModelName
		} else if originTask.Properties.UpstreamModelName != "" {
			info.OriginModelName = originTask.Properties.UpstreamModelName
		} else {
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			if m, ok := taskData["model"].(string); ok && m != "" {
				info.OriginModelName = m
			}
		}
	}

	// 锁定到原始任务的渠道（重试时复用同一渠道，轮换 key）
	ch, err := model.GetChannelById(originTask.ChannelId, true)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "channel_not_found", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "task_channel_disable", http.StatusBadRequest)
	}
	if info.Action == constant.TaskActionRemix && !model.IsSupportedVideoProtocol(ch.GetOtherSettings().VideoProtocol) {
		return service.TaskErrorWrapperLocal(errors.New("unsupported video protocol"), "unsupported_video_protocol", http.StatusBadRequest)
	}
	info.LockedChannel = ch

	if originTask.ChannelId != info.ChannelId {
		key, _, newAPIError := ch.GetNextEnabledKey()
		if newAPIError != nil {
			return service.TaskErrorWrapper(newAPIError, "channel_no_available_key", newAPIError.StatusCode)
		}
		common.SetContextKey(c, constant.ContextKeyChannelKey, key)
		common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, ch.GetBaseURL())
		common.SetContextKey(c, constant.ContextKeyChannelId, originTask.ChannelId)

		info.ChannelBaseUrl = ch.GetBaseURL()
		info.ChannelId = originTask.ChannelId
		info.ChannelType = ch.Type
		info.ApiKey = key
	}

	// 提取 remix 参数（时长、分辨率 → OtherRatios）
	if info.Action == constant.TaskActionRemix {
		if originTask.PrivateData.BillingContext != nil {
			info.TaskVideoResolution = originTask.PrivateData.BillingContext.VideoResolution
			// 新的 remix 逻辑：直接从原始任务的 BillingContext 中提取 OtherRatios（如果存在）
			for s, f := range originTask.PrivateData.BillingContext.OtherRatios {
				info.PriceData.AddOtherRatio(s, f)
			}
		} else {
			// 旧的 remix 逻辑：直接从 task data 解析 seconds 和 size（如果存在）
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			secondsStr, _ := taskData["seconds"].(string)
			seconds, _ := strconv.Atoi(secondsStr)
			if seconds <= 0 {
				seconds = 4
			}
			// 历史任务数据可能包含未经校验的时长，作为计费乘数前必须钳制
			if seconds > relaycommon.MaxTaskDurationSeconds {
				seconds = relaycommon.MaxTaskDurationSeconds
			}
			sizeStr, _ := taskData["size"].(string)
			info.PriceData.AddOtherRatio("seconds", float64(seconds))
			info.PriceData.AddOtherRatio("size", 1)
			if sizeStr == "1792x1024" || sizeStr == "1024x1792" {
				info.PriceData.AddOtherRatio("size", 1.666667)
			}
		}
	}

	return nil
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（仅首次）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 控制器负责 defer Refund 和成功后 Settle。
func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (*TaskSubmitResult, *dto.TaskError) {
	info.InitChannelMeta(c)
	// 1. 确定 platform → 创建适配器 → 验证请求
	platform := constant.TaskPlatform(c.GetString("platform"))
	isTripo := info.RelayMode == relayconstant.RelayModeTripo3DSubmit
	if info.RelayMode == relayconstant.RelayModeVideoSubmit && !model.IsSupportedVideoProtocol(info.ChannelOtherSettings.VideoProtocol) {
		return nil, service.TaskErrorWrapperLocal(errors.New("unsupported video protocol"), "unsupported_video_protocol", http.StatusBadRequest)
	}
	isFluxVideo := info.RelayMode == relayconstant.RelayModeVideoSubmit && model.IsFluxPortVideoChannel(info.ChannelType, info.ChannelOtherSettings)
	if isFluxVideo {
		platform = constant.TaskPlatformFluxPortVideo
	}
	if isTripo {
		if !info.ChannelOtherSettings.AsyncImageEnabled || model.AsyncImageProvider(info.ChannelOtherSettings) != relaykitdto.AsyncImageProviderFluxPort {
			return nil, service.TaskErrorWrapperLocal(errors.New("Tripo3D requires a FluxPort channel"), "tripo3d_not_supported", http.StatusBadRequest)
		}
		platform = constant.TaskPlatformTripo3D
	}
	if info.RelayMode == relayconstant.RelayModeImageSubmit {
		if !info.ChannelOtherSettings.AsyncImageEnabled {
			return nil, service.TaskErrorWrapperLocal(errors.New("asynchronous image generation is disabled for the selected channel"), "async_image_not_supported", http.StatusBadRequest)
		}
		switch model.AsyncImageProvider(info.ChannelOtherSettings) {
		case relaykitdto.AsyncImageProviderAli:
			platform = constant.TaskPlatformAsyncImageAli
		case relaykitdto.AsyncImageProviderFluxPort:
			platform = constant.TaskPlatformFluxPort
		case relaykitdto.AsyncImageProviderNewAPI:
			platform = constant.TaskPlatformAsyncImageNewAPI
		default:
			return nil, service.TaskErrorWrapperLocal(errors.New("invalid asynchronous image protocol"), "async_image_not_supported", http.StatusBadRequest)
		}
	}
	if platform == "" {
		platform = GetTaskPlatform(c)
	}
	adaptor := GetTaskAdaptor(platform)
	if adaptor == nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid api platform: %s", platform), "invalid_api_platform", http.StatusBadRequest)
	}
	adaptor.Init(info)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	// 2.5 应用渠道的模型映射（与同步任务对齐）
	info.OriginModelName = modelName
	info.UpstreamModelName = modelName
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
	}
	if info.RelayMode == relayconstant.RelayModeImageSubmit && !model.ChannelMetadataSupportsAsyncImage(
		info.ChannelType,
		info.ChannelBaseUrl,
		info.ChannelOtherSettings,
		info.UpstreamModelName,
	) {
		return nil, service.TaskErrorWrapperLocal(errors.New("the selected channel does not support native asynchronous image generation for this model"), "async_image_not_supported", http.StatusBadRequest)
	}
	if validator, ok := adaptor.(channel.MappedTaskRequestValidator); ok {
		if taskErr := validator.ValidateMappedTaskRequest(c, info); taskErr != nil {
			return nil, taskErr
		}
	}
	if fp, ok := adaptor.(*fluxport.TaskAdaptor); ok {
		if id := fp.ParentTaskID(); id != "" {
			parent, found := common.GetContextKeyType[*model.Task](c, constant.ContextKeyFluxPortParent)
			if !found || parent.TaskID != id || parent.UserId != info.UserId ||
				parent.ChannelId != info.ChannelId || parent.PrivateData.Key != info.ApiKey ||
				parent.Properties.UpstreamModelName != info.UpstreamModelName {
				return nil, service.TaskErrorWrapperLocal(errors.New("invalid parent image task"), "invalid_parent_task", http.StatusBadRequest)
			}
			if err := fp.BindParent(parent); err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "invalid_image_action", http.StatusBadRequest)
			}
		}
		info.ImageOperation = fp.Operation()
	}
	if isTripo || info.RelayMode == relayconstant.RelayModeImageSubmit {
		if billing_setting.GetBillingMode(info.OriginModelName) == billing_setting.BillingModeTieredExpr {
			return nil, service.TaskErrorWrapperLocal(errors.New("tiered expression billing is not supported for this asynchronous task"), "async_image_billing_not_supported", http.StatusBadRequest)
		}
		meta := info.Request.GetTokenCountMeta()
		if meta == nil {
			return nil, service.TaskErrorWrapperLocal(errors.New("image token metadata is unavailable"), "invalid_image_request", http.StatusBadRequest)
		}
		if setting.ShouldCheckPromptSensitive() {
			if contains, _ := service.CheckSensitiveText(meta.CombineText); contains {
				return nil, service.TaskErrorWrapperLocal(errors.New("prompt contains sensitive words"), "sensitive_words_detected", http.StatusBadRequest)
			}
		}
	}

	// 3. 预生成公开 task ID（仅首次）
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}

	// 4. 价格计算：基础模型价格
	info.OriginModelName = modelName
	if info.Action != constant.TaskActionRemix {
		info.TaskVideoResolution = ""
	}
	if info.RelayMode != relayconstant.RelayModeImageSubmit {
		if provider, ok := adaptor.(channel.TaskVideoResolutionProvider); ok {
			resolution, resolutionErr := provider.VideoBillingResolution(c, info)
			if resolutionErr != nil {
				return nil, service.TaskErrorWrapperLocal(resolutionErr, "invalid_video_resolution", http.StatusBadRequest)
			}
			info.TaskVideoResolution = billing_setting.NormalizeVideoResolution(resolution)
		}
	}
	priceData := info.PriceData
	var err error
	if info.RelayMode == relayconstant.RelayModeImageSubmit {
		meta := info.Request.GetTokenCountMeta()
		promptTokens, countErr := service.EstimateRequestToken(c, meta, info)
		if countErr != nil {
			return nil, service.TaskErrorWrapper(countErr, "count_token_failed", http.StatusInternalServerError)
		}
		info.SetEstimatePromptTokens(promptTokens)
		priceData, err = helper.ModelPriceHelper(c, info, promptTokens, meta)
		if err == nil && !priceData.UsePrice {
			priceData.Quota = priceData.QuotaToPreConsume
		}
	} else {
		priceData, err = helper.ModelPriceHelperPerCall(c, info)
	}
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest)
	}
	if isFluxVideo && !priceData.UsePrice {
		return nil, service.TaskErrorWrapperLocal(errors.New("configure a fixed video price for the FluxPort model"), "model_price_error", http.StatusBadRequest)
	}
	if isTripo && !priceData.UsePrice {
		return nil, service.TaskErrorWrapperLocal(errors.New("configure a per-call price for the Tripo3D model"), "model_price_error", http.StatusBadRequest)
	}
	info.PriceData = priceData

	// 5. 计费估算：让适配器根据用户请求提供 OtherRatios（时长、分辨率等）
	//    必须在 ModelPriceHelperPerCall 之后调用（它会重建 PriceData）。
	//    ResolveOriginTask 可能已在 remix 路径中预设了 OtherRatios，此处合并。
	estimatedRatios := taskBillingRatios(
		modelName,
		info.PriceData.UsePrice,
		adaptor.EstimateBilling(c, info),
	)
	if info.TaskResolutionPrice {
		estimatedRatios = billing_setting.FilterTaskBillingRatios(estimatedRatios, true, true)
		info.PriceData.ReplaceOtherRatios(billing_setting.FilterTaskBillingRatios(info.PriceData.OtherRatios(), true, true))
	}
	if len(estimatedRatios) > 0 {
		for k, v := range estimatedRatios {
			info.PriceData.AddOtherRatio(k, v)
		}
	}

	// 6. 将 OtherRatios 应用到基础额度（饱和转换，防止溢出成负数）
	if !common.StringsContains(constant.TaskPricePatches, modelName) {
		quota, clamp := taskQuotaFromPriceData(info.PriceData, float64(info.PriceData.Quota))
		info.PriceData.Quota = quota
		noteTaskQuotaClamp(info, clamp)
	}

	// 7. 预扣费（仅首次 — 重试时 info.Billing 已存在，跳过）
	if info.Billing == nil && !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(apiErr)
		}
	} else if info.Billing != nil && info.PriceData.Quota > info.Billing.GetPreConsumedQuota() {
		if reserveErr := info.Billing.Reserve(info.PriceData.Quota); reserveErr != nil {
			return nil, service.TaskErrorWrapperLocal(reserveErr, "reserve_task_quota_failed", http.StatusForbidden)
		}
		info.FinalPreConsumedQuota = info.Billing.GetPreConsumedQuota()
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "build_request_failed", http.StatusInternalServerError)
	}

	// 9. 发送请求
	info.DiscardUnsentSubmission = false
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		if isFluxVideo {
			return nil, service.TaskErrorWrapper(errors.New("FluxPort video submission could not be confirmed. Contact support with your request ID before resubmitting."), "video_submission_uncertain", http.StatusBadGateway)
		}
		return nil, service.TaskErrorWrapper(err, "do_request_failed", http.StatusInternalServerError)
	}
	if !platform.IsFluxPort() && resp != nil && (resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices) {
		responseBody, _ := io.ReadAll(resp.Body)
		return nil, service.TaskErrorWrapper(fmt.Errorf("%s", string(responseBody)), "fail_to_fetch_task", resp.StatusCode)
	}

	// 10. 返回 OtherRatios 给下游（header 必须在 DoResponse 写 body 之前设置）
	otherRatios := info.PriceData.OtherRatios()
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	ratiosJSON, _ := common.Marshal(otherRatios)
	c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))

	// 11. 解析响应
	upstreamTaskID, taskData, taskErr := adaptor.DoResponse(c, resp, info)
	if taskErr != nil {
		return nil, taskErr
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	adjustedRatios := taskBillingRatios(
		modelName,
		info.PriceData.UsePrice,
		adaptor.AdjustBillingOnSubmit(info, taskData),
	)
	if info.TaskResolutionPrice {
		adjustedRatios = billing_setting.FilterTaskBillingRatios(adjustedRatios, true, true)
	}
	if !common.StringsContains(constant.TaskPricePatches, modelName) && len(adjustedRatios) > 0 {
		if adjustedQuota, ok := recalcQuotaFromRatios(info, adjustedRatios); ok {
			// 基于调整后的 ratios 重新计算 quota
			finalQuota = adjustedQuota
			info.PriceData.ReplaceOtherRatios(adjustedRatios)
			info.PriceData.Quota = finalQuota
		}
	}
	var clientResponse *TaskClientResponse
	var pollingConfig *model.TaskPollingConfig
	if provider, ok := adaptor.(channel.TaskPollingConfigProvider); ok {
		pollingConfig, err = provider.TaskPollingConfig(upstreamTaskID)
		if err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "build_task_polling_config_failed", http.StatusInternalServerError)
		}
	}
	if info.RelayMode == relayconstant.RelayModeImageSubmit {
		clientResponse = &TaskClientResponse{
			StatusCode: http.StatusAccepted,
			Header: http.Header{
				"Location":    []string{fmt.Sprintf("/v1/images/generations/%s", info.PublicTaskID)},
				"Retry-After": []string{"5"},
			},
		}
	}

	if isTripo || isFluxVideo {
		// Persist and reserve exactly once before returning the native receipt.
		clientResponse = &TaskClientResponse{StatusCode: http.StatusAccepted}
	}

	return &TaskSubmitResult{
		UpstreamTaskID: upstreamTaskID,
		TaskData:       taskData,
		Platform:       platform,
		Quota:          finalQuota,
		ClientResponse: clientResponse,
		PollingConfig:  pollingConfig,
	}, nil
}

func taskBillingRatios(modelName string, usePrice bool, ratios map[string]float64) map[string]float64 {
	if len(ratios) == 0 || !usePrice || billing_setting.ShouldMultiplyTaskDuration(modelName) {
		return ratios
	}

	filtered := make(map[string]float64, len(ratios))
	for name, ratio := range ratios {
		if name != "seconds" {
			filtered[name] = ratio
		}
	}
	return filtered
}

// recalcQuotaFromRatios 根据 adjustedRatios 重新计算 quota。
// 公式: baseQuota × ∏(ratio) — 其中 baseQuota 是不含 OtherRatios 的基础额度。
func recalcQuotaFromRatios(info *relaycommon.RelayInfo, ratios map[string]float64) (int, bool) {
	// 从 PriceData 获取不含 OtherRatios 的基础价格
	baseQuota := info.PriceData.RemoveOtherRatiosFromFloat(float64(info.PriceData.Quota))
	priceData := info.PriceData
	if !priceData.ReplaceOtherRatios(ratios) {
		return 0, false
	}
	quota, clamp := taskQuotaFromPriceData(priceData, baseQuota)
	noteTaskQuotaClamp(info, clamp)
	return quota, true
}

func taskQuotaFromPriceData(priceData hosttypes.PriceData, fallbackBaseQuota float64) (int, *common.QuotaClamp) {
	baseQuota := fallbackBaseQuota
	if priceData.UsePrice {
		baseQuota = priceData.ModelPrice * common.QuotaPerUnit * priceData.GroupRatioInfo.GroupRatio
	}
	return common.QuotaFromFloatChecked(priceData.ApplyOtherRatiosToFloat(baseQuota))
}

// noteTaskQuotaClamp records the first quota saturation event onto the task's
// RelayInfo so LogTaskConsumption can surface it on the submit log's
// admin_info. First non-nil clamp wins.
func noteTaskQuotaClamp(info *relaycommon.RelayInfo, clamp *common.QuotaClamp) {
	if clamp == nil || info == nil {
		return
	}
	if info.QuotaClamp == nil {
		info.QuotaClamp = clamp
	}
}

var fetchRespBuilders = map[int]func(c *gin.Context) (respBody []byte, taskResp *dto.TaskError){
	relayconstant.RelayModeSunoFetchByID:  sunoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeSunoFetch:      sunoFetchRespBodyBuilder,
	relayconstant.RelayModeVideoFetchByID: videoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeImageFetch:     imageFetchByIDRespBodyBuilder,
}

func RelayTaskFetch(c *gin.Context, relayMode int) (taskResp *dto.TaskError) {
	respBuilder, ok := fetchRespBuilders[relayMode]
	if !ok {
		return service.TaskErrorWrapperLocal(errors.New("invalid_relay_mode"), "invalid_relay_mode", http.StatusBadRequest)
	}

	respBody, taskErr := respBuilder(c)
	if taskErr != nil {
		return taskErr
	}
	if len(respBody) == 0 {
		respBody = []byte("{\"code\":\"success\",\"data\":null}")
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, err := io.Copy(c.Writer, bytes.NewBuffer(respBody))
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "copy_response_body_failed", http.StatusInternalServerError)
		return
	}
	return
}

func imageFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskID := c.Param("task_id")
	if taskID == "" {
		return nil, service.TaskErrorWrapperLocal(errors.New("task_id is required"), "invalid_request", http.StatusBadRequest)
	}

	originTask, exist, err := model.GetByTaskId(c.GetInt("id"), taskID)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
	}
	if !exist || originTask.Action != constant.TaskActionImageGenerate {
		return nil, service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusNotFound)
	}

	adaptor := GetTaskAdaptor(originTask.Platform)
	if adaptor == nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid task platform: %s", originTask.Platform), "invalid_task_platform", http.StatusInternalServerError)
	}
	converter, ok := adaptor.(channel.OpenAIImageTaskConverter)
	if !ok {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("image task conversion is not implemented for platform %s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
	}
	if isTaskQuotaFailure(originTask) {
		// 图片适配器可能优先读取上游原始响应中的 error。
		originTask.Data = nil
		originTask.FailReason = common.UpstreamQuotaErrorMessage
	}
	respBody, err = converter.ConvertToOpenAIImageTask(originTask)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "convert_to_openai_image_task_failed", http.StatusInternalServerError)
	}
	return respBody, nil
}

func sunoFetchRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	userId := c.GetInt("id")
	var condition = struct {
		IDs    []any  `json:"ids"`
		Action string `json:"action"`
	}{}
	err := c.BindJSON(&condition)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "invalid_request", http.StatusBadRequest)
		return
	}
	var tasks []any
	if len(condition.IDs) > 0 {
		taskModels, err := model.GetByTaskIds(userId, condition.IDs)
		if err != nil {
			taskResp = service.TaskErrorWrapper(err, "get_tasks_failed", http.StatusInternalServerError)
			return
		}
		for _, task := range taskModels {
			if task.Platform == constant.TaskPlatformTripo3D || task.Platform == constant.TaskPlatformFluxPortVideo {
				continue
			}
			tasks = append(tasks, TaskModel2Dto(task, false))
		}
	} else {
		tasks = make([]any, 0)
	}
	respBody, err = common.Marshal(dto.TaskResponse[[]any]{
		Code: "success",
		Data: tasks,
	})
	return
}

func sunoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("id")
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist || originTask.Platform.IsFluxPort() {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask, false),
	})
	return
}

func videoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("task_id")
	if taskId == "" {
		taskId = c.GetString("task_id")
	}
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist || (originTask.Platform.IsFluxPort() && originTask.Platform != constant.TaskPlatformFluxPortVideo) {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	if originTask.HasUnsupportedVideoProtocol() {
		return nil, service.TaskErrorWrapperLocal(errors.New("video protocol is no longer supported"), "unsupported_video_protocol", http.StatusGone)
	}

	isOpenAIVideoAPI := strings.HasPrefix(c.Request.RequestURI, "/v1/videos/")

	// FluxPort clients read the persisted snapshot. Gemini and Vertex
	// retain their realtime lookup when supported.
	if originTask.Platform == constant.TaskPlatformFluxPortVideo {
		if originTask.PrivateData.TokenId != common.GetContextKeyInt(c, constant.ContextKeyTokenId) {
			return nil, service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusNotFound)
		}
		c.Header("Cache-Control", "private, no-store")
		if retry := fluxport.VideoRetryAfter(originTask); retry != "" {
			c.Header("Retry-After", retry)
		}
	} else if realtimeResp := tryRealtimeFetch(c.Request.Context(), originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		adaptor := GetTaskAdaptor(originTask.Platform)
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		converter, ok := adaptor.(channel.OpenAIVideoConverter)
		if !ok {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		}
		if isTaskQuotaFailure(originTask) {
			// 视频适配器可能直接透传上游响应，只返回公开任务信息。
			video := relaykitdto.NewOpenAIVideo()
			video.ID = originTask.TaskID
			video.Model = originTask.Properties.OriginModelName
			video.Status = relaykitdto.VideoStatusFailed
			video.Progress = 100
			video.CreatedAt = originTask.CreatedAt
			video.CompletedAt = originTask.FinishTime
			video.Error = &relaykitdto.OpenAIVideoError{Code: "upstream_error", Message: common.UpstreamQuotaErrorMessage}
			respBody, err = common.Marshal(video)
		} else {
			respBody, err = converter.ConvertToOpenAIVideo(originTask)
		}
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "convert_to_openai_video_failed", http.StatusInternalServerError)
		}
		return respBody, nil
	}

	// 通用 TaskDto 格式
	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask, false),
	})
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
	}
	return
}

// tryRealtimeFetch 尝试从上游实时拉取 Gemini/Vertex 任务状态。
// 仅当渠道类型为 Gemini 或 Vertex 时触发；其他渠道或出错时返回 nil。
// 当非 OpenAI Video API 时，还会构建自定义格式的响应体。
func tryRealtimeFetch(ctx context.Context, task *model.Task, isOpenAIVideoAPI bool) []byte {
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi && channelModel.Type != constant.ChannelTypeGemini {
		return nil
	}

	baseURL := constant.ChannelBaseURLs[channelModel.Type]
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(channelModel.Type)))
	if adaptor == nil {
		return nil
	}

	resp, err := adaptor.FetchTask(baseURL, channelModel.Key, map[string]any{
		"task_id": task.GetUpstreamTaskID(),
		"action":  task.Action,
	}, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	ti, err := adaptor.ParseTaskResult(body)
	if err != nil || ti == nil {
		return nil
	}

	snap := task.Snapshot()
	service.MergeTaskBillingRatios(task, ti.BillingRatios)

	// 将上游最新状态更新到 task
	if ti.Status != "" {
		task.Status = model.TaskStatus(ti.Status)
	}
	if ti.Progress != "" {
		task.Progress = ti.Progress
	}
	switch task.Status {
	case model.TaskStatusSuccess:
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = time.Now().Unix()
		}
	case model.TaskStatusFailure:
		task.Progress = taskcommon.ProgressComplete
		task.FailReason = ti.Reason
		if task.FinishTime == 0 {
			task.FinishTime = time.Now().Unix()
		}
	}
	if strings.HasPrefix(ti.Url, "data:") {
		// data: URI — kept in Data, not ResultURL
	} else if ti.Url != "" {
		task.PrivateData.ResultURL = ti.Url
	} else if task.Status == model.TaskStatusSuccess {
		// No URL from adaptor — construct proxy URL using public task ID
		task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
	}

	if !snap.Equal(task.Snapshot()) {
		won, updateErr := task.UpdateWithStatus(snap.Status)
		if updateErr != nil {
			logger.LogError(ctx, fmt.Sprintf("realtime task update failed for %s: %s", task.TaskID, updateErr.Error()))
		} else if won && (task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure) {
			service.FinalizeTaskTerminalState(ctx, adaptor, task, ti)
		}
	}

	// 统一由调用者处理 OpenAI 格式和额度错误，避免把失败原因当作 URL 透传。
	if isOpenAIVideoAPI || isTaskQuotaFailure(task) {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(body)
	out := map[string]any{
		"error":    nil,
		"format":   format,
		"metadata": nil,
		"status":   mapTaskStatusToSimple(task.Status),
		"task_id":  task.TaskID,
		"url":      task.GetResultURL(),
	}
	respBody, _ := common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: out,
	})
	return respBody
}

// detectVideoFormat 从 Gemini/Vertex 原始响应中探测视频格式
func detectVideoFormat(rawBody []byte) string {
	var raw map[string]any
	if err := common.Unmarshal(rawBody, &raw); err != nil {
		return "mp4"
	}
	respObj, ok := raw["response"].(map[string]any)
	if !ok {
		return "mp4"
	}
	vids, ok := respObj["videos"].([]any)
	if !ok || len(vids) == 0 {
		return "mp4"
	}
	v0, ok := vids[0].(map[string]any)
	if !ok {
		return "mp4"
	}
	mt, ok := v0["mimeType"].(string)
	if !ok || mt == "" || strings.Contains(mt, "mp4") {
		return "mp4"
	}
	return mt
}

// mapTaskStatusToSimple 将内部 TaskStatus 映射为简化状态字符串
func mapTaskStatusToSimple(status model.TaskStatus) string {
	switch status {
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		return "queued"
	default:
		return "processing"
	}
}

func isTaskQuotaFailure(task *model.Task) bool {
	return task.Status == model.TaskStatusFailure && common.IsQuotaError(task.FailReason, string(task.Data))
}

func TaskModel2Dto(task *model.Task, isAdmin bool) *dto.TaskDto {
	result := &dto.TaskDto{
		ID:         task.ID,
		CreatedAt:  task.CreatedAt,
		UpdatedAt:  task.UpdatedAt,
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		UserId:     task.UserId,
		Group:      task.Group,
		ChannelId:  task.ChannelId,
		Quota:      task.Quota,
		Action:     task.Action,
		Status:     string(task.Status),
		FailReason: task.FailReason,
		ResultURL:  task.GetResultURL(),
		SubmitTime: task.SubmitTime,
		StartTime:  task.StartTime,
		FinishTime: task.FinishTime,
		Progress:   task.Progress,
		Properties: task.Properties,
		Username:   task.Username,
		Data:       task.Data,
	}
	if !isAdmin && task.Platform == constant.TaskPlatformFluxPort {
		// The raw provider receipt contains private task IDs and asset paths.
		result.Data, _ = (&fluxport.TaskAdaptor{}).ConvertToOpenAIImageTask(task)
		result.ResultURL = ""
	}
	if !isAdmin && task.Platform == constant.TaskPlatformFluxPortVideo {
		result.Data, _ = fluxport.VideoResponse(task)
		result.ResultURL = ""
		if task.Status == model.TaskStatusSuccess {
			if ready, _, err := fluxport.VideoAssetStatus(task.Data); err == nil && ready {
				result.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
			}
		}
	}
	if !isAdmin && task.Platform == constant.TaskPlatformTripo3D {
		result.Data, _ = fluxport.Tripo3DResponse(task)
		result.ResultURL = ""
	}
	if !isAdmin && isTaskQuotaFailure(task) {
		result.FailReason = common.UpstreamQuotaErrorMessage
		result.ResultURL = ""
		result.Data = nil
	}
	return result
}
