package relay

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// structuredTaskUpstreamError projects only fields the native presenter may
// see. Free-form upstream text must never enter a TaskError or its logs.
func structuredTaskUpstreamError(resp *http.Response) *dto.TaskUpstreamError {
	if resp == nil {
		return nil
	}
	upstream := &dto.TaskUpstreamError{Status: resp.StatusCode}
	if values := resp.Header.Values("Retry-After"); len(values) == 1 {
		value := strings.Trim(values[0], " \t")
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			upstream.RetryAfter = strconv.FormatUint(seconds, 10)
		} else if date, err := http.ParseTime(value); err == nil {
			upstream.RetryAfter = date.UTC().Format(http.TimeFormat)
		}
	}
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusUnprocessableEntity {
		return upstream
	}
	if resp.Body == nil {
		return upstream
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, jsplugin.MaxRejectedBodyBytes+1))
	if err != nil || len(body) > jsplugin.MaxRejectedBodyBytes {
		return upstream
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(body, &fields) != nil {
		return upstream
	}
	raw, present := fields["code"]
	if !present {
		var nested map[string]json.RawMessage
		if common.Unmarshal(fields["error"], &nested) != nil {
			return upstream
		}
		raw = nested["code"]
	}
	// An arbitrary identifier can itself be a credential. Only accept
	// signed 32-bit integers and a fixed vocabulary of public error names.
	if code, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32); err == nil {
		upstream.Code = int32(code)
	} else {
		var name string
		if common.Unmarshal(raw, &name) == nil {
			switch name {
			case "invalid_request_error", "invalid_parameter", "invalid_value", "content_policy_violation":
				upstream.Code = name
			}
		}
	}
	return upstream
}

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	ClientResponse any
	Platform       constant.TaskPlatform
	Quota          int
	PollingConfig  *model.TaskPollingConfig
	Immediate      *relaycommon.TaskInfo
	PluginState    []byte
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
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	if !exist || originTask.Platform.IsFluxPort() || originTask.Platform == constant.TaskPlatformPromptHubsImage || (info.Action == constant.TaskActionRemix && originTask.ProtectsVideoProvider()) {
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
			var taskData map[string]any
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
			return service.TaskErrorWrapper(newAPIError, "channel_no_available_key", newAPIError.StatusCode, common.UpstreamAddresses(c)...)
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
			var taskData map[string]any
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

// ApplyChannelPin copies plugin-declared origin-task facts from the prepare
// context onto RelayInfo and, when the resolved pin retries on the same
// channel, writes LockedChannel. ResolveOriginTask is unchanged.
func ApplyChannelPin(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if info == nil {
		return nil
	}
	if info.TaskRelayInfo == nil {
		info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	}
	if tasks, ok := common.GetContextKeyType[[]*model.Task](c, constant.ContextKeyOriginTasks); ok {
		refs := make([]relaycommon.OriginTaskRef, 0, len(tasks))
		for _, task := range tasks {
			if task == nil {
				continue
			}
			refs = append(refs, relaycommon.OriginTaskRef{
				TaskID:         task.TaskID,
				UpstreamTaskID: task.GetUpstreamTaskID(),
				Action:         task.Action,
				Status:         string(task.Status),
				Data:           append([]byte(nil), task.Data...),
			})
		}
		info.OriginTasks = refs
	}
	pin, found, _ := service.GetChannelConstraints(c).ResolvedPin()
	if !found || pin.RetryMode != dto.PinRetrySameChannel {
		return nil
	}
	ch, err := model.CacheGetChannel(pin.ChannelId)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "origin_task_channel_disabled", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "origin_task_channel_disabled", http.StatusBadRequest)
	}
	info.LockedChannel = ch
	return nil
}

// ApplyOriginTaskAffinity is the compatibility name for ApplyChannelPin.
func ApplyOriginTaskAffinity(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return ApplyChannelPin(c, info)
}

