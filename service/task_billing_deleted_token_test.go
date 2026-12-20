package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTaskRefundAfterTokenDeletion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		subID  int
	}{
		{"wallet with single deletion", BillingSourceWallet, 0},
		{"subscription with batch deletion", BillingSourceSubscription, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			const userID, tokenID, channelID, quota = 41, 42, 43, 1200
			seedUser(t, userID, 5000)
			seedToken(t, tokenID, userID, "task-deleted", 8000)
			seedChannel(t, channelID)
			seedChargedAccounting(t, userID, channelID, tokenID, quota, 1)
			task := makeTask(userID, channelID, quota, tokenID, tc.source, tc.subID)
			require.NoError(t, model.DB.Create(task).Error)
			if tc.subID > 0 {
				seedSubscription(t, tc.subID, userID, 10000, quota)
				n, err := model.BatchDeleteTokens([]int{tokenID}, userID)
				require.NoError(t, err)
				require.Equal(t, 1, n)
			} else {
				require.NoError(t, model.DeleteTokenById(tokenID, userID))
			}
			task.Status = model.TaskStatusFailure
			won, err := task.UpdateWithStatus(model.TaskStatusInProgress)
			require.NoError(t, err)
			require.True(t, won)
			retry := *task
			FinalizeTaskTerminalState(context.Background(), &mockAdaptor{}, task, &relaycommon.TaskInfo{Status: model.TaskStatusFailure})
			require.Zero(t, getTaskQuota(t, task.ID))
			require.True(t, RefundTaskQuota(context.Background(), &retry, "stale retry"))
			assert.Zero(t, retry.Quota)
			if tc.subID == 0 {
				assert.Equal(t, 5000+quota, getUserQuota(t, userID))
			} else {
				assert.Equal(t, 5000, getUserQuota(t, userID))
				assert.Zero(t, getSubscriptionUsed(t, tc.subID))
			}
			var deleted model.Token
			require.NoError(t, model.DB.Unscoped().First(&deleted, tokenID).Error)
			assert.True(t, deleted.DeletedAt.Valid)
			assert.Equal(t, 8000, deleted.RemainQuota)
			assert.Equal(t, quota, deleted.UsedQuota)
			assert.Zero(t, getUserUsedQuota(t, userID))
			assert.Zero(t, getChannelUsedQuota(t, channelID))
			assert.EqualValues(t, 1, countLogs(t))
			log := getLastLog(t)
			require.NotNil(t, log)
			assert.Equal(t, model.LogTypeRefund, log.Type)
			assert.Equal(t, tokenID, log.TokenId)
		})
	}
}

func TestTaskRefundConcurrentRetriesCreditOnce(t *testing.T) {
	truncate(t)
	const userID, tokenID, quota = 51, 52, 1200
	seedUser(t, userID, 5000)
	seedToken(t, tokenID, userID, "task-retry", 8000)
	task := makeTask(userID, 0, quota, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatusFailure
	require.NoError(t, model.DB.Create(task).Error)
	start := make(chan struct{})
	done := make(chan bool, 2)
	for range 2 {
		snapshot := *task
		go func() {
			<-start
			done <- RefundTaskQuota(context.Background(), &snapshot, "retry")
		}()
	}
	close(start)
	assert.True(t, <-done)
	assert.True(t, <-done)
	assert.Equal(t, 5000+quota, getUserQuota(t, userID))
	assert.Equal(t, 8000+quota, getTokenRemainQuota(t, tokenID))
	assert.Zero(t, getTaskQuota(t, task.ID))
	assert.EqualValues(t, 1, countLogs(t))
}

func TestTaskRefundTokenLookupFailureRemainsRetryable(t *testing.T) {
	truncate(t)
	const userID, tokenID, quota = 61, 62, 1200
	seedUser(t, userID, 5000)
	seedToken(t, tokenID, userID, "task-transient", 8000)
	task := makeTask(userID, 0, quota, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatusFailure
	require.NoError(t, model.DB.Create(task).Error)
	const callback = "test:task-refund-token-read-error"
	fail := true
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if fail && tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("temporary token read failure"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, model.DB.Callback().Query().Remove(callback)) })
	assert.False(t, RefundTaskQuota(context.Background(), task, "failed lookup"))
	fail = false
	assert.Equal(t, quota, getTaskQuota(t, task.ID))
	assert.Equal(t, 5000, getUserQuota(t, userID))
	assert.Equal(t, 8000, getTokenRemainQuota(t, tokenID))
	assert.Zero(t, countLogs(t))
	assert.True(t, RefundTaskQuota(context.Background(), task, "retry"))
	assert.Equal(t, 5000+quota, getUserQuota(t, userID))
	assert.Equal(t, 8000+quota, getTokenRemainQuota(t, tokenID))
	assert.Zero(t, getTaskQuota(t, task.ID))
	assert.EqualValues(t, 1, countLogs(t))
}

