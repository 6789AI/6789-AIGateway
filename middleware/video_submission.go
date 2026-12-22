package middleware

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const VideoSubmissionReceipt = "video_submission_receipt"

// VideoSubmissionAuth only admits a spent token for a completed receipt of
// its own. ReplayVideoSubmission terminates those requests before dispatch.
// All the usual user, IP, expiry and group checks in tokenAuth still apply.
func VideoSubmissionAuth(c *gin.Context) {
	clientKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if clientKey == "" {
		TokenAuth()(c)
		return
	}
	tokenAuth(func(key string) (*model.Token, error) {
		token, err := model.ValidateTaskQueryToken(key)
		if err != nil {
			return token, err
		}
		submission, err := model.FindVideoSubmission(token.UserId, token.Id, clientKey)
		if err != nil {
			return token, fmt.Errorf("%w: %w", model.ErrDatabase, err)
		}
		if submission.Completed() {
			c.Set(VideoSubmissionReceipt, submission)
		} else if token.Status != common.TokenStatusEnabled || (!token.UnlimitedQuota && token.RemainQuota <= 0) {
			return token, model.ErrTokenInvalid
		}
		return token, nil
	})(c)
}
