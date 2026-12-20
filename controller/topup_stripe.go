package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/checkout/session"
	"github.com/stripe/stripe-go/v81/price"
	"github.com/stripe/stripe-go/v81/webhook"
)

var stripeAdaptor = &StripeAdaptor{}

// StripePayRequest represents a payment request for Stripe checkout.
type StripePayRequest struct {
	// Amount is the requested token count in TOKENS mode, otherwise whole units.
	Amount int64 `json:"amount"`
	// PaymentMethod specifies the payment method (e.g., "stripe").
	PaymentMethod string `json:"payment_method"`
	// SuccessURL is the optional custom URL to redirect after successful payment.
	// If empty, defaults to the server's console log page.
	SuccessURL string `json:"success_url,omitempty"`
	// CancelURL is the optional custom URL to redirect when payment is canceled.
	// If empty, defaults to the server's console topup page.
	CancelURL string `json:"cancel_url,omitempty"`
}

type StripeAdaptor struct {
}

type stripeTopUpQuote struct {
	units         int64
	creditUnits   decimal.Decimal
	creditedQuota int
	payable       decimal.Decimal
	unitPrice     decimal.Decimal
}

// Stripe applies the group ratio to credit as well as price. Preset
// discounts change the payment only. Always check the final credit limit.
func prepareStripeTopUp(c *gin.Context, user *model.User, requested int64) (*stripeTopUpQuote, bool) {
	perUnit, pricePerUnit := common.QuotaPerUnit, setting.StripeUnitPrice
	if requested <= 0 || !validTopUpUnit(perUnit) || !validTopUpUnit(pricePerUnit) {
		paymentError(c, common.NewMessage("Invalid top-up amount"))
		return nil, false
	}

	unit := decimal.NewFromFloat(perUnit)
	displayUnit := decimal.NewFromInt(1)
	units := requested
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		displayUnit = unit
		var err error
		units, err = tokenTopUpUnits(requested, unit)
		if err != nil {
			paymentError(c, err)
			return nil, false
		}
	}
	if minUnits := int64(setting.StripeMinTopUp); units < minUnits {
		minAmount := decimal.NewFromInt(minUnits).Mul(displayUnit)
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minAmount.String()}))
		return nil, false
	}
	if units > 10000 {
		maxAmount := decimal.NewFromInt(10000).Mul(displayUnit)
		paymentError(c, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": maxAmount.String()}))
		return nil, false
	}

	creditUnits := decimal.NewFromInt(units).Mul(stripeCreditRatio(user.Group))
	credit, err := validateCreditedQuota(creditUnits.Mul(unit))
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(user.Id, credit)
	}
	if err != nil {
		paymentError(c, err)
		return nil, false
	}
	unitPrice := decimal.NewFromFloat(pricePerUnit)
	payable := creditUnits.Mul(unitPrice)
	if discount := operation_setting.GetPaymentSetting().AmountDiscount[int(requested)]; discount > 0 {
		if !validTopUpUnit(discount) {
			paymentError(c, common.NewMessage("Invalid top-up amount"))
			return nil, false
		}
		payable = payable.Mul(decimal.NewFromFloat(discount))
	}
	if rejectLowTopUpPayment(c, payable.InexactFloat64()) {
		return nil, false
	}
	payable = payable.Round(2)
	if payable.Shift(2).GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		paymentError(c, common.NewMessage("Invalid top-up amount"))
		return nil, false
	}
	return &stripeTopUpQuote{
		units: units, creditUnits: creditUnits, creditedQuota: credit,
		payable: payable, unitPrice: unitPrice,
	}, true
}

func (*StripeAdaptor) RequestAmount(c *gin.Context, req *StripePayRequest) {
	user, err := model.GetUserById(c.GetInt("id"), false)
	if err != nil || user == nil {
		paymentError(c, common.NewMessage("User does not exist"))
		return
	}
	quote, ok := prepareStripeTopUp(c, user, req.Amount)
	if !ok {
		return
	}
	response := gin.H{"message": "success", "data": quote.payable.StringFixed(2)}
	if !quote.creditUnits.Equal(decimal.NewFromInt(quote.units)) {
		response["credited_quota"] = quote.creditedQuota
	}
	c.JSON(http.StatusOK, response)
}

