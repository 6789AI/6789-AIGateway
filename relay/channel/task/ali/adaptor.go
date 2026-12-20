// Package ali keeps the legacy asynchronous Images API envelope. DashScope
// conversion, submission, metering and polling run through the Alibaba plugin.
package ali

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relayhelper "github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

type TaskAdaptor struct {
	*jsplugin.TaskAdaptor
	plugin  *pluginruntime.LoadedPlugin
	baseURL string
	key     string
}

var (
	_ channel.TaskAdaptor               = (*TaskAdaptor)(nil)
	_ channel.OpenAIImageTaskConverter  = (*TaskAdaptor)(nil)
	_ channel.TaskPollingConfigProvider = (*TaskAdaptor)(nil)
)

func New(plugin *pluginruntime.LoadedPlugin) *TaskAdaptor {
	return &TaskAdaptor{TaskAdaptor: jsplugin.New(plugin), plugin: plugin}
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.TaskAdaptor.Init(info)
	a.baseURL, a.key = strings.TrimRight(info.ChannelBaseUrl, "/"), info.ApiKey
	if info.ChannelType == constant.ChannelTypeNewAPI {
		a.baseURL += "/ali"
	}
}

func (a *TaskAdaptor) GetChannelName() string { return "ali" }

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.RelayMode != relayconstant.RelayModeImageSubmit {
		return service.TaskErrorWrapperLocal(errors.New("expected asynchronous image generation"), "invalid_relay_mode", http.StatusBadRequest)
	}
	req, err := relayhelper.GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_image_request", http.StatusBadRequest)
	}
	if (req.Stream != nil && *req.Stream) || (req.ResponseFormat != "" && req.ResponseFormat != "url") {
		return service.TaskErrorWrapperLocal(errors.New("asynchronous image generation requires non-streaming URL output"), "invalid_image_request", http.StatusBadRequest)
	}
	info.Request = req
	info.Action = constant.TaskActionImageGenerate
	return nil
}

func (a *TaskAdaptor) ValidateMappedTaskRequest(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if !constant.UpdateTask {
		return service.TaskErrorWrapperLocal(errors.New("asynchronous task polling is disabled"), "async_task_polling_disabled", http.StatusServiceUnavailable)
	}
	modelName := info.UpstreamModelName
	if modelName == "" {
		modelName = info.OriginModelName
	}
	if model_setting.IsSyncImageModel(modelName) {
		return service.TaskErrorWrapperLocal(fmt.Errorf("model %s uses synchronous generation", info.OriginModelName), "async_image_not_supported", http.StatusBadRequest)
	}
	var body map[string]any
	if err := common.UnmarshalBodyReusable(c, &body); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_image_request", http.StatusBadRequest)
	}
	// Decode on a copy so this compatibility route never takes over the
	// synchronous endpoint's presenter. Preserve the original body on retries.
	attempt := c.Copy()
	attempt.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{
		Plugin: a.plugin, Protocol: pluginruntime.ProtocolOpenAIImage, Model: info.OriginModelName,
	})
	attempt.Set(pluginruntime.ContextKeyProtocolRequest, pluginruntime.ProtocolRequestContext{
		RouteRequestContext: pluginruntime.RouteRequestContext{Path: c.Request.URL.Path, Method: c.Request.Method, Headers: jsplugin.ClientRequestHeaders(c.Request.Header), Body: map[string]any{"kind": "json", "value": body}},
		Protocol:            pluginruntime.ProtocolOpenAIImage, Operation: "generate", Model: info.OriginModelName, UpstreamModel: modelName,
	})
	if err := a.TaskAdaptor.ValidateRequestAndSetAction(attempt, info); err != nil {
		return err
	}
	// The plugin also supports synchronous images and videos. Verify its
	// converted descriptor before charging, even if a model alias bypassed
	// the legacy list of synchronous-only models.
	header := &http.Request{Header: make(http.Header)}
	if err := a.BuildRequestHeader(attempt, header, info); err != nil || header.Header.Get("X-DashScope-Async") != "enable" || (info.Action != "text_to_image" && info.Action != "image_to_image") {
		return service.TaskErrorWrapperLocal(errors.New("the selected model does not support asynchronous image generation"), "async_image_not_supported", http.StatusBadRequest)
	}
	req, _ := attempt.Get("task_request")
	c.Set("task_request", req)
	info.Action = constant.TaskActionImageGenerate
	return nil
}

// Older image tasks use n as the multiplier. Keeping it prevents an
// image_count multiplier from being applied in addition to the request's n.
func (a *TaskAdaptor) EstimateBillingValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]float64, error) {
	ratios, err := a.TaskAdaptor.EstimateBillingValidated(c, info)
	if err != nil {
		return nil, err
	}
	if count, ok := ratios["image_count"]; ok {
		delete(ratios, "image_count")
		ratios["n"] = count
	}
	return ratios, nil
}

