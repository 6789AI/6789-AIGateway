package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestStaleTokenValidationCannotUndoRefund(t *testing.T) {
	truncateTables(t)
	redisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = redisEnabled })
	token := Token{UserId: 1, Key: "pending-refund", Status: common.TokenStatusEnabled, UsedQuota: 50}
	require.NoError(t, token.Insert())

	// Complete the refund between the auth read and its exhaustion write.
	const callback = "test:refund_after_auth_read"
	refunded := false
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if !refunded && tx.Statement.Table == "tokens" {
			refunded = true
			require.NoError(t, IncreaseTokenQuota(token.Id, token.Key, 50))
		}
	}))
	t.Cleanup(func() { assert.NoError(t, DB.Callback().Query().Remove(callback)) })
	_, err := ValidateUserToken(token.Key)
	require.ErrorIs(t, err, ErrTokenInvalid)
	require.True(t, refunded)
	restored, err := ValidateUserToken(token.Key)
	require.NoError(t, err)
	assert.Equal(t, common.TokenStatusEnabled, restored.Status)
	assert.Equal(t, 50, restored.RemainQuota)
	assert.Zero(t, restored.UsedQuota)
}

func TestTokenRefundRestoresOnlyValidExhaustedTokens(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	for _, tc := range []struct {
		name                   string
		initial, balance, want int
		expires                int64
	}{
		{"refunded", common.TokenStatusExhausted, 0, common.TokenStatusEnabled, -1},
		{"debt settled to zero", common.TokenStatusExhausted, -50, common.TokenStatusExhausted, -1},
		{"expired while pending", common.TokenStatusExhausted, 0, common.TokenStatusExhausted, 1},
		{"disabled", common.TokenStatusDisabled, 0, common.TokenStatusDisabled, -1},
		{"expired", common.TokenStatusExpired, 0, common.TokenStatusExpired, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := Token{UserId: 1, Key: "refund-" + tc.name, Status: tc.initial, ExpiredTime: tc.expires, RemainQuota: tc.balance, UsedQuota: 100}
			require.NoError(t, token.Insert())
			// This cache snapshot predates the refund. Readers must not keep
			// using its status once a positive balance has been restored.
			_, err := GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			stale, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			require.NoError(t, IncreaseTokenQuota(token.Id, token.Key, 50))
			_, err = cacheInitToken(*stale)
			require.NoError(t, err)
			stored := getTokenFromDB(t, token.Id)
			assert.Equal(t, tc.want, stored.Status)
			assert.Equal(t, tc.balance+50, stored.RemainQuota)
			assert.Equal(t, 50, stored.UsedQuota)
			updated, err := ValidateUserToken(token.Key)
			if tc.want == common.TokenStatusEnabled {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrTokenInvalid)
			}
			require.NotNil(t, updated)
			assert.Equal(t, stored.Status, updated.Status)
			assert.Equal(t, stored.RemainQuota, updated.RemainQuota)
			assert.Equal(t, stored.UsedQuota, updated.UsedQuota)
		})
	}
}