func (*StripeAdaptor) RequestPay(c *gin.Context, req *StripePayRequest) {
	if req.PaymentMethod != model.PaymentMethodStripe {
		paymentError(c, common.NewMessage("Unsupported payment channel"))
		return
	}

	if req.SuccessURL != "" && common.ValidateRedirectURL(req.SuccessURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment success redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	if req.CancelURL != "" && common.ValidateRedirectURL(req.CancelURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment cancel redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	id := c.GetInt("id")
	user, err := model.GetUserById(id, false)
	if err != nil || user == nil {
		paymentError(c, common.NewMessage("User does not exist"))
		return
	}
	quote, ok := prepareStripeTopUp(c, user, req.Amount)
	if !ok {
		return
	}

	checkout, err := createStripeTopUpSession(user.StripeCustomer, user.Email, quote, req.SuccessURL, req.CancelURL)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create Checkout Session user_id=%d amount=%d error=%q", id, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	referenceId := stripeTradeNo(checkout.ID)
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          quote.units,
		Money:           quote.creditUnits.InexactFloat64(),
		CreditedQuota:   &quote.creditedQuota,
		StripeAmount:    checkout.AmountSubtotal,
		StripeCurrency:  string(checkout.Currency),
		TradeNo:         referenceId,
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, referenceId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Stripe top-up order created user_id=%d trade_no=%s amount=%d money=%.2f", id, referenceId, req.Amount, quote.payable.InexactFloat64()))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"pay_link": checkout.URL,
		},
	})
}

func RequestStripeAmount(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestAmount(c, &req)
}

func RequestStripePay(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestPay(c, &req)
}

func StripeWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	if !isStripeWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("Stripe webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.URL.Path, c.ClientIP()))
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	payload, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe webhook failed to read request body path=%q client_ip=%s error=%q", c.Request.URL.Path, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}

	signature := c.GetHeader("Stripe-Signature")
	logger.LogInfo(ctx, common.LogText("Stripe webhook received request path=%q client_ip=%s body_bytes=%d", c.Request.URL.Path, c.ClientIP(), len(payload)))
	event, err := webhook.ConstructEventWithOptions(payload, signature, setting.StripeWebhookSecret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})

	if err != nil {
		logger.LogWarn(ctx, common.LogText("Stripe webhook signature verification failed path=%q client_ip=%s error_type=%T", c.Request.URL.Path, c.ClientIP(), err))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	callerIp := c.ClientIP()
	logger.LogInfo(ctx, common.LogText("Stripe webhook signature verified event_type=%s client_ip=%s path=%q", string(event.Type), callerIp, c.Request.URL.Path))
	// A Stripe signature does not make a payer-supplied client_reference_id authoritative.
	if event.Data == nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	sessionID, _ := event.Data.Object["id"].(string)
	tradeNo := stripeTradeNo(sessionID)
	switch event.Type {
	case stripe.EventTypeCheckoutSessionCompleted:
		sessionCompleted(ctx, event, tradeNo, callerIp)
	case stripe.EventTypeCheckoutSessionExpired:
		sessionExpired(ctx, event, tradeNo)
	case stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded:
		sessionAsyncPaymentSucceeded(ctx, event, tradeNo, callerIp)
	case stripe.EventTypeCheckoutSessionAsyncPaymentFailed:
		sessionAsyncPaymentFailed(ctx, tradeNo, callerIp)
	default:
		logger.LogInfo(ctx, common.LogText("Stripe webhook ignored event event_type=%s client_ip=%s", string(event.Type), callerIp))
	}

	c.Status(http.StatusOK)
}

