package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/webhook"
)

func signedEpayNotification(t *testing.T, handler gin.HandlerFunc, trade, money string) *httptest.ResponseRecorder {
	t.Helper()
	params := url.Values{"money": {money}, "out_trade_no": {trade}, "pid": {operation_setting.EpayId}, "trade_status": {epay.StatusTradeSuccess}, "type": {"alipay"}}
	params.Set("sign", epay.MD5String(params.Encode(), operation_setting.EpayKey))
	params.Set("sign_type", "MD5")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/notify?"+params.Encode(), nil)
	handler(c)
	return rec
}

func TestEpayNotificationMatchesOrderBeforeWalletCredit(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	common.QuotaPerUnit = 500_000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	require.NoError(t, model.DB.AutoMigrate(&model.AffiliateReward{}))
	oldRebate, oldBasis := common.AffiliateRebateEnabled, common.AffiliateRebateBasisPoints
	t.Cleanup(func() { common.AffiliateRebateEnabled, common.AffiliateRebateBasisPoints = oldRebate, oldBasis })
	common.AffiliateRebateEnabled, common.AffiliateRebateBasisPoints = true, 1000
	inviter := model.User{Username: "referrer", Status: common.UserStatusEnabled, AffCode: "referral"}
	require.NoError(t, model.DB.Create(&inviter).Error)
	require.NoError(t, model.DB.Model(&user).Update("inviter_id", inviter.Id).Error)
	var response struct{ Data map[string]string }
	require.NoError(t, common.UnmarshalJsonStr(postTopUpRequest(t, user.Id, 1_000_000, RequestEpay), &response))
	trade := response.Data["out_trade_no"]
	require.NotEmpty(t, trade)
	require.Equal(t, "2.00", response.Data["money"])

	common.QuotaPerUnit = 400_000
	for _, bad := range []string{"1.99", "2.01", "2.001", "2e0"} {
		assert.Equal(t, "fail", signedEpayNotification(t, EpayNotify, trade, bad).Body.String())
		assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(trade).Status)
	}
	before, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota, before)
	for _, money := range []string{"2.0", "2.00"} {
		require.Equal(t, "success", signedEpayNotification(t, EpayNotify, trade, money).Body.String())
	}
	after, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 1_000_000, after-before)
	require.NoError(t, model.DB.First(&inviter, inviter.Id).Error)
	assert.Equal(t, 100_000, inviter.AffQuota)
}

