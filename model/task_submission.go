package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	taskSubmissionPending   = "pending"
	taskSubmissionCompleted = "completed"
	taskSubmissionFailed    = "failed"
	taskSubmissionLease     = 10 * time.Minute
	taskSubmissionAttempts  = 3
)

// TaskSubmission serializes client-idempotent asynchronous task creation.
// ScopeHash and RequestHash contain digests only; raw client keys and payloads
// are never persisted.
type TaskSubmission struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	ScopeHash          string `json:"scope_hash" gorm:"type:varchar(64);not null;uniqueIndex"`
	RequestHash        string `json:"request_hash" gorm:"type:varchar(64);not null"`
	TaskID             string `json:"task_id" gorm:"type:varchar(191);not null;uniqueIndex"`
	UserID             int    `json:"user_id" gorm:"not null;index"`
	TokenID            int    `json:"token_id" gorm:"not null;index"`
	ChannelID          int    `json:"channel_id" gorm:"not null"`
	ChannelKeyIndex    int    `json:"channel_key_index" gorm:"not null"`
	ChannelFingerprint string `json:"-" gorm:"type:varchar(64)"`
	Status             string `json:"status" gorm:"type:varchar(20);not null;index"`
	LeaseToken         string `json:"lease_token" gorm:"type:varchar(64);not null"`
	LeaseExpiresAt     int64  `json:"lease_expires_at" gorm:"not null;index"`
	CreatedAt          int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt          int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

type TaskSubmissionState string

const (
	TaskSubmissionOwner     TaskSubmissionState = "owner"
	TaskSubmissionInFlight  TaskSubmissionState = "in_flight"
	TaskSubmissionReplay    TaskSubmissionState = "replay"
	TaskSubmissionConflict  TaskSubmissionState = "conflict"
	TaskSubmissionUncertain TaskSubmissionState = "uncertain"
)

type TaskSubmissionReservation struct {
	State              TaskSubmissionState
	TaskID             string
	ChannelID          int
	ChannelKeyIndex    int
	ChannelFingerprint string
	LeaseToken         string
}

func TaskSubmissionScopeHash(userID, tokenID int, path, key string) string {
	scope := fmt.Sprintf("%d\x00%d\x00%s\x00%s", userID, tokenID, path, key)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
}

// Preserve H3's original namespace so that a change of video provider never
// grants a second submission for the same client operation.
func VideoSubmissionScopeHash(userID, tokenID int, key string) string {
	return TaskSubmissionScopeHash(userID, tokenID, "fluxport-video", key)
}

// FindVideoSubmission is read-only. In particular, a receipt lookup must
// never create a reservation or take over an expired lease.
func FindVideoSubmission(userID, tokenID int, key string) (*TaskSubmission, error) {
	if key == "" {
		return nil, nil
	}
	return findTaskSubmission(userID, tokenID, VideoSubmissionScopeHash(userID, tokenID, key))
}

// FindImageSubmission retrieves an existing receipt without reserving a job.
func FindImageSubmission(userID, tokenID int, key string) (*TaskSubmission, error) {
	if key == "" {
		return nil, nil
	}
	return findTaskSubmission(userID, tokenID, TaskSubmissionScopeHash(userID, tokenID, "/v1/images/generations", key))
}

func findTaskSubmission(userID, tokenID int, scope string) (*TaskSubmission, error) {
	if userID <= 0 || tokenID <= 0 {
		return nil, nil
	}
	var row TaskSubmission
	result := DB.Where("scope_hash = ? AND user_id = ? AND token_id = ?",
		scope, userID, tokenID).Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &row, nil
}

func (s *TaskSubmission) Completed() bool {
	return s != nil && s.Status == taskSubmissionCompleted
}

// CompletedTaskSubmission returns the original account binding for an owned
// task. A preview cannot be upgraded against a different provider account.
func CompletedTaskSubmission(userID int, taskID string) (*TaskSubmission, error) {
	var row TaskSubmission
	err := DB.Where("user_id = ? AND task_id = ? AND status = ?", userID, taskID, taskSubmissionCompleted).Take(&row).Error
	return &row, err
}

// ClaimPromptHubsDraft is independent of the client idempotency key. There is
// one upgrade per preview, across API tokens, output tiers and retries. The
// channel binding and lease survive a lost receipt for the whole draft life.
func ClaimPromptHubsDraft(origin *TaskSubmission, childID, lease string, expiresAt int64) (*TaskSubmission, error) {
	if !origin.Completed() || childID == "" || lease == "" {
		return nil, errors.New("invalid draft upgrade submission")
	}
	claim := TaskSubmission{
		ScopeHash:       TaskSubmissionScopeHash(origin.UserID, 0, "prompthubs-draft", origin.TaskID),
		RequestHash:     origin.ScopeHash,
		TaskID:          "draft-" + childID,
		UserID:          origin.UserID,
		TokenID:         origin.TokenID,
		ChannelID:       origin.ChannelID,
		ChannelKeyIndex: origin.ChannelKeyIndex,
		Status:          taskSubmissionPending,
		LeaseToken:      lease,
		LeaseExpiresAt:  expiresAt,
	}
	var owner TaskSubmission
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim).Error; err != nil {
			return err
		}
		// MySQL clientFoundRows can report a duplicate no-op as an insert.
		return lockForUpdate(tx).Where("scope_hash = ?", claim.ScopeHash).Take(&owner).Error
	})
	if err != nil || owner.TaskID != claim.TaskID || owner.LeaseToken != lease {
		return nil, err
	}
	return &claim, nil
}

