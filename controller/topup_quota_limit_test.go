package controller

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"gorm.io/gorm"
)

func TestTopUpQuotaValidation(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	testCases := []struct {
		name        string
		displayType string
		amount      int64
		wantQuota   int
		wantErr     bool
	}{
		{
			name:        "currency amount below limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4294,
			wantQuota:   2_147_000_000,
		},
		{
			name:        "currency amount above limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4295,
			wantErr:     true,
		},
		{
			name:        "token amount above maximum without a whole order",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_483_647,
			wantErr:     true,
		},
		{
			name:        "token amount first unrepresentable order",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_500_000,
			wantErr:     true,
		},
		{
			name:        "token amount above legacy int32 range",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      4_294_500_000,
			wantErr:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			amount, err := validateTopUpQuota(tc.amount)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, amount.quota)
		})
	}
}

func TestValidateTopUpQuotaReturnsMaximumAmount(t *testing.T) {
	oldQuotaPerUnit, oldDisplayType := common.QuotaPerUnit, operation_setting.GetQuotaDisplayType()
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	for _, tc := range []struct {
		name, displayType    string
		unit                 float64
		maxAmount, overLimit int64
	}{
		{"currency", operation_setting.QuotaDisplayTypeUSD, 500_000, 4_294, 4_295},
		{"tokens", operation_setting.QuotaDisplayTypeTokens, 500_000, 2_147_000_000, 2_147_500_000},
		{"fractional_unit", operation_setting.QuotaDisplayTypeTokens, 2.5, 2_147_483_645, 2_147_483_650},
		{"legacy_safe_max", operation_setting.QuotaDisplayTypeTokens, 1, 2_147_483_646, 2_147_483_647},
	} {
		t.Run(tc.name, func(t *testing.T) {
			common.QuotaPerUnit = tc.unit
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			_, err := validateTopUpQuota(tc.maxAmount)
			require.NoError(t, err)
			_, err = validateTopUpQuota(tc.overLimit)
			require.EqualError(t, err, fmt.Sprintf("Top-up amount cannot exceed %d", tc.maxAmount))
		})
	}
}

func TestTokenTopUpRejectsUnrepresentableUnits(t *testing.T) {
	oldQuotaPerUnit, oldDisplayType := common.QuotaPerUnit, operation_setting.GetQuotaDisplayType()
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})
	for _, unit := range []float64{0, -1, math.Inf(1), math.NaN(), 1e-20} {
		t.Run(fmt.Sprint(unit), func(t *testing.T) {
			common.QuotaPerUnit = unit
			_, err := validateTopUpQuota(1)
			require.EqualError(t, err, "Invalid top-up amount")
		})
	}
}

func TestRequestAmountRejectsTopUpThatCannotBeSettled(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	maxAmount := decimal.NewFromInt(common.MaxTopUpQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(fmt.Sprintf(`{"amount":%d}`, maxAmount+1)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, fmt.Sprintf(`{"message":"error","data":"Top-up amount cannot exceed %d","message_key":"Top-up amount cannot exceed {{max}}","message_params":{"max":%d}}`, maxAmount, maxAmount), recorder.Body.String())
}

func TestRequestAmountRejectsTopUpThatWouldOverflowWallet(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	oldDB := model.DB
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
		model.DB = oldDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	require.NoError(t, model.DB.Create(&model.User{
		Id:       42,
		Username: "topup_capacity_user",
		Quota:    common.MaxWalletBalance - 100_000,
		Status:   common.UserStatusEnabled,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 42)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(`{"amount":1}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"message":"error","data":"Top-up quota limit exceeded","message_key":"Top-up quota limit exceeded"}`, recorder.Body.String())
}

func TestValidateCreditedQuotaRejectsOverflow(t *testing.T) {
	_, err := validateCreditedQuota(decimal.NewFromInt(2_147_483_646))
	require.NoError(t, err)
	_, err = validateCreditedQuota(decimal.NewFromInt(2_147_483_647))
	require.Error(t, err)
	_, err = validateCreditedQuota(decimal.NewFromInt(int64(common.MaxWalletQuota / 2)))
	require.NoError(t, err)
	_, err = validateCreditedQuota(decimal.Zero)
	require.EqualError(t, err, "Top-up quota must be greater than 0")
	_, err = validateCreditedQuota(decimal.NewFromInt(common.MaxWalletQuota + 1))
	require.EqualError(
		t,
		err,
		"Top-up quota exceeds the range the system can represent",
	)
}

func TestStripeCreditedQuotaIncludesGroupRatio(t *testing.T) {
	user, backend := setupStripeCheckout(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":2}`))
	assert.JSONEq(t, `{"message":"success","data":"4294.00","credited_quota":2147000000}`, postTopUpRequest(t, user.Id, 2147, RequestStripeAmount))
	for _, tooLarge := range []int64{2148, common.MaxWalletQuota} {
		assert.Contains(t, postTopUpRequest(t, user.Id, tooLarge, RequestStripeAmount), `"message":"error"`)
		assert.Contains(t, postStripeCheckout(t, user.Id, tooLarge), `"message":"error"`)
	}
	require.Empty(t, backend.sessions)
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":0}`))
	require.Contains(t, postStripeCheckout(t, user.Id, 1), `"message":"success"`)
	postStripeTopUpReceipt(t, stripe.CheckoutSession{Currency: stripe.CurrencyUSD, AmountSubtotal: 100, AmountTotal: 100})
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota+500_000, quota)
}
