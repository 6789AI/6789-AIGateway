package service

import (
	"regexp"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
)

// BuildTaskPluginView converts a persisted task into the deliberately narrow
// public shape permitted at JavaScript plugin boundaries.
func BuildTaskPluginView(task *model.Task) (dto.TaskView, error) {
	createdAt := task.CreatedAt
	if createdAt == 0 {
		createdAt = task.SubmitTime
	}
	view := dto.TaskView{
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		Status:     string(task.Status),
		Progress:   task.PublicProgress(),
		FailReason: task.PublicFailReason(),
		CreatedAt:  createdAt,
		UpdatedAt:  task.UpdatedAt,
		FinishedAt: task.FinishTime,
	}
	if task.IsHJMVideo() {
		view.Platform = ""
	}
	if task.IsUpstreamQuotaFailure() {
		view.FailReason = common.UpstreamQuotaErrorMessage
		return view, nil
	}
	if task.RequiresVideoReceiptRedaction() {
		view.Data = PublicVideoReceipt(task)
		return view, nil
	}
	if len(task.Data) > 0 {
		if err := common.Unmarshal(task.PublicData(), &view.Data); err != nil {
			return dto.TaskView{}, err
		}
		view.Data = replacePrivateTaskID(view.Data, task.PrivateData.UpstreamTaskID, task.TaskID)
	}
	return view, nil
}

var sd25VideoSize = regexp.MustCompile(`^[0-9]{1,4}x[0-9]{1,4}$`)

// PublicVideoReceipt builds the public data shared by both query formats.
// Provider receipts may include private URLs, reference media and account
// balances. Keep them intact in storage for settlement and diagnostics.
func PublicVideoReceipt(task *model.Task) map[string]any {
	host := task.ToOpenAIVideo()
	data := map[string]any{
		"id": host.ID, "object": host.Object, "model": host.Model,
		"status": host.Status, "progress": host.Progress, "created_at": host.CreatedAt,
	}
	if task.Status == model.TaskStatusFailure {
		data["error"] = map[string]string{"code": "video_generation_failed", "message": task.PublicFailReason()}
		return data
	}
	if host.CompletedAt != 0 {
		data["completed_at"] = host.CompletedAt
	}
	available := task.Status == model.TaskStatusSuccess && task.ResultRetrievable()
	data["video_available"] = available
	if available {
		data["url"] = taskcommon.BuildProxyURL(task.TaskID)
	}
	// The HJM presenters need only the reconciliation signal. Never pass the
	// original metadata object through, even when the task is still pending.
	if task.IsHJMVideo() {
		if task.Status == model.TaskStatusInProgress {
			var flags struct {
				Status   string `json:"status"`
				Metadata struct {
					ReconciliationRequired bool `json:"reconciliation_required"`
				} `json:"metadata"`
			}
			_ = common.Unmarshal(task.Data, &flags)
			if flags.Metadata.ReconciliationRequired || flags.Status == "unknown" ||
				flags.Status == "accepted_unconfirmed" || flags.Status == "pending_confirmation" {
				data["metadata"] = map[string]bool{"reconciliation_required": true}
			}
		}
		return data
	}
	var raw map[string]any
	if common.Unmarshal(task.Data, &raw) != nil {
		return data
	}
	for name, value := range raw {
		switch name {
		case "seconds", "duration", "expires_at", "poll_after_ms":
			var n int64
			switch v := value.(type) {
			case float64:
				n = int64(v)
				if float64(n) != v {
					continue
				}
			case string:
				parsed, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					continue
				}
				n = parsed
			default:
				continue
			}
			if n < 0 || ((name == "seconds" || name == "duration") && (n < 5 || n > 30)) {
				continue
			}
			data[name] = value
		case "size":
			if size, ok := value.(string); ok && sd25VideoSize.MatchString(size) {
				data[name] = size
			}
		case "resolution":
			switch value {
			case "480p", "720p", "1080p":
				data[name] = value
			}
		case "aspect_ratio", "ratio":
			switch value {
			case "16:9", "9:16", "1:1", "21:9", "4:3", "3:4", "adaptive":
				data[name] = value
			}
		case "video_url", "download_url", "file":
			if available {
				data[name] = data["url"]
			}
		}
	}
	return data
}

// replacePrivateTaskID rewrites exact private IDs only in known task-ID fields.
// Map keys and opaque strings, including URLs containing the ID, are preserved.
func replacePrivateTaskID(value any, privateTaskID, publicTaskID string) any {
	if privateTaskID == "" || privateTaskID == publicTaskID {
		return value
	}
	switch typed := value.(type) {
	case []any:
		replaced := make([]any, len(typed))
		for index, item := range typed {
			replaced[index] = replacePrivateTaskID(item, privateTaskID, publicTaskID)
		}
		return replaced
	case map[string]any:
		replaced := make(map[string]any, len(typed))
		for key, item := range typed {
			if (key == "id" || key == "task_id" || key == "taskId") && item == privateTaskID {
				replaced[key] = publicTaskID
				continue
			}
			replaced[key] = replacePrivateTaskID(item, privateTaskID, publicTaskID)
		}
		return replaced
	default:
		return value
	}
}