func HasTaskSubmission(scopeHash string) (bool, error) {
	var count int64
	err := DB.Model(&TaskSubmission{}).Where("scope_hash = ?", scopeHash).Count(&count).Error
	return count != 0, err
}

// ReserveTaskSubmission creates or claims one durable task submission. Failed
// and expired reservations retain the same public task ID and channel binding.
func ReserveTaskSubmission(scopeHash, requestHash, taskID string, userID, tokenID int) (TaskSubmissionReservation, error) {
	return reserveTaskSubmission(scopeHash, requestHash, taskID, userID, tokenID, false)
}

// ReserveVideoTaskSubmission retains the public API for video callers.
func ReserveVideoTaskSubmission(scopeHash, requestHash, taskID string, userID, tokenID int) (TaskSubmissionReservation, error) {
	return ReserveSingleDispatchSubmission(scopeHash, requestHash, taskID, userID, tokenID)
}

// ReserveSingleDispatchSubmission never authorizes a second POST once a
// channel was bound. A lost receipt can still represent a billable job.
func ReserveSingleDispatchSubmission(scopeHash, requestHash, taskID string, userID, tokenID int) (TaskSubmissionReservation, error) {
	return reserveTaskSubmission(scopeHash, requestHash, taskID, userID, tokenID, true)
}

func reserveTaskSubmission(scopeHash, requestHash, taskID string, userID, tokenID int, singleDispatch bool) (TaskSubmissionReservation, error) {
	scopeHash = strings.TrimSpace(scopeHash)
	requestHash = strings.TrimSpace(requestHash)
	taskID = strings.TrimSpace(taskID)
	if len(scopeHash) != 64 || len(requestHash) != 64 || taskID == "" || len(taskID) > 191 || userID <= 0 || tokenID <= 0 {
		return TaskSubmissionReservation{}, errors.New("invalid task submission identity")
	}
	leaseToken, err := common.GenerateRandomCharsKey(32)
	if err != nil {
		return TaskSubmissionReservation{}, fmt.Errorf("generate task submission lease: %w", err)
	}

	for attempt := 0; attempt < taskSubmissionAttempts; attempt++ {
		var reservation TaskSubmissionReservation
		now := time.Now().Unix()
		err := DB.Transaction(func(tx *gorm.DB) error {
			candidate := TaskSubmission{
				ScopeHash:      scopeHash,
				RequestHash:    requestHash,
				TaskID:         taskID,
				UserID:         userID,
				TokenID:        tokenID,
				Status:         taskSubmissionPending,
				LeaseToken:     leaseToken,
				LeaseExpiresAt: now + int64(taskSubmissionLease/time.Second),
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate)
			if result.Error != nil {
				return result.Error
			}
			// MySQL clientFoundRows can report one affected row for a no-op
			// duplicate. Every protocol sharing this scope must verify the
			// stored request and lease, including retryable image protocols.
			var existing TaskSubmission
			if err := lockForUpdate(tx).Where("scope_hash = ?", scopeHash).Take(&existing).Error; err != nil {
				return err
			}
			reservation = TaskSubmissionReservation{
				TaskID:             existing.TaskID,
				ChannelID:          existing.ChannelID,
				ChannelKeyIndex:    existing.ChannelKeyIndex,
				ChannelFingerprint: existing.ChannelFingerprint,
			}
			if !singleDispatch {
				reservation.LeaseToken = existing.LeaseToken
			}
			if existing.UserID != userID || existing.TokenID != tokenID || existing.RequestHash != requestHash {
				reservation.State = TaskSubmissionConflict
				return nil
			}
			switch existing.Status {
			case taskSubmissionCompleted:
				reservation.State = TaskSubmissionReplay
				return nil
			case taskSubmissionPending:
				if existing.ChannelID == 0 && existing.TaskID == taskID && existing.LeaseToken == leaseToken {
					reservation.State = TaskSubmissionOwner
					reservation.LeaseToken = leaseToken
					return nil
				}
				if existing.LeaseExpiresAt > now {
					reservation.State = TaskSubmissionInFlight
					return nil
				}
			case taskSubmissionFailed:
			default:
				return fmt.Errorf("invalid task submission status: %s", existing.Status)
			}

			if singleDispatch && existing.ChannelID != 0 {
				// Keep the original lease intact so a late first receipt can
				// still commit its task after the lease deadline.
				reservation.State = TaskSubmissionUncertain
				return nil
			}

			if existing.Status == taskSubmissionFailed {
				result = tx.Model(&TaskSubmission{}).
					Where("id = ? AND status = ?", existing.ID, taskSubmissionFailed).
					Updates(map[string]any{
						"status":           taskSubmissionPending,
						"lease_token":      leaseToken,
						"lease_expires_at": now + int64(taskSubmissionLease/time.Second),
					})
			} else {
				result = tx.Model(&TaskSubmission{}).
					Where("id = ? AND status = ? AND lease_expires_at <= ?", existing.ID, taskSubmissionPending, now).
					Updates(map[string]any{
						"lease_token":      leaseToken,
						"lease_expires_at": now + int64(taskSubmissionLease/time.Second),
					})
			}
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 1 {
				reservation.State = TaskSubmissionOwner
				reservation.LeaseToken = leaseToken
			} else {
				reservation.State = TaskSubmissionInFlight
			}
			return nil
		})
		if err == nil {
			return reservation, nil
		}
		if !isSQLiteBusyError(err) || attempt == taskSubmissionAttempts-1 {
			return TaskSubmissionReservation{}, err
		}
		time.Sleep(time.Duration(attempt+1) * 25 * time.Millisecond)
	}
	return TaskSubmissionReservation{}, errors.New("task submission reservation attempts exhausted")
}