// A rejected video request can contain signed media, private job IDs or billing
// data. A parser error can also include the plugin source location. Use only
// host-defined codes for both the response and the error sent to report hooks.
// Operators can correlate the HTTP status and upstream request ID in the log.
func protectedVideoSubmissionError(status int, code string, uncertain bool) *dto.TaskError {
	message := "Video submission could not be confirmed. Check the original task before resubmitting."
	switch {
	case code == "insufficient_quota":
		message = common.UpstreamQuotaErrorMessage
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		message = "Video request rejected. Check the prompt, parameters and reference media."
	}
	return &dto.TaskError{
		Code: code, StatusCode: status, NoRetry: uncertain,
		Message: message, Error: fmt.Errorf("video submission failed (%s)", code),
	}
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（重试时补足差额）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 共享控制器编排负责未落库退款、最终额度预留、落库和结算。
func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (result *TaskSubmitResult, submitErr *dto.TaskError) {
	info.InitChannelMeta(c)

	// The attempt's late request plugins see the client body before it is
	// validated and priced; a changed body is decoded again.
	if changed, apiErr := requestplugin.TaskAttempt(c, info); apiErr != nil {
		return nil, requestplugin.TaskError(apiErr)
	} else if changed {
		if taskErr := middleware.RefreshTaskPluginRequest(c); taskErr != nil {
			return nil, taskErr
		}
	}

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
		case constant.TaskPlatformPromptHubsImage:
			platform = constant.TaskPlatformPromptHubsImage
		case relaykitdto.AsyncImageProviderNewAPI:
			platform = constant.TaskPlatformAsyncImageNewAPI
		default:
			return nil, service.TaskErrorWrapperLocal(errors.New("invalid asynchronous image protocol"), "async_image_not_supported", http.StatusBadRequest)
		}
	}
	if platform == "" {
		platform = GetTaskPlatform(c)
	}
	platform, adaptor := getTaskAdaptorForRequest(c, platform)
	protectedImage := platform == constant.TaskPlatformPromptHubsImage
	if protectedImage {
		// Only locally validated parameter errors and gateway account errors
		// may reach the user. Never relay a provider body, URL or hook trace.
		defer func() {
			if submitErr == nil {
				return
			}
			switch submitErr.Code {
			case "invalid_image_request", "async_task_polling_disabled", "request_cancelled":
				return
			case "model_price_error":
				submitErr = service.TaskErrorWrapperLocal(errors.New("Configure a fixed per-request price for this image model."), "model_price_error", http.StatusBadRequest)
			default:
				if !info.DiscardUnsentSubmission {
					submitErr = service.TaskErrorWrapperLocal(errors.New("Image submission could not be confirmed. Check the original request before resubmitting."), "image_submission_uncertain", http.StatusBadGateway)
				} else if submitErr.StatusCode != http.StatusForbidden && submitErr.StatusCode != http.StatusPaymentRequired {
					submitErr = service.TaskErrorWrapperLocal(errors.New("Image service unavailable. Contact support with your request ID."), "image_unavailable", submitErr.StatusCode)
				}
			}
		}()
	}
	if platform.ProtectsVideoProvider() {
		// Configuration and metering errors can include the plugin key, a
		// mapped model or hook output. Keep the code and retry policy but
		// don't pass that detail to the caller or the submission report.
		defer func() {
			if submitErr == nil {
				return
			}
			var message string
			switch submitErr.Code {
			case "invalid_api_platform", "task_plugin_disabled", "model_mapping_failed", "build_request_failed":
				message = "Video service unavailable. Contact support with your request ID."
			case "model_price_error":
				message = "Pricing is unavailable for this video model. Contact support with your request ID."
			case "plugin_usage_invalid", "invalid_video_resolution":
				message = "Check the requested video duration and resolution."
			case "build_task_polling_config_failed":
				message = "Video submission could not be confirmed. Check the original task before resubmitting."
				submitErr.NoRetry = true
			default:
				return
			}
			submitErr.Message, submitErr.Error = message, errors.New(message)
			submitErr.Data, submitErr.Upstream = nil, nil
		}()
	}
	if adaptor == nil {
		code, message := TaskPlatformUnavailableError(platform)
		return nil, service.TaskErrorWrapperLocal(errors.New(message), code, http.StatusBadRequest)
	}
	if platform == constant.TaskPlatformPromptHubsVideo && !model.ValidPromptHubsVideoConnection(info.ChannelMeta) {
		return nil, service.TaskErrorWrapperLocal(errors.New("invalid video service configuration"), "build_request_failed", http.StatusServiceUnavailable)
	}
	// buildSubmitRequest runs during validation and the unreleased plugin
	// contract exposes this host-generated id to that hook.
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}
	adaptor.Init(info)
	// Plugin submit hooks run during ValidateRequestAndSetAction and cache the
	// upstream body. OriginModelName is already seeded on that line (protocol
	// resolved_task_model, legacy submit, or GenRelayInfo original_model), so
	// map before validation. The empty-name CoverTaskActionToModelName
	// synthesis happens after validate and cannot move; skip the late block
	// when early mapping ran so a chain is never applied twice.
	mappedBeforeValidate := info.OriginModelName != ""
	if mappedBeforeValidate {
		info.UpstreamModelName = info.OriginModelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
	}
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	if !mappedBeforeValidate {
		info.OriginModelName = modelName
		info.UpstreamModelName = modelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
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
	// 4. 价格计算：基础模型价格。重试可能换了插件或渠道，每次尝试都重新定价，
	//    不沿用上一次尝试的表达式快照。
	info.OriginModelName = modelName
	if info.Action != constant.TaskActionRemix {
		info.TaskVideoResolution = ""
	}
	info.TieredBillingSnapshot = nil
	var priceData types.PriceData
	var err error
	pluginKey := c.GetString("task_plugin_key")
	pinnedValue, _ := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinnedPlugin, _ := pinnedValue.(jsplugin.PinnedPlugin)
	if pinnedPlugin.Plugin != nil {
		pluginKey = pinnedPlugin.Plugin.Meta.Key
	}
	exprStr, overridden, exists := billing_setting.ResolveTaskBillingExpr(pluginKey, modelName, info.UpstreamModelName)
	// All Prompt Hubs Seedance models meter output seconds by resolution.
	// Only the two 4k models have additional reference-video price tiers.
	// Never fall back to a fixed price or a seconds-only alias expression.
	promptHubsSeedance := platform == constant.TaskPlatformPromptHubsVideo && constant.IsPromptHubsSeedanceModel(info.UpstreamModelName)
	videoReferenceTiers := info.UpstreamModelName == constant.PromptHubsS20Model || info.UpstreamModelName == constant.PromptHubsS25Model
	if promptHubsSeedance {
		keys := billingexpr.UsedUsageKeys(exprStr)
		if !exists || !keys["seconds"] || !keys["resolution"] || keys["has_video"] != videoReferenceTiers {
			return nil, service.TaskErrorWrapperLocal(errors.New("video pricing does not match the model's usage tiers"), "model_price_error", http.StatusBadRequest)
		}
	}
	useTiered := exists || billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr
	// A plugin that also relays the model charges its chat requests with the
	// model-level price. Its tasks share only a per-call price or a usage
	// expression; any other price would charge them a chat price.
	relaysModel := pinnedPlugin.Plugin != nil && pinnedPlugin.Plugin.Meta.RelaysModel(modelName)
	if exists && !billing_setting.TaskPriceExpr(exprStr, overridden, relaysModel) {
		err = errors.New(i18n.T(c, i18n.MsgRelayTaskPriceNotConfigured, map[string]any{"Model": modelName, "Plugin": pluginKey}))
		return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
	}
	if protectedImage {
		// A single operation returns up to four originals plus a preview.
		// Output counts and provider usage never multiply the flat price.
		if useTiered {
			return nil, service.TaskErrorWrapperLocal(errors.New("expected per-request price"), "model_price_error", http.StatusBadRequest)
		}
		priceData, err = helper.ModelPriceHelperPerCall(c, info)
		if err != nil || !priceData.UsePrice {
			return nil, service.TaskErrorWrapperLocal(errors.New("missing image price"), "model_price_error", http.StatusBadRequest)
		}
	} else if useTiered {
		provider, supported := adaptor.(channel.TaskUsageFactsProvider)
		if billingexpr.UsesFixedPricing(exprStr) {
			return nil, service.TaskErrorWrapper(fmt.Errorf("fixed pricing is not supported for task usage expressions"), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		if !exists || !supported {
			return nil, service.TaskErrorWrapper(fmt.Errorf("task model %s has no usage expression or meter", modelName), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		sharedModel := pinnedPlugin.Generation.SharedModel(modelName) || pinnedPlugin.Generation.SharedModel(info.UpstreamModelName)
		if (sharedModel || promptHubsSeedance) && pinnedPlugin.Plugin != nil {
			schema, _ := pinnedPlugin.Plugin.Meta.UsageForModels(info.UpstreamModelName, modelName)
			if !billing_setting.TaskExprCompatible(exprStr, schema) {
				return nil, service.TaskErrorWrapper(fmt.Errorf("task model %s pricing is not configured for plugin %s", modelName, pluginKey), "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
			}
		}
		var facts map[string]any
		if validatedProvider, ok := adaptor.(channel.TaskValidatedUsageFactsProvider); ok {
			facts, err = validatedProvider.ExtractUsageFactsValidated(c, info)
			if err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
		} else {
			facts = provider.ExtractUsageFacts(c, info)
		}
		if promptHubsSeedance && (facts["seconds"] == nil || facts["resolution"] == nil || (videoReferenceTiers && facts["has_video"] == nil)) {
			return nil, service.TaskErrorWrapperLocal(errors.New("incomplete video usage"), "plugin_usage_invalid", http.StatusBadRequest)
		}
		cost, trace, runErr := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
		if runErr != nil || cost < 0 {
			if runErr == nil {
				runErr = fmt.Errorf("negative task expression result")
			}
			return nil, service.TaskErrorWrapper(runErr, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
		priceData, err = helper.TaskExpressionPrice(c, info, modelName, exprStr, cost, trace.MatchedTier, facts)
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
	} else if info.RelayMode == relayconstant.RelayModeImageSubmit {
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
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
	} else {
		if provider, ok := adaptor.(channel.TaskVideoResolutionProvider); ok {
			resolution, resolutionErr := provider.VideoBillingResolution(c, info)
			if resolutionErr != nil {
				return nil, service.TaskErrorWrapperLocal(resolutionErr, "invalid_video_resolution", http.StatusBadRequest)
			}
			info.TaskVideoResolution = billing_setting.NormalizeVideoResolution(resolution)
		}
		priceData, err = helper.ModelPriceHelperPerCall(c, info)
		if err == nil && relaysModel && !priceData.UsePrice {
			err = errors.New(i18n.T(c, i18n.MsgRelayTaskPriceNotConfigured, map[string]any{"Model": modelName, "Plugin": pluginKey}))
		}
		if err != nil {
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest, common.UpstreamAddresses(c)...)
		}
	}
	if isFluxVideo && !useTiered && !priceData.UsePrice {
		return nil, service.TaskErrorWrapperLocal(errors.New("configure a fixed video price for the FluxPort model"), "model_price_error", http.StatusBadRequest)
	}
	if isTripo && !useTiered && !priceData.UsePrice {
		return nil, service.TaskErrorWrapperLocal(errors.New("configure a per-call price for the Tripo3D model"), "model_price_error", http.StatusBadRequest)
	}
	if info.Action == constant.TaskActionRemix && !useTiered {
		inherited := taskBillingRatios(modelName, priceData.UsePrice, info.PriceData.OtherRatios())
		priceData.ReplaceOtherRatios(billing_setting.FilterTaskBillingRatios(inherited, true, info.TaskResolutionPrice))
	}
	info.PriceData = priceData

	// 5. 计费估算：让适配器根据用户请求提供 OtherRatios（时长、分辨率等）
	//    必须在 ModelPriceHelperPerCall 之后调用（它会重建 PriceData）。
	//    ResolveOriginTask 可能已在 remix 路径中预设了 OtherRatios，此处合并。
	if info.TieredBillingSnapshot == nil && !protectedImage {
		var estimatedRatios map[string]float64
		if validatedProvider, ok := adaptor.(channel.TaskValidatedBillingProvider); ok {
			estimatedRatios, err = validatedProvider.EstimateBillingValidated(c, info)
			if err != nil {
				return nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
		} else {
			estimatedRatios = adaptor.EstimateBilling(c, info)
		}
		estimatedRatios = taskBillingRatios(modelName, info.PriceData.UsePrice, estimatedRatios)
		if info.TaskResolutionPrice {
			estimatedRatios = billing_setting.FilterTaskBillingRatios(estimatedRatios, true, true)
			info.PriceData.ReplaceOtherRatios(billing_setting.FilterTaskBillingRatios(info.PriceData.OtherRatios(), true, true))
		}
		if len(estimatedRatios) > 0 {
			for k, v := range estimatedRatios {
				info.PriceData.AddOtherRatio(k, v)
			}
		}
	}

	// 6. 将 OtherRatios 应用到基础额度（饱和转换，防止溢出成负数）
	if info.TieredBillingSnapshot == nil && !common.StringsContains(constant.TaskPricePatches, modelName) {
		quota, clamp := taskQuotaFromPriceData(info.PriceData, float64(info.PriceData.Quota))
		info.PriceData.Quota = quota
		noteTaskQuotaClamp(info, clamp)
	}

	// 7. 预扣费：首次尝试创建计费会话；重试时会话已存在，换到更贵的渠道要在
	//    发起上游请求前补足预扣，余额不足就不发请求。
	if info.Billing != nil || !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(apiErr)
		}
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "build_request_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	// The egress request plugins check the body the attempt sends; the
	// reservation of a stopped attempt is refunded.
	requestBody, apiErr := requestplugin.TaskEgress(c, info, requestBody)
	if apiErr != nil {
		return nil, requestplugin.TaskError(apiErr)
	}

	// 9. 发送请求
	if (info.HasVideoSubmissionReservation() && !isFluxVideo) || info.HasPromptHubsImageReservation() || info.HasLocalImageReservation() {
		// The protected task transport will mark the POST as sent after
		// preparing its URL, headers and signature.
		if err := c.Request.Context().Err(); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "request_cancelled", http.StatusRequestTimeout)
		}
	} else {
		info.DiscardUnsentSubmission = false
	}
	if info.HasLocalImageReservation() {
		// A client disconnect after dispatch must not lose the only receipt.
		// Bound the upstream wait, then persist it independently of the client.
		detached := c.Request.WithContext(context.WithoutCancel(c.Request.Context()))
		timeout := time.Duration(constant.TaskPluginProtocolTimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 10 * time.Minute
		}
		upstream, cancel := context.WithTimeout(detached.Context(), timeout)
		c.Request = detached.WithContext(upstream)
		defer func() {
			cancel()
			c.Request = detached
		}()
	}
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		if isFluxVideo {
			return nil, service.TaskErrorWrapper(errors.New("FluxPort video submission could not be confirmed. Contact support with your request ID before resubmitting."), "video_submission_uncertain", http.StatusBadGateway)
		}
		if platform.ProtectsVideoProvider() {
			// The transport wraps failures from Client.Do with this code. A
			// local URL or header setup failure has not sent a POST yet.
			apiErr, ok := errors.AsType[*relaytypes.NewAPIError](err)
			return nil, protectedVideoSubmissionError(http.StatusInternalServerError, "do_request_failed", ok && apiErr.GetErrorCode() == relaytypes.ErrorCodeDoRequestFailed)
		}
		return nil, service.TaskErrorWrapper(err, "do_request_failed", http.StatusInternalServerError, common.UpstreamAddresses(c)...)
	}
	if resp == nil {
		if platform.ProtectsVideoProvider() {
			return nil, protectedVideoSubmissionError(http.StatusBadGateway, "fail_to_fetch_task", true)
		}
		return nil, service.TaskErrorWrapperLocal(errors.New("upstream returned an empty response"), "fail_to_fetch_task", http.StatusBadGateway)
	}
	defer resp.Body.Close()
	// Any 2xx is a successful submission: task APIs commonly answer 201 Created
	// or 202 Accepted, and parseSubmitResponse receives the exact status code.
	if protectedImage && resp.StatusCode/100 != 2 {
		return nil, service.TaskErrorWrapperLocal(errors.New("Image submission failed"), "image_submission_failed", http.StatusBadGateway)
	}
	if !platform.IsFluxPort() && resp.StatusCode/100 != 2 {
		// Non-2xx replies bypass the JS parser. Read a bounded prefix for
		// quota classification only. A gateway failure can hide an accepted job.
		if platform.ProtectsVideoProvider() {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, jsplugin.MaxRejectedBodyBytes))
			if common.IsQuotaError(string(body)) {
				return nil, protectedVideoSubmissionError(resp.StatusCode, "insufficient_quota", resp.StatusCode >= http.StatusInternalServerError)
			}
			return nil, protectedVideoSubmissionError(resp.StatusCode, "fail_to_fetch_task", resp.StatusCode >= http.StatusInternalServerError)
		}
		pinned, _ := common.GetContextKeyType[jsplugin.PinnedRoute](c, jsplugin.ContextKeyPinnedRoute)
		if pinned.Route.Type == jsplugin.RouteTypeSubmit && pinned.Route.UpstreamError == jsplugin.RouteUpstreamErrorStructured {
			return nil, &dto.TaskError{
				Code: "fail_to_fetch_task", StatusCode: resp.StatusCode,
				Error:    fmt.Errorf("task submission returned HTTP %d", resp.StatusCode),
				Upstream: structuredTaskUpstreamError(resp),
			}
		}
		responseBody, _ := io.ReadAll(resp.Body)
		return nil, service.TaskErrorWrapper(errors.New(string(responseBody)), "fail_to_fetch_task", resp.StatusCode, common.UpstreamAddresses(c)...)
	}

	// 10. Parse only. The controller presents the response after the durable
	// task barrier and billing settlement.
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	if taskErr != nil {
		if platform.ProtectsVideoProvider() {
			failure := protectedVideoSubmissionError(taskErr.StatusCode, taskErr.Code, true)
			failure.LocalError = taskErr.LocalError
			return nil, failure
		}
		return nil, taskErr
	}
	if parsed == nil {
		if platform.ProtectsVideoProvider() {
			return nil, protectedVideoSubmissionError(http.StatusBadGateway, "plugin_submit_response_invalid", true)
		}
		return nil, service.TaskErrorWrapperLocal(errors.New("task adaptor returned an empty response"), "plugin_submit_response_invalid", http.StatusBadGateway)
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusFailure {
		finalQuota = 0
	} else if snap := info.TieredBillingSnapshot; snap != nil {
		if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusSuccess && len(parsed.Immediate.UsageFacts) > 0 {
			settlement, facts, err := service.EvaluateTaskCompletionUsage(snap, parsed.Immediate.UsageFacts)
			if err != nil {
				logger.LogWarn(c, common.LogText("task immediate usage settlement failed; retaining reserved quota: %v", err))
			} else {
				finalQuota = settlement.ActualQuotaAfterGroup
				snap.UsageFacts = facts
				snap.EstimatedTier = settlement.MatchedTier
				noteTaskQuotaClamp(info, settlement.Clamp)
			}
		}
	} else if !protectedImage {
		adjustedRatios := taskBillingRatios(
			modelName,
			info.PriceData.UsePrice,
			adaptor.AdjustBillingOnSubmit(info, parsed.TaskData),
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
	}
	clientResponse := parsed.ClientResponse
	var pollingConfig *model.TaskPollingConfig
	if protectedImage {
		// Bind the credential to the original base URL across channel edits.
		pollingConfig = &model.TaskPollingConfig{URL: info.ChannelBaseUrl}
	} else if platform == constant.TaskPlatformPromptHubsVideo {
		pollingConfig = model.PromptHubsVideoPollingConfig(info.ChannelMeta)
	}
	if provider, ok := adaptor.(channel.TaskPollingConfigProvider); ok {
		pollingConfig, err = provider.TaskPollingConfig(parsed.UpstreamTaskID)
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

	info.PriceData.Quota = finalQuota

	return &TaskSubmitResult{
		UpstreamTaskID: parsed.UpstreamTaskID,
		TaskData:       parsed.TaskData,
		ClientResponse: clientResponse,
		Platform:       platform,
		Quota:          finalQuota,

		PollingConfig: pollingConfig,
		Immediate:     parsed.Immediate,
		PluginState:   parsed.PluginState,
	}, nil
}

func taskBillingRatios(modelName string, usePrice bool, ratios map[string]float64) map[string]float64 {
	if len(ratios) == 0 || !usePrice {
		return ratios
	}
	return billing_setting.FilterTaskBillingRatios(ratios, billing_setting.ShouldMultiplyTaskDuration(modelName), false)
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

func taskQuotaFromPriceData(priceData types.PriceData, fallbackBaseQuota float64) (int, *common.QuotaClamp) {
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

	platform := originTask.Platform
	if platform == constant.TaskPlatformPromptHubsImage {
		if !middleware.CanReadPromptHubsImage(c, originTask) {
			return nil, service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusNotFound)
		}
		c.Header("Cache-Control", "private, no-store")
		body, err := common.Marshal(service.PublicImageReceipt(originTask))
		if err != nil {
			return nil, service.TaskErrorWrapperLocal(errors.New("failed to read image task"), "image_unavailable", http.StatusInternalServerError)
		}
		return body, nil
	}
	if platform == constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeAli)) {
		platform = constant.TaskPlatformAsyncImageAli
	}
	adaptor := GetTaskAdaptor(platform)
	if adaptor == nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid task platform: %s", originTask.Platform), "invalid_task_platform", http.StatusInternalServerError)
	}
	converter, ok := adaptor.(channel.OpenAIImageTaskConverter)
	if !ok {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("image task conversion is not implemented for platform %s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
	}
	if originTask.IsUpstreamQuotaFailure() {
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
	if !exist || !originTask.ResultRetrievable() || (originTask.Platform.IsFluxPort() && originTask.Platform != constant.TaskPlatformFluxPortVideo) {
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
	} else if originTask.ProtectsVideoProvider() {
		c.Header("Cache-Control", "private, no-store")
	} else if realtimeResp := tryRealtimeFetch(c.Request.Context(), originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		platform := originTask.VideoPlatform()
		adaptor := GetTaskAdaptor(platform)
		converter, ok := adaptor.(channel.OpenAIVideoConverter)
		if platform.ProtectsVideoProvider() && !ok {
			return nil, service.TaskErrorWrapperLocal(errors.New("Video query temporarily unavailable"), "video_unavailable", http.StatusServiceUnavailable)
		}
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		if !ok {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		}
		if originTask.IsUpstreamQuotaFailure() {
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
			if platform.ProtectsVideoProvider() {
				return nil, service.TaskErrorWrapperLocal(errors.New("Failed to read video task"), "convert_to_openai_video_failed", http.StatusInternalServerError)
			}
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
	if task.IsNonVideoTask() || taskcommon.IsLegacySora(task) {
		return nil
	}
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi && channelModel.Type != constant.ChannelTypeGemini {
		return nil
	}
	// A reconfigured channel must not receive a different provider's job
	// or the key saved with it. Both numeric and plugin identities exist.
	platform := constant.TaskPlatform(strconv.Itoa(channelModel.Type))
	if task.Platform != "" && task.Platform != platform && string(task.Platform) != taskPluginKeys[platform] {
		return nil
	}
	// Expired or delayed provider operations cannot change a settled result.
	if task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure {
		return realtimeVideoResponse(task, isOpenAIVideoAPI)
	}

	baseURL := constant.GetChannelBaseURL(channelModel.Type)
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(platform)
	if adaptor == nil {
		return nil
	}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:     channelModel.Type,
		ChannelId:       channelModel.Id,
		ChannelBaseUrl:  baseURL,
		ApiKey:          channelModel.Key,
		ChannelSetting:  channelModel.GetSetting(),
		HeadersOverride: channelModel.GetHeaderOverride(),
	}})

	resp, err := adaptor.FetchTask(baseURL, channelModel.Key, task, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	// A failed lookup is not a generation result. Leave retry policy to the poller.
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return realtimeVideoResponse(task, isOpenAIVideoAPI)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}
	ti, err := adaptor.ParseTaskResult(task, resp, body)
	if err != nil || ti == nil {
		return nil
	}

	// Reuse this response rather than fetching the operation a second time.
	// A background poll may win the CAS while this request is in flight.
	candidate := *task
	if err := service.ApplyVideoTaskResult(ctx, adaptor, &candidate, ti, body, task.NextPollAt); err != nil {
		return nil
	}
	stored, found, err := model.GetByTaskId(task.UserId, task.TaskID)
	if err != nil || !found || stored.ID != task.ID || !stored.ResultRetrievable() {
		return nil
	}
	*task = *stored
	return realtimeVideoResponse(task, isOpenAIVideoAPI)
}

func realtimeVideoResponse(task *model.Task, isOpenAIVideoAPI bool) []byte {
	// 统一由调用者处理 OpenAI 格式和额度错误，避免把失败原因当作 URL 透传。
	if isOpenAIVideoAPI || task.IsUpstreamQuotaFailure() {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(task.Data)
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

func TaskModel2Dto(task *model.Task, admin ...bool) *dto.TaskDto {
	isAdmin := len(admin) > 0 && admin[0]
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
		Action:     constant.NormalizeTaskAction(task.Action),
		Status:     string(task.Status),
		FailReason: task.PublicFailReason(),
		ResultURL:  task.GetResultURL(),
		SubmitTime: task.SubmitTime,
		StartTime:  task.StartTime,
		FinishTime: task.FinishTime,
		Progress:   task.Progress,
		Properties: task.Properties,
		Username:   task.Username,
		Data:       task.PublicData(),
	}
	if task.RequiresVideoReceiptRedaction() {
		if isAdmin {
			result.FailReason = common.PublicErrorText(task.FailReason)
			result.Data = task.DiagnosticData()
		} else {
			if task.ProtectsVideoProvider() {
				result.Platform = ""
				result.Progress = task.PublicProgress()
			}
			receipt := service.PublicVideoReceipt(task)
			result.Data, _ = common.Marshal(receipt)
			result.ResultURL, _ = receipt["url"].(string)
			result.Properties = model.Properties{OriginModelName: task.Properties.OriginModelName}
		}
	}
	if !isAdmin && task.Platform == constant.TaskPlatformPromptHubsImage {
		result.Platform = ""
		result.Progress = task.PublicProgress()
		result.Properties = model.Properties{OriginModelName: task.Properties.OriginModelName}
		result.Data, _ = common.Marshal(service.PublicImageReceipt(task))
		result.ResultURL = ""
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
	if !isAdmin && task.IsUpstreamQuotaFailure() {
		result.FailReason = common.UpstreamQuotaErrorMessage
		result.ResultURL = ""
		result.Data = nil
	}
	return result
}
