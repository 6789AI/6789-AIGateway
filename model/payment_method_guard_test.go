package model

import (
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func insertUserForPaymentGuardTest(t *testing.T, id int, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: "payment_guard_user",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertSubscriptionPlanForPaymentGuardTest(t *testing.T, id int) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Id:            id,
		Title:         "Guard Plan",
		PriceAmount:   9.99,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
		TotalAmount:   1000,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

func insertSubscriptionOrderForPaymentGuardTest(t *testing.T, tradeNo string, userID int, planID int, paymentProvider string) {
	t.Helper()
	order := &SubscriptionOrder{
		UserId:          userID,
		PlanId:          planID,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, order.Insert())
}

func insertTopUpForPaymentGuardTest(t *testing.T, tradeNo string, userID int, paymentProvider string) {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          2,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, topUp.Insert())
}

func getTopUpStatusForPaymentGuardTest(t *testing.T, tradeNo string) string {
	t.Helper()
	topUp := GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	return topUp.Status
}

func countUserSubscriptionsForPaymentGuardTest(t *testing.T, userID int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", userID).Count(&count).Error)
	return count
}

func getUserQuotaForPaymentGuardTest(t *testing.T, userID int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").Where("id = ?", userID).First(&user).Error)
	return user.Quota
}

func TestRechargeWaffoPancake_RejectsMismatchedPaymentMethod(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 101, 0)
	insertTopUpForPaymentGuardTest(t, "waffo-pancake-guard", 101, PaymentProviderStripe)

	err := RechargeWaffoPancake("waffo-pancake-guard")
	require.Error(t, err)

	topUp := GetTopUpByTradeNo("waffo-pancake-guard")
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 101))
}

func TestCompleteEpayTopUpRollsBackWhenUserDoesNotExist(t *testing.T) {
	truncateTables(t)

	topUp := &TopUp{
		UserId:          999999,
		Amount:          2,
		Money:           2,
		TradeNo:         "epay-missing-user",
		PaymentProvider: PaymentProviderEpay,
		PaymentMethod:   "alipay",
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, topUp.Insert())

	_, _, err := CompleteEpayTopUp(topUp.TradeNo, "alipay")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	completion, err := ManualCompleteTopUp(topUp.TradeNo, "", true)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Zero(t, completion)

	stored := GetTopUpByTradeNo(topUp.TradeNo)
	require.NotNil(t, stored)
	assert.Equal(t, common.TopUpStatusPending, stored.Status)
}

func TestUpdatePendingTopUpStatus_RejectsMismatchedPaymentProvider(t *testing.T) {
	testCases := []struct {
		name                    string
		tradeNo                 string
		storedPaymentProvider   string
		expectedPaymentProvider string
		targetStatus            string
	}{
		{
			name:                    "stripe expire",
			tradeNo:                 "stripe-expire-guard",
			storedPaymentProvider:   PaymentProviderCreem,
			expectedPaymentProvider: PaymentProviderStripe,
			targetStatus:            common.TopUpStatusExpired,
		},
		{
			name:                    "waffo failed",
			tradeNo:                 "waffo-failed-guard",
			storedPaymentProvider:   PaymentProviderStripe,
			expectedPaymentProvider: PaymentProviderWaffo,
			targetStatus:            common.TopUpStatusFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			insertUserForPaymentGuardTest(t, 150, 0)
			insertTopUpForPaymentGuardTest(t, tc.tradeNo, 150, tc.storedPaymentProvider)

			err := UpdatePendingTopUpStatus(tc.tradeNo, tc.expectedPaymentProvider, tc.targetStatus)
			require.ErrorIs(t, err, ErrPaymentMethodMismatch)
			assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, tc.tradeNo))
		})
	}
}

func TestCompleteSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 202, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 301)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-guard-order", 202, plan.Id, PaymentProviderStripe)

	err := CompleteSubscriptionOrder("sub-guard-order", `{"provider":"epay"}`, PaymentProviderEpay, "alipay")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-guard-order")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
	assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, 202))

	topUp := GetTopUpByTradeNo("sub-guard-order")
	assert.Nil(t, topUp)
}

