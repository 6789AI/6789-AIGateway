package model

import (
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTaskSubmissionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Task{}, &TaskSubmission{}))
	previousDB := DB
	previousType := common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		DB = previousDB
		common.SetMainDatabaseType(previousType)
	})
	return db
}

func TestTaskSubmissionReservationPreventsDuplicateCreationAndReusesTask(t *testing.T) {
	setupTaskSubmissionTestDB(t)
	scopeHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	requestHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	first, err := ReserveTaskSubmission(scopeHash, requestHash, "task_public", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionOwner, first.State)

	bound, err := BindTaskSubmissionChannel(scopeHash, first.TaskID, first.LeaseToken, 89, 2, "original-account")
	require.NoError(t, err)
	assert.Equal(t, 89, bound.ChannelID)
	assert.Equal(t, 2, bound.ChannelKeyIndex)

	duplicate, err := ReserveTaskSubmission(scopeHash, requestHash, "task_other", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionInFlight, duplicate.State)
	assert.Equal(t, "task_public", duplicate.TaskID)

	require.NoError(t, FailTaskSubmission(scopeHash, first.TaskID, first.LeaseToken))
	retry, err := ReserveTaskSubmission(scopeHash, requestHash, "task_other", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionOwner, retry.State)
	assert.Equal(t, "task_public", retry.TaskID)
	assert.Equal(t, 89, retry.ChannelID)
	assert.Equal(t, 2, retry.ChannelKeyIndex)
	assert.Equal(t, "original-account", retry.ChannelFingerprint)

	task := &Task{TaskID: retry.TaskID, UserId: 10, Status: TaskStatusSubmitted}
	require.NoError(t, InsertTaskWithSubmission(task, scopeHash, retry.LeaseToken))
	replay, err := ReserveTaskSubmission(scopeHash, requestHash, "task_third", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionReplay, replay.State)
	assert.Equal(t, "task_public", replay.TaskID)
	_, exists, err := GetByTaskId(10, replay.TaskID)
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestTaskSubmissionRejectsBodyConflict(t *testing.T) {
	setupTaskSubmissionTestDB(t)
	scopeHash := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	requestHash := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

	_, err := ReserveTaskSubmission(scopeHash, requestHash, "task_public", 10, 20)
	require.NoError(t, err)
	conflict, err := ReserveTaskSubmission(
		scopeHash,
		"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		"task_other",
		10,
		20,
	)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionConflict, conflict.State)
}

func TestTaskSubmissionExpiredLeaseRejectsStaleOwner(t *testing.T) {
	db := setupTaskSubmissionTestDB(t)
	scopeHash := "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	requestHash := "1111111111111111111111111111111111111111111111111111111111111111"

	first, err := ReserveTaskSubmission(scopeHash, requestHash, "task_public", 10, 20)
	require.NoError(t, err)
	require.NoError(t, db.Model(&TaskSubmission{}).
		Where("scope_hash = ?", scopeHash).
		Update("lease_expires_at", time.Now().Add(-time.Minute).Unix()).Error)

	reclaimed, err := ReserveTaskSubmission(scopeHash, requestHash, "task_other", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionOwner, reclaimed.State)
	assert.Equal(t, first.TaskID, reclaimed.TaskID)
	assert.NotEqual(t, first.LeaseToken, reclaimed.LeaseToken)
	_, err = BindTaskSubmissionChannel(scopeHash, first.TaskID, first.LeaseToken, 89, 0, "")
	require.Error(t, err)

	err = InsertTaskWithSubmission(
		&Task{TaskID: first.TaskID, UserId: 10, Status: TaskStatusSubmitted},
		scopeHash,
		first.LeaseToken,
	)
	require.Error(t, err)
	var taskCount int64
	require.NoError(t, db.Model(&Task{}).Where("task_id = ?", first.TaskID).Count(&taskCount).Error)
	assert.Zero(t, taskCount, "a stale owner must not leave a task row behind")

	require.NoError(t, InsertTaskWithSubmission(
		&Task{TaskID: reclaimed.TaskID, UserId: 10, Status: TaskStatusSubmitted},
		scopeHash,
		reclaimed.LeaseToken,
	))
}

func simulateClientFoundRows(t *testing.T, db *gorm.DB) {
	t.Helper()
	// Simulate MySQL clientFoundRows on the SQLite fixture. The same public
	// ID on a duplicate insert must not confer ownership of the original lease.
	require.NoError(t, db.Callback().Create().After("gorm:create").Register("test:client_found_rows", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*TaskSubmission); ok && tx.RowsAffected == 0 {
			tx.RowsAffected = 1
		}
	}))
}

