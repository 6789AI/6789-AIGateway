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
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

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

	defer func() {
		if newAPIError != nil {
			logger.LogError(c, fmt.Sprintf("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			newAPIError = relayErrorForClient(newAPIError, requestId)
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, newAPIError.ToOpenAIError())
			case types.RelayFormatClaude:
				c.JSON(newAPIError.StatusCode, gin.H{
					"type":  "error",
					"error": newAPIError.ToClaudeError(),
				})
			default:
				c.JSON(newAPIError.StatusCode, gin.H{
					"error": newAPIError.ToOpenAIError(),
				})
			}
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest)
		}
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}
	defer func() {
		if newAPIError != nil {
			service.RefundPromotionUse(c, relayInfo)
			return
		}
		service.CommitPromotionUse(c, relayInfo)
	}()

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		addUsedChannel(c, channel.Id)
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

		if newAPIError == nil {
			relayInfo.LastError = nil
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError)

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if openaiErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

func isUpstreamQuotaError(err *types.NewAPIError) bool {
	// 本站预扣费也会返回相同的错误码和提示，只有上游响应需要隐藏。
	if err.GetErrorType() == types.ErrorTypeNewAPIError {
		switch err.GetErrorCode() {
		case types.ErrorCodeBadResponse, types.ErrorCodeBadResponseBody, types.ErrorCodeBadResponseStatusCode:
			return common.IsQuotaError(err.Error())
		}
		return false
	}
	upstream, _ := err.RelayError.(types.OpenAIError)
	return common.IsQuotaError(string(err.GetErrorCode()), upstream.Type, err.Error())
}

func relayErrorForClient(err *types.NewAPIError, requestID string) *types.NewAPIError {
	if isUpstreamQuotaError(err) {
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

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.Error())))
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = err.GetErrorType()
		other["error_code"] = err.GetErrorCode()
		other["status_code"] = err.StatusCode
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		if isUpstreamQuotaError(err) {
			adminInfo["upstream_quota_error"] = true
		}
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		model.RecordErrorLog(c, userId, channelId, modelName, tokenName, err.MaskSensitiveErrorWithStatusCode(), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	}

}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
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
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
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

func RelayTaskFetch(c *gin.Context) {
	relayTaskFetch(c, 0)
}

func RelayImageTaskFetch(c *gin.Context) {
	relayTaskFetch(c, relayconstant.RelayModeImageFetch)
}

func relayTaskFetch(c *gin.Context, relayMode int) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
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

func RelayTask(c *gin.Context) {
	relayTask(c, 0)
}

func RelayImageTask(c *gin.Context) {
	relayTask(c, relayconstant.RelayModeImageSubmit)
}

// A channel's URL or a multi-key slot can change between a timeout and
// retry. Sending the same key to a different account cannot deduplicate it.
func imageChannelFingerprint(scope, baseURL, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope+"\x00"+baseURL+"\x00"+key)))
}

