package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskRefundWithDurableTokenReservation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		deleted bool
	}{
		{"active token retains the original allowance", false},
		{"deleted token remains absent from cache", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupBillingTestDB(t, &Task{}, &Token{})
			resetBatchUpdateTestState(t)
			redis := useUserCacheMiniRedis(t)
			common.BatchUpdateEnabled = true
			const balance, allowance, reservation = 9_007_199_254_740_993, 50, 20
			user := createReserveTestUser(t, balance)
			token := Token{UserId: user.Id, Key: "task-reserved-token", RemainQuota: allowance}
			require.NoError(t, token.Insert())
			cached, err := GetUserCache(user.Id)
			require.NoError(t, err)
			require.Equal(t, balance, cached.Quota)
			reserved, err := TryReserveUserQuota(user.Id, reservation)
			require.NoError(t, err)
			require.True(t, reserved)
			reserved, err = TryReserveTokenQuota(token.Id, token.Key, reservation, false)
			require.NoError(t, err)
			require.True(t, reserved)
			require.Equal(t, allowance-reservation, getTokenFromDB(t, token.Id).RemainQuota)
			redis.Del(getTokenCacheKey(token.Key))
			_, err = GetTokenByKey(token.Key, true)
			require.NoError(t, err)
			task := Task{UserId: user.Id, Status: TaskStatusFailure, Quota: reservation, PrivateData: TaskPrivateData{TokenId: token.Id}}
			require.NoError(t, DB.Create(&task).Error)
			if tc.deleted {
				require.NoError(t, token.Delete())
			}
			retry := task
			applied, err := task.SettleQuota(0, 0)
			require.NoError(t, err)
			require.True(t, applied)
			applied, err = retry.SettleQuota(0, 0)
			require.NoError(t, err)
			require.False(t, applied)
			assert.Equal(t, balance, getUserQuotaFromDB(t, user.Id))
			cached, err = GetUserCache(user.Id)
			require.NoError(t, err)
			assert.Equal(t, balance, cached.Quota)
			batchUpdate()
			if tc.deleted {
				assert.False(t, redis.Exists(getTokenCacheKey(token.Key)))
				var deleted Token
				require.NoError(t, DB.Unscoped().First(&deleted, token.Id).Error)
				assert.True(t, deleted.DeletedAt.Valid)
				assert.Equal(t, allowance-reservation, deleted.RemainQuota, "refund must not mutate a revoked token")
			} else {
				live, err := cacheGetTokenByKey(token.Key)
				require.NoError(t, err)
				assert.Equal(t, allowance, live.RemainQuota)
				assert.Zero(t, live.UsedQuota)
				persisted := getTokenFromDB(t, token.Id)
				assert.Equal(t, allowance, persisted.RemainQuota)
				assert.Zero(t, persisted.UsedQuota)
			}
		})
	}
}

func TestTaskRefundDoesNotTreatForeignOrUnusableTokenAsRevoked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     string
		userID  int
		deleted bool
	}{
		{"foreign soft deletion", "other-owner", 2, true},
		{"missing active key", "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupBillingTestDB(t, &Task{}, &Token{})
			user := User{Id: 1, Username: "task-owner", Quota: 30}
			require.NoError(t, DB.Create(&user).Error)
			token := Token{UserId: tc.userID, Key: tc.key, RemainQuota: 50}
			require.NoError(t, token.Insert())
			if tc.deleted {
				require.NoError(t, token.Delete())
			}
			task := Task{UserId: user.Id, Status: TaskStatusFailure, Quota: 10, PrivateData: TaskPrivateData{TokenId: token.Id}}
			require.NoError(t, DB.Create(&task).Error)
			applied, err := task.SettleQuota(0, 0)
			require.Error(t, err)
			assert.False(t, applied)
			assert.Equal(t, 30, getUserQuotaFromDB(t, user.Id))
			var stored Task
			require.NoError(t, DB.First(&stored, task.ID).Error)
			assert.Equal(t, 10, stored.Quota)
		})
	}
}

func TestTaskRefundRejectsConflictingStaleSubscriptionAmount(t *testing.T) {
	setupBillingTestDB(t, &Task{}, &Token{}, &UserSubscription{})
	user := createReserveTestUser(t, 10)
	token := Token{UserId: user.Id, Key: "active-task-token", RemainQuota: 80, UsedQuota: 20}
	require.NoError(t, token.Insert())
	sub := UserSubscription{UserId: user.Id, AmountTotal: 100, AmountUsed: 50}
	require.NoError(t, DB.Create(&sub).Error)
	task := Task{
		UserId: user.Id, Status: TaskStatusSuccess, Quota: 20,
		PrivateData: TaskPrivateData{TokenId: token.Id, SubscriptionId: sub.Id},
	}
	require.NoError(t, DB.Create(&task).Error)
	stale := task
	applied, err := task.SettleQuota(12, sub.Id)
	require.NoError(t, err)
	require.True(t, applied)

	applied, err = stale.SettleQuota(0, sub.Id)
	require.Error(t, err)
	assert.False(t, applied)
	require.NoError(t, DB.First(&sub, sub.Id).Error)
	assert.EqualValues(t, 42, sub.AmountUsed)
	assert.Equal(t, 88, getTokenFromDB(t, token.Id).RemainQuota)
	assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id))
	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	assert.Equal(t, 12, stored.Quota)
}
