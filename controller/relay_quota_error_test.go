package controller

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const preConsumeFailure = "预扣费额度失败, 用户剩余额度: ＄0.030000, 需要预扣费额度: ＄0.060000"

func TestRelayUpstreamQuotaErrorForClient(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"new api", `{"error":{"type":"new_api_error","code":"insufficient_user_quota","message":"` + preConsumeFailure + ` (request id: upstream)","param":"＄0.03","metadata":{"cost":0.06}}}`},
		{"wrapped text", `{"message":"status_code=403, ` + preConsumeFailure + `"}`},
		{"plain text", "status_code=403, " + preConsumeFailure},
		{"code only", `{"error":{"code":"pre_consume_token_quota_failed","message":"need $0.06"}}`},
		{"type only", `{"error":{"type":"insufficient_quota","message":"need $0.06"}}`},
		{"token quota", `{"error":"token quota is not enough, token remain quota: $0.03, need quota: $0.06"}`},
		{"credit balance", `{"error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := service.RelayErrorHandler(t.Context(), &http.Response{
				StatusCode: http.StatusForbidden,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}, false)
			require.NotNil(t, upstream)
			original := upstream.Error()
			client := relayErrorForClient(upstream, "local-id")

			assert.Equal(t, http.StatusForbidden, client.StatusCode)
			assert.Equal(t, types.OpenAIError{
				Message: "当前模型故障，请联系6789管理员", Type: "upstream_error", Code: "upstream_error",
			}, client.ToOpenAIError())
			assert.Equal(t, types.ClaudeError{
				Message: "当前模型故障，请联系6789管理员", Type: "upstream_error",
			}, client.ToClaudeError())
			assert.Equal(t, original, upstream.Error())
		})
	}
}

func TestRelayPreservesLocalWalletAndTokenQuotaFailures(t *testing.T) {
	require.NoError(t, i18n.Init())
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "local", Quota: 15000}).Error)
	require.NoError(t, db.Create(&model.Token{UserId: 1, Key: "local-token", RemainQuota: 15000}).Error)
	settings := operation_setting.GetGeneralSetting()
	oldDisplay, oldUnit := settings.QuotaDisplayType, common.QuotaPerUnit
	settings.QuotaDisplayType, common.QuotaPerUnit = operation_setting.QuotaDisplayTypeUSD, 500000
	t.Cleanup(func() {
		settings.QuotaDisplayType, common.QuotaPerUnit = oldDisplay, oldUnit
	})

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("Accept-Language", "zh")
	info := &relaycommon.RelayInfo{UserId: 1, TokenKey: "local-token", ForcePreConsume: true}
	info.UserSetting.BillingPreference = "wallet_only"
	wallet := service.PreConsumeBilling(ctx, 30000, info)
	require.NotNil(t, wallet)
	assert.Equal(t, http.StatusForbidden, wallet.StatusCode)
	client := relayErrorForClient(wallet, "local-id").ToOpenAIError()
	assert.Equal(t, preConsumeFailure+" (request id: local-id)", client.Message)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, client.Code)

	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 1).Update("quota", 60000).Error)
	token := service.PreConsumeBilling(ctx, 30000, info)
	require.NotNil(t, token)
	client = relayErrorForClient(token, "local-id").ToOpenAIError()
	assert.Equal(t, "token quota is not enough, token remain quota: ＄0.030000, need quota: ＄0.060000 (request id: local-id)", client.Message)
	assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, client.Code)
}

func TestRelayPreservesUnrelatedUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		msg    string
	}{
		{http.StatusForbidden, "access_denied", "Permission denied"},
		{http.StatusTooManyRequests, "rate_limit_exceeded", "Requests per minute quota exceeded"},
	} {
		original := types.OpenAIError{Type: "request_error", Code: tc.code, Message: tc.msg}
		upstream := types.WithOpenAIError(original, tc.status)
		assert.Equal(t, original, relayErrorForClient(upstream, "local-id").ToOpenAIError())
	}
}

func TestRespondTaskErrorHidesOnlyUpstreamQuota(t *testing.T) {
	upstream := service.TaskErrorWrapper(errors.New(`{"error":{"message":"`+preConsumeFailure+`"}}`), "fail_to_fetch_task", http.StatusForbidden)
	upstream.Data = map[string]any{"cost": 0.06}
	local := service.TaskErrorFromAPIError(types.NewErrorWithStatusCode(errors.New(preConsumeFailure), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden))
	for _, tc := range []struct {
		err     *taskdto.TaskError
		code    string
		message string
	}{
		{upstream, "upstream_error", "当前模型故障，请联系6789管理员"},
		{local, "insufficient_user_quota", preConsumeFailure},
	} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		respondTaskError(ctx, tc.err)
		assert.Equal(t, http.StatusForbidden, recorder.Code)
		var response taskdto.TaskError
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		assert.Equal(t, taskdto.TaskError{Code: tc.code, Message: tc.message}, response)
	}
}

func TestTaskPluginProtocolsHideUpstreamQuota(t *testing.T) {
	for name, respond := range map[string]func(*gin.Context, *taskdto.TaskError){"image": respondTaskPluginImageError, "responses": respondPluginProtocolSubmissionError} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
			respond(c, service.TaskErrorWrapper(errors.New(`{"code":"insufficient_quota","message":"private-balance-4813"}`), "invalid_request", http.StatusBadRequest))
			assert.Equal(t, 400, recorder.Code)
			assert.Contains(t, recorder.Body.String(), common.UpstreamQuotaErrorMessage)
			assert.NotContains(t, recorder.Body.String(), "4813")
			assert.NotContains(t, recorder.Body.String(), "insufficient_quota")
		})
	}
}
