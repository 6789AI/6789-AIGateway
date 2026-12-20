// Package gateway binds the opt-in 6789 protocols to the task plugin runtime.
// The host owns credential snapshots, parent authorization, idempotency and
// billing limits. Plugins can never redirect a saved poll key to another URL.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	runtime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pluginkit"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	"github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/task/newapi"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type protocol interface {
	channel.TaskRequestBuilder
	channel.TaskPollingConfigProvider
	channel.MappedTaskRequestValidator
	Init(*relaycommon.RelayInfo)
	ValidateRequestAndSetAction(*gin.Context, *relaycommon.RelayInfo) *dto.TaskError
	BuildRequestBody(*gin.Context, *relaycommon.RelayInfo) (io.Reader, error)
	DoRequest(*gin.Context, *relaycommon.RelayInfo, io.Reader) (*http.Response, error)
	DoResponse(*gin.Context, *http.Response, *relaycommon.RelayInfo) (string, []byte, *dto.TaskError)
	FetchTask(string, string, map[string]any, string) (*http.Response, error)
	ParseTaskResult(taskcommon.PluginPoll, []byte) (*relaycommon.TaskInfo, error)
}

type Adaptor struct {
	*jsplugin.TaskAdaptor
	plugin *runtime.LoadedPlugin
	host   protocol
	body   []byte
}

func New(plugin *runtime.LoadedPlugin) channel.TaskAdaptor {
	var host protocol
	switch plugin.Meta.Key {
	case constant.TaskPlatformFluxPortVideo:
		host = &fluxport.VideoAdaptor{}
	case constant.TaskPlatformFluxPort:
		host = &fluxport.TaskAdaptor{}
	case constant.TaskPlatformTripo3D:
		host = &fluxport.TripoAdaptor{}
	case constant.TaskPlatformAsyncImageNewAPI:
		host = &newapi.TaskAdaptor{}
	default:
		return jsplugin.New(plugin)
	}
	return &Adaptor{TaskAdaptor: jsplugin.New(plugin), plugin: plugin, host: host}
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.TaskAdaptor.Init(info)
	a.host.Init(info)
}

func (a *Adaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return a.host.ValidateRequestAndSetAction(c, info)
}

func (a *Adaptor) ValidateMappedTaskRequest(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if taskErr := a.host.ValidateMappedTaskRequest(c, info); taskErr != nil {
		return taskErr
	}
	if fp, ok := a.host.(*fluxport.TaskAdaptor); ok {
		if id := fp.ParentTaskID(); id != "" {
			parent, found := common.GetContextKeyType[*model.Task](c, constant.ContextKeyFluxPortParent)
			if !found || parent.TaskID != id || parent.UserId != info.UserId ||
				parent.ChannelId != info.ChannelId || parent.PrivateData.Key != info.ApiKey ||
				parent.Properties.UpstreamModelName != info.UpstreamModelName {
				return service.TaskErrorWrapperLocal(errors.New("invalid parent image task"), "invalid_parent_task", http.StatusBadRequest)
			}
			if err := fp.BindParent(parent); err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_image_action", http.StatusBadRequest)
			}
		}
		info.ImageOperation = fp.Operation()
	}

	if err := a.prepareSubmit(c, info); err != nil {
		return service.TaskErrorWrapperLocal(err, "plugin_request_invalid", http.StatusBadRequest)
	}
	return nil
}

func (a *Adaptor) prepareSubmit(c *gin.Context, info *relaycommon.RelayInfo) error {
	target, err := a.host.BuildRequestURL(info)
	if err != nil {
		return err
	}
	body, err := a.host.BuildRequestBody(c, info)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	var request map[string]any
	if err = common.Unmarshal(raw, &request); err != nil {
		return err
	}
	desc, err := a.plugin.CallRequestDescriptor(c.Request.Context(), "buildSubmitRequest", map[string]any{
		"submitUrl": target, "requestBody": request, "action": info.Action, "upstreamModel": info.UpstreamModelName,
	})
	if err != nil || desc.Method != http.MethodPost || desc.URL != target || !reflect.DeepEqual(desc.Body, request) {
		return errors.New("task plugin rejected the validated request")
	}
	// Preserve raw JSON (including large seeds and provider extensions) once
	// the descriptor agrees with the host's authorized and priced request.
	a.body = raw
	c.Set("task_request", request)
	return nil
}