func TestCompleteSubscriptionOrder_RecordsActualPaymentOnWalletReceipt(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "new receipt"
		if existing {
			name = "pending receipt"
		}
		t.Run(name, func(t *testing.T) {
			truncateTables(t)
			const trade = "sub-epay-receipt"
			user := insertUserForPaymentGuardTest(t, 203, 100)
			plan := insertSubscriptionPlanForPaymentGuardTest(t, 302)
			insertSubscriptionOrderForPaymentGuardTest(t, trade, user.Id, plan.Id, PaymentProviderEpay)
			require.NoError(t, DB.Model(&SubscriptionOrder{}).Where("trade_no = ?", trade).Update("payment_method", "alipay").Error)
			if existing {
				receipt := &TopUp{TradeNo: trade, UserId: user.Id, PaymentMethod: "alipay", Status: common.TopUpStatusPending}
				require.NoError(t, receipt.Insert())
			}

			require.NoError(t, CompleteSubscriptionOrder(trade, "", PaymentProviderEpay, "wxpay"))
			require.NoError(t, CompleteSubscriptionOrder(trade, "", PaymentProviderEpay, "wxpay"))
			order := GetSubscriptionOrderByTradeNo(trade)
			require.NotNil(t, order)
			receipt := GetTopUpByTradeNo(trade)
			require.NotNil(t, receipt)
			assert.Equal(t, common.TopUpStatusSuccess, receipt.Status)
			assert.Equal(t, PaymentProviderEpay, receipt.PaymentProvider)
			assert.Equal(t, "wxpay", receipt.PaymentMethod)
			assert.Equal(t, order.PaymentMethod, receipt.PaymentMethod)
			assert.Equal(t, order.Money, receipt.Money)
			assert.Zero(t, receipt.Amount)
			assert.Equal(t, 100, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
		})
	}
}

func TestCompleteSubscriptionOrder_RejectsConflictingWalletReceipt(t *testing.T) {
	const userID = 204
	for _, tc := range []struct {
		name    string
		receipt TopUp
	}{
		{"different provider", TopUp{UserId: userID, PaymentProvider: PaymentProviderStripe}},
		{"unrelated method", TopUp{UserId: userID, PaymentMethod: "bank"}},
		{"different buyer", TopUp{UserId: userID + 1}},
		{"wallet top-up", TopUp{UserId: userID, Amount: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			const trade = "sub-receipt-conflict"
			insertUserForPaymentGuardTest(t, userID, 0)
			plan := insertSubscriptionPlanForPaymentGuardTest(t, 303)
			insertSubscriptionOrderForPaymentGuardTest(t, trade, userID, plan.Id, PaymentProviderEpay)
			tc.receipt.TradeNo = trade
			tc.receipt.Status = common.TopUpStatusPending
			require.NoError(t, tc.receipt.Insert())

			require.ErrorIs(t, CompleteSubscriptionOrder(trade, "", PaymentProviderEpay, "wxpay"), ErrPaymentMethodMismatch)
			order := GetSubscriptionOrderByTradeNo(trade)
			require.NotNil(t, order)
			assert.Equal(t, common.TopUpStatusPending, order.Status)
			assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, trade))
			assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, userID))
		})
	}
}

func TestExpireSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 303, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 401)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-expire-guard", 303, plan.Id, PaymentProviderStripe)

	err := ExpireSubscriptionOrder("sub-expire-guard", PaymentProviderCreem)
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-expire-guard")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
}

func createEpayTestOrder(t *testing.T, userId int, tradeNo string, provider string, status string) TopUp {
	t.Helper()
	topUp := TopUp{
		UserId:          userId,
		Amount:          2,
		Money:           10.0,
		TradeNo:         tradeNo,
		PaymentMethod:   "alipay",
		PaymentProvider: provider,
		CreateTime:      common.GetTimestamp(),
		Status:          status,
	}
	require.NoError(t, DB.Create(&topUp).Error)
	return topUp
}

func TestRechargeEpayCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 501, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTONCE", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.NotZero(t, reloaded.CompleteTime)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayKeepsRedisAndDatabaseCreditInSync(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 5
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	// An odd BIGINT above 2^53 detects float rounding on either side of the cache.
	const before = 10_000_000_000_000_007
	user := insertUserForPaymentGuardTest(t, 502, before)
	require.NoError(t, ValidateTopUpQuotaCapacity(user.Id, 10))
	require.NoError(t, populateUserCache(*user))
	order := createEpayTestOrder(t, user.Id, "EPAYTESTREDISSYNC", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, before+10, getUserQuotaForPaymentGuardTest(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, before+10, cached.Quota)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	cached, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, before+10, cached.Quota)
}

func TestRechargeEpayUpdatesPaymentMethodToActual(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 503, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTMETHOD", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "wxpay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, "wxpay", reloaded.PaymentMethod)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayRejectsForeignAndNonPendingOrders(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 504, 7)

	t.Run("order from another payment provider", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTSTRIPE", PaymentProviderStripe, common.TopUpStatusPending)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("order that is not pending", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTEXPIRED", PaymentProviderEpay, common.TopUpStatusExpired)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		_, err := RechargeEpay("EPAYTESTMISSING", "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpNotFound)
	})
}

func TestRechargeEpayRejectsQuotaOverflowBeforeCompletingOrder(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = float64(common.MaxWalletQuota + 1)
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 505, 3)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTOVERFLOW", PaymentProviderEpay, common.TopUpStatusPending)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.Error(t, err)
	assert.Equal(t, 3, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

func TestRechargeEpayEnforcesFinalWalletQuotaLimit(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	testCases := []struct {
		name         string
		currentQuota int
		wantErr      bool
		wantQuota    int
		wantStatus   string
	}{
		{
			name:         "credit crosses the old single-request ceiling",
			currentQuota: common.MaxQuota - 1,
			wantQuota:    common.MaxQuota + 999_999,
			wantStatus:   common.TopUpStatusSuccess,
		},
		{
			name:         "allows exact funding limit",
			currentQuota: common.MaxWalletBalance - 1_000_000,
			wantQuota:    common.MaxWalletBalance,
			wantStatus:   common.TopUpStatusSuccess,
		},
		{
			name:         "rejects balance above wallet quota domain",
			currentQuota: common.MaxWalletBalance - 999_999,
			wantErr:      true,
			wantQuota:    common.MaxWalletBalance - 999_999,
			wantStatus:   common.TopUpStatusPending,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForPaymentGuardTest(t, 506, tc.currentQuota)
			order := createEpayTestOrder(t, user.Id, "EPAYTESTWALLETLIMIT", PaymentProviderEpay, common.TopUpStatusPending)

			_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			if tc.wantErr {
				require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.Equal(t, tc.wantStatus, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		})
	}
}

func TestTopUpReplaySingleCreditBoundary(t *testing.T) {
	order := TopUp{PaymentProvider: PaymentProviderCreem, Amount: 2_147_483_646}
	credit, err := topUpQuota(&order)
	require.NoError(t, err)
	assert.Equal(t, 2_147_483_646, credit)
	order.Amount++
	credit, err = topUpQuota(&order)
	require.ErrorIs(t, err, ErrInvalidTopUpQuota)
	assert.Zero(t, credit)
}

func TestTopUpRechecksCapacityAfterCheckout(t *testing.T) {
	truncateTables(t)
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500_000
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })

	user := insertUserForPaymentGuardTest(t, 507, common.MaxWalletBalance-1_000_000)
	require.NoError(t, ValidateTopUpQuotaCapacity(user.Id, 1_000_000))
	first := createEpayTestOrder(t, user.Id, "CHECKOUT-A", PaymentProviderEpay, common.TopUpStatusPending)
	second := createEpayTestOrder(t, user.Id, "CHECKOUT-B", PaymentProviderEpay, common.TopUpStatusPending)
	_, credited, err := CompleteEpayTopUp(first.TradeNo, "alipay")
	require.NoError(t, err)
	assert.Equal(t, 1_000_000, credited)
	_, _, err = CompleteEpayTopUp(second.TradeNo, "alipay")
	require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, second.TradeNo))
	_, credited, err = CompleteEpayTopUp(first.TradeNo, "alipay")
	require.NoError(t, err)
	assert.Zero(t, credited)
	assert.Equal(t, common.MaxWalletBalance, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestLegacyPendingTopUpGuards(t *testing.T) {
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500_000
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })

	for _, tc := range []struct {
		name     string
		provider string
		method   string
		amount   int64
		finished int64
		wantErr  error
	}{
		{"unattributed", "", "alipay", 2, 0, ErrPaymentMethodMismatch},
		{"ambiguous units", "", PaymentMethodCreem, 2, 0, ErrPaymentMethodMismatch},
		{"unknown provider", "unverified", "alipay", 2, 0, ErrPaymentMethodMismatch},
		{"subscription receipt", PaymentProviderBalance, PaymentMethodBalance, 2, 0, ErrPaymentMethodMismatch},
		{"pending with completion time", PaymentProviderEpay, "alipay", 2, 100, ErrTopUpStatusInvalid},
		{"over single credit limit", PaymentProviderEpay, "alipay", 4295, 0, ErrInvalidTopUpQuota},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			enableAffiliateRebateForTest(t, 1000)
			inviter := User{Username: "legacy-parent", AffCode: "p", Status: common.UserStatusEnabled}
			require.NoError(t, DB.Create(&inviter).Error)
			buyer := User{Username: "legacy-buyer", AffCode: "b", Status: common.UserStatusEnabled, InviterId: inviter.Id, Quota: 31}
			require.NoError(t, DB.Create(&buyer).Error)
			order := TopUp{
				UserId: buyer.Id, TradeNo: "legacy-pending", Amount: tc.amount, Money: 10,
				PaymentProvider: tc.provider, PaymentMethod: tc.method, Status: common.TopUpStatusPending,
				CompleteTime: tc.finished,
			}
			require.NoError(t, order.Insert())

			alreadyDone, err := RechargeEpayCallback(order.TradeNo, "alipay", "", "10.00")
			assert.ErrorIs(t, err, tc.wantErr)
			assert.False(t, alreadyDone)
			result, err := ManualCompleteTopUp(order.TradeNo, "", true)
			assert.ErrorIs(t, err, tc.wantErr)
			assert.Zero(t, result)
			assert.Equal(t, 31, getUserQuotaForPaymentGuardTest(t, buyer.Id))
			unchanged := GetTopUpByTradeNo(order.TradeNo)
			require.NotNil(t, unchanged)
			assert.Equal(t, order, *unchanged)
			var rewards, logs int64
			require.NoError(t, DB.Model(&AffiliateReward{}).Count(&rewards).Error)
			require.NoError(t, DB.Model(&Log{}).Where("type = ?", LogTypeTopup).Count(&logs).Error)
			assert.Zero(t, rewards)
			assert.Zero(t, logs)
		})
	}
}

