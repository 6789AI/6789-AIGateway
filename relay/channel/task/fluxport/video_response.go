package fluxport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type videoReceipt struct {
	ID     json.RawMessage `json:"id"`
	TaskID json.RawMessage `json:"task_id"`
}

func (r videoReceipt) id() (string, error) {
	var id string
	for _, value := range []json.RawMessage{r.ID, r.TaskID} {
		if len(value) == 0 {
			continue
		}
		next := common.JsonRawMessageToString(value)
		kind := common.GetJsonType(value)
		if (kind != "string" && kind != "number") || !validTaskID.MatchString(next) || (id != "" && next != id) {
			return "", errors.New("invalid or conflicting FluxPort video task IDs")
		}
		id = next
	}
	return id, nil
}

func (a *VideoAdaptor) DoResponse(c *gin.Context, resp *http.Response, _ *relaycommon.RelayInfo) (string, []byte, *taskdto.TaskError) {
	defer resp.Body.Close()
	if delay := resp.Header.Get("Retry-After"); delay != "" {
		c.Header("Retry-After", delay)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		message := "FluxPort video submission could not be confirmed. Contact support with your request ID before resubmitting."
		switch status {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			message = "FluxPort rejected the video request. Check the prompt, media URLs and 15-second reference audio limit."
		case http.StatusUnauthorized, http.StatusForbidden:
			message = "FluxPort video authorization failed. Ask the administrator to check the channel key and its model group."
		case http.StatusTooManyRequests:
			message = "FluxPort video rate limit exceeded. Follow Retry-After before trying again."
		}
		return "", nil, service.TaskErrorWrapper(errors.New(message), "fluxport_video_error", status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusBadGateway)
	}
	// An ID is enough to recover an accepted job. Do not require a complete
	// status payload or write a response until the controller persists it.
	var receipt videoReceipt
	if err := common.Unmarshal(body, &receipt); err != nil {
		return "", nil, service.TaskErrorWrapper(errors.New("invalid FluxPort video receipt"), "invalid_response", http.StatusBadGateway)
	}
	id, err := receipt.id()
	if err != nil || len(receipt.ID) == 0 {
		return "", nil, service.TaskErrorWrapper(errors.New("invalid FluxPort video receipt ID. Contact support with your request ID before resubmitting"), "invalid_response", http.StatusBadGateway)
	}
	return id, body, nil
}

type videoResult struct {
	videoReceipt
	Status            string          `json:"status"`
	Available         json.RawMessage `json:"video_available"`
	AssetState        string          `json:"asset_state"`
	UnavailableReason string          `json:"video_unavailable_reason"`
	Expired           bool            `json:"video_expired"`
	ExpiresAt         json.RawMessage `json:"video_expires_at"`
}

func (r videoResult) expiry() int64 {
	value := common.JsonRawMessageToString(r.ExpiresAt)
	if ts, err := strconv.ParseInt(value, 10, 64); err == nil {
		if ts >= 1_000_000_000_000 {
			return ts / 1000
		}
		return ts
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.Unix()
	}
	return 0
}

func (r videoResult) assetStatus() (available, expired bool) {
	expiry := r.expiry()
	if r.Expired || strings.EqualFold(r.AssetState, "expired") || strings.EqualFold(r.UnavailableReason, "expired") ||
		(expiry > 0 && expiry <= time.Now().Unix()) {
		return false, true
	}
	// An omitted flag is supported. When present, only a JSON boolean true
	// authorizes download, including while saving data is incomplete.
	if !strings.EqualFold(r.Status, "completed") || (len(r.Available) > 0 && string(r.Available) != "true") {
		return false, false
	}
	switch strings.ToLower(r.AssetState) {
	case "saving", "pending", "processing", "unavailable":
		return false, false
	}
	return len(r.Available) > 0 || r.UnavailableReason == "", false
}

// VideoAssetStatus applies the same readiness and expiry checks at download
// time, including an expiry that has passed since the final successful poll.
func VideoAssetStatus(data []byte) (available, expired bool, err error) {
	var result videoResult
	if err := common.Unmarshal(data, &result); err != nil {
		return false, false, err
	}
	available, expired = result.assetStatus()
	return available, expired, nil
}

