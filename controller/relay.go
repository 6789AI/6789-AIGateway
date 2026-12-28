package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	case relayconstant.RelayModeToolsSearch, relayconstant.RelayModeToolsFetch:
		err = relay.DeepSeekToolsHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	var relayInfo *relaycommon.RelayInfo
	var ingressRecord []relaycommon.RequestPluginRecord
	// Registered first so that it runs last: the request plugins' report
	// hooks receive the request once the client has the whole response and
	// the request has settled.
	defer func() {
		requestplugin.Report(c, relayFormat, relayInfo, ingressRecord, newAPIError)
	}()

	defer func() {
		if newAPIError != nil {
			service.RecordRequestPolicyTermination(c, newAPIError)
			newAPIError = relayErrorForClient(newAPIError, requestId)
			logger.LogError(c, common.LogText("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			upstreamURLs := common.UpstreamAddresses(c)
			if relayFormat != types.RelayFormatOpenAIRealtime && c.Writer.Written() &&
				strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
				helper.StreamErrorData(c, relayFormat, newAPIError)
				return
			}
			if relayFormat != types.RelayFormatOpenAIRealtime {
				c.Header("Content-Type", "application/json; charset=utf-8")
			}
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, newAPIError.ToOpenAIError(upstreamURLs...))
			case types.RelayFormatClaude:
				c.JSON(newAPIError.StatusCode, gin.H{
					"type":  "error",
					"error": newAPIError.ToClaudeError(upstreamURLs...),
				})
			default:
				c.JSON(newAPIError.StatusCode, gin.H{
					"error": newAPIError.ToOpenAIError(upstreamURLs...),
				})
			}
		}
	}()

	// Ingress takes the request plugin plan and may patch the stored body
	// before it is parsed. A Realtime session runs its instances on its
	// events instead.
	var ingressSteps []relaycommon.RequestPluginStep
	if relayFormat == types.RelayFormatOpenAIRealtime {
		requestplugin.StartRealtime(c)
	} else if ingressSteps, ingressRecord, newAPIError = requestplugin.Ingress(c, relayFormat); newAPIError != nil {
		// The request reached no channel; its error log shows what the
		// plugins did.
		ingress := &relaycommon.RelayInfo{}
		ingress.SetRequestPluginIngress(ingressSteps, ingressRecord)
		service.RecordRelayErrorLog(c, 0, newAPIError, ingress)
		return
	}

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		}
		return
	}

	relayInfo, err = relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}
	relayInfo.SetRequestPluginIngress(ingressSteps, ingressRecord)

	defer func() {
		recovered := recover()
		resultErr := newAPIError
		if recovered != nil {
			resultErr = types.NewError(fmt.Errorf("relay panic: %v", recovered), types.ErrorCodeBadResponse)
		}
		if relayFormat != types.RelayFormatOpenAIRealtime {
			perfmetrics.RecordRelayResult(c.Request.Context(), relayInfo, resultErr)
		}
		if recovered != nil {
			panic(recovered)
		}
	}()

	generalSettings := operation_setting.GetGeneralSetting()
	if relayFormat == types.RelayFormatClaude && relayInfo.IsStream && generalSettings.PingIntervalEnabled {
		stopKeepAlive := helper.StartStreamKeepAlive(c, time.Duration(generalSettings.PingIntervalSeconds)*time.Second)
		defer stopKeepAlive()
	}

	if newAPIError = relay.PrepareRequestBilling(c, relayInfo); newAPIError != nil {
		return
	}
	defer func() {
		newAPIError = relay.RefundFailedRequestBilling(c, relayInfo, newAPIError)
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: common.NormalizeRelayPath(c.Request.URL.Path),
		Retry:       common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.StreamStatus = nil
		relayInfo.PerformanceBusinessRejection = false
		relayInfo.PerformanceOutputTokens = 0
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		service.AppendUsedChannel(c, channel.Id)
		if billingErr := service.PrepareTieredBillingForSelectedGroup(c, relayInfo); billingErr != nil {
			newAPIError = billingErr
			break
		}

		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		// The request plugins' reply checks read the answer this attempt
		// writes; without a reply instance nothing changes.
		finishReply := requestplugin.Reply(c, relayFormat, relayInfo)
		switch relayFormat {
		case types.RelayFormatOpenAIRealtime:
			newAPIError = relay.WssHelper(c, relayInfo)
		case types.RelayFormatClaude:
			newAPIError = relay.ClaudeHelper(c, relayInfo)
		case types.RelayFormatGemini:
			newAPIError = geminiRelayHandler(c, relayInfo)
		default:
			newAPIError = relayHandler(c, relayInfo)
		}
		finishReply()

		if newAPIError == nil {
			service.MarkRequestPolicySuccess(c, relayInfo.StreamStatus)
			relayInfo.LastError = nil
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		decision := service.DecideRelayRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry())
		service.RecordPolicyFailure(c, channel.Id, newAPIError, decision)
		processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError, relayInfo)

		if decision.Action != "retry" {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := common.LogText("retry: %s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
}

// CountClaudeTokens implements Anthropic's token-counting utility endpoint.
// It deliberately skips upstream generation and billing; callers use this
// endpoint to size prompts before creating a Message.
func CountClaudeTokens(c *gin.Context) {
	request, err := helper.GetAndValidateClaudeRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": common.MessageWithRequestId(common.PublicError(err).Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	info := relaycommon.GenRelayInfoClaude(c, request)
	inputTokens, err := service.CountRequestToken(c, request.GetTokenCountMeta(), info)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "api_error",
				"message": common.MessageWithRequestId(common.PublicError(err).Error(), c.GetString(common.RequestIdKey)),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"input_tokens": inputTokens})
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime", "responses"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		channel := &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}
		service.RequestPolicy(c).BeginAttempt(channel, info.UsingGroup)
		return channel, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		return nil, types.NewError(errors.New(i18n.T(c, i18n.MsgRelayRetryGetChannelFailed, map[string]any{"Group": selectGroup, "Model": info.OriginModelName, "Error": err.Error()})), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(errors.New(i18n.T(c, i18n.MsgRelayRetryNoAvailableChannel, map[string]any{"Group": selectGroup, "Model": info.OriginModelName})), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	service.RequestPolicy(c).BeginAttempt(channel, selectGroup)
	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func relayErrorForClient(err *types.NewAPIError, requestID string) *types.NewAPIError {
	if service.IsUpstreamQuotaError(err) {
		// 重新构造公开错误，避免透传原始 param、metadata 和上游请求 ID。
		return types.WithOpenAIError(types.OpenAIError{
			Message: common.UpstreamQuotaErrorMessage,
			Type:    string(types.ErrorTypeUpstreamError),
			Code:    string(types.ErrorTypeUpstreamError),
		}, err.StatusCode)
	}
	result := *err
	result.SetMessage(common.MessageWithRequestId(err.Error(), requestID))
	return &result
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	service.ProcessChannelError(c, channelError, err, relayInfo)
}

func RelayMidjourney(c *gin.Context) {
	policy := service.RequestPolicy(c)
	defer func() {
		if policy.Attempts > 0 && !policy.Successful {
			service.RecordRequestPolicyTermination(c, types.NewErrorWithStatusCode(errors.New("Midjourney submission failed"), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway, types.ErrOptionWithSkipRetry()))
		}
	}()
	var relayInfo *relaycommon.RelayInfo
	var reportErr *types.NewAPIError
	// Registered first so that it runs last: the request plugins' report
	// hooks receive a submission once the client has the response.
	defer func() {
		requestplugin.Report(c, types.RelayFormatMjProxy, relayInfo, nil, reportErr)
	}()
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", common.PublicError(err)),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *taskdto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	default:
		if reportErr = midjourneyRequestPlugins(c, relayInfo); reportErr != nil {
			code := constant.MjRequestError
			if reportErr.StatusCode >= http.StatusInternalServerError {
				code = constant.MjErrorUnknown
			}
			c.JSON(reportErr.StatusCode, gin.H{
				"description": common.MessageWithRequestId(reportErr.Error(), c.GetString(common.RequestIdKey)),
				"type":        string(reportErr.GetErrorCode()),
				"code":        code,
			})
			return
		}
		if relayInfo.RelayMode == relayconstant.RelayModeSwapFace {
			mjErr = relay.RelaySwapFace(c, relayInfo)
		} else {
			mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
		}
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		policy.Successful = false
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = i18n.T(c, i18n.MsgRelayGroupSaturated)
			statusCode = http.StatusTooManyRequests
		}
		reportErr = types.NewErrorWithStatusCode(fmt.Errorf("%s %s", mjErr.Description, mjErr.Result), types.ErrorCodeBadResponseStatusCode, statusCode)
		c.JSON(statusCode, gin.H{
			"description": common.PublicErrorText(fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, common.LogText("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

// midjourneyRequestPlugins runs the request plugins of a Midjourney
// submission on its client body before the body is read: the request's
// ingress, then the late ingress of its channel. A Midjourney submission
// has one attempt, so the late record stays with the request's. A stop is
// written to the error log.
func midjourneyRequestPlugins(c *gin.Context, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	_, steps, record, apiErr := requestplugin.SubmitIngress(c, types.RelayFormatMjProxy, common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
	relayInfo.SetRequestPluginIngress(steps, record)
	channelID := 0
	if apiErr == nil {
		relayInfo.InitChannelMeta(c)
		channelID = relayInfo.ChannelId
		_, apiErr = requestplugin.TaskAttempt(c, relayInfo)
		relayInfo.SetRequestPluginIngress(relayInfo.RequestPluginSteps, relayInfo.RequestPluginRecord)
	}
	if apiErr != nil {
		service.RecordRelayErrorLog(c, channelID, apiErr, relayInfo)
	}
	return apiErr
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	// The web fallback may already have applied static-asset cache headers.
	// A missing API or asset can appear after an upgrade; never cache its 404.
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

// RelayTaskPluginEndpoint keeps unclaimed shared-endpoint traffic on its
// existing handler while claimed requests enter the generation-pinned
// host-owned protocol bridge.
func RelayTaskPluginEndpoint(c *gin.Context, fallback gin.HandlerFunc) {
	pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint)
	if !exists {
		fallback(c)
		return
	}
	pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint)
	if !ok || pinned.Plugin == nil || pinned.Generation == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": "Task protocol request failed",
				"type":    "new_api_error",
				"code":    "task_protocol_error",
			},
		})
		return
	}
	switch pinned.Protocol {
	case "openai_responses":
		serveTaskPluginProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
	case pluginruntime.ProtocolOpenAIImage:
		serveTaskPluginImageProtocol(c, pinned, defaultPluginProtocolBridgeDeps())
	default:
		fallback(c)
	}
}

func RelayTaskFetch(c *gin.Context) {
	relayTaskFetch(c, 0)
}

func RelayImageTaskFetch(c *gin.Context) {
	relayTaskFetch(c, relayconstant.RelayModeImageFetch)
}

func relayTaskFetch(c *gin.Context, relayMode int) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if relayMode != 0 {
		relayInfo.RelayMode = relayMode
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

type taskSubmissionOutcome struct {
	Result    *relay.TaskSubmitResult
	Task      *model.Task
	RelayInfo *relaycommon.RelayInfo
}

func RelayTask(c *gin.Context) {
	relayTask(c, 0)
}

func RelayImageTask(c *gin.Context) {
	relayTask(c, relayconstant.RelayModeImageSubmit)
}

func prepareTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (bool, *taskdto.TaskError) {
	channelSettings, _ := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
	isImage := relayInfo.RelayMode == relayconstant.RelayModeImageSubmit
	imageProvider := model.AsyncImageProvider(channelSettings)
	promptHubsImage := isImage && imageProvider == constant.TaskPlatformPromptHubsImage &&
		c.GetString("task_plugin_key") == constant.TaskPlatformPromptHubsImage
	isTripo := relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit
	clientKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	// Any asynchronous provider may be selected first for the same alias.
	// Ali and New API only participate when the caller supplies a key.
	localImage := isImage && clientKey != "" && (imageProvider == dto.AsyncImageProviderNewAPI || imageProvider == dto.AsyncImageProviderAli)
	channelType := common.GetContextKeyInt(c, constant.ContextKeyChannelType)
	isFluxVideo := relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && model.IsFluxPortVideoChannel(channelType, channelSettings)
	isOpenAIVideo := relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && isOpenAIVideoCreation(c, channelType, channelSettings)
	// Every provider on the two shared creation routes must reserve an
	// explicit key atomically. A check without a reservation races a retry
	// routed to another provider. Unkeyed legacy plugins stay unchanged.
	keyedVideo := relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && clientKey != "" &&
		c.Request.Method == http.MethodPost && (c.Request.URL.Path == "/v1/videos" || c.Request.URL.Path == "/v1/video/generations")
	isVideo := isFluxVideo || isOpenAIVideo || keyedVideo
	if isImage || isTripo {
		if !channelSettings.AsyncImageEnabled || (!promptHubsImage && !localImage && imageProvider != dto.AsyncImageProviderFluxPort) {
			return false, nil
		}
	} else if !isVideo {
		return false, nil
	}

	scopePath := c.Request.URL.Path
	if (isVideo || promptHubsImage) && clientKey == "" {
		clientKey = uuid.NewString()
	}
	if isTripo {
		// A single UUID identifies one operation, including its path. Keep the
		// client UUID separate from the credential sent to FluxPort.
		scopePath = "/v1/tripo3d"
		if clientKey == "" {
			clientKey = uuid.NewString()
		} else if len(clientKey) != 36 || uuid.Validate(clientKey) != nil {
			return false, service.TaskErrorWrapperLocal(errors.New("Tripo3D Idempotency-Key must be a UUID"), "invalid_request", http.StatusBadRequest)
		}
		clientKey = strings.ToLower(clientKey)
		c.Header("Idempotency-Key", clientKey)
	}
	if len([]rune(clientKey)) > 200 {
		return false, service.TaskErrorWrapperLocal(errors.New("Idempotency-Key must not exceed 200 characters"), "invalid_request", http.StatusBadRequest)
	}
	if isOpenAIVideo || isFluxVideo || promptHubsImage {
		c.Header("Idempotency-Key", clientKey)
	}
	sourceKey := clientKey
	if sourceKey == "" {
		sourceKey = relayInfo.RequestId
		if sourceKey == "" {
			sourceKey = model.GenerateTaskID()
		}
	}
	var scopeHash string
	if isVideo {
		scopeHash = model.VideoSubmissionScopeHash(relayInfo.UserId, relayInfo.TokenId, sourceKey)
	} else {
		scopeHash = model.TaskSubmissionScopeHash(relayInfo.UserId, relayInfo.TokenId, scopePath, sourceKey)
	}
	modal := false
	// A FluxPort editing window permits one confirmation, even if a client
	// retries it with a fresh request key. Keep that boundary locally too.
	if parent, ok := common.GetContextKeyType[*model.Task](c, constant.ContextKeyFluxPortParent); isImage && ok {
		var request struct {
			Operation string `json:"operation"`
		}
		if err := common.UnmarshalBodyReusable(c, &request); err != nil {
			return false, service.TaskErrorWrapperLocal(err, "invalid_image_request", http.StatusBadRequest)
		}
		if request.Operation == "modal" {
			scopeHash = model.TaskSubmissionScopeHash(relayInfo.UserId, 0, "fluxport-modal", parent.TaskID)
			modal = true
		}
	}
	if isTripo {
		relayInfo.UpstreamIdempotencyKey = uuid.NewSHA1(uuid.NameSpaceURL, []byte(scopeHash)).String()
	} else if !isVideo && !localImage {
		relayInfo.UpstreamIdempotencyKey = "newapi-" + scopeHash
	}
	if clientKey == "" && !modal {
		return false, nil
	}

	requestHash, hashErr := submissionBodyHash(c, isVideo && !isFluxVideo)
	if hashErr != nil {
		return false, hashErr
	}

	// Share the scope across image providers, but separate their request
	// hashes so a retry cannot claim another protocol's lease.
	if promptHubsImage {
		requestHash = fmt.Sprintf("%x", sha256.Sum256([]byte("image-single-dispatch\x00"+requestHash)))
	} else if localImage {
		requestHash = fmt.Sprintf("%x", sha256.Sum256([]byte(imageProvider+"\x00"+requestHash)))
	}
	if relayInfo.PublicTaskID == "" {
		relayInfo.PublicTaskID = model.GenerateTaskID()
	}
	reserve := model.ReserveTaskSubmission
	singleDispatch := isVideo || promptHubsImage || localImage
	if singleDispatch {
		reserve = model.ReserveSingleDispatchSubmission
	}
	reservation, err := reserve(scopeHash, requestHash, relayInfo.PublicTaskID, relayInfo.UserId, relayInfo.TokenId)
	if err != nil {
		return false, service.TaskErrorWrapperLocal(err, "task_idempotency_failed", http.StatusInternalServerError)
	}
	var replay *model.Task
	switch reservation.State {
	case model.TaskSubmissionConflict:
		return false, service.TaskErrorWrapperLocal(errors.New("Idempotency-Key is already bound to a different request"), "idempotency_conflict", http.StatusConflict)
	case model.TaskSubmissionInFlight:
		c.Header("Retry-After", "3")
		return false, service.TaskErrorWrapperLocal(errors.New("an operation with this Idempotency-Key is still in progress"), "idempotency_in_progress", http.StatusConflict)
	case model.TaskSubmissionUncertain:
		if isImage {
			return false, service.TaskErrorWrapperLocal(errors.New("Image submission is unconfirmed. Do not resubmit. Contact support with your request ID."), "idempotency_uncertain", http.StatusConflict)
		}
		return false, service.TaskErrorWrapperLocal(errors.New("previous video submission could not be confirmed, check with the provider before creating a new task"), "idempotency_uncertain", http.StatusConflict)
	case model.TaskSubmissionReplay:
		task, exists, getErr := model.GetByTaskId(relayInfo.UserId, reservation.TaskID)
		if getErr != nil {
			return false, service.TaskErrorWrapperLocal(getErr, "task_idempotency_failed", http.StatusInternalServerError)
		}
		if !exists || task == nil {
			return false, service.TaskErrorWrapperLocal(errors.New("the idempotent task no longer exists"), "idempotent_task_gone", http.StatusGone)
		}
		if isVideo {
			// Another request may have committed between authentication and
			// taking the reservation. Return only its original public receipt.
			if task.PrivateData.TokenId != relayInfo.TokenId || isFluxVideo != (task.Platform == constant.TaskPlatformFluxPortVideo) {
				return false, service.TaskErrorWrapperLocal(errors.New("unexpected video task"), "idempotency_conflict", http.StatusConflict)
			}
			writeVideoSubmissionReceipt(c, task)
			return true, nil
		}
		if isTripo {
			if task.Platform != constant.TaskPlatformTripo3D || task.PrivateData.TokenId != relayInfo.TokenId {
				return false, service.TaskErrorWrapperLocal(errors.New("unexpected Tripo3D task"), "idempotency_conflict", http.StatusConflict)
			}
			if task.Tripo3DReplayAllowed() {
				replay = task
				break
			}
			writeTripo3DResponse(c, task, http.StatusAccepted)
			return true, nil
		}
		if promptHubsImage {
			if task.Platform != constant.TaskPlatformPromptHubsImage || !middleware.CanReadPromptHubsImage(c, task) {
				return false, service.TaskErrorWrapperLocal(errors.New("unexpected image task"), "idempotency_conflict", http.StatusConflict)
			}
			writePromptHubsImageReceipt(c, task)
			return true, nil
		}
		expectedPlatform := constant.TaskPlatform(constant.TaskPlatformFluxPort)
		if localImage {
			expectedPlatform = constant.TaskPlatformAsyncImageNewAPI
			if imageProvider == dto.AsyncImageProviderAli {
				expectedPlatform = constant.TaskPlatformAsyncImageAli
			}
		}
		if task.Platform != expectedPlatform || task.Action != constant.TaskActionImageGenerate || (localImage && task.PrivateData.TokenId != relayInfo.TokenId) {
			return false, service.TaskErrorWrapperLocal(errors.New("unexpected image task"), "idempotency_conflict", http.StatusConflict)
		}
		if localImage && common.HasPreferDirective(c.Request.Header, "respond-async") {
			c.Header("Preference-Applied", "respond-async")
		}
		c.Header("Location", "/v1/images/generations/"+task.TaskID)
		c.Header("Retry-After", "5")
		image := dto.NewImageTaskResponse(task.TaskID)
		image.CreatedAt = task.CreatedAt
		image.Model = task.Properties.OriginModelName
		switch task.Status {
		case model.TaskStatusInProgress:
			image.Status = dto.ImageTaskStatusInProgress
		case model.TaskStatusSuccess:
			image.Status = dto.ImageTaskStatusCompleted
		case model.TaskStatusFailure:
			image.Status = dto.ImageTaskStatusFailed
		}
		c.JSON(http.StatusAccepted, image)
		return true, nil
	case model.TaskSubmissionOwner:
	default:
		return false, service.TaskErrorWrapperLocal(errors.New("invalid task idempotency state"), "task_idempotency_failed", http.StatusInternalServerError)
	}

	// Single-dispatch owners have not sent a POST. Only a fresh FluxPort modal
	// can be released, as its previous lease might have reached FluxPort.
	relayInfo.DiscardUnsentSubmission = singleDispatch || (modal && reservation.TaskID == relayInfo.PublicTaskID)
	relayInfo.PublicTaskID = reservation.TaskID
	relayInfo.TaskSubmissionScope = scopeHash
	relayInfo.TaskSubmissionLeaseToken = reservation.LeaseToken
	if reservation.ChannelID == 0 {
		if replay != nil {
			return false, service.TaskErrorWrapperLocal(errors.New("missing original Tripo3D channel"), "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
		}
		return false, nil
	}
	lockedChannel, err := model.GetChannelById(reservation.ChannelID, true)
	if err != nil {
		return false, service.TaskErrorWrapperLocal(err, "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	if status, ok := lockedChannel.ChannelInfo.MultiKeyStatusList[reservation.ChannelKeyIndex]; ok && status != common.ChannelStatusEnabled {
		return false, service.TaskErrorWrapperLocal(errors.New("original FluxPort credential is disabled"), "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	group := relayInfo.UsingGroup
	if group == "auto" {
		group = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	}
	currentID := common.GetContextKeyInt(c, constant.ContextKeyChannelId)
	_, pinned, _ := service.GetChannelConstraints(c).ResolvedPin()
	supported := model.ChannelSupportsAsyncImage(lockedChannel, relayInfo.OriginModelName)
	if isTripo {
		supported = model.ChannelSupportsTripo3D(lockedChannel, c.Request.URL.Path, relayInfo.OriginModelName)
	}
	if lockedChannel.Status != common.ChannelStatusEnabled ||
		model.AsyncImageProvider(lockedChannel.TaskProtocolSettings()) != dto.AsyncImageProviderFluxPort ||
		!supported ||
		(currentID != lockedChannel.Id && (pinned || !model.IsChannelEnabledForGroupModel(group, relayInfo.OriginModelName, lockedChannel.Id))) {
		return false, service.TaskErrorWrapperLocal(errors.New("original FluxPort channel is unavailable"), "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	if setupErr := middleware.SetupContextForSelectedChannel(c, lockedChannel, relayInfo.OriginModelName); setupErr != nil {
		return false, service.TaskErrorWrapperLocal(setupErr.Err, "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	key, err := lockedChannel.GetKeyByIndex(reservation.ChannelKeyIndex)
	if err != nil {
		return false, service.TaskErrorWrapperLocal(err, "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	if reservation.ChannelFingerprint != model.TaskChannelFingerprint(scopeHash, lockedChannel.GetBaseURL(), key) {
		return false, service.TaskErrorWrapperLocal(errors.New("original FluxPort channel credentials changed"), "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
	}
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, reservation.ChannelKeyIndex)
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, lockedChannel.ChannelInfo.IsMultiKey)
	relayInfo.InitChannelMeta(c)
	relayInfo.LockedChannel = lockedChannel
	relayInfo.TaskSubmissionChannelBound = true
	if replay != nil {
		return true, replayTripo3DTask(c, relayInfo, replay)
	}
	return false, nil
}

func relayTask(c *gin.Context, relayMode int) {
	var relayInfo *relaycommon.RelayInfo
	var taskErr *taskdto.TaskError
	// Registered first so that it runs last: the request plugins' report
	// hooks receive the submission once the client has the response.
	defer func() {
		requestplugin.Report(c, types.RelayFormatTask, relayInfo, nil, taskReportError(taskErr))
	}()
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		respondTaskSubmissionError(c, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if relayMode != 0 {
		relayInfo.RelayMode = relayMode
	}
	if action := c.GetString("task_action"); action != "" {
		relayInfo.Action = action
	}

	if taskErr = relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	if taskErr = relay.ApplyOriginTaskAffinity(c, relayInfo); taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}

	handled, taskErr := prepareTaskSubmission(c, relayInfo)
	if taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	if handled {
		return
	}
	var outcome *taskSubmissionOutcome
	outcome, taskErr = executeTaskSubmission(c, relayInfo)
	if taskErr != nil {
		respondTaskSubmissionError(c, taskErr)
		return
	}
	presentTaskSubmission(c, outcome)
}

// taskReportError is the error a task submission's client received, as the
// request plugins' report record shows it; nil when it succeeded.
func taskReportError(taskErr *taskdto.TaskError) *types.NewAPIError {
	if taskErr == nil {
		return nil
	}
	err := taskErr.Error
	if err == nil {
		err = errors.New(taskErr.Message)
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCode(taskErr.Code), taskErr.StatusCode)
}

// executeTaskSubmission owns the retry, billing, and persistence lifecycle.
// It deliberately performs no client response writes so JSON and protocol
// presenters share the same durable task barrier. Its cancellation semantics
// come from c.Request.Context: native task endpoints use the client context,
// while the Responses bridge supplies an independently bounded context.
func executeTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (*taskSubmissionOutcome, *taskdto.TaskError) {
	return executeTaskSubmissionWith(c, relayInfo, relay.RelayTaskSubmit)
}

type taskSubmitAttempt func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError)

func executeTaskSubmissionWith(
	c *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	submit taskSubmitAttempt,
) (*taskSubmissionOutcome, *taskdto.TaskError) {
	policy := service.RequestPolicy(c)
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	diagnostics.start(relayInfo)
	var result *relay.TaskSubmitResult
	var taskErr *taskdto.TaskError
	var draftClaim *model.TaskSubmission
	var draftRejected bool
	durable := false
	stage := "start"
	defer func() {
		// The client of a relayed event stream already holds the vendor's
		// work, so the submission is billed instead of refunded.
		if durable {
			return
		}
		if draftClaim != nil && (relayInfo.DiscardUnsentSubmission || draftRejected) {
			if err := model.DiscardUnsentTaskSubmission(draftClaim.ScopeHash, draftClaim.TaskID, draftClaim.LeaseToken); err != nil {
				logger.LogError(c, "failed to release draft upgrade reservation: "+err.Error())
			}
		}
		if c.Writer.Written() {
			// No task row exists to finalize a streamed promotion after an
			// insert failure or cancellation. Follow the charge for delivered
			// work, except when the provider explicitly reported failure.
			if result != nil && result.Immediate != nil && result.Immediate.Status == model.TaskStatusFailure {
				service.RefundPromotionUse(c, relayInfo)
			} else {
				service.CommitPromotionUse(c, relayInfo)
			}
			return
		}
		if relayInfo.Billing != nil {
			diagnostics.refund(stage)
			relayInfo.Billing.Refund(c)
		}
		service.RefundPromotionUse(c, relayInfo)
		if relayInfo.TaskSubmissionScope != "" && !relayInfo.TaskSubmissionCompleted {
			release := model.FailTaskSubmission
			if relayInfo.DiscardUnsentSubmission {
				release = model.DiscardUnsentTaskSubmission
			}
			if failErr := release(relayInfo.TaskSubmissionScope, relayInfo.PublicTaskID, relayInfo.TaskSubmissionLeaseToken); failErr != nil {
				logger.LogError(c, "failed to release task idempotency reservation: "+failErr.Error())
			}
		}
	}()
	stage = "before_attempt"
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_attempt", 0)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// The request plugins' ingress runs once, on the client body, before the
	// submission is validated, priced or reserved; a changed body is decoded
	// again.
	stage = "request_plugins"
	var format types.RelayFormat = types.RelayFormatTask
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedEndpoint); ok && (pinned.Protocol == string(types.RelayFormatOpenAIResponses) || pinned.Protocol == pluginruntime.ProtocolOpenAIImage) {
			format = types.RelayFormat(pinned.Protocol)
		}
	}
	ingressModel := relayInfo.OriginModelName
	if ingressModel == "" {
		ingressModel = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}
	changed, ingressSteps, ingressRecord, ingressErr := requestplugin.SubmitIngress(c, format, ingressModel)
	relayInfo.SetRequestPluginIngress(ingressSteps, ingressRecord)
	if ingressErr != nil {
		// The submission reached no channel and reserved nothing; its error
		// log shows what the plugins did.
		service.RecordRelayErrorLog(c, 0, ingressErr, relayInfo)
		taskErr = requestplugin.TaskError(ingressErr)
		diagnostics.failed(stage, "request_plugin", taskErr, false)
		return nil, taskErr
	}
	if changed {
		if taskErr = middleware.RefreshTaskPluginRequest(c); taskErr != nil {
			diagnostics.failed(stage, "request_decode", taskErr, false)
			return nil, taskErr
		}
	}

	requestPath := common.GetContextKeyString(c, constant.ContextKeyChannelSelectionPath)
	if requestPath == "" {
		requestPath = common.NormalizeRelayPath(c.Request.URL.Path)
	}
	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: requestPath,
		Retry:       common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		relayInfo.RuntimeHeadersOverride = nil
		relayInfo.UseRuntimeHeadersOverride = false

		stage = "select_channel"
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("before_attempt", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			policy.BeginAttempt(channel, relayInfo.UsingGroup)
			if retryParam.GetRetry() > 0 && relayInfo.TaskSubmissionScope == "" {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", channelErr.StatusCode)
				break
			}
		}
		diagnostics.attempt(retryParam.GetRetry()+1, channel, relayInfo.LockedChannel != nil)

		if retryParam.GetRetry() > 0 {
			settings := channel.TaskProtocolSettings()
			if (relayInfo.RelayMode == relayconstant.RelayModeImageSubmit && (model.AsyncImageProvider(settings) == dto.AsyncImageProviderFluxPort || model.AsyncImageProvider(settings) == constant.TaskPlatformPromptHubsImage)) ||
				(relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && (model.IsFluxPortVideoChannel(channel.Type, settings) || isOpenAIVideoCreation(c, channel.Type, settings))) {
				// Switching to a protected protocol here would bypass its reservation.
				break
			}
		}
		service.AppendUsedChannel(c, channel.Id)
		promptHubs := c.GetString("task_plugin_key") == constant.TaskPlatformPromptHubsVideo
		if promptHubs && relayInfo.Action == "draft_upgrade" {
			draftClaim, taskErr = reservePromptHubsDraft(c, relayInfo, channel.Id)
			if taskErr != nil {
				break
			}
		}
		if relayInfo.TaskSubmissionScope != "" && !relayInfo.TaskSubmissionChannelBound {
			var fingerprint string
			if promptHubs || relayInfo.RelayMode == relayconstant.RelayModeImageSubmit || relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit {
				fingerprint = model.TaskChannelFingerprint(relayInfo.TaskSubmissionScope,
					common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl),
					common.GetContextKeyString(c, constant.ContextKeyChannelKey))
			}
			binding, bindErr := model.BindTaskSubmissionChannel(
				relayInfo.TaskSubmissionScope,
				relayInfo.PublicTaskID,
				relayInfo.TaskSubmissionLeaseToken,
				channel.Id,
				common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex),
				fingerprint,
			)
			if bindErr != nil {
				taskErr = service.TaskErrorWrapperLocal(bindErr, "task_idempotency_channel_failed", http.StatusInternalServerError)
				break
			}
			if binding.ChannelID != channel.Id {
				taskErr = service.TaskErrorWrapperLocal(errors.New("task idempotency channel changed concurrently"), "task_idempotency_channel_failed", http.StatusConflict)
				break
			}
			lockedChannel, loadErr := model.GetChannelById(binding.ChannelID, true)
			if loadErr != nil {
				taskErr = service.TaskErrorWrapperLocal(loadErr, "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
				break
			}
			relayInfo.LockedChannel = lockedChannel
			relayInfo.TaskSubmissionChannelBound = true
		}
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			stage = "read_body"
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		stage = "submit"
		result, taskErr = submit(c, relayInfo)
		if draftClaim != nil {
			draftRejected = promptHubsDraftRejected(taskErr)
		}
		if requestErr := c.Request.Context().Err(); requestErr != nil {
			diagnostics.cancelled("after_submit", retryParam.GetRetry()+1)
			taskErr = service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
			break
		}
		if taskErr == nil {
			diagnostics.attemptSucceeded(retryParam.GetRetry()+1, result)
			break
		}

		taskAPIError := taskSubmissionAPIError(taskErr)
		relayInfo.LastError = taskAPIError
		if relayInfo.TaskSubmissionScope != "" || relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit {
			// A timed out POST may have been accepted. Never fail it over to another key.
			taskErr.NoRetry = true
		}
		decision := decideTaskRetry(c, taskErr, common.RetryTimes-retryParam.GetRetry())
		service.RecordPolicyFailure(c, channel.Id, taskAPIError, decision)
		if !taskErr.LocalError {
			processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				taskAPIError,
				relayInfo)
		} else if requestplugin.Stopped(taskErr) {
			// A request plugin stopped the attempt; its error log shows what
			// the plugins did.
			service.RecordRelayErrorLog(c, channel.Id, taskReportError(taskErr), relayInfo)
		}

		willRetry := decision.Action == "retry"
		diagnostics.attemptFailed(retryParam.GetRetry()+1, channel, taskErr, willRetry)
		if !willRetry {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := common.LogText("retry: %s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	if taskErr != nil {
		diagnostics.failed(stage, "task_error", taskErr, false)
		return nil, taskErr
	}
	if result == nil {
		taskErr = service.TaskErrorWrapperLocal(errors.New("task submission returned no result"), "task_submit_failed", http.StatusInternalServerError)
		diagnostics.failed("submit", "missing_result", taskErr, false)
		return nil, taskErr
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_reserve", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	// Reserve any submit-time upward billing adjustment before persistence.
	// This keeps insertion failures fully refundable while ensuring settlement
	// after the barrier normally has a zero positive delta. A relayed event
	// stream is billed even when this reserve fails: settlement then charges
	// past the available quota, as it does for any usage above its reservation.
	if relayInfo.Billing != nil {
		stage = "reserve"
		diagnostics.reserve("reserve_start", result.Quota)
		if reserveErr := relayInfo.Billing.Reserve(result.Quota); reserveErr != nil {
			common.SysError(common.LogText("reserve adjusted task billing error: %s", reserveErr.Error()))
			if !c.Writer.Written() {
				taskErr = service.TaskErrorWrapperLocal(errors.New("insufficient quota for adjusted task cost"), string(types.ErrorCodeInsufficientUserQuota), http.StatusForbidden)
				diagnostics.failed("reserve", "insufficient_quota", taskErr, false)
				return nil, taskErr
			}
		} else {
			diagnostics.reserve("reserve_complete", result.Quota)
		}
	}
	if requestErr := c.Request.Context().Err(); requestErr != nil {
		diagnostics.cancelled("before_insert", retryParam.GetRetry()+1)
		return nil, service.TaskErrorWrapperLocal(requestErr, "request_cancelled", http.StatusRequestTimeout)
	}

	stage = "insert"
	task := model.InitTask(result.Platform, relayInfo)
	task.PrivateData.Execution = service.TaskExecutionSnapshotFromContext(c)
	if relayInfo.HasVideoSubmissionReservation() && task.Platform != constant.TaskPlatformFluxPortVideo {
		task.PrivateData.Execution.OpenAIVideoReceipt = common.GetPointer(isOpenAIVideoReceipt(c))
	}
	task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
	task.PrivateData.BillingSource = relayInfo.BillingSource
	task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
	task.PrivateData.TokenId = relayInfo.TokenId
	task.PrivateData.NodeName = common.NodeName
	task.PrivateData.PollingConfig = result.PollingConfig
	if result.Platform.UsesPollSchedule() {
		task.NextPollAt = service.NextTaskPollAt(result.Platform, c.Writer.Header().Get("Retry-After"), result.TaskData, time.Now())
	}
	if relayInfo.PromotionActivityKey != "" {
		task.PrivateData.PromotionRequestId = relayInfo.RequestId
		task.PrivateData.PromotionFreeUsage = relayInfo.PromotionFreeUsage
	}
	isTaskPricePatch := common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName)
	otherRatios := relayInfo.PriceData.OtherRatios()
	var multiplyByDuration *bool
	if relayInfo.PriceData.UsePrice {
		multiply := billing_setting.ShouldMultiplyTaskDuration(relayInfo.OriginModelName)
		multiplyByDuration = &multiply
	}
	var applyBillingRatios *bool
	if isTaskPricePatch {
		apply := false
		applyBillingRatios = &apply
		otherRatios = nil
	}
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		Version:            model.TaskBillingContextVersion,
		TieredSnapshot:     relayInfo.TieredBillingSnapshot,
		ModelPrice:         relayInfo.PriceData.ModelPrice,
		GroupRatio:         relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		ModelRatio:         relayInfo.PriceData.ModelRatio,
		OtherRatios:        otherRatios,
		OriginModelName:    relayInfo.OriginModelName,
		PerCallBilling:     isTaskPricePatch || relayInfo.PriceData.UsePrice,
		MultiplyByDuration: multiplyByDuration,
		ResolutionPrice:    relayInfo.TaskResolutionPrice,
		VideoResolution:    relayInfo.TaskVideoResolution,
		ApplyBillingRatios: applyBillingRatios,
	}
	task.Quota = result.Quota
	task.Data = result.TaskData
	if len(result.PluginState) > 0 {
		task.PrivateData.PluginState = result.PluginState
	}
	// A request plugin instance that may report the task gets it once, at
	// its final state.
	task.PrivateData.RequestPlugins = requestplugin.TaskReport(c, relayInfo)
	task.Action = relayInfo.Action
	if immediate := result.Immediate; immediate != nil {
		task.Status = model.TaskStatus(immediate.Status)
		task.Progress = immediate.Progress
		if immediate.Status == model.TaskStatusSuccess || immediate.Status == model.TaskStatusFailure {
			task.FinishTime = time.Now().Unix()
		}
		if immediate.Status == model.TaskStatusFailure {
			task.FailReason = immediate.Reason
		}
		if immediate.Url != "" {
			task.PrivateData.ResultURL = immediate.Url
		} else if immediate.Status == model.TaskStatusSuccess && task.Platform != constant.TaskPlatformPromptHubsImage {
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
	}
	// The presenter reads the in-memory snapshot. Asynchronous tasks also
	// need it in storage for polling and retrieval.
	var insertOmits []string
	immediateTerminal := result.Immediate != nil && (result.Immediate.Status == model.TaskStatusSuccess || result.Immediate.Status == model.TaskStatusFailure)
	if pluginruntime.DiscardsImmediateResult(c) {
		if immediateTerminal {
			task.PrivateData.ResultDiscarded = true
			insertOmits = append(insertOmits, "data")
		} else if pinned, ok := common.GetContextKeyType[pluginruntime.PinnedRoute](c, pluginruntime.ContextKeyPinnedRoute); ok {
			logger.LogWarn(c, common.LogText("task plugin route %s %s declares retainResult: false but returned an asynchronous result; retaining task %s", pinned.Route.Method, pinned.Route.Path, task.TaskID))
		}
	}
	diagnostics.insertStart(task)
	var insertErr error
	if relayInfo.TaskSubmissionScope != "" {
		insertErr = persistAcceptedTask(task, relayInfo)
	} else {
		insertErr = task.InsertWithContext(c.Request.Context(), insertOmits...)
	}
	if insertErr != nil {
		common.SysError(common.LogText("insert task error: %s", insertErr.Error()))
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to persist task"), "task_insert_failed", http.StatusInternalServerError)
		diagnostics.failed("insert", "database_error", taskErr, false)
		// The client of a relayed event stream already holds the vendor's
		// work, so it is settled and logged without a task row.
		if c.Writer.Written() {
			if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
				common.SysError(common.LogText("settle task billing error: %s", settleErr.Error()))
				return nil, taskErr
			}
			service.LogTaskConsumption(c, relayInfo, task)
		}
		return nil, taskErr
	}
	durable = true
	requestplugin.TaskCreated(c)
	if immediateTerminal {
		if task.Status == model.TaskStatusFailure {
			service.RefundPromotionUse(c, relayInfo)
		} else {
			service.CommitPromotionUse(c, relayInfo)
		}
		// Reported once settled, whatever the settlement did.
		defer requestplugin.ReportTask(task)
		defer service.NotifyPromptHubsVideo(task)
	}
	stage = "settle"
	diagnostics.durable(task)
	diagnostics.settleStart(task, result.Quota)

	if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
		common.SysError(common.LogText("settle task billing error: %s", settleErr.Error()))
		taskErr = service.TaskErrorWrapperLocal(errors.New("failed to settle task billing"), "task_billing_settlement_failed", http.StatusInternalServerError)
		diagnostics.failed("settle", "billing_error", taskErr, true)
		return nil, taskErr
	}
	perfmetrics.RecordImmediateTaskResult(relayInfo, result.Immediate)
	if task.Status != model.TaskStatusFailure {
		service.MarkRequestPolicySuccess(c, nil)
	} else {
		policy.AddEvent(service.PolicyEvent{Decision: service.PolicyDecision{Action: "stop", Reason: "task_failed", Source: "upstream"}})
	}
	service.LogTaskConsumption(c, relayInfo, task)
	diagnostics.complete(task, result.Quota)

	return &taskSubmissionOutcome{Result: result, Task: task, RelayInfo: relayInfo}, nil
}

func presentTaskSubmission(c *gin.Context, outcome *taskSubmissionOutcome) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	// A native route that relayed the vendor's event stream has answered.
	if c.Writer.Written() {
		diagnostics.present(outcome.Task, "native_stream")
		return
	}
	task := outcome.Task
	if receipt, ok := outcome.Result.ClientResponse.(*relay.TaskClientResponse); ok && receipt != nil {
		switch task.Platform {
		case constant.TaskPlatformPromptHubsImage:
			writePromptHubsImageReceipt(c, task)
		case constant.TaskPlatformFluxPortVideo:
			writeFluxPortVideoResponse(c, task)
		case constant.TaskPlatformTripo3D:
			writeTripo3DResponse(c, task, receipt.StatusCode)
		default:
			for name, values := range receipt.Header {
				for _, v := range values {
					c.Header(name, v)
				}
			}
			if common.HasPreferDirective(c.Request.Header, "respond-async") {
				c.Header("Preference-Applied", "respond-async")
			}
			imageTask := dto.NewImageTaskResponse(task.TaskID)
			imageTask.CreatedAt = task.CreatedAt
			if imageTask.CreatedAt == 0 {
				imageTask.CreatedAt = task.SubmitTime
			}
			imageTask.Model = outcome.RelayInfo.OriginModelName
			c.JSON(receipt.StatusCode, imageTask)
		}
		return
	}
	writeTaskRatioHeader(c, outcome.RelayInfo.PriceData.OtherRatios())
	if pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedRoute); exists {
		if pinned, ok := pinnedValue.(pluginruntime.PinnedRoute); ok && pinned.Plugin != nil && pinned.Route.Render != "" {
			view, err := service.BuildTaskPluginView(outcome.Task)
			requestValue, _ := c.Get(pluginruntime.ContextKeyRouteRequest)
			requestContext, _ := requestValue.(pluginruntime.RouteRequestContext)
			if err == nil {
				viewValue, valueErr := taskPluginProtocolJSONValue(view)
				if valueErr == nil {
					if body, callErr := pinned.Plugin.Engine.CallPath(c.Request.Context(), "native", []string{pinned.Route.Render}, requestContext.JSValue(), viewValue); callErr == nil {
						if replyErr := middleware.WriteNativeReply(c, http.StatusOK, body); replyErr == nil {
							diagnostics.present(outcome.Task, "native_presenter")
							return
						} else {
							logger.LogError(c, common.LogText("task plugin native submit presenter failed: %s", replyErr.Error()))
						}
					} else {
						logger.LogError(c, common.LogText("task plugin native submit presenter failed: %s", callErr.Error()))
					}
				} else {
					logger.LogError(c, common.LogText("encode task plugin native submit view failed: %s", valueErr.Error()))
				}
			} else {
				logger.LogError(c, common.LogText("build task plugin native submit view failed: %s", err.Error()))
			}
		}
	}
	writeHostTaskReceipt(c, task, outcome.RelayInfo.OriginModelName, "queued")
}

func writeTaskRatioHeader(c *gin.Context, ratios map[string]float64) {
	if ratios == nil {
		ratios = map[string]float64{}
	}
	if ratiosJSON, err := common.Marshal(ratios); err == nil {
		c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))
	}
}

