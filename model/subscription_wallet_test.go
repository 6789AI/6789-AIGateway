package model

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionWalletDB(t *testing.T) {
	t.Helper()
	setupBillingTestDB(t, &SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &TopUp{})
	// A fresh database can reuse plan IDs from earlier fixtures.
	require.NoError(t, PurgeSubscriptionPlanCache())
}

func createSubscriptionWalletPlan(t *testing.T) *SubscriptionPlan {
	t.Helper()
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 100
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
	plan := &SubscriptionPlan{
		Title: "Monthly", PriceAmount: 3, Enabled: true, MaxPurchasePerUser: 1,
		DurationUnit: SubscriptionDurationMonth, DurationValue: 1, TotalAmount: 1000,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

func TestSubscriptionBalanceCannotSpendReservedQuota(t *testing.T) {
	for _, state := range []string{"live", "expired", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			setupSubscriptionWalletDB(t)
			resetBatchUpdateTestState(t)
			server := useUserCacheMiniRedis(t)
			common.BatchUpdateEnabled = true
			user := createReserveTestUser(t, 1000)
			plan := createSubscriptionWalletPlan(t)
			ok, err := TryReserveUserQuota(user.Id, 800)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, 200, getUserQuotaFromDB(t, user.Id))
			switch state {
			case "expired":
				server.FastForward(time.Duration(userCacheTTLSeconds()+1) * time.Second)
			case "unavailable":
				server.Close()
			}

			require.ErrorContains(t, PurchaseSubscriptionWithBalance(user.Id, plan.Id), "Insufficient balance")
			ok, err = TryReserveUserQuota(user.Id, 300)
			require.NoError(t, err)
			assert.False(t, ok)
			batchUpdate()
			assert.Equal(t, 200, getUserQuotaFromDB(t, user.Id))
			assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
			var orders int64
			require.NoError(t, DB.Model(&SubscriptionOrder{}).Where("user_id = ?", user.Id).Count(&orders).Error)
			assert.Zero(t, orders)
			if state != "unavailable" {
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 200, cached.Quota)
			}
		})
	}
}

func TestSubscriptionBalanceConcurrentRelayReserve(t *testing.T) {
	setupSubscriptionWalletDB(t)
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		sqlDB, err := DB.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(2)
	}
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	require.NoError(t, populateUserCache(user))
	plan := createSubscriptionWalletPlan(t)

	var reserveErr error
	var reserved bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		reserved, reserveErr = TryReserveUserQuota(user.Id, 800)
	}()
	purchased := PurchaseSubscriptionWithBalance(user.Id, plan.Id)
	<-done
	require.NoError(t, reserveErr)
	want := 700
	if reserved {
		require.ErrorContains(t, purchased, "Insufficient balance")
		assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
		want = 200
	} else {
		require.NoError(t, purchased)
		assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
	}
	batchUpdate()
	assert.Equal(t, want, getUserQuotaFromDB(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, want, cached.Quota)
}

func TestSubscriptionBalanceRollbackPreservesWallet(t *testing.T) {
	setupSubscriptionWalletDB(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	require.NoError(t, populateUserCache(user))
	plan := createSubscriptionWalletPlan(t)
	require.NoError(t, PurchaseSubscriptionWithBalance(user.Id, plan.Id))
	// The second purchase fails after the wallet update, inside the transaction.
	require.ErrorContains(t, PurchaseSubscriptionWithBalance(user.Id, plan.Id), "Purchase limit")
	batchUpdate()
	assert.Equal(t, 700, getUserQuotaFromDB(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 700, cached.Quota)
	assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
	var orders []SubscriptionOrder
	require.NoError(t, DB.Where("user_id = ?", user.Id).Find(&orders).Error)
	require.Len(t, orders, 1)
	assert.Equal(t, common.TopUpStatusSuccess, orders[0].Status)
	assert.Equal(t, "charged_quota=300", orders[0].ProviderPayload)
}

// The package SQLite fixture has a single connection. All transactional
// reads, including plan resolution and the billing clock, must reuse it.
func TestSubscriptionPaymentAndRefundSingleConnection(t *testing.T) {
	setupSubscriptionWalletDB(t)
	user := createReserveTestUser(t, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 0)
	const trade = "sub-single-connection"
	insertSubscriptionOrderForPaymentGuardTest(t, trade, user.Id, plan.Id, PaymentProviderStripe)
	require.NoError(t, CompleteSubscriptionOrder(trade, "paid-notification", PaymentProviderStripe, ""))
	require.NoError(t, CompleteSubscriptionOrder(trade, "paid-notification", PaymentProviderStripe, ""))
	assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, trade))

	require.NoError(t, DB.AutoMigrate(&SubscriptionPreConsumeRecord{}))
	const request = "subscription-refund-single-connection"
	t.Cleanup(func() { DB.Where("request_id = ?", request).Delete(&SubscriptionPreConsumeRecord{}) })
	consumed, err := PreConsumeUserSubscription(request, user.Id, "model", 0, 100)
	require.NoError(t, err)
	require.EqualValues(t, 100, consumed.AmountUsedAfter)
	require.NoError(t, RefundSubscriptionPreConsume(request))
	require.NoError(t, RefundSubscriptionPreConsume(request))
	var sub UserSubscription
	require.NoError(t, DB.First(&sub, consumed.UserSubscriptionId).Error)
	assert.Zero(t, sub.AmountUsed)
	var record SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", request).First(&record).Error)
	assert.Equal(t, "refunded", record.Status)
}

