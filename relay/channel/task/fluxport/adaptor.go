package fluxport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	imagePath = "/v1/images/generations"
	modelName = "midjourney-v8.2"
)

type TaskAdaptor struct {
	taskcommon.BaseBilling
	baseURL          string
	apiKey           string
	request          *request
	upstreamParentID string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

func (a *TaskAdaptor) GetModelList() []string { return []string{modelName} }
func (a *TaskAdaptor) GetChannelName() string { return "FluxPort" }

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.RelayMode != relayconstant.RelayModeImageSubmit || c.ContentType() != gin.MIMEJSON {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort requires a JSON image generation request"), "invalid_image_request", http.StatusBadRequest)
	}
	var req request
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_image_request", http.StatusBadRequest)
	}
	if err := req.validate(); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_image_request", http.StatusBadRequest)
	}
	info.Request = &dto.ImageRequest{Model: req.Model, Prompt: req.Prompt, N: common.GetPointer(uint(1))}
	info.Action = constant.TaskActionImageGenerate
	// Use the original JSON when forwarding, without retaining another copy of large inputs.
	req.Images = nil
	req.Mask = ""
	a.request = &req
	return nil
}

func (a *TaskAdaptor) ValidateMappedTaskRequest(_ *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.UpstreamModelName != modelName {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort requires midjourney-v8.2"), "invalid_image_request", http.StatusBadRequest)
	}
	if !constant.UpdateTask {
		return service.TaskErrorWrapperLocal(errors.New("asynchronous task polling is disabled"), "async_task_polling_disabled", http.StatusServiceUnavailable)
	}
	if _, err := a.BuildRequestURL(info); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_base_url", http.StatusBadRequest)
	}
	return nil
}

func (a *TaskAdaptor) Operation() string    { return a.request.Operation }
func (a *TaskAdaptor) ParentTaskID() string { return a.request.ParentTaskID }

func (a *TaskAdaptor) BindParent(parent *model.Task) error {
	if parent == nil || parent.TaskID != a.ParentTaskID() || parent.Platform != constant.TaskPlatformFluxPort || parent.Status != model.TaskStatusSuccess {
		return errors.New("invalid FluxPort parent_task_id")
	}
	upstreamID := parent.GetUpstreamTaskID()
	expected, err := a.TaskPollingConfig(upstreamID)
	if err != nil || parent.PrivateData.PollingConfig == nil || parent.PrivateData.PollingConfig.URL != expected.URL {
		return errors.New("FluxPort endpoint differs from the parent task")
	}
	var previous taskResponse
	if err := common.Unmarshal(parent.Data, &previous); err != nil || previous.Midjourney == nil {
		return errors.New("parent task has no Midjourney actions")
	}
	for _, action := range previous.Midjourney.Actions {
		if action.Operation != a.Operation() || action.ActionID != a.request.ActionID {
			continue
		}
		if a.Operation() == "modal" && a.request.Zoom == nil && previous.Midjourney.Operation != "inpaint" {
			return errors.New("mask_base64 requires an inpaint parent task")
		}
		if a.Operation() == "modal" && a.request.Zoom != nil && previous.Midjourney.Operation != "custom_zoom" {
			return errors.New("zoom requires a custom_zoom parent task")
		}
		a.upstreamParentID = upstreamID
		return nil
	}
	return errors.New("operation and action_id must match a button returned by the parent task")
}

func apiRoot(raw string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return "", errors.New("invalid FluxPort base URL")
	}
	// Accept either an origin, an SDK base ending in /v1, or a full image URL.
	var fullURL bool
	base.Path, fullURL = strings.CutSuffix(strings.TrimRight(base.Path, "/"), imagePath)
	if !fullURL {
		base.Path = strings.TrimSuffix(base.Path, "/v1")
	}
	return base.String(), nil
}

func (a *TaskAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	root, err := apiRoot(a.baseURL)
	if err != nil {
		return "", err
	}
	return root + imagePath, nil
}

func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	key := strings.TrimSpace(info.UpstreamIdempotencyKey)
	if key == "" {
		key = info.PublicTaskID
	}
	if key == "" {
		return errors.New("missing FluxPort request identifier")
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", gin.MIMEJSON)
	req.Header.Set("Accept", gin.MIMEJSON)
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	if a.request == nil || (a.ParentTaskID() != "" && a.upstreamParentID == "") {
		return nil, errors.New("unvalidated FluxPort request or parent task")
	}
	var raw map[string]json.RawMessage
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return nil, err
	}
	// Preserve provider options and explicit zero values. Always replace fields
	// controlling billing, model selection and task ownership with validated values.
	payload := make(map[string]any, len(raw))
	for key, value := range raw {
		switch strings.ToLower(key) {
		case "async", "stream", "response_format", "model", "n", "operation", "parent_task_id", "action_id", "speed":
			continue
		}
		payload[key] = value
	}
	payload["model"] = info.UpstreamModelName
	payload["operation"] = a.Operation()
	payload["n"] = 1
	if a.ParentTaskID() == "" {
		payload["speed"] = "fast"
	} else {
		payload["parent_task_id"] = a.upstreamParentID
		payload["action_id"] = a.request.ActionID
	}
	body, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(body), nil
}

func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, body)
}

var validTaskID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (a *TaskAdaptor) DoResponse(_ *gin.Context, resp *http.Response, _ *relaycommon.RelayInfo) (string, []byte, *taskdto.TaskError) {
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusBadGateway)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", nil, service.TaskErrorWrapper(errors.New(http.StatusText(resp.StatusCode)), "fluxport_error", resp.StatusCode)
	}
	var result struct {
		TaskID string `json:"task_id"`
	}
	if err := common.Unmarshal(body, &result); err != nil || !validTaskID.MatchString(result.TaskID) {
		return "", nil, service.TaskErrorWrapper(errors.New("invalid FluxPort task_id"), "invalid_response", http.StatusBadGateway)
	}
	return result.TaskID, body, nil
}

func (a *TaskAdaptor) TaskPollingConfig(taskID string) (*model.TaskPollingConfig, error) {
	if !validTaskID.MatchString(taskID) {
		return nil, errors.New("invalid FluxPort task_id")
	}
	root, err := apiRoot(a.baseURL)
	if err != nil {
		return nil, err
	}
	// Derive the documented summary endpoint from the configured channel.
	// Never send credentials to a status_url supplied in the response.
	return &model.TaskPollingConfig{
		URL: root + "/v1/images/tasks/" + taskID + "?view=summary",
		Headers: http.Header{
			"Authorization": {"Bearer " + a.apiKey},
			"Accept":        {gin.MIMEJSON},
		},
	}, nil
}

func (a *TaskAdaptor) FetchTask(baseURL, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, _ := body["task_id"].(string)
	if !validTaskID.MatchString(taskID) {
		return nil, errors.New("invalid FluxPort task_id")
	}
	config, _ := body["polling_config"].(*model.TaskPollingConfig)
	if config == nil {
		fallback := TaskAdaptor{baseURL: baseURL, apiKey: key}
		var err error
		config, err = fallback.TaskPollingConfig(taskID)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequest(http.MethodGet, config.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = http.Header(config.Headers).Clone()
	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("create FluxPort HTTP client: %w", err)
	}
	pollClient := *client
	pollClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return pollClient.Do(req)
}
