package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTopUpPaymentTest(t *testing.T) model.User {
	t.Helper()
	gin.SetMode(gin.TestMode)
	setupEpayCallbackTest(t)
	oldPath, oldLogDB, oldRedis := common.SQLitePath, model.LOG_DB, common.RedisEnabled
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldUnit, oldDisplay := common.QuotaPerUnit, operation_setting.GetQuotaDisplayType()
	oldPrice, oldMin := operation_setting.Price, operation_setting.MinTopUp
	oldDiscounts, oldRatios := operation_setting.GetPaymentSetting().AmountDiscount, common.TopupGroupRatio2JSONString()
	oldWaffoEnabled, oldWaffoPrice, oldWaffoMin := setting.WaffoEnabled, setting.WaffoUnitPrice, setting.WaffoMinTopUp
	oldMerchant, oldKey, oldProduct := setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID
	oldPancakePrice, oldPancakeMin := setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp
	t.Cleanup(func() {
		common.SQLitePath, model.LOG_DB, common.RedisEnabled = oldPath, oldLogDB, oldRedis
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldUnit, oldDisplay
		operation_setting.Price, operation_setting.MinTopUp = oldPrice, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatios))
		setting.WaffoEnabled, setting.WaffoUnitPrice, setting.WaffoMinTopUp = oldWaffoEnabled, oldWaffoPrice, oldWaffoMin
		setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID = oldMerchant, oldKey, oldProduct
		setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = oldPancakePrice, oldPancakeMin
	})

	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.SQLitePath, common.RedisEnabled = ":memory:", false
	require.NoError(t, model.InitDBForMaintenance())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = model.DB
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}))
	user := model.User{Username: "token-topup", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	operation_setting.EpayKey = "test-key"
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	operation_setting.Price, operation_setting.MinTopUp = 1, 1
	setting.WaffoEnabled, setting.WaffoUnitPrice, setting.WaffoMinTopUp = true, 1, 1
	setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey, setting.WaffoPancakeProductID = "offline", "offline", "offline"
	setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = 1, 1
	return user
}

func TestTopUpQuoteMinimum(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	common.QuotaPerUnit = 500_000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	oldStripePrice, oldStripeMin := setting.StripeUnitPrice, setting.StripeMinTopUp
	t.Cleanup(func() { setting.StripeUnitPrice, setting.StripeMinTopUp = oldStripePrice, oldStripeMin })
	setting.StripeMinTopUp = 1

	// Stop at order insertion before Waffo dispatches any external request.
	var captured *model.TopUp
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("test:minimum_payment", func(tx *gorm.DB) {
		if order, ok := tx.Statement.Dest.(*model.TopUp); ok {
			captured = order
			tx.AddError(errors.New("offline payment test"))
		}
	}))
	for _, provider := range []struct {
		name         string
		unitPrice    *float64
		quote, order gin.HandlerFunc
	}{
		{model.PaymentProviderEpay, &operation_setting.Price, RequestAmount, RequestEpay},
		{model.PaymentProviderWaffo, &setting.WaffoUnitPrice, RequestWaffoAmount, RequestWaffoPay},
		{model.PaymentProviderWaffoPancake, &setting.WaffoPancakeUnitPrice, RequestWaffoPancakeAmount, RequestWaffoPancakePay},
		// Stripe creates the remote checkout session before inserting an order.
		{model.PaymentProviderStripe, &setting.StripeUnitPrice, RequestStripeAmount, nil},
	} {
		t.Run(provider.name, func(t *testing.T) {
			captured = nil
			*provider.unitPrice = 0.009
			const tooLow = `{"message":"error","data":"Payment amount is too low","message_key":"Payment amount is too low"}`
			assert.JSONEq(t, tooLow, postTopUpRequest(t, user.Id, 1, provider.quote))
			if provider.order != nil {
				assert.JSONEq(t, tooLow, postTopUpRequest(t, user.Id, 1, provider.order))
				require.Nil(t, captured)
			}

			*provider.unitPrice = 0.01
			assert.JSONEq(t, `{"message":"success","data":"0.01"}`, postTopUpRequest(t, user.Id, 1, provider.quote))
			if provider.order != nil {
				postTopUpRequest(t, user.Id, 1, provider.order)
				require.NotNil(t, captured)
				assert.Equal(t, 0.01, captured.Money)
			}
		})
	}
}