func (a *VideoAdaptor) ParseTaskResult(body []byte) (*relaycommon.TaskInfo, error) {
	var result videoResult
	if err := common.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	id, err := result.id()
	if err != nil {
		return nil, err
	}
	info := &relaycommon.TaskInfo{TaskID: id}
	switch strings.ToLower(result.Status) {
	case "queued":
		info.Status = model.TaskStatusQueued
	case "in_progress", "paused", "pending_confirmation":
		info.Status = model.TaskStatusInProgress
	case "completed":
		// Saving is transient. Expiration after successful generation does
		// not mean the task failed and must not trigger a refund.
		available, expired := result.assetStatus()
		if available || expired {
			info.Status = model.TaskStatusSuccess
		} else {
			info.Status = model.TaskStatusInProgress
		}
	case "failed":
		info.Status = model.TaskStatusFailure
		info.Reason = videoFailureMessage
	case "canceled", "cancelled":
		info.Status = model.TaskStatusFailure
		info.Reason = "FluxPort video generation canceled"
	default:
		return nil, errors.New("unknown FluxPort video task status")
	}
	return info, nil
}

const videoFailureMessage = "FluxPort video generation failed. Check the prompt and reference media, or contact support with your task ID."

func videoPollSeconds(task *model.Task) int64 {
	if task.Status == model.TaskStatusFailure || task.Status == model.TaskStatusSuccess {
		return 0
	}
	return max(5, task.NextPollAt-time.Now().Unix())
}

// VideoRetryAfter returns an HTTP delay for nonterminal tasks only.
func VideoRetryAfter(task *model.Task) string {
	if seconds := videoPollSeconds(task); seconds > 0 {
		return strconv.FormatInt(seconds, 10)
	}
	return ""
}

// VideoResponse rebuilds the public result from a small allowlist. Raw job
// IDs, signed links, upstream error text and billing details stay private.
func VideoResponse(task *model.Task) ([]byte, error) {
	var result videoResult
	if len(task.Data) != 0 {
		if err := common.Unmarshal(task.Data, &result); err != nil {
			if task.Status != model.TaskStatusNotStart && task.Status != model.TaskStatusSubmitted {
				return nil, err
			}
			// The provider has accepted the task. A malformed optional field in
			// its receipt must not prevent returning the public ID for polling.
			result = videoResult{}
		}
	}
	out := struct {
		*dto.OpenAIVideo
		Available         bool            `json:"video_available"`
		Expired           bool            `json:"video_expired"`
		ExpiresAt         json.RawMessage `json:"video_expires_at,omitempty"`
		AssetState        string          `json:"asset_state,omitempty"`
		UnavailableReason string          `json:"video_unavailable_reason,omitempty"`
		PollAfterMS       int64           `json:"poll_after_ms,omitempty"`
	}{
		OpenAIVideo: dto.NewOpenAIVideo(),
		PollAfterMS: videoPollSeconds(task) * 1000,
	}
	out.ID, out.TaskID = task.TaskID, task.TaskID
	out.Model = task.Properties.OriginModelName
	out.CreatedAt = task.CreatedAt
	out.SetProgressStr(task.Progress)
	status := strings.ToLower(result.Status)
	switch task.Status {
	case model.TaskStatusSuccess:
		out.Available, out.Expired = result.assetStatus()
		out.Status, out.CompletedAt = dto.VideoStatusCompleted, task.FinishTime
		if !out.Available && !out.Expired {
			out.Status = dto.VideoStatusInProgress
			out.CompletedAt = 0
		}
	case model.TaskStatusFailure:
		out.Status = dto.VideoStatusFailed
		out.Error = &dto.OpenAIVideoError{Code: "video_generation_failed", Message: videoFailureMessage}
		if status == "canceled" || status == "cancelled" {
			out.Status = "canceled"
			out.Error = &dto.OpenAIVideoError{Code: "video_generation_canceled", Message: "FluxPort video generation canceled"}
		}
	default:
		switch status {
		case "paused", "pending_confirmation":
			out.Status = status
		case "in_progress", "completed":
			out.Status = dto.VideoStatusInProgress
		default:
			if task.Status == model.TaskStatusInProgress {
				out.Status = dto.VideoStatusInProgress
			}
		}
	}
	if result.expiry() > 0 {
		out.ExpiresAt = result.ExpiresAt
	}
	switch state := strings.ToLower(result.AssetState); state {
	case "pending", "saving", "processing", "unavailable", "ready", "available", "saved", "expired":
		out.AssetState = state
	}
	if out.Expired {
		out.AssetState, out.UnavailableReason = "expired", "expired"
	} else if !out.Available && result.UnavailableReason != "" {
		out.UnavailableReason = "temporarily_unavailable"
	}
	return common.Marshal(out)
}

func (a *VideoAdaptor) ConvertToOpenAIVideo(task *model.Task) ([]byte, error) {
	return VideoResponse(task)
}