func isOpenAIVideoReceipt(c *gin.Context) bool {
	pinned, ok := common.GetContextKeyType[pluginruntime.PinnedEndpoint](c, pluginruntime.ContextKeyPinnedEndpoint)
	return ok && pinned.Protocol == "openai_video" && pinned.Operation.Name == "create"
}

func writeHostTaskReceipt(c *gin.Context, task *model.Task, modelName, status string) {
	diagnostics := newTaskPluginSubmitDiagnostics(c)
	openAIVideo := isOpenAIVideoReceipt(c)
	if snapshot := task.PrivateData.Execution; snapshot != nil && snapshot.OpenAIVideoReceipt != nil {
		openAIVideo = *snapshot.OpenAIVideoReceipt
	}
	if openAIVideo {
		diagnostics.present(task, "openai_video_create")
		c.JSON(http.StatusOK, task.ToOpenAIVideo())
		return
	}
	createdAt := task.CreatedAt
	if createdAt == 0 {
		createdAt = task.SubmitTime
	}
	diagnostics.present(task, "host_fallback")
	c.JSON(http.StatusOK, map[string]any{
		"id":         task.TaskID,
		"task_id":    task.TaskID,
		"status":     status,
		"model":      modelName,
		"created_at": createdAt,
	})
}

func respondTaskSubmissionError(c *gin.Context, taskErr *taskdto.TaskError) {
	service.RecordRequestPolicyTermination(c, taskSubmissionAPIError(taskErr))
	newTaskPluginSubmitDiagnostics(c).presentError(taskErr)
	// The client of a relayed event stream already has the vendor's events,
	// including any error event; nothing can follow them.
	if c.Writer.Written() {
		return
	}
	if !taskErr.LocalError && common.IsQuotaError(taskErr.Code, taskErr.Message) {
		respondTaskError(c, taskErr)
		return
	}
	if middleware.RespondTaskPluginError(c, taskErr) {
		return
	}
	respondTaskError(c, taskErr)
}