func TestRecalculateTaskAfterTokenDeletion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		actual int
	}{
		{"partial refund", 700}, {"additional charge", 1700},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			const userID, tokenID, quota = 71, 72, 1200
			seedUser(t, userID, 5000)
			seedToken(t, tokenID, userID, "task-deleted-settlement", 8000)
			task := makeTask(userID, 0, quota, tokenID, BillingSourceWallet, 0)
			task.Status = model.TaskStatusSuccess
			require.NoError(t, model.DB.Create(task).Error)
			require.NoError(t, model.DeleteTokenById(tokenID, userID))
			RecalculateTaskQuota(context.Background(), task, tc.actual, common.NewMessage("actual cost"))
			assert.Equal(t, 5000+quota-tc.actual, getUserQuota(t, userID))
			assert.Equal(t, tc.actual, getTaskQuota(t, task.ID))
			assert.EqualValues(t, 1, countLogs(t))
		})
	}
}

func TestPollingRecoversInterruptedFailureSettlement(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cost      int
		failTable string
	}{
		{"full refund", 0, "tokens"},
		{"chargeable failure", 350, "tokens"},
		{"promotion unavailable", 0, "promotion_reservations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			ctx := context.Background()
			oldFactory, oldLimit := GetTaskAdaptorFunc, constant.TaskQueryLimit
			constant.TaskQueryLimit = 100
			t.Cleanup(func() { GetTaskAdaptorFunc = oldFactory; constant.TaskQueryLimit = oldLimit })
			seedUser(t, 1, 5000)
			seedToken(t, 41, 1, "task-transient", 8000)
			seedTaskPollingChannel(t, 42, true)
			seedChargedAccounting(t, 1, 42, 41, 1200, 1)
			task := makeTask(1, 42, 1200, 41, BillingSourceWallet, 0)
			task.SubmitTime = time.Now().Unix()
			task.Platform = "kling"
			task.PrivateData.UpstreamTaskID = "job1"
			task.Action = constant.TaskActionImageToVideo
			task.PrivateData.PromotionRequestId = "failure-recovery"
			granted, err := model.ReservePromotionUse(1, task.PrivateData.PromotionRequestId, "v1:absolute:100:200")
			require.NoError(t, err)
			require.True(t, granted)
			require.NoError(t, model.DB.Create(task).Error)
			GetTaskAdaptorFunc = func(constant.TaskPlatform) TaskPollingAdaptor {
				return &failedUsageAdaptor{scriptedPollingAdaptor: scriptedPollingAdaptor{parse: &relaycommon.TaskInfo{Status: model.TaskStatusFailure, Reason: "failed"}}, cost: tc.cost}
			}
			const callback = "test:failed-task-recovery"
			fail := true
			require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
				if fail && tx.Statement.Table == tc.failTable {
					tx.AddError(errors.New("temporary database failure"))
				}
			}))
			t.Cleanup(func() { require.NoError(t, model.DB.Callback().Query().Remove(callback)) })
			require.Equal(t, 1, RunTaskPollingOnce(ctx, nil).UnfinishedTasks)
			fail = false
			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.EqualValues(t, model.TaskStatusFailure, stored.Status)
			require.Equal(t, 1200, stored.Quota)
			require.Equal(t, 5000, getUserQuota(t, 1))
			require.True(t, model.HasUnfinishedSyncTasks(), "the scheduler must wake up even when only a refund is pending")
			GetTaskAdaptorFunc = func(constant.TaskPlatform) TaskPollingAdaptor {
				t.Fatal("a failed task must never poll the upstream again")
				return nil
			}
			RunTaskPollingOnce(ctx, nil)
			RunTaskPollingOnce(ctx, nil)
			assert.False(t, model.HasUnfinishedSyncTasks())
			assert.Equal(t, 6200-tc.cost, getUserQuota(t, 1))
			assert.Equal(t, 9200-tc.cost, getTokenRemainQuota(t, 41))
			assert.Equal(t, tc.cost, getTaskQuota(t, task.ID))
			assert.Equal(t, tc.cost, getUserUsedQuota(t, 1))
			assert.EqualValues(t, tc.cost, getChannelUsedQuota(t, 42))
			assert.Equal(t, tc.cost, getTokenUsedQuota(t, 41))
			assert.Equal(t, 1, getUserRequestCount(t, 1))
			assert.EqualValues(t, 1, countLogs(t))
			var usage model.PromotionUsage
			require.NoError(t, model.DB.Where("user_id = ?", 1).Take(&usage).Error)
			assert.Zero(t, usage.ReservedCount)
			assert.Zero(t, usage.UsedCount)
		})
	}
}

type failedUsageAdaptor struct {
	scriptedPollingAdaptor
	cost int
}

func (a *failedUsageAdaptor) AdjustBillingOnComplete(*model.Task, *relaycommon.TaskInfo) int {
	return a.cost
}