func TestLegacyTopUpProviderAndSingleCreditLimit(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	common.QuotaPerUnit = 500_000
	orders := []model.TopUp{
		{TradeNo: "unattributed", Amount: 2, Money: 2},
		{TradeNo: "too-large", PaymentProvider: model.PaymentProviderEpay, Amount: 4295, Money: 4295},
		{TradeNo: "within-limit", PaymentProvider: model.PaymentProviderEpay, Amount: 4294, Money: 4294},
	}
	for i := range orders {
		orders[i].UserId = user.Id
		orders[i].PaymentMethod = "alipay"
		orders[i].Status = common.TopUpStatusPending
	}
	require.NoError(t, model.DB.Create(&orders).Error)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/complete", strings.NewReader(`{"trade_no":"unattributed"}`))
	AdminCompleteTopUp(c)
	var failure struct {
		Success bool   `json:"success"`
		Key     string `json:"message_key"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &failure))
	assert.False(t, failure.Success)
	assert.Equal(t, "Cannot verify this order's payment provider. Reconcile the payment before crediting the wallet.", failure.Key)
	assert.Equal(t, "fail", signedEpayNotification(t, EpayNotify, "unattributed", "2.00").Body.String())
	assert.Equal(t, "fail", signedEpayNotification(t, EpayNotify, "too-large", "4295.00").Body.String())
	for _, order := range orders[:2] {
		stored := model.GetTopUpByTradeNo(order.TradeNo)
		require.NotNil(t, stored)
		assert.Equal(t, common.TopUpStatusPending, stored.Status)
		assert.Zero(t, stored.CompleteTime)
	}
	for range 2 {
		require.Equal(t, "success", signedEpayNotification(t, EpayNotify, "within-limit", "4294.00").Body.String())
	}
	after, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota+2_147_000_000, after)
}

func TestEpayManualCompletionUsesOriginalQuota(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	common.QuotaPerUnit = 500_000
	var response struct{ Data map[string]string }
	require.NoError(t, common.UnmarshalJsonStr(postTopUpRequest(t, user.Id, 2, RequestEpay), &response))
	common.QuotaPerUnit = 600_000
	completion, err := model.ManualCompleteTopUp(response.Data["out_trade_no"], "127.0.0.1", false)
	require.NoError(t, err)
	assert.Equal(t, 1_000_000, completion.CreditedQuota)
}

func TestEpaySubscriptionPaymentMatchesSignedAmount(t *testing.T) {
	user := setupTopUpPaymentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}, &model.SubscriptionPlan{}, &model.UserSubscription{}))
	require.NoError(t, model.PurgeSubscriptionPlanCache())
	t.Cleanup(func() { require.NoError(t, model.PurgeSubscriptionPlanCache()) })
	plan := model.SubscriptionPlan{Title: "Monthly", PriceAmount: 9.99, Currency: "USD", DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, Enabled: true, TotalAmount: 1000}
	require.NoError(t, model.DB.Create(&plan).Error)
	order := model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, Money: 9.99, TradeNo: "epay-sub-test", PaymentMethod: "alipay", PaymentProvider: model.PaymentProviderEpay, Status: common.TopUpStatusPending}
	require.NoError(t, order.Insert())
	assert.Equal(t, "fail", signedEpayNotification(t, SubscriptionEpayNotify, order.TradeNo, "1.00").Body.String())
	assert.Contains(t, signedEpayNotification(t, SubscriptionEpayReturn, order.TradeNo, "9.98").Header().Get("Location"), "pay=fail")
	assert.Equal(t, common.TopUpStatusPending, model.GetSubscriptionOrderByTradeNo(order.TradeNo).Status)
	require.Equal(t, "success", signedEpayNotification(t, SubscriptionEpayNotify, order.TradeNo, "9.99").Body.String())
	assert.Contains(t, signedEpayNotification(t, SubscriptionEpayReturn, order.TradeNo, "9.99").Header().Get("Location"), "pay=success")
	count, err := model.CountUserSubscriptionsByPlan(user.Id, plan.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
}

type topUpStripeBackend struct {
	stripe.Backend
	sessions  []*stripe.CheckoutSessionParams
	unitPrice int64
}

func (b *topUpStripeBackend) Call(method, path, key string, params stripe.ParamsContainer, result stripe.LastResponseSetter) error {
	switch path {
	case "/v1/prices/price_1":
		*result.(*stripe.Price) = stripe.Price{ID: "price_1", Product: &stripe.Product{ID: "prod_1"}, Currency: stripe.CurrencyUSD, Active: true, Type: stripe.PriceTypeOneTime, BillingScheme: stripe.PriceBillingSchemePerUnit, UnitAmount: b.unitPrice}
	case "/v1/checkout/sessions":
		order := params.(*stripe.CheckoutSessionParams)
		b.sessions = append(b.sessions, order)
		line := order.LineItems[0]
		amount := b.unitPrice
		if line.PriceData != nil {
			amount = *line.PriceData.UnitAmount
		}
		amount *= *line.Quantity
		*result.(*stripe.CheckoutSession) = stripe.CheckoutSession{ID: fmt.Sprintf("cs_%d", len(b.sessions)), URL: "https://checkout.invalid/fixture", Currency: stripe.CurrencyUSD, AmountSubtotal: amount, AmountTotal: amount}
	default:
		return fmt.Errorf("unexpected Stripe request %s %s", method, path)
	}
	return nil
}

func setupStripeCheckout(t *testing.T) (model.User, *topUpStripeBackend) {
	t.Helper()
	user := setupTopUpPaymentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}))
	backend := &topUpStripeBackend{unitPrice: 100}
	original := stripe.GetBackend(stripe.APIBackend)
	secret, hook, priceID := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	unit, min, promos := setting.StripeUnitPrice, setting.StripeMinTopUp, setting.StripePromotionCodesEnabled
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, original)
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = secret, hook, priceID
		setting.StripeUnitPrice, setting.StripeMinTopUp, setting.StripePromotionCodesEnabled = unit, min, promos
	})
	stripe.SetBackend(stripe.APIBackend, backend)
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_offline", "offline", "price_1"
	setting.StripeUnitPrice, setting.StripeMinTopUp, setting.StripePromotionCodesEnabled = 1, 1, true
	common.QuotaPerUnit = 500_000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	return user, backend
}

func postStripeCheckout(t *testing.T, userID int, amount int64) string {
	t.Helper()
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Set("id", userID)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/stripe/pay", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"stripe"}`, amount)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	RequestStripePay(ctx)
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func postStripeTopUpReceipt(t *testing.T, session stripe.CheckoutSession) {
	t.Helper()
	session.ID = "cs_1"
	session.Status = stripe.CheckoutSessionStatusComplete
	session.PaymentStatus = stripe.CheckoutSessionPaymentStatusPaid
	payload, err := common.Marshal(gin.H{"type": stripe.EventTypeCheckoutSessionCompleted, "data": gin.H{"object": session}})
	require.NoError(t, err)
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: setting.StripeWebhookSecret})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/stripe/webhook", bytes.NewReader(payload))
	c.Request.Header.Set("Stripe-Signature", signed.Header)
	StripeWebhook(c)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestStripeTokenCheckoutAndCredit(t *testing.T) {
	user, b := setupStripeCheckout(t)
	for _, bad := range []int64{10_000, 5_250_000, 2_147_500_000} {
		assert.Contains(t, postTopUpRequest(t, user.Id, bad, RequestStripeAmount), `"message":"error"`)
		assert.Contains(t, postStripeCheckout(t, user.Id, bad), `"message":"error"`)
	}
	require.Empty(t, b.sessions)
	assert.JSONEq(t, `{"message":"success","data":"11.00"}`, postTopUpRequest(t, user.Id, 5_500_000, RequestStripeAmount))
	require.Contains(t, postStripeCheckout(t, user.Id, 5_500_000), `"message":"success"`)
	require.Len(t, b.sessions, 1)
	line := b.sessions[0].LineItems[0]
	assert.Equal(t, "price_1", *line.Price)
	assert.EqualValues(t, 11, *line.Quantity)
	common.QuotaPerUnit = 600_000
	paid := stripe.CheckoutSession{Currency: stripe.CurrencyUSD, AmountSubtotal: 1100, AmountTotal: 1100}
	postStripeTopUpReceipt(t, paid)
	postStripeTopUpReceipt(t, paid)
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota+5_500_000, quota)
}