func sessionCompleted(ctx context.Context, event stripe.Event, referenceId, callerIp string) {
	customerId := event.GetObjectValue("customer")
	status := event.GetObjectValue("status")
	if "complete" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.completed has unexpected status, ignored trade_no=%s status=%s client_ip=%s", referenceId, status, callerIp))
		return
	}

	paymentStatus := event.GetObjectValue("payment_status")
	if paymentStatus != "paid" {
		logger.LogInfo(ctx, common.LogText("Stripe Checkout payment not completed, waiting for async result trade_no=%s payment_status=%s client_ip=%s", referenceId, paymentStatus, callerIp))
		return
	}

	fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentSucceeded handles delayed payment methods (bank transfer, SEPA, etc.)
// that confirm payment after the checkout session completes.
func sessionAsyncPaymentSucceeded(ctx context.Context, event stripe.Event, referenceId, callerIp string) {
	customerId := event.GetObjectValue("customer")
	logger.LogInfo(ctx, common.LogText("Stripe async payment succeeded trade_no=%s client_ip=%s", referenceId, callerIp))

	fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentFailed marks orders as failed when delayed payment methods
// ultimately fail (e.g. bank transfer not received, SEPA rejected).
func sessionAsyncPaymentFailed(ctx context.Context, referenceId, callerIp string) {
	logger.LogWarn(ctx, common.LogText("Stripe async payment failed trade_no=%s client_ip=%s", referenceId, callerIp))

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed event missing order number client_ip=%s", callerIp))
		return
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)

	topUp := model.GetTopUpByTradeNo(referenceId)
	if topUp == nil {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed but local order not found trade_no=%s client_ip=%s", referenceId, callerIp))
		return
	}

	if topUp.PaymentProvider != model.PaymentProviderStripe {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed but order payment gateway mismatch trade_no=%s payment_provider=%s client_ip=%s", referenceId, topUp.PaymentProvider, callerIp))
		return
	}

	if topUp.Status != common.TopUpStatusPending {
		logger.LogInfo(ctx, common.LogText("Stripe async payment failed but order not pending, ignored trade_no=%s status=%s client_ip=%s", referenceId, topUp.Status, callerIp))
		return
	}

	topUp.Status = common.TopUpStatusFailed
	if err := topUp.Update(); err != nil {
		logger.LogError(ctx, common.LogText("Stripe failed to mark top-up order as failed trade_no=%s client_ip=%s error=%q", referenceId, callerIp, err.Error()))
		return
	}
	logger.LogInfo(ctx, common.LogText("Stripe top-up order marked as failed trade_no=%s client_ip=%s", referenceId, callerIp))
}