// The two purchases share a user, but not a trade number. Force both cold
// transactions to meet immediately before contending for that user's row.
func TestSubscriptionBalanceAndPaymentRespectConcurrentPlanLimit(t *testing.T) {
	for _, method := range []string{"balance", "payment"} {
		t.Run(method, func(t *testing.T) {
			setupSubscriptionWalletDB(t)
			resetBatchUpdateTestState(t)
			user := createReserveTestUser(t, 1000)
			plan := createSubscriptionWalletPlan(t)
			trades := []string{"limit-first", "limit-second"}
			if method == "payment" {
				for _, trade := range trades {
					insertSubscriptionOrderForPaymentGuardTest(t, trade, user.Id, plan.Id, PaymentProviderStripe)
				}
			}
			purchase := func(trade string) error {
				if method == "balance" {
					return PurchaseSubscriptionWithBalance(user.Id, plan.Id)
				}
				return CompleteSubscriptionOrder(trade, "paid-notification", PaymentProviderStripe, "")
			}
			var results [2]error
			if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
				// The SQLite fixture serializes transactions on a single connection.
				for i, trade := range trades {
					results[i] = purchase(trade)
				}
			} else {
				pool, err := DB.DB()
				require.NoError(t, err)
				pool.SetMaxOpenConns(3)
				arrived := make(chan struct{}, 2)
				release := make(chan struct{})
				var wg sync.WaitGroup
				const callback = "test:two-cold-subscription-orders"
				require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
					if !strings.HasSuffix(tx.Statement.Table, "users") {
						return
					}
					select {
					case <-release:
						return
					default:
					}
					arrived <- struct{}{}
					<-release
				}))
				func() {
					defer func() {
						close(release)
						wg.Wait()
						require.NoError(t, DB.Callback().Query().Remove(callback))
					}()
					for i, trade := range trades {
						require.NoError(t, PurgeSubscriptionPlanCache())
						wg.Add(1)
						go func() {
							defer wg.Done()
							results[i] = purchase(trade)
						}()
						select {
						case <-arrived:
						case <-time.After(10 * time.Second):
							t.Fatal("purchase did not reach the user lock")
						}
					}
				}()
			}
			if results[0] != nil {
				results[0], results[1] = results[1], results[0]
			}
			require.NoError(t, results[0])
			assert.ErrorContains(t, results[1], "Purchase limit")
			assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
			if method == "balance" {
				assert.Equal(t, 700, getUserQuotaFromDB(t, user.Id))
			} else {
				var held SubscriptionOrder
				require.NoError(t, DB.Where("user_id = ? AND status = ?", user.Id, SubscriptionOrderPaymentReview).First(&held).Error)
				assert.Equal(t, "paid-notification", held.ProviderPayload)
				require.NoError(t, ExpireSubscriptionOrder(held.TradeNo, PaymentProviderStripe))
				assert.ErrorIs(t, purchase(held.TradeNo), errSubscriptionPurchaseLimit)
				assert.EqualValues(t, 1, countUserSubscriptionsForPaymentGuardTest(t, user.Id))
			}
		})
	}
}