// BindTaskSubmissionChannel pins retries to the provider credential scope that
// received the original request.
func BindTaskSubmissionChannel(scopeHash, taskID, leaseToken string, channelID, channelKeyIndex int, fingerprint string) (TaskSubmissionReservation, error) {
	if channelID <= 0 || channelKeyIndex < 0 {
		return TaskSubmissionReservation{}, errors.New("invalid task submission channel")
	}
	var reservation TaskSubmissionReservation
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing TaskSubmission
		if err := lockForUpdate(tx).
			Where("scope_hash = ? AND task_id = ? AND lease_token = ?", scopeHash, taskID, leaseToken).
			Take(&existing).Error; err != nil {
			return err
		}
		if existing.Status != taskSubmissionPending {
			return errors.New("task submission is not pending")
		}
		if existing.ChannelID == 0 {
			result := tx.Model(&TaskSubmission{}).
				Where(
					"id = ? AND channel_id = 0 AND lease_token = ? AND status = ?",
					existing.ID,
					leaseToken,
					taskSubmissionPending,
				).
				Updates(map[string]any{"channel_id": channelID, "channel_key_index": channelKeyIndex, "channel_fingerprint": fingerprint})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("task submission lease was lost")
			}
			existing.ChannelID = channelID
			existing.ChannelKeyIndex = channelKeyIndex
			existing.ChannelFingerprint = fingerprint
		}
		reservation = TaskSubmissionReservation{
			State:              TaskSubmissionOwner,
			TaskID:             existing.TaskID,
			ChannelID:          existing.ChannelID,
			ChannelKeyIndex:    existing.ChannelKeyIndex,
			ChannelFingerprint: existing.ChannelFingerprint,
			LeaseToken:         existing.LeaseToken,
		}
		return nil
	})
	return reservation, err
}

// DiscardUnsentTaskSubmission frees a fresh editing window when local
// validation failed. A request that may have reached the provider must
// instead retain its original body hash and channel binding.
func DiscardUnsentTaskSubmission(scopeHash, taskID, leaseToken string) error {
	return DB.Where("scope_hash = ? AND task_id = ? AND lease_token = ? AND status = ?",
		scopeHash, taskID, leaseToken, taskSubmissionPending).Delete(&TaskSubmission{}).Error
}

func FailTaskSubmission(scopeHash, taskID, leaseToken string) error {
	if scopeHash == "" || taskID == "" || leaseToken == "" {
		return nil
	}
	return DB.Model(&TaskSubmission{}).
		Where("scope_hash = ? AND task_id = ? AND lease_token = ? AND status = ?", scopeHash, taskID, leaseToken, taskSubmissionPending).
		Updates(map[string]any{"status": taskSubmissionFailed, "lease_expires_at": time.Now().Unix()}).Error
}

// InsertTaskWithSubmission commits the public task and idempotency replay state
// atomically, so a retry can never observe "completed" without its task row.
func InsertTaskWithSubmission(task *Task, scopeHash, leaseToken string) error {
	if task == nil {
		return errors.New("task is required")
	}
	if scopeHash == "" {
		return task.Insert()
	}
	if leaseToken == "" {
		return errors.New("task submission lease is required")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(task).Error; err != nil {
			return err
		}
		result := tx.Model(&TaskSubmission{}).
			Where("scope_hash = ? AND task_id = ? AND lease_token = ? AND status = ?", scopeHash, task.TaskID, leaseToken, taskSubmissionPending).
			Updates(map[string]any{"status": taskSubmissionCompleted, "lease_expires_at": int64(0)})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("task submission reservation is missing")
		}
		return nil
	})
}