func (a *Adaptor) BuildRequestBody(_ *gin.Context, _ *relaycommon.RelayInfo) (io.Reader, error) {
	if a.body == nil {
		return nil, errors.New("task plugin has no validated body")
	}
	return bytes.NewReader(a.body), nil
}

func (a *Adaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return a.host.BuildRequestURL(info)
}
func (a *Adaptor) BuildRequestHeader(c *gin.Context, r *http.Request, info *relaycommon.RelayInfo) error {
	return a.host.BuildRequestHeader(c, r, info)
}
func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (*http.Response, error) {
	return a.host.DoRequest(c, info, body)
}

func (a *Adaptor) ParseResponse(c *gin.Context, r *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *dto.TaskError) {
	id, body, taskErr := a.host.DoResponse(c, r, info)
	if taskErr != nil {
		return nil, taskErr
	}
	// Keep original decimal IDs above 2^53 intact across the JS boundary.
	var fields map[string]json.RawMessage
	if err := common.Unmarshal(body, &fields); err != nil {
		return nil, service.TaskErrorWrapperLocal(err, "invalid_response", http.StatusBadGateway)
	}
	receipt := map[string]any{}
	for _, key := range []string{"id", "task_id", "worksId", "creationsId"} {
		if value := fields[key]; len(value) > 0 && string(value) != "null" {
			receipt[key] = strings.TrimSpace(common.JsonRawMessageToString(value))
		}
	}
	parsed, err := a.plugin.CallParseSubmitResponse(context.WithoutCancel(c.Request.Context()), map[string]any{"action": info.Action}, pluginkit.SubmitResponse{StatusCode: r.StatusCode, Body: receipt})
	if err != nil || parsed.TaskID != id {
		return nil, service.TaskErrorWrapperLocal(errors.New("invalid task receipt"), "invalid_response", http.StatusBadGateway)
	}
	return &channel.TaskSubmitResponse{UpstreamTaskID: parsed.TaskID, TaskData: body, PluginState: parsed.State}, nil
}

func (a *Adaptor) TaskPollingConfig(id string) (*model.TaskPollingConfig, error) {
	return a.host.TaskPollingConfig(id)
}

func (a *Adaptor) FetchTask(baseURL, key string, task *model.Task, proxy string) (*http.Response, error) {
	id := task.GetUpstreamTaskID()
	cfg := task.PrivateData.PollingConfig
	if cfg != nil {
		desc, err := a.plugin.CallRequestDescriptor(context.Background(), "buildQueryRequest", map[string]any{"queryUrl": cfg.URL, "taskId": id, "action": task.Action})
		if err != nil || desc.Method != http.MethodGet || desc.URL != cfg.URL {
			return nil, errors.New("invalid task polling descriptor")
		}
	}
	// Historical New API and MJ tasks without snapshots use the validated
	// channel URL. H3 and Tripo require a snapshot and fail closed without one.
	return a.host.FetchTask(baseURL, key, map[string]any{"task_id": id, "action": task.Action, "polling_config": cfg}, proxy)
}

func (a *Adaptor) ParseTaskResult(task *model.Task, resp *http.Response, body []byte) (*relaycommon.TaskInfo, error) {
	result, err := a.host.ParseTaskResult(taskcommon.PluginPoll{Plugin: a.plugin, Task: task, Response: resp}, body)
	if err != nil {
		return nil, err
	}
	if result.TaskID != "" && result.TaskID != task.GetUpstreamTaskID() {
		return nil, errors.New("polling response belongs to a different task")
	}
	return result, nil
}

func (a *Adaptor) ConvertToOpenAIImageTask(task *model.Task) ([]byte, error) {
	if converter, ok := a.host.(channel.OpenAIImageTaskConverter); ok {
		return converter.ConvertToOpenAIImageTask(task)
	}
	return nil, errors.New("not an image task")
}

func (a *Adaptor) ConvertToOpenAIVideo(task *model.Task) ([]byte, error) {
	if converter, ok := a.host.(channel.OpenAIVideoConverter); ok {
		return converter.ConvertToOpenAIVideo(task)
	}
	return nil, errors.New("not a video task")
}
