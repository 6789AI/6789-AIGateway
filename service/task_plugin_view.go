package service

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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
	if task.Platform == constant.TaskPlatformPromptHubsImage {
		view.Platform = ""
		view.Data = PublicImageReceipt(task)
		return view, nil
	}
	if task.ProtectsVideoProvider() {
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

// PublicImageReceipt is shared by the initial 202, keyed replays and GETs.
// Only authenticated gateway paths may appear in a client-facing receipt.
func PublicImageReceipt(task *model.Task) map[string]any {
	created := task.CreatedAt
	if created == 0 {
		created = task.SubmitTime
	}
	progress, _ := strconv.Atoi(strings.TrimSuffix(task.PublicProgress(), "%"))
	receipt := map[string]any{
		"id": task.TaskID, "task_id": task.TaskID, "object": "image.generation.task",
		"created_at": created, "model": task.Properties.OriginModelName,
		"status": "queued", "progress": progress,
	}
	switch task.Status {
	case model.TaskStatusInProgress:
		receipt["status"] = "in_progress"
	case model.TaskStatusFailure:
		receipt["status"] = "failed"
		receipt["error"] = map[string]string{"code": "image_generation_failed", "message": task.PublicFailReason()}
	case model.TaskStatusSuccess:
		receipt["status"] = "completed"
		receipt["progress"] = 100
		receipt["completed_at"] = task.FinishTime
		urls, grid := task.PublicPromptHubsImageAssets()
		data := make([]map[string]string, len(urls))
		for i, path := range urls {
			data[i] = map[string]string{"url": path}
		}
		receipt["data"] = data
		if grid != "" {
			receipt["grid_image_url"] = grid
		}
		if len(data) == 0 {
			if texts := task.PublicPromptHubsImageDescriptions(); len(texts) > 0 {
				receipt["texts"] = texts
			}
		}
	}
	return receipt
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
		if host.LastFrameURL != nil {
			data["last_frame_url"] = *host.LastFrameURL
		}
	}
	// Protected video presenters need only the reconciliation signal. Never pass the
	// original metadata object through, even when the task is still pending.
	if task.ProtectsVideoProvider() {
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