func TestManualTopUpLegacySuccessAndRollback(t *testing.T) {
	truncateTables(t)
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500_000
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
	user := insertUserForPaymentGuardTest(t, 508, common.MaxWalletBalance)
	paid := createEpayTestOrder(t, user.Id, "paid-before-provider", "", common.TopUpStatusSuccess)
	result, err := ManualCompleteTopUp(paid.TradeNo, "", false)
	require.NoError(t, err)
	assert.Zero(t, result)

	pending := createEpayTestOrder(t, user.Id, "wallet-at-limit", PaymentProviderEpay, common.TopUpStatusPending)
	result, err = ManualCompleteTopUp(pending.TradeNo, "", false)
	require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
	assert.Zero(t, result)
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, pending.TradeNo))
	assert.Equal(t, common.MaxWalletBalance, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestLegacyTopUpInvalidUnitRemainsPending(t *testing.T) {
	truncateTables(t)
	oldUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
	user := insertUserForPaymentGuardTest(t, 509, 10)
	pending := createEpayTestOrder(t, user.Id, "unusable-unit", PaymentProviderEpay, common.TopUpStatusPending)
	for _, unit := range []float64{math.NaN(), math.Inf(1), -1, 0} {
		common.QuotaPerUnit = unit
		_, err := RechargeEpayCallback(pending.TradeNo, "alipay", "", "10.00")
		require.ErrorIs(t, err, ErrInvalidTopUpQuota)
	}
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, pending.TradeNo))
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, user.Id))
}