// fulfillOrder is the shared logic for crediting quota after payment is confirmed.
func fulfillOrder(ctx context.Context, event stripe.Event, referenceId string, customerId string, callerIp string) {
	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe order completion missing order number client_ip=%s", callerIp))
		return
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)
	payload := map[string]any{
		"customer":     customerId,
		"amount_total": event.GetObjectValue("amount_total"),
		"currency":     strings.ToUpper(event.GetObjectValue("currency")),
		"event_type":   string(event.Type),
	}
	if err := model.CompleteSubscriptionOrder(referenceId, common.GetJsonString(payload), model.PaymentProviderStripe, ""); err == nil {
		logger.LogInfo(ctx, common.LogText("Stripe subscription order processed trade_no=%s event_type=%s client_ip=%s", referenceId, string(event.Type), callerIp))
		return
	} else if err != nil && !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		logger.LogError(ctx, common.LogText("Stripe subscription order processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
		return
	}

	// Use integer minor units from the signed payload. With Adaptive Pricing,
	// reconcile in the checkout's original currency.
	var checkout stripe.CheckoutSession
	if err := common.Unmarshal(event.Data.Raw, &checkout); err != nil {
		logger.LogError(ctx, common.LogText("Stripe malformed checkout payload trade_no=%s", referenceId))
		return
	}
	receipt := model.StripeReceipt{Currency: string(checkout.Currency), Subtotal: checkout.AmountSubtotal, Total: checkout.AmountTotal}
	if checkout.AllowPromotionCodes && checkout.TotalDetails != nil {
		receipt.PromotionDiscount = checkout.TotalDetails.AmountDiscount
	}
	if source := checkout.CurrencyConversion; source != nil {
		receipt.Currency = string(source.SourceCurrency)
		receipt.Subtotal, receipt.Total = source.AmountSubtotal, source.AmountTotal
		if receipt.PromotionDiscount > 0 && source.AmountSubtotal >= source.AmountTotal && source.AmountTotal > 0 {
			receipt.PromotionDiscount = source.AmountSubtotal - source.AmountTotal
		}
	}
	if err := model.RechargeStripe(referenceId, customerId, callerIp, receipt); err != nil {
		logger.LogError(ctx, common.LogText("Stripe top-up processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
		return
	}
	logger.LogInfo(ctx, common.LogText("Stripe top-up succeeded trade_no=%s minor_units=%d currency=%s event_type=%s client_ip=%s", referenceId, receipt.Total, receipt.Currency, string(event.Type), callerIp))
}

func sessionExpired(ctx context.Context, event stripe.Event, referenceId string) {
	status := event.GetObjectValue("status")
	if "expired" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired has unexpected status, ignored trade_no=%s status=%s", referenceId, status))
		return
	}

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired missing order number"))
		return
	}

	// Subscription order expiration
	LockOrder(referenceId)
	defer UnlockOrder(referenceId)
	if err := model.ExpireSubscriptionOrder(referenceId, model.PaymentProviderStripe); err == nil {
		logger.LogInfo(ctx, common.LogText("Stripe subscription order expired trade_no=%s", referenceId))
		return
	} else if err != nil && !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		logger.LogError(ctx, common.LogText("Stripe subscription order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		return
	}

	err := model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusExpired)
	if errors.Is(err, model.ErrTopUpNotFound) {
		logger.LogWarn(ctx, common.LogText("Stripe top-up order not found, cannot mark as expired trade_no=%s", referenceId))
		return
	}
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe top-up order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		return
	}

	logger.LogInfo(ctx, common.LogText("Stripe top-up order expired trade_no=%s", referenceId))
}

// The order key binds one local order to one server-created Checkout Session
// without exposing the session ID in wallet history.
func stripeTradeNo(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return fmt.Sprintf("stripe_%x", common.Sha256Raw([]byte(sessionID))[:16])
}