func writePromptHubsImageReceipt(c *gin.Context, task *model.Task) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Location", "/v1/images/generations/"+task.TaskID)
	if task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		c.Header("Retry-After", "5")
	}
	if common.HasPreferDirective(c.Request.Header, "respond-async") {
		c.Header("Preference-Applied", "respond-async")
	}
	c.JSON(http.StatusAccepted, service.PublicImageReceipt(task))
}

func writeFluxPortVideoResponse(c *gin.Context, task *model.Task) {
	body, err := fluxport.VideoResponse(task)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to read FluxPort video task")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Location", "/v1/videos/"+task.TaskID)
	c.Header("Retry-After", fluxport.VideoRetryAfter(task))
	c.Data(http.StatusAccepted, "application/json", body)
}

func persistAcceptedTask(task *model.Task, relayInfo *relaycommon.RelayInfo) error {
	if task == nil {
		return errors.New("task is required")
	}
	if relayInfo == nil || relayInfo.TaskRelayInfo == nil || relayInfo.TaskSubmissionScope == "" {
		return task.Insert()
	}
	if err := model.InsertTaskWithSubmission(task, relayInfo.TaskSubmissionScope, relayInfo.TaskSubmissionLeaseToken); err != nil {
		return err
	}
	relayInfo.TaskSubmissionCompleted = true
	return nil
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	if !taskErr.LocalError && common.IsQuotaError(taskErr.Code, taskErr.Message) {
		c.JSON(taskErr.StatusCode, taskdto.TaskError{
			Code:    string(types.ErrorTypeUpstreamError),
			Message: common.UpstreamQuotaErrorMessage,
		})
		return
	}
	public := *taskErr
	public.Message = common.PublicErrorText(taskErr.Message)
	if taskErr.StatusCode == http.StatusTooManyRequests {
		public.Message = i18n.T(c, i18n.MsgRelayGroupUpstreamSaturated)
	}
	c.JSON(public.StatusCode, &public)
}

