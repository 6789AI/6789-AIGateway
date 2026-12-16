package fluxport

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// Asset endpoints require the same credentials used to submit the task.
type Asset struct {
	URL         string          `json:"url"`
	DownloadURL string          `json:"download_url"`
	Width       int             `json:"width,omitempty"`
	Height      int             `json:"height,omitempty"`
	ExpiresAt   json.RawMessage `json:"expires_at,omitempty"`
}

type action struct {
	ActionID       string `json:"action_id"`
	Operation      string `json:"operation"`
	Label          string `json:"label,omitempty"`
	RequiresPrompt *bool  `json:"requires_prompt,omitempty"`
	RequiresMask   *bool  `json:"requires_mask,omitempty"`
	RequiresZoom   *bool  `json:"requires_zoom,omitempty"`
}

type midjourney struct {
	Operation     string   `json:"operation"`
	Speed         string   `json:"speed,omitempty"`
	Actions       []action `json:"actions"`
	Text          string   `json:"text,omitempty"`
	Texts         []string `json:"texts,omitempty"`
	RequiresModal *bool    `json:"requires_modal,omitempty"`
}

type taskResponse struct {
	TaskID        string          `json:"task_id"`
	Status        string          `json:"status"`
	Assets        []Asset         `json:"assets"`
	Midjourney    *midjourney     `json:"midjourney"`
	RequiresModal *bool           `json:"requires_modal"`
	PollAfterMS   int             `json:"poll_after_ms"`
	ExpiresAt     json.RawMessage `json:"expires_at"`
	Error         json.RawMessage `json:"error"`
	Message       string          `json:"message"`
}

func (a *TaskAdaptor) ParseTaskResult(body []byte) (*relaycommon.TaskInfo, error) {
	var upstream taskResponse
	if err := common.Unmarshal(body, &upstream); err != nil {
		return nil, fmt.Errorf("decode FluxPort image task result: %w", err)
	}
	result := &relaycommon.TaskInfo{TaskID: upstream.TaskID}
	switch strings.ToLower(strings.TrimSpace(upstream.Status)) {
	case "queued":
		result.Status = model.TaskStatusQueued
	case "dispatching", "running", "paused", "pending", "uncertain":
		result.Status = model.TaskStatusInProgress
	case "success":
		// A single operation may return multiple images, just text (describe)
		// or a confirmation button. None changes the per-operation price.
		hasResult := upstream.RequiresModal != nil && *upstream.RequiresModal
		if mj := upstream.Midjourney; mj != nil {
			hasResult = hasResult || mj.Text != "" || len(mj.Texts) > 0 || len(mj.Actions) > 0 ||
				(mj.RequiresModal != nil && *mj.RequiresModal)
		}
		for _, asset := range upstream.Assets {
			if strings.TrimSpace(asset.URL) != "" || strings.TrimSpace(asset.DownloadURL) != "" {
				hasResult = true
				break
			}
		}
		if !hasResult {
			return nil, fmt.Errorf("FluxPort success response has no result")
		}
		result.Status = model.TaskStatusSuccess
	case "failed", "canceled", "cancelled", "client_disconnected":
		result.Status = model.TaskStatusFailure
		switch common.GetJsonType(upstream.Error) {
		case "string":
			result.Reason = common.JsonRawMessageToString(upstream.Error)
		case "object":
			var details struct {
				Message string `json:"message"`
			}
			if common.Unmarshal(upstream.Error, &details) == nil {
				result.Reason = details.Message
			}
		}
		if result.Reason == "" {
			result.Reason = upstream.Message
		}
		if result.Reason == "" {
			result.Reason = "FluxPort task " + upstream.Status
		}
		if upstream.TaskID != "" {
			result.Reason = strings.ReplaceAll(result.Reason, upstream.TaskID, "[task]")
		}
		result.Reason = common.MaskSensitiveInfo(result.Reason)
	default:
		return nil, fmt.Errorf("unknown FluxPort task status %q", upstream.Status)
	}
	return result, nil
}

func (a *TaskAdaptor) ConvertToOpenAIImageTask(task *model.Task) ([]byte, error) {
	var upstream taskResponse
	if len(task.Data) > 0 {
		if err := common.Unmarshal(task.Data, &upstream); err != nil {
			return nil, fmt.Errorf("decode stored FluxPort image task: %w", err)
		}
	}
	// Only expose public IDs and local asset routes. Other fields such as the
	// provider's status_url, parent ID and account charges stay internal.
	result := struct {
		*dto.ImageTaskResponse
		UpstreamStatus string          `json:"upstream_status,omitempty"`
		Assets         []Asset         `json:"assets"`
		Midjourney     *midjourney     `json:"midjourney,omitempty"`
		RequiresModal  *bool           `json:"requires_modal,omitempty"`
		PollAfterMS    int             `json:"poll_after_ms,omitempty"`
		ExpiresAt      json.RawMessage `json:"expires_at,omitempty"`
	}{
		ImageTaskResponse: dto.NewImageTaskResponse(task.TaskID),
		UpstreamStatus:    upstream.Status,
		Assets:            []Asset{},
		Midjourney:        upstream.Midjourney,
		RequiresModal:     upstream.RequiresModal,
		PollAfterMS:       upstream.PollAfterMS,
		ExpiresAt:         upstream.ExpiresAt,
	}
	result.Model = task.Properties.OriginModelName
	result.CreatedAt = task.CreatedAt
	if result.CreatedAt == 0 {
		result.CreatedAt = task.SubmitTime
	}
	if progress, err := strconv.Atoi(strings.TrimSuffix(task.Progress, "%")); err == nil {
		result.Progress = min(max(progress, 0), 100)
	}
	switch task.Status {
	case model.TaskStatusInProgress:
		result.Status = dto.ImageTaskStatusInProgress
	case model.TaskStatusSuccess:
		result.Status = dto.ImageTaskStatusCompleted
		result.Progress = 100
		result.CompletedAt = task.FinishTime
		for i, asset := range upstream.Assets {
			if strings.TrimSpace(asset.URL) == "" && strings.TrimSpace(asset.DownloadURL) == "" {
				continue
			}
			proxyURL := fmt.Sprintf("%s/%s/assets/%d", imagePath, url.PathEscape(task.TaskID), i)
			asset.URL = proxyURL
			asset.DownloadURL = proxyURL
			result.Assets = append(result.Assets, asset)
			result.Data = append(result.Data, dto.ImageData{Url: proxyURL})
		}
	case model.TaskStatusFailure:
		result.Status = dto.ImageTaskStatusFailed
		result.Progress = 100
		result.CompletedAt = task.FinishTime
		result.Error = &dto.ImageTaskError{Message: task.FailReason}
	}
	return common.Marshal(result)
}