func TestTokenTopUpQuoteAndSettlement(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{10_500_000: 0.5}
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens

	// Waffo calls its external SDK only after inserting an order. Capture the
	// order at that boundary and stop the handler before any outbound request.
	var captured *model.TopUp
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("test:offline_topup", func(tx *gorm.DB) {
		if order, ok := tx.Statement.Dest.(*model.TopUp); ok && order.PaymentProvider != model.PaymentProviderEpay && captured != order {
			captured = order
			tx.AddError(errors.New("offline payment test"))
		}
	}))

	for _, provider := range []struct {
		name         string
		quote, order gin.HandlerFunc
	}{
		{model.PaymentProviderEpay, RequestAmount, RequestEpay},
		{model.PaymentProviderWaffo, RequestWaffoAmount, RequestWaffoPay},
		{model.PaymentProviderWaffoPancake, RequestWaffoPancakeAmount, RequestWaffoPancakePay},
	} {
		for _, tc := range []struct {
			name               string
			unit               float64
			amount, orderUnits int64
			price              string
			rejectUnit         string
		}{
			{"partial", 500_000, 5_250_000, 0, "", "500000"},
			{"larger_partial", 500_000, 10_250_000, 0, "", "500000"},
			{"fractional_unit_partial", 2.5, 6, 0, "", "2.5"},
			{"whole", 500_000, 5_500_000, 11, "11.00", ""},
			{"discount", 500_000, 10_500_000, 21, "10.50", ""},
			{"largest_whole", 500_000, 2_147_000_000, 4294, "4294.00", ""},
			{"fractional_unit_whole", 0.14, 7, 50, "50.00", ""},
		} {
			t.Run(provider.name+"/"+tc.name, func(t *testing.T) {
				common.QuotaPerUnit = tc.unit
				captured = nil
				before, err := model.GetUserQuota(user.Id, true)
				require.NoError(t, err)
				quote := postTopUpRequest(t, user.Id, tc.amount, provider.quote)
				order := postTopUpRequest(t, user.Id, tc.amount, provider.order)
				if tc.rejectUnit != "" {
					want := fmt.Sprintf(`{"message":"error","data":"Top-up amount must be a multiple of %s tokens","message_key":"Top-up amount must be a multiple of {{unit}} tokens","message_params":{"unit":%q}}`, tc.rejectUnit, tc.rejectUnit)
					assert.JSONEq(t, want, quote)
					assert.JSONEq(t, want, order)
					assert.Nil(t, captured)
					var pending int64
					require.NoError(t, model.DB.Model(&model.TopUp{}).Where("status = ?", common.TopUpStatusPending).Count(&pending).Error)
					assert.Zero(t, pending)
					return
				}

				assert.JSONEq(t, fmt.Sprintf(`{"message":"success","data":%q}`, tc.price), quote)
				if provider.name == model.PaymentProviderEpay {
					var payment struct {
						Message string
						Data    map[string]string
					}
					require.NoError(t, common.UnmarshalJsonStr(order, &payment))
					require.Equal(t, "success", payment.Message)
					assert.Equal(t, tc.price, payment.Data["money"])
					captured = model.GetTopUpByTradeNo(payment.Data["out_trade_no"])
					require.NotNil(t, captured)
					_, _, err = model.CompleteEpayTopUp(captured.TradeNo, captured.PaymentMethod)
					require.NoError(t, err)
				} else {
					require.NotNil(t, captured)
					// Replay only the captured row and the local settlement step.
					require.NoError(t, model.DB.Create(captured).Error)
					if provider.name == model.PaymentProviderWaffo {
						require.NoError(t, model.RechargeWaffo(captured.TradeNo, "127.0.0.1"))
					} else {
						require.NoError(t, model.RechargeWaffoPancake(captured.TradeNo))
					}
				}
				assert.Equal(t, tc.orderUnits, captured.Amount)
				assert.Equal(t, tc.price, fmt.Sprintf("%.2f", captured.Money))
				after, err := model.GetUserQuota(user.Id, true)
				require.NoError(t, err)
				assert.Equal(t, tc.amount, int64(after-before))
			})
		}
	}
}

func postTopUpRequest(t *testing.T, userID int, amount int64, handler gin.HandlerFunc) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"alipay"}`, amount)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}
