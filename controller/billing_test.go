package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSubscriptionWalletTotal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageUserTestDB(t)
	previousTokenStat, previousUnit := common.DisplayTokenStatEnabled, common.QuotaPerUnit
	previousType, previousRate := operation_setting.GetQuotaDisplayType(), operation_setting.USDExchangeRate
	t.Cleanup(func() {
		common.DisplayTokenStatEnabled, common.QuotaPerUnit = previousTokenStat, previousUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType, operation_setting.USDExchangeRate = previousType, previousRate
	})
	common.DisplayTokenStatEnabled, common.QuotaPerUnit = false, 500_000
	operation_setting.USDExchangeRate = 7
	user := model.User{Username: "subscription-wallet"}
	require.NoError(t, db.Create(&user).Error)

	for _, tc := range []struct {
		name, display   string
		remaining, used int
		want            float64
	}{
		{"total_above_int64", operation_setting.QuotaDisplayTypeTokens, common.MaxWalletBalance, common.MaxQuota + 1, 1 << 63},
		{"round_once", operation_setting.QuotaDisplayTypeTokens, 9_007_199_254_740_993, 1, 9_007_199_254_740_994},
		{"overdraft", operation_setting.QuotaDisplayTypeTokens, -9_007_199_254_740_993, 9_007_199_254_740_994, 1},
		{"usd", operation_setting.QuotaDisplayTypeUSD, 500_000, 250_000, 1.5},
		{"cny", operation_setting.QuotaDisplayTypeCNY, 500_000, 250_000, 10.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.display
			require.NoError(t, db.Model(&user).Updates(map[string]any{"quota": tc.remaining, "used_quota": tc.used}).Error)
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/dashboard/billing/subscription", nil)
			ctx.Set("id", user.Id)
			GetSubscription(ctx)
			require.Equal(t, http.StatusOK, recorder.Code)
			var subscription OpenAISubscriptionResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &subscription))
			assert.Equal(t, "billing_subscription", subscription.Object)
			assert.Equal(t, tc.want, subscription.HardLimitUSD)
			assert.Equal(t, tc.want, subscription.SoftLimitUSD)
			assert.Equal(t, tc.want, subscription.SystemHardLimitUSD)
		})
	}
}