func prepareTaskSubmission(c *gin.Context, relayInfo *relaycommon.RelayInfo) (bool, *taskdto.TaskError) {
	channelSettings, _ := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
	isImage := relayInfo.RelayMode == relayconstant.RelayModeImageSubmit
	isTripo := relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit
	const fluxVideoScope = "fluxport-video"
	clientKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	channelType := common.GetContextKeyInt(c, constant.ContextKeyChannelType)
	isFluxVideo := relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && model.IsFluxPortVideoChannel(channelType, channelSettings)
	if !isFluxVideo && clientKey != "" && (c.Request.URL.Path == "/v1/videos" || c.Request.URL.Path == "/v1/video/generations") {
		// The same model can be routed to a different protocol on a later
		// request. Never let it repeat a previous FluxPort POST.
		scope := model.TaskSubmissionScopeHash(relayInfo.UserId, relayInfo.TokenId, fluxVideoScope, clientKey)
		if exists, err := model.HasTaskSubmission(scope); err != nil {
			return false, service.TaskErrorWrapperLocal(err, "task_idempotency_failed", http.StatusServiceUnavailable)
		} else if exists {
			return false, service.TaskErrorWrapperLocal(errors.New("this key is bound to a FluxPort video submission, check the original task"), "idempotency_conflict", http.StatusConflict)
		}
	}
	if isImage || isTripo {
		if !channelSettings.AsyncImageEnabled || model.AsyncImageProvider(channelSettings) != dto.AsyncImageProviderFluxPort {
			return false, nil
		}
	} else if !isFluxVideo {
		return false, nil
	}

	scopePath := c.Request.URL.Path
	if isFluxVideo {
		// FluxPort video does not document upstream idempotency. Serialize
		// both video entry points locally and never forward this header.
		scopePath = fluxVideoScope
		if clientKey == "" {
			clientKey = uuid.NewString()
		}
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
	if isFluxVideo {
		c.Header("Idempotency-Key", clientKey)
	}
	sourceKey := clientKey
	if sourceKey == "" {
		sourceKey = relayInfo.RequestId
		if sourceKey == "" {
			sourceKey = model.GenerateTaskID()
		}
	}
	scopeHash := model.TaskSubmissionScopeHash(relayInfo.UserId, relayInfo.TokenId, scopePath, sourceKey)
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
	} else if !isFluxVideo {
		relayInfo.UpstreamIdempotencyKey = "newapi-" + scopeHash
	}
	if clientKey == "" && !modal {
		return false, nil
	}

	storage, err := common.GetBodyStorage(c)
	if err != nil {
		status := http.StatusBadRequest
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		return false, service.TaskErrorWrapperLocal(err, "read_request_body_failed", status)
	}
	reader, err := storage.NewReader()
	if err != nil {
		return false, service.TaskErrorWrapperLocal(err, "read_request_body_failed", http.StatusBadRequest)
	}
	requestHasher := sha256.New()
	_, _ = io.WriteString(requestHasher, c.Request.Method)
	_, _ = io.WriteString(requestHasher, "\x00"+c.Request.URL.Path+"\x00"+c.GetHeader("Content-Type")+"\x00")
	_, copyErr := io.Copy(requestHasher, reader)
	closeErr := reader.Close()
	if copyErr != nil {
		return false, service.TaskErrorWrapperLocal(copyErr, "read_request_body_failed", http.StatusBadRequest)
	}
	if closeErr != nil {
		return false, service.TaskErrorWrapperLocal(closeErr, "read_request_body_failed", http.StatusBadRequest)
	}

	requestHash := fmt.Sprintf("%x", requestHasher.Sum(nil))
	if relayInfo.PublicTaskID == "" {
		relayInfo.PublicTaskID = model.GenerateTaskID()
	}
	reservation, err := model.ReserveTaskSubmission(scopeHash, requestHash, relayInfo.PublicTaskID, relayInfo.UserId, relayInfo.TokenId)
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
	case model.TaskSubmissionReplay:
		task, exists, getErr := model.GetByTaskId(relayInfo.UserId, reservation.TaskID)
		if getErr != nil {
			return false, service.TaskErrorWrapperLocal(getErr, "task_idempotency_failed", http.StatusInternalServerError)
		}
		if !exists || task == nil {
			return false, service.TaskErrorWrapperLocal(errors.New("the idempotent task no longer exists"), "idempotent_task_gone", http.StatusGone)
		}
		if isFluxVideo {
			if task.Platform != constant.TaskPlatformFluxPortVideo || task.PrivateData.TokenId != relayInfo.TokenId {
				return false, service.TaskErrorWrapperLocal(errors.New("unexpected FluxPort video task"), "idempotency_conflict", http.StatusConflict)
			}
			writeFluxPortVideoResponse(c, task)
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
		if task.Platform != constant.TaskPlatformFluxPort || task.Action != constant.TaskActionImageGenerate {
			return false, service.TaskErrorWrapperLocal(errors.New("unexpected image task"), "idempotency_conflict", http.StatusConflict)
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

	// Reclaimed leases may already have reached FluxPort. Only a new
	// reservation can safely be released after a local validation error.
	relayInfo.DiscardUnsentSubmission = (modal || isFluxVideo) && reservation.TaskID == relayInfo.PublicTaskID
	relayInfo.PublicTaskID = reservation.TaskID
	relayInfo.TaskSubmissionScope = scopeHash
	relayInfo.TaskSubmissionLeaseToken = reservation.LeaseToken
	if reservation.ChannelID == 0 {
		if replay != nil {
			return false, service.TaskErrorWrapperLocal(errors.New("missing original Tripo3D channel"), "task_idempotency_channel_unavailable", http.StatusServiceUnavailable)
		}
		return false, nil
	}
	if isFluxVideo {
		// The previous POST may have succeeded even when its receipt was
		// lost. A bound reservation must never authorize another POST.
		return false, service.TaskErrorWrapperLocal(errors.New("previous video submission could not be confirmed, check with the provider before creating a new task"), "idempotency_uncertain", http.StatusConflict)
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
	_, pinned := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId)
	supported := model.ChannelSupportsAsyncImage(lockedChannel, relayInfo.OriginModelName)
	if isTripo {
		supported = model.ChannelSupportsTripo3D(lockedChannel, c.Request.URL.Path, relayInfo.OriginModelName)
	}
	if lockedChannel.Status != common.ChannelStatusEnabled ||
		model.AsyncImageProvider(lockedChannel.GetOtherSettings()) != dto.AsyncImageProviderFluxPort ||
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
	if reservation.ChannelFingerprint != imageChannelFingerprint(scopeHash, lockedChannel.GetBaseURL(), key) {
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
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if relayMode != 0 {
		relayInfo.RelayMode = relayMode
	}
	var result *relay.TaskSubmitResult
	var taskErr *taskdto.TaskError
	defer func() {
		if taskErr != nil && relayInfo.Billing != nil {
			relayInfo.Billing.Refund(c)
		}
		if taskErr != nil {
			service.RefundPromotionUse(c, relayInfo)
			if !relayInfo.TaskSubmissionCompleted {
				release := model.FailTaskSubmission
				if relayInfo.DiscardUnsentSubmission {
					release = model.DiscardUnsentTaskSubmission
				}
				if failErr := release(relayInfo.TaskSubmissionScope, relayInfo.PublicTaskID, relayInfo.TaskSubmissionLeaseToken); failErr != nil {
					logger.LogError(c, "failed to release task idempotency reservation: "+failErr.Error())
				}
			}
		}
	}()

	handled, taskErr := prepareTaskSubmission(c, relayInfo)
	if taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}
	if handled {
		return
	}

	if resolveErr := relay.ResolveOriginTask(c, relayInfo); resolveErr != nil {
		taskErr = resolveErr
		respondTaskError(c, taskErr)
		return
	}

	requestPath := common.GetContextKeyString(c, constant.ContextKeyChannelSelectionPath)
	if requestPath == "" {
		requestPath = c.Request.URL.Path
	}
	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: requestPath,
		Retry:       common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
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
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}

		if retryParam.GetRetry() > 0 &&
			((relayInfo.RelayMode == relayconstant.RelayModeImageSubmit && model.AsyncImageProvider(channel.GetOtherSettings()) == dto.AsyncImageProviderFluxPort) ||
				(relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && model.IsFluxPortVideoChannel(channel.Type, channel.GetOtherSettings()))) {
			// Entering FluxPort here would bypass its initial reservation.
			break
		}
		addUsedChannel(c, channel.Id)
		if relayInfo.TaskSubmissionScope != "" && !relayInfo.TaskSubmissionChannelBound {
			var fingerprint string
			if relayInfo.RelayMode == relayconstant.RelayModeImageSubmit || relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit {
				fingerprint = imageChannelFingerprint(relayInfo.TaskSubmissionScope,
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
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		result, taskErr = relay.RelayTaskSubmit(c, relayInfo)
		if taskErr == nil {
			break
		}

		if !taskErr.LocalError {
			processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode))
		}

		// A submission timeout can still mean that FluxPort accepted and
		// charged the task. Never fail it over to another key or channel.
		if relayInfo.RelayMode == relayconstant.RelayModeTripo3DSubmit ||
			(relayInfo.RelayMode == relayconstant.RelayModeImageSubmit && relayInfo.UpstreamIdempotencyKey != "") ||
			(relayInfo.RelayMode == relayconstant.RelayModeVideoSubmit && model.IsFluxPortVideoChannel(relayInfo.ChannelType, relayInfo.ChannelOtherSettings)) {
			break
		}
		if !shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		taskQuota := result.Quota
		if result.ClientResponse != nil && relayInfo.Billing != nil {
			// Async tasks retain the full reservation until their terminal state.
			// This leaves a durable refund/settlement amount if the process exits.
			taskQuota = relayInfo.Billing.GetPreConsumedQuota()
		}
		task := model.InitTask(result.Platform, relayInfo)
		if result.Platform.UsesPollSchedule() {
			now := time.Now()
			task.NextPollAt = service.NextTaskPollAt(result.Platform, c.Writer.Header().Get("Retry-After"), result.TaskData, now)
		}
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		task.PrivateData.PollingConfig = result.PollingConfig
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		task.PrivateData.TokenId = relayInfo.TokenId
		task.PrivateData.NodeName = common.NodeName
		if relayInfo.PromotionActivityKey != "" {
			task.PrivateData.PromotionRequestId = relayInfo.RequestId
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
		task.Quota = taskQuota
		task.Data = result.TaskData
		task.Action = relayInfo.Action

		if result.ClientResponse != nil {
			if insertErr := persistAcceptedTask(task, relayInfo); insertErr != nil {
				taskErr = service.TaskErrorWrapperLocal(insertErr, "insert_task_failed", http.StatusInternalServerError)
			} else {
				relayInfo.PriceData.Quota = taskQuota
				service.LogTaskConsumption(c, relayInfo)
				if task.Platform == constant.TaskPlatformFluxPortVideo {
					writeFluxPortVideoResponse(c, task)
					return
				}
				if task.Platform == constant.TaskPlatformTripo3D {
					writeTripo3DResponse(c, task, result.ClientResponse.StatusCode)
					return
				}
				for name, values := range result.ClientResponse.Header {
					for _, value := range values {
						c.Header(name, value)
					}
				}
				if common.HasPreferDirective(c.Request.Header, "respond-async") {
					c.Header("Preference-Applied", "respond-async")
				}
				createdAt := task.CreatedAt
				if createdAt == 0 {
					createdAt = task.SubmitTime
				}
				imageTask := dto.NewImageTaskResponse(task.TaskID)
				imageTask.CreatedAt = createdAt
				imageTask.Model = relayInfo.OriginModelName
				body, marshalErr := common.Marshal(imageTask)
				if marshalErr != nil {
					common.SysError("marshal image task response error: " + marshalErr.Error())
					c.Status(http.StatusInternalServerError)
				} else {
					c.Data(result.ClientResponse.StatusCode, "application/json", body)
				}
			}
		} else {
			if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
				common.SysError("settle task billing error: " + settleErr.Error())
			}
			service.LogTaskConsumption(c, relayInfo)
			if insertErr := task.Insert(); insertErr != nil {
				common.SysError("insert task error: " + insertErr.Error())
			}
		}
	}
	if taskErr != nil {
		respondTaskError(c, taskErr)
	}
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
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *taskdto.TaskError, retryTimes int) bool {
	if taskErr == nil {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if taskErr.Code == "async_image_not_supported" {
		return true
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
