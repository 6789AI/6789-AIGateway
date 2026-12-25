package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHJMVideoLogVisibility(t *testing.T) {
	truncateTables(t)
	const details = `"is_model_mapped":true,"upstream_model_name":"private-model","response_model":{"upstream_model":"private-model"},"task_id":"task_public","model_price":0.2,"subscription_total":9007199254740993`
	for _, log := range []*Log{
		{Type: LogTypeError, Content: "private-error", Other: `{"admin_info":{"task_plugin":{"key":"hjm_c19"}},"status_code":503,"error_code":"private-code","error_type":"private-type","content_parts":["private-copy"],` + details + `}`},
		{Type: LogTypeRefund, Content: "private-error", Other: `{"root_info":{"task_plugin":{"key":"hjm_kling"}},"reason":"private-error","content_parts":["private-copy"],` + details + `}`},
		{Type: LogTypeConsume, Content: "Action text_to_video", Other: `{"admin_info":{"task_plugin":{"key":"hjm_wan"}},"request_path":"/v1/tasks/hjm_wan","usage_facts":{"seconds":5,"resolution":"720p","account":"private-account"},` + details + `}`},
	} {
		log.UserId, log.TokenId = 81, 82
		log.ModelName, log.UpstreamRequestId, log.RequestId = "public-model", "private-request", "local-id"
		require.NoError(t, LOG_DB.Create(log).Error)
	}

	list, _, err := GetUserLogs(81, LogFilter{}, 0, 10)
	require.NoError(t, err)
	token, err := GetLogByTokenId(82)
	require.NoError(t, err)
	var exported []*Log
	require.NoError(t, StreamUserLogs(t.Context(), 81, LogFilter{}, func(log *Log) error {
		exported = append(exported, log)
		return nil
	}))
	for _, rows := range [][]*Log{list, token, exported} {
		require.Len(t, rows, 3)
		for _, row := range rows {
			raw, err := common.Marshal(row)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "private-")
			assert.NotContains(t, string(raw), "hjm_")
			assert.NotContains(t, row.Other, "is_model_mapped")
			assert.Equal(t, "local-id", row.RequestId)
			assert.Equal(t, "public-model", row.ModelName)
			assert.Contains(t, row.Other, "task_public")
			assert.Contains(t, row.Other, "9007199254740993")
			assert.NotEmpty(t, row.Content)
			if row.Type == LogTypeConsume {
				assert.Contains(t, row.Other, `"seconds":5`)
				assert.Contains(t, row.Other, `"resolution":"720p"`)
				assert.Equal(t, "Action text_to_video", row.Content)
			}
		}
	}

	internal, _, err := GetAllLogs(LogFilter{Type: LogTypeError, RequestId: "local-id"}, 0, 10)
	require.NoError(t, err)
	require.Len(t, internal, 1)
	FormatAdminLogs(internal)
	assert.Equal(t, "private-request", internal[0].UpstreamRequestId)
	assert.Contains(t, internal[0].Other, "private-model")
	assert.Equal(t, "private-error", internal[0].Content)

	// An unrelated plugin keeps its existing error and mapping contract.
	other := &Log{Type: LogTypeError, Content: "bad duration", Other: `{"admin_info":{"task_plugin":{"key":"kling"}},` + details + `}`}
	formatUserLogs([]*Log{other}, 0)
	assert.Equal(t, "bad duration", other.Content)
	assert.Contains(t, other.Other, "private-model")
}