func TestImageSubmissionDuplicateNoOpDoesNotCrossProtocols(t *testing.T) {
	db := setupTaskSubmissionTestDB(t)
	simulateClientFoundRows(t, db)
	scope := TaskSubmissionScopeHash(10, 20, "/v1/images/generations", "same-key")
	first, err := ReserveSingleDispatchSubmission(scope, strings.Repeat("a", 64), "original", 10, 20)
	require.NoError(t, err)
	require.Equal(t, TaskSubmissionOwner, first.State)
	_, err = BindTaskSubmissionChannel(scope, first.TaskID, first.LeaseToken, 89, 0, "original-account")
	require.NoError(t, err)

	retry, err := ReserveTaskSubmission(scope, strings.Repeat("b", 64), "different", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionConflict, retry.State)
	require.NoError(t, InsertTaskWithSubmission(&Task{TaskID: first.TaskID, UserId: 10, Status: TaskStatusSubmitted}, scope, first.LeaseToken))
	retry, err = ReserveTaskSubmission(scope, strings.Repeat("b", 64), "again", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionConflict, retry.State)
}

func TestVideoSubmissionExpiredBoundLeaseAcceptsOnlyOriginalReceipt(t *testing.T) {
	db := setupTaskSubmissionTestDB(t)
	simulateClientFoundRows(t, db)
	scope := TaskSubmissionScopeHash(10, 20, "video", "late")
	body := strings.Repeat("a", 64)
	first, err := ReserveVideoTaskSubmission(scope, body, "original", 10, 20)
	require.NoError(t, err)
	require.Equal(t, TaskSubmissionOwner, first.State)
	require.NotEmpty(t, first.LeaseToken)
	_, err = BindTaskSubmissionChannel(scope, first.TaskID, first.LeaseToken, 89, 0, "")
	require.NoError(t, err)

	duplicate, err := ReserveVideoTaskSubmission(scope, body, first.TaskID, 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionInFlight, duplicate.State)
	assert.Empty(t, duplicate.LeaseToken)
	require.NoError(t, db.Model(&TaskSubmission{}).Where("scope_hash = ?", scope).Update("lease_expires_at", 0).Error)
	expired, err := ReserveVideoTaskSubmission(scope, body, "next", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionUncertain, expired.State)
	assert.Equal(t, first.TaskID, expired.TaskID)
	assert.Empty(t, expired.LeaseToken)

	task := &Task{TaskID: first.TaskID, UserId: 10, Status: TaskStatusSubmitted}
	require.NoError(t, InsertTaskWithSubmission(task, scope, first.LeaseToken))
	replay, err := ReserveVideoTaskSubmission(scope, body, "retry", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionReplay, replay.State)
	assert.Equal(t, first.TaskID, replay.TaskID)
}

func TestVideoSubmissionBoundFailureRemainsUncertain(t *testing.T) {
	setupTaskSubmissionTestDB(t)
	scope := TaskSubmissionScopeHash(10, 20, "video", "lost-receipt")
	body := strings.Repeat("b", 64)
	first, err := ReserveVideoTaskSubmission(scope, body, "original", 10, 20)
	require.NoError(t, err)
	_, err = BindTaskSubmissionChannel(scope, first.TaskID, first.LeaseToken, 89, 2, "")
	require.NoError(t, err)
	require.NoError(t, FailTaskSubmission(scope, first.TaskID, first.LeaseToken))
	for _, id := range []string{"retry", "retry-again"} {
		retry, err := ReserveVideoTaskSubmission(scope, body, id, 10, 20)
		require.NoError(t, err)
		assert.Equal(t, TaskSubmissionUncertain, retry.State)
		assert.Equal(t, first.TaskID, retry.TaskID)
		assert.Equal(t, 89, retry.ChannelID)
		assert.Empty(t, retry.LeaseToken)
	}
	conflict, err := ReserveVideoTaskSubmission(scope, strings.Repeat("c", 64), "different", 10, 20)
	require.NoError(t, err)
	assert.Equal(t, TaskSubmissionConflict, conflict.State)
}

func TestVideoSubmissionCanReclaimUnboundLease(t *testing.T) {
	db := setupTaskSubmissionTestDB(t)
	for _, state := range []string{"failed", "expired"} {
		t.Run(state, func(t *testing.T) {
			scope := TaskSubmissionScopeHash(10, 20, "video", state)
			body := strings.Repeat("a", 64)
			first, err := ReserveVideoTaskSubmission(scope, body, "original-"+state, 10, 20)
			require.NoError(t, err)
			if state == "failed" {
				require.NoError(t, FailTaskSubmission(scope, first.TaskID, first.LeaseToken))
			} else {
				require.NoError(t, db.Model(&TaskSubmission{}).Where("scope_hash = ?", scope).Update("lease_expires_at", 0).Error)
			}
			retry, err := ReserveVideoTaskSubmission(scope, body, "next", 10, 20)
			require.NoError(t, err)
			require.Equal(t, TaskSubmissionOwner, retry.State)
			assert.Equal(t, first.TaskID, retry.TaskID)
			assert.NotEqual(t, first.LeaseToken, retry.LeaseToken)
			_, err = BindTaskSubmissionChannel(scope, first.TaskID, first.LeaseToken, 1, 0, "")
			require.Error(t, err)
			_, err = BindTaskSubmissionChannel(scope, retry.TaskID, retry.LeaseToken, 2, 0, "")
			require.NoError(t, err)
		})
	}
}
