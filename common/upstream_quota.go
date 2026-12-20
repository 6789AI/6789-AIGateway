package common

import "strings"

const UpstreamQuotaErrorMessage = "当前模型故障，请联系6789管理员"

// IsQuotaError matches provider error codes, messages and wrapped task errors.
// Callers must distinguish local billing errors before hiding provider details.
func IsQuotaError(details ...string) bool {
	for _, detail := range details {
		if detail == "" {
			continue
		}
		lower := strings.ToLower(detail)
		for _, marker := range []string{
			"insufficient_user_quota", "pre_consume_token_quota_failed", "insufficient_quota",
			"insufficient_balance", "insufficient_credit", "billing_hard_limit_reached",
			"预扣费额度失败", "预扣费失败", "预扣额度失败", "需要预扣费额度",
			"额度不足", "余额不足", "配额不足", "额度已用尽",
			"quota exhausted", "quota is exhausted", "quota is not enough", "insufficient quota", "insufficient balance",
			"insufficient credit", "credit balance is too low", "exceeded your current quota",
		} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}