func createStripeTopUpSession(customerId, email string, quote *stripeTopUpQuote, successURL, cancelURL string) (*stripe.CheckoutSession, error) {
	if !strings.HasPrefix(setting.StripeApiSecret, "sk_") && !strings.HasPrefix(setting.StripeApiSecret, "rk_") {
		return nil, errors.New("invalid Stripe API key")
	}

	// Use custom URLs if provided, otherwise use defaults
	if successURL == "" {
		successURL = paymentReturnPath("/usage-logs")
	}
	if cancelURL == "" {
		cancelURL = paymentReturnPath("/wallet")
	}

	item := &stripe.CheckoutSessionLineItemParams{
		Price:    stripe.String(setting.StripePriceId),
		Quantity: stripe.Int64(quote.units),
	}
	// Keep the configured price for ordinary purchases. A group rate or
	// preset discount may require a non-integral quantity at that price.
	// Bill one bundle of the same product for the exact quoted total.
	if !quote.payable.Equal(quote.unitPrice.Mul(decimal.NewFromInt(quote.units)).Round(2)) {
		prices := price.Client{B: stripe.GetBackend(stripe.APIBackend), Key: setting.StripeApiSecret}
		listed, err := prices.Get(setting.StripePriceId, nil)
		if err != nil {
			return nil, err
		}
		if !listed.Active || listed.Type != stripe.PriceTypeOneTime || listed.BillingScheme != stripe.PriceBillingSchemePerUnit ||
			listed.TransformQuantity != nil || listed.CustomUnitAmount != nil || listed.Product == nil || listed.Product.ID == "" {
			return nil, errors.New("Stripe top-up requires an active one-time per-unit price")
		}
		unit := decimal.NewFromInt(listed.UnitAmount)
		if listed.UnitAmountDecimal > 0 {
			unit = decimal.NewFromFloat(listed.UnitAmountDecimal)
		}
		if !unit.Equal(quote.unitPrice.Shift(model.StripeMinorUnitScale(string(listed.Currency)))) {
			return nil, errors.New("Stripe unit price differs from the configured price")
		}
		minor, err := quote.minorUnits(listed.Currency)
		if err != nil {
			return nil, err
		}
		item = &stripe.CheckoutSessionLineItemParams{
			Quantity: stripe.Int64(1),
			PriceData: &stripe.CheckoutSessionLineItemPriceDataParams{
				Product:    stripe.String(listed.Product.ID),
				Currency:   stripe.String(string(listed.Currency)),
				UnitAmount: stripe.Int64(minor),
			},
		}
		if listed.TaxBehavior != "" {
			item.PriceData.TaxBehavior = stripe.String(string(listed.TaxBehavior))
		}
	}
	params := &stripe.CheckoutSessionParams{
		SuccessURL:          stripe.String(successURL),
		CancelURL:           stripe.String(cancelURL),
		LineItems:           []*stripe.CheckoutSessionLineItemParams{item},
		Mode:                stripe.String(string(stripe.CheckoutSessionModePayment)),
		AllowPromotionCodes: stripe.Bool(setting.StripePromotionCodesEnabled),
	}
	checkout, err := createStripeCheckoutSession(params, customerId, email)
	if err != nil {
		return nil, err
	}
	expected, err := quote.minorUnits(checkout.Currency)
	if err != nil {
		return nil, err
	}
	if item.PriceData != nil && string(checkout.Currency) != *item.PriceData.Currency {
		return nil, errors.New("Stripe checkout currency differs from the product price")
	}
	if checkout.AmountSubtotal != expected || checkout.AmountTotal != expected {
		return nil, errors.New("Stripe checkout does not match quoted price")
	}
	return checkout, nil
}

func (quote *stripeTopUpQuote) minorUnits(currency stripe.Currency) (int64, error) {
	amount := quote.payable.Shift(model.StripeMinorUnitScale(string(currency)))
	if (currency == "isk" || currency == "ugx") && !quote.payable.IsInteger() {
		return 0, errors.New("Stripe requires whole payment units for this currency")
	}
	if len(currency) != 3 || !amount.IsInteger() || !amount.IsPositive() || amount.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, errors.New("invalid Stripe payment amount or currency")
	}
	return amount.IntPart(), nil
}

func createStripeCheckoutSession(params *stripe.CheckoutSessionParams, customerId, email string) (*stripe.CheckoutSession, error) {
	if customerId == "" {
		if email != "" {
			params.CustomerEmail = stripe.String(email)
		}

		params.CustomerCreation = stripe.String(string(stripe.CheckoutSessionCustomerCreationAlways))
	} else {
		params.Customer = stripe.String(customerId)
	}

	client := session.Client{B: stripe.GetBackend(stripe.APIBackend), Key: setting.StripeApiSecret}
	checkout, err := client.New(params)
	if err != nil {
		return nil, err
	}
	if checkout.ID == "" || checkout.URL == "" {
		return nil, errors.New("Stripe returned an incomplete Checkout Session")
	}
	return checkout, nil
}

func stripeCreditRatio(group string) decimal.Decimal {
	ratio := common.GetTopupGroupRatio(group)
	if ratio == 0 {
		ratio = 1
	}
	return decimal.NewFromFloat(ratio)
}

func GetChargedAmount(count float64, user model.User) float64 {
	return decimal.NewFromFloat(count).Mul(stripeCreditRatio(user.Group)).InexactFloat64()
}
