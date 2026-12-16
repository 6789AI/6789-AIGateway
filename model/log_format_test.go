package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFormatUserLogsStripsQuotaSaturation verifies the admin-only quota
// saturation marker (nested under other.admin_info) is removed for non-admin
// log views, since formatUserLogs strips the whole admin_info object.
func TestFormatUserLogsStripsQuotaSaturation(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"admin_info": map[string]interface{}{
			"quota_saturation": map[string]interface{}{
				"op":      "QuotaFromDecimal",
				"kind":    "overflow",
				"clamped": common.MaxQuota,
			},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	_, hasAdminInfo := parsed["admin_info"]
	require.False(t, hasAdminInfo, "admin_info (and nested quota_saturation) must be stripped for non-admin views")
	// Non-admin billing fields remain visible.
	require.Contains(t, parsed, "model_price")
}

func TestUpstreamQuotaLogVisibility(t *testing.T) {
	truncateTables(t)
	original := &Log{
		UserId: 81, TokenId: 82, Type: LogTypeError, RequestId: "local-id",
		Content: "status_code=403, 预扣费额度失败, 用户剩余额度: ＄0.030000, 需要预扣费额度: ＄0.060000 (request id: upstream-id)",
		Other:   `{"error_type":"openai_error","error_code":"insufficient_user_quota","status_code":403,"admin_info":{"use_channel":["1"]}}`,
	}
	require.NoError(t, LOG_DB.Create(original).Error)

	userLogs, _, err := GetUserLogs(81, LogTypeError, 0, 0, "", "", 0, 10, "", "local-id", "")
	require.NoError(t, err)
	tokenLogs, err := GetLogByTokenId(82)
	require.NoError(t, err)
	for _, logs := range [][]*Log{userLogs, tokenLogs} {
		require.Len(t, logs, 1)
		assert.Equal(t, "当前模型故障，请联系6789管理员", logs[0].Content)
		assert.JSONEq(t, `{"status_code":403}`, logs[0].Other)
		assert.Equal(t, original.RequestId, logs[0].RequestId)
	}

	adminLogs, _, err := GetAllLogs(LogTypeError, 0, 0, "", "", "", 0, 10, 0, "", "local-id", "")
	require.NoError(t, err)
	require.Len(t, adminLogs, 1)
	assert.Equal(t, original.Content, adminLogs[0].Content)
	assert.JSONEq(t, original.Other, adminLogs[0].Other)
}

func TestFormatUserLogsHidesQuotaFailureDetails(t *testing.T) {
	logs := []*Log{
		{Type: LogTypeError, Content: "status_code=403, 用户额度不足, 剩余额度: $0.00"},
		{Type: LogTypeError, Content: "required $0.06", Other: `{"admin_info":{"upstream_quota_error":true}}`},
		{Type: LogTypeRefund, Other: `{"task_id":"task_1","reason":"token quota is not enough, need quota: $0.06"}`},
		{Type: LogTypeError, Content: "status_code=403, permission denied", Other: `{"error_code":"access_denied"}`},
		{Type: LogTypeConsume, Content: "余额不足"},
		{Type: LogTypeError, Content: "用户额度不足, 剩余额度: $0.00", Other: `{"error_type":"new_api_error","error_code":"insufficient_user_quota"}`},
		{Type: LogTypeConsume, Other: `{"stream_status":{"errors":["eof","预扣费失败, $0.06"],"end_error":"余额不足 $0.03"}}`},
	}
	formatUserLogs(logs, 0)

	assert.Equal(t, "当前模型故障，请联系6789管理员", logs[0].Content)
	assert.Equal(t, "当前模型故障，请联系6789管理员", logs[1].Content)
	assert.JSONEq(t, `{"task_id":"task_1","reason":"当前模型故障，请联系6789管理员"}`, logs[2].Other)
	assert.Equal(t, "status_code=403, permission denied", logs[3].Content)
	assert.JSONEq(t, `{"error_code":"access_denied"}`, logs[3].Other)
	assert.Equal(t, "余额不足", logs[4].Content)
	assert.Equal(t, "用户额度不足, 剩余额度: $0.00", logs[5].Content)
	assert.JSONEq(t, `{"stream_status":{"errors":["eof","当前模型故障，请联系6789管理员"],"end_error":"当前模型故障，请联系6789管理员"}}`, logs[6].Other)
}