// taskSubmissionAPIError adapts a task error for the shared relay error paths.
// TaskError.Error is nil for many local rejections, so fall back to the message.
func taskSubmissionAPIError(taskErr *taskdto.TaskError) *types.NewAPIError {
	err := taskErr.Error
	if err == nil {
		err = errors.New(taskErr.Message)
	}
	return types.NewOpenAIError(err, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode)
}

// decideTaskRetry is the single retry decision for task submissions. The
// reason is recorded in the request policy decision events of the log details.
func decideTaskRetry(c *gin.Context, taskErr *taskdto.TaskError, retryTimes int) service.PolicyDecision {
	stop := service.PolicyDecision{Action: "stop", Source: "system"}
	retry := service.PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "system"}
	switch {
	case taskErr == nil:
		stop.Reason = "request_completed"
	case taskErr.NoRetry:
		stop.Reason = "task_accepted"
	case requestplugin.Stopped(taskErr):
		stop.Reason, stop.Source = "local_rejection", "plugin"
	case service.ShouldSkipRetryAfterChannelAffinityFailure(c):
		stop.Reason, stop.Source = "strict_session", "session_rule"
		if source := service.RequestPolicy(c).SessionModeSource; source != "" {
			stop.Source = source
		}
	case retryTimes <= 0:
		stop.Reason, stop.Source = "attempt_budget_exhausted", "global"
	case service.GetChannelConstraints(c).SuppressesRetry():
		stop.Reason, stop.Source = "pinned_channel", "channel_constraint"
	case taskErr.Code == "async_image_not_supported":
		return retry
	case taskErr.StatusCode == http.StatusTooManyRequests, taskErr.StatusCode == 307:
		return retry
	case taskErr.StatusCode/100 == 5:
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			stop.Reason = "system_retry_exclusion"
			break
		}
		return retry
	case taskErr.StatusCode == http.StatusBadRequest, taskErr.StatusCode == 408:
		// azure处理超时不重试
		stop.Reason = "status_not_retryable"
	case taskErr.LocalError:
		stop.Reason = "local_rejection"
	case taskErr.StatusCode/100 == 2:
		stop.Reason = "system_retry_exclusion"
	default:
		return retry
	}
	return stop
}
