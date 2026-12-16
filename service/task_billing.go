package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// LogTaskConsumption 记录任务消费日志和统计信息（仅记录，不涉及实际扣费）。
// 实际扣费已由 BillingSession（PreConsumeBilling + SettleBilling）完成。
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo) {
	tokenName := c.GetString("token_name")
	logContent := fmt.Sprintf("操作 %s", info.Action)
	if info.ImageOperation != "" {
		logContent = fmt.Sprintf("图片操作 %s", info.ImageOperation)
	}
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = fmt.Sprintf("%s，按次计费", logContent)
	} else {
		if otherRatios := info.PriceData.OtherRatios(); len(otherRatios) > 0 {
			var contents []string
			for key, ra := range otherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
			if len(contents) > 0 {
				logContent = fmt.Sprintf("%s, 计算参数：%s", logContent, strings.Join(contents, ", "))
			}
		}
	}
	other := make(map[string]interface{})
	other["is_task"] = true
	other["request_path"] = c.Request.URL.Path
	other["model_price"] = info.PriceData.ModelPrice
	if info.TaskResolutionPrice {
		other["video_resolution"] = info.TaskVideoResolution
		other["resolution_price"] = true
	}
	if info.PriceData.ModelRatio > 0 {
		other["model_ratio"] = info.PriceData.ModelRatio
	}
	other["group_ratio"] = info.PriceData.GroupRatioInfo.GroupRatio
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = info.PriceData.GroupRatioInfo.GroupSpecialRatio
	}
	if info.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = info.UpstreamModelName
	}
	appendBillingInfo(info, other)
	attachQuotaSaturation(c, info, other)
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		Other:     other,
	})
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, info.PriceData.Quota)
	model.UpdateChannelUsedQuota(info.ChannelId, info.PriceData.Quota)
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("获取令牌 key 失败 (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

// taskAdjustFunding 调整任务的资金来源（钱包或订阅），delta > 0 表示扣费，delta < 0 表示退还。
func taskAdjustFunding(task *model.Task, delta int) error {
	if taskIsSubscription(task) {
		return model.PostConsumeUserSubscriptionDelta(task.PrivateData.SubscriptionId, int64(delta))
	}
	if delta > 0 {
		return model.DecreaseUserQuota(task.UserId, delta, false)
	}
	return model.IncreaseUserQuota(task.UserId, -delta, false)
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
// 令牌调整失败必须返回给账务流程，不能只记录日志后继续清除任务额度。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int) error {
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return nil
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		return fmt.Errorf("令牌不存在或 key 为空 (tokenId=%d)", task.PrivateData.TokenId)
	}
	var err error
	if delta > 0 {
		err = model.DecreaseTokenQuota(task.PrivateData.TokenId, tokenKey, delta)
	} else {
		err = model.IncreaseTokenQuota(task.PrivateData.TokenId, tokenKey, -delta)
	}
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
		return err
	}
	return nil
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) map[string]interface{} {
	other := make(map[string]interface{})
	if task.PrivateData.PromotionFreeUsage {
		other["promotion_free_usage"] = true
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		other["model_price"] = bc.ModelPrice
		if bc.ResolutionPrice {
			other["video_resolution"] = bc.VideoResolution
			other["resolution_price"] = true
		}
		if bc.ModelRatio > 0 {
			other["model_ratio"] = bc.ModelRatio
		}
		other["group_ratio"] = bc.GroupRatio
		if priceData := taskBillingContextPriceData(bc); priceData != nil {
			for k, v := range priceData.OtherRatios() {
				other[k] = v
			}
		}
	}
	props := task.Properties
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = props.UpstreamModelName
	}
	return other
}

func taskBillingContextPriceData(bc *model.TaskBillingContext) *types.PriceData {
	if bc == nil {
		return nil
	}
	ratios := taskBillingRatiosForContext(bc, bc.OtherRatios)
	if len(ratios) == 0 {
		return nil
	}
	priceData := &types.PriceData{}
	if !priceData.ReplaceOtherRatios(ratios) {
		return nil
	}
	return priceData
}

func taskBillingRatiosForContext(bc *model.TaskBillingContext, ratios map[string]float64) map[string]float64 {
	if len(ratios) == 0 || bc == nil {
		return ratios
	}
	if bc.ApplyBillingRatios != nil && !*bc.ApplyBillingRatios {
		return nil
	}
	if !bc.PerCallBilling {
		return ratios
	}
	multiplyDuration := bc.MultiplyByDuration == nil || *bc.MultiplyByDuration
	return billing_setting.FilterTaskBillingRatios(ratios, multiplyDuration, bc.ResolutionPrice)
}