func TestStripeDiscountChangesCheckoutButNotCredit(t *testing.T) {
	user, b := setupStripeCheckout(t)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{10: 0.5}
	assert.JSONEq(t, `{"message":"success","data":"5.00"}`, postTopUpRequest(t, user.Id, 10, RequestStripeAmount))
	require.Contains(t, postStripeCheckout(t, user.Id, 10), `"message":"success"`)
	require.Len(t, b.sessions, 1)
	line := b.sessions[0].LineItems[0]
	require.NotNil(t, line.PriceData)
	assert.Equal(t, "prod_1", *line.PriceData.Product)
	assert.Equal(t, "usd", *line.PriceData.Currency)
	assert.EqualValues(t, 500, *line.PriceData.UnitAmount)
	assert.EqualValues(t, 1, *line.Quantity)
	assert.True(t, *b.sessions[0].AllowPromotionCodes)
	trade := stripeTradeNo("cs_1")
	for _, bad := range []stripe.CheckoutSession{
		{Currency: stripe.CurrencyEUR, AmountSubtotal: 500, AmountTotal: 500},
		{Currency: stripe.CurrencyUSD, AmountSubtotal: 400, AmountTotal: 400},
		{Currency: stripe.CurrencyUSD, AmountSubtotal: 500, AmountTotal: 400},
	} {
		postStripeTopUpReceipt(t, bad)
		require.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(trade).Status)
	}
	paid := stripe.CheckoutSession{Currency: stripe.CurrencyUSD, AmountSubtotal: 500, AmountTotal: 400, AllowPromotionCodes: true, TotalDetails: &stripe.CheckoutSessionTotalDetails{AmountDiscount: 100}}
	postStripeTopUpReceipt(t, paid)
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota+5_000_000, quota)
	assert.Equal(t, 4.0, model.GetTopUpByTradeNo(trade).PaymentAmount())
}

func TestStripeRejectsCheckoutPriceMismatch(t *testing.T) {
	user, b := setupStripeCheckout(t)
	b.unitPrice = 120
	assert.Contains(t, postStripeCheckout(t, user.Id, 500_000), `"message":"error"`)
	assert.Nil(t, model.GetTopUpByTradeNo(stripeTradeNo("cs_1")))
}

func TestStripeTokenGroupRateAndPresetUseOriginalQuantity(t *testing.T) {
	user, b := setupStripeCheckout(t)
	common.QuotaPerUnit = 100_000
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":0.75}`))
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{1_100_000: 0.8}
	assert.Contains(t, postStripeCheckout(t, user.Id, 1_000_100_000), `"message":"error"`)
	require.Empty(t, b.sessions)
	assert.JSONEq(t, `{"message":"success","data":"6.60","credited_quota":825000}`, postTopUpRequest(t, user.Id, 1_100_000, RequestStripeAmount))
	require.Contains(t, postStripeCheckout(t, user.Id, 1_100_000), `"message":"success"`)
	require.Len(t, b.sessions, 1)
	line := b.sessions[0].LineItems[0]
	require.NotNil(t, line.PriceData)
	assert.EqualValues(t, 660, *line.PriceData.UnitAmount)
	assert.EqualValues(t, 1, *line.Quantity)
	postStripeTopUpReceipt(t, stripe.CheckoutSession{Currency: stripe.CurrencyUSD, AmountSubtotal: 660, AmountTotal: 660})
	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, user.Quota+825_000, quota)
}

func TestPaymentLogsExcludeSignedPayloads(t *testing.T) {
	setupStripeCheckout(t)
	var logs bytes.Buffer
	common.LogWriterMu.Lock()
	info, errors := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = &logs, &logs
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter, gin.DefaultErrorWriter = info, errors
		common.LogWriterMu.Unlock()
	})

	for _, tc := range []struct {
		handler      gin.HandlerFunc
		method, path string
	}{
		{StripeWebhook, http.MethodPost, "/api/stripe/webhook"},
		{EpayNotify, http.MethodGet, "/api/user/epay/notify"},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(tc.method, tc.path+"?sign=private-query", strings.NewReader("private-payload"))
		c.Request.Header.Set("Stripe-Signature", "private-signature")
		tc.handler(c)
	}
	common.LogWriterMu.Lock()
	output := logs.String()
	common.LogWriterMu.Unlock()
	assert.Contains(t, output, "/api/stripe/webhook")
	assert.Contains(t, output, "/api/user/epay/notify")
	assert.NotContains(t, output, "private-")
}