func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	ratios, _ := a.EstimateBillingValidated(c, info)
	return ratios
}

func (a *TaskAdaptor) TaskPollingConfig(taskID string) (*model.TaskPollingConfig, error) {
	if strings.TrimSpace(taskID) == "" {
		return nil, errors.New("task_id is required")
	}
	return &model.TaskPollingConfig{
		URL:     a.baseURL + "/api/v1/tasks/" + url.PathEscape(taskID),
		Headers: map[string][]string{"Authorization": {"Bearer " + a.key}},
	}, nil
}

// Keep the key and its destination together across channel edits. The
// snapshot already includes the New API /ali prefix when applicable.
func (a *TaskAdaptor) FetchTask(baseURL, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil {
		return nil, errors.New("image task is required")
	}
	if cfg := task.PrivateData.PollingConfig; cfg != nil && cfg.URL != "" {
		root, ok := strings.CutSuffix(cfg.URL, "/api/v1/tasks/"+url.PathEscape(task.GetUpstreamTaskID()))
		if !ok || root == "" {
			return nil, errors.New("invalid image polling URL")
		}
		saved, ok := strings.CutPrefix(http.Header(cfg.Headers).Get("Authorization"), "Bearer ")
		if !ok || saved == "" || (task.PrivateData.Key != "" && saved != task.PrivateData.Key) {
			return nil, errors.New("invalid image polling credentials")
		}
		baseURL, key = root, saved
		channelType := constant.ChannelTypeAli
		if _, credential := pluginruntime.ParseCredential(saved); credential {
			channelType = constant.ChannelTypeTaskPlugin
		}
		a.TaskAdaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: channelType, ChannelId: task.ChannelId, ChannelBaseUrl: root, ApiKey: saved,
		}})
	}
	return a.TaskAdaptor.FetchTask(baseURL, key, task, proxy)
}

func (a *TaskAdaptor) ParseTaskResult(task *model.Task, resp *http.Response, body []byte) (*relaycommon.TaskInfo, error) {
	result, err := a.TaskAdaptor.ParseTaskResult(task, resp, body)
	if err != nil {
		return nil, err
	}
	if result.Status == "UNKNOWN" {
		var failure struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if common.Unmarshal(body, &failure) == nil && failure.Code != "" {
			result.Status = string(model.TaskStatusFailure)
			result.Reason = common.MaskSensitiveInfo(strings.TrimSpace(failure.Code + ": " + failure.Message))
		}
	}
	if result.Status == string(model.TaskStatusSuccess) {
		if count, ok := result.UsageFacts["image_count"].(float64); ok && count > 0 && count <= dto.MaxImageN {
			result.BillingRatios = map[string]float64{"n": count}
		}
	}
	return result, nil
}

func (a *TaskAdaptor) ConvertToOpenAIImageTask(task *model.Task) ([]byte, error) {
	result := dto.NewImageTaskResponse(task.TaskID)
	result.CreatedAt = task.CreatedAt
	if result.CreatedAt == 0 {
		result.CreatedAt = task.SubmitTime
	}
	result.Model = task.Properties.OriginModelName
	if progress, err := strconv.Atoi(strings.TrimSuffix(task.Progress, "%")); err == nil {
		result.Progress = min(max(progress, 0), 100)
	}
	switch task.Status {
	case model.TaskStatusInProgress:
		result.Status = dto.ImageTaskStatusInProgress
	case model.TaskStatusSuccess, model.TaskStatusFailure:
		result.CompletedAt = task.FinishTime
		if result.CompletedAt == 0 {
			result.CompletedAt = task.UpdatedAt
		}
		result.Progress = 100
		if task.Status == model.TaskStatusFailure {
			result.Status = dto.ImageTaskStatusFailed
			var failure struct {
				Output struct {
					Code string `json:"code"`
				} `json:"output"`
			}
			_ = common.Unmarshal(task.Data, &failure)
			result.Error = &dto.ImageTaskError{Code: failure.Output.Code, Message: task.FailReason}
			break
		}
		view, err := service.BuildTaskPluginView(task)
		if err != nil {
			return nil, err
		}
		data, err := common.Marshal(view)
		if err != nil {
			return nil, err
		}
		// Discard vendor metadata and expose only the image entries.
		var rendered struct {
			Data []dto.ImageData `json:"data"`
		}
		if err := a.plugin.Engine.CallPathInto(context.Background(), &rendered, "protocols", []string{"openai_image", "render"}, map[string]any{"model": result.Model}, pluginruntime.RawJSON(data)); err != nil {
			return nil, err
		}
		result.Status = dto.ImageTaskStatusCompleted
		result.Data = rendered.Data[:min(len(rendered.Data), dto.MaxImageN)]
	}
	return common.Marshal(result)
}