// MergeTaskBillingRatios merges upstream-observed task ratios into the
// submission-time billing snapshot while preserving its billing policy.
func MergeTaskBillingRatios(task *model.Task, ratios map[string]float64) {
	if task == nil || task.PrivateData.BillingContext == nil {
		return
	}
	billingContext := task.PrivateData.BillingContext
	billingRatios := taskBillingRatiosForContext(billingContext, ratios)
	if len(billingRatios) == 0 {
		return
	}
	priceData := taskBillingContextPriceData(billingContext)
	if priceData == nil {
		priceData = &types.PriceData{}
	}
	for name, ratio := range billingRatios {
		priceData.AddOtherRatio(name, ratio)
	}
	billingContext.OtherRatios = priceData.OtherRatios()
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，将预扣的 quota 退还给用户（支持钱包和订阅），并退还令牌额度。
// 返回资金来源是否已成功退还；失败时保留 quota，供显式重试或人工对账。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) bool {
	if !refundTaskPromotionUse(ctx, task) {
		// Keep the quota marker pending so a later reconciliation can retry both
		// the activity refund and the funding refund without losing accounting.
		return false
	}
	quota := task.Quota
	if quota == 0 {
		return true
	}

	// 1. 退还资金来源（钱包或订阅）
	if err := taskAdjustFunding(task, -quota); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("退还资金来源失败 task %s: %s", task.TaskID, err.Error()))
		return false
	}

	// 2. 退还令牌额度。资金已经调整时，令牌失败必须补偿资金并保留
	// task quota，避免下一次重试重复退款。
	if err := taskAdjustTokenQuota(ctx, task, -quota); err != nil {
		if rollbackErr := taskAdjustFunding(task, quota); rollbackErr != nil {
			logger.LogError(ctx, fmt.Sprintf("令牌退款失败且资金补偿失败 task %s: token=%v funding=%v", task.TaskID, err, rollbackErr))
		}
		return false
	}

	// 3. 先清除持久化标记，确保后续重试不会再次退款。回写失败时同时
	// 补偿令牌和资金，保留原额度供后续重试或人工对账。
	task.Quota = 0
	if err := task.UpdateQuota(); err != nil {
		task.Quota = quota
		rollbackTokenErr := taskAdjustTokenQuota(ctx, task, quota)
		rollbackFundingErr := taskAdjustFunding(task, quota)
		logger.LogError(ctx, fmt.Sprintf("退款清除 task quota 失败，已尝试补偿 task %s: persist=%v token=%v funding=%v", task.TaskID, err, rollbackTokenErr, rollbackFundingErr))
		return false
	}

	// The submit log counted the reservation as cumulative usage. Keep the
	// user/channel totals aligned with the actual net charge after refund.
	model.UpdateUserUsedQuota(task.UserId, -quota)
	model.UpdateChannelUsedQuota(task.ChannelId, -quota)

	// 4. 记录日志
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	other["reason"] = reason
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     quota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
	})
	return true
}

// RecalculateTaskQuota 通用的异步差额结算。
// actualQuota 是任务完成后的实际应扣额度，与预扣额度 (task.Quota) 做差额结算。
// reason 用于日志记录（例如 "token重算" 或 "adaptor调整"）。
// clamps 可选：若计算 actualQuota 时发生额度饱和，将其记入日志 admin_info（仅管理员可见）。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason string, clamps ...*common.QuotaClamp) {
	if err := recalculateTaskQuota(ctx, task, actualQuota, reason, clamps...); err != nil {
		logger.LogError(ctx, fmt.Sprintf("任务 %s 差额结算未完成，已尝试补偿: %s", task.TaskID, err.Error()))
	}
}

func recalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason string, clamps ...*common.QuotaClamp) error {
	if actualQuota < 0 {
		return nil
	}
	preConsumedQuota := task.Quota
	quotaDelta := actualQuota - preConsumedQuota

	if quotaDelta == 0 {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 预扣费准确（%s，%s）",
			task.TaskID, logger.LogQuota(actualQuota), reason))
		return nil
	}

	logger.LogInfo(ctx, fmt.Sprintf("任务 %s 差额结算：delta=%s（实际：%s，预扣：%s，%s）",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason,
	))

	// 调整资金来源
	if err := taskAdjustFunding(task, quotaDelta); err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算资金调整失败 task %s: %s", task.TaskID, err.Error()))
		return err
	}

	// 调整令牌额度
	if err := taskAdjustTokenQuota(ctx, task, quotaDelta); err != nil {
		if rollbackErr := taskAdjustFunding(task, -quotaDelta); rollbackErr != nil {
			logger.LogError(ctx, fmt.Sprintf("差额结算令牌调整失败且资金补偿失败 task %s: token=%v funding=%v", task.TaskID, err, rollbackErr))
		}
		return err
	}

	task.Quota = actualQuota
	if err := task.UpdateQuota(); err != nil {
		task.Quota = preConsumedQuota
		rollbackTokenErr := taskAdjustTokenQuota(ctx, task, -quotaDelta)
		rollbackFundingErr := taskAdjustFunding(task, -quotaDelta)
		logger.LogError(ctx, fmt.Sprintf("差额结算回写 quota 失败，已尝试补偿 task %s: persist=%v token=%v funding=%v", task.TaskID, err, rollbackTokenErr, rollbackFundingErr))
		return err
	}

	var logType int
	var logQuota int
	if quotaDelta > 0 {
		logType = model.LogTypeConsume
		logQuota = quotaDelta
	} else {
		logType = model.LogTypeRefund
		logQuota = -quotaDelta
	}
	// The submit log already counted the pre-consumed amount and incremented
	// request_count. Only adjust the cumulative net usage for the difference;
	// settlement must never count a second request.
	model.UpdateUserUsedQuota(task.UserId, quotaDelta)
	model.UpdateChannelUsedQuota(task.ChannelId, quotaDelta)
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	other["pre_consumed_quota"] = preConsumedQuota
	other["actual_quota"] = actualQuota
	for _, clamp := range clamps {
		attachQuotaSaturationToOther(other, clamp)
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   reason,
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
		NodeName:  task.PrivateData.NodeName,
	})
	return nil
}

// RecalculateTaskQuotaByTokens 根据实际 token 消耗重新计费（异步差额结算）。
// 当任务成功且返回了 totalTokens 时，根据模型倍率和分组倍率重新计算实际扣费额度，
// 与预扣费的差额进行补扣或退还。支持钱包和订阅计费来源。
func RecalculateTaskQuotaByTokens(ctx context.Context, task *model.Task, totalTokens int) {
	if totalTokens <= 0 {
		return
	}

	modelName := taskModelName(task)
	var modelRatio, finalGroupRatio float64
	if billingContext := task.PrivateData.BillingContext; billingContext != nil && billingContext.Version >= model.TaskBillingContextVersion {
		if billingContext.GroupRatio == 0 {
			RecalculateTaskQuota(ctx, task, 0, "token重算：提交时分组倍率为 0")
			return
		}
		modelRatio = billingContext.ModelRatio
		finalGroupRatio = billingContext.GroupRatio
	} else {
		var hasRatioSetting bool
		modelRatio, hasRatioSetting, _ = ratio_setting.GetModelRatio(modelName)
		if !hasRatioSetting {
			return
		}

		group := task.Group
		userGroup := ""
		user, userErr := model.GetUserById(task.UserId, false)
		if userErr == nil {
			userGroup = user.Group
			if group == "" {
				group = userGroup
			}
		}
		if group == "" {
			return
		}

		finalGroupRatio = ratio_setting.GetGroupRatio(group)
		if specialRatio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group); ok {
			finalGroupRatio = specialRatio
		}
	}
	if modelRatio <= 0 || finalGroupRatio <= 0 {
		return
	}

	// 计算 OtherRatios 乘积（视频折扣、时长等）
	otherMultiplier := 1.0
	if priceData := taskBillingContextPriceData(task.PrivateData.BillingContext); priceData != nil {
		otherMultiplier = priceData.OtherRatioMultiplier()
	}

	// 计算实际应扣费额度: totalTokens * modelRatio * groupRatio * otherMultiplier（饱和转换，防止溢出成负数）
	actualQuota, clamp := common.QuotaFromFloatChecked(float64(totalTokens) * modelRatio * finalGroupRatio * otherMultiplier)

	reason := fmt.Sprintf("token重算：tokens=%d, modelRatio=%.2f, groupRatio=%.2f, otherMultiplier=%.4f", totalTokens, modelRatio, finalGroupRatio, otherMultiplier)
	RecalculateTaskQuota(ctx, task, actualQuota, reason, clamp)
}
