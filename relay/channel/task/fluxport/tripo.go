package fluxport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type TripoAdaptor struct {
	taskcommon.BaseBilling
	baseURL string
	apiKey  string
	path    string
	action  string
	request tripoRequest
}

// Tripo3DBaseURL keeps a reverse proxy prefix while accepting either an
// origin, an SDK base ending in /v1, or the Tripo API root.
func Tripo3DBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("invalid Tripo3D base URL")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if root, ok := strings.CutSuffix(u.Path, "/v1/tripo3d"); ok {
		u.Path = root
	} else {
		u.Path = strings.TrimSuffix(u.Path, "/v1")
	}
	return u.String(), nil
}

func (a *TripoAdaptor) Init(info *relaycommon.RelayInfo) {
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

func (a *TripoAdaptor) GetModelList() []string {
	return []string{constant.Tripo3DV31, constant.Tripo3DV30, "tripo3d-segment", "tripo3d-decimate", "tripo3d-image2decimate"}
}

func (a *TripoAdaptor) GetChannelName() string { return "FluxPort Tripo3D" }

func (a *TripoAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.RelayMode != relayconstant.RelayModeTripo3DSubmit || c.Request.Method != http.MethodPost || c.ContentType() != gin.MIMEJSON {
		return service.TaskErrorWrapperLocal(errors.New("Tripo3D task creation requires a JSON POST"), "invalid_tripo3d_request", http.StatusBadRequest)
	}
	a.path = c.Request.URL.Path
	switch a.path {
	case constant.Tripo3DGeneratePath:
		a.action = constant.TaskActionTripo3DGenerate
	case constant.Tripo3DSegmentPath:
		a.action = constant.TaskActionTripo3DSegment
	case constant.Tripo3DDecimatePath:
		a.action = constant.TaskActionTripo3DDecimate
	case constant.Tripo3DImage2DecimatePath:
		a.action = constant.TaskActionTripo3DImage2Decimate
	default:
		return service.TaskErrorWrapperLocal(errors.New("unsupported Tripo3D operation"), "invalid_tripo3d_request", http.StatusBadRequest)
	}
	var req tripoRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_tripo3d_request", http.StatusBadRequest)
	}
	var raw map[string]json.RawMessage
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_tripo3d_request", http.StatusBadRequest)
	}
	if err := req.validate(a.path, raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_tripo3d_request", http.StatusBadRequest)
	}
	a.request = req
	info.Action = a.action
	meta := &dto.ImageRequest{Model: info.OriginModelName}
	if req.Prompt != nil {
		meta.Prompt = *req.Prompt
	}
	info.Request = meta
	return nil
}

func (a *TripoAdaptor) ValidateMappedTaskRequest(_ *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if err := a.request.mapModel(a.path, info.UpstreamModelName); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_tripo3d_request", http.StatusBadRequest)
	}
	if !constant.UpdateTask {
		return service.TaskErrorWrapperLocal(errors.New("asynchronous task polling is disabled"), "async_task_polling_disabled", http.StatusServiceUnavailable)
	}
	if _, err := a.BuildRequestURL(info); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_base_url", http.StatusBadRequest)
	}
	return nil
}

func (a *TripoAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	root, err := Tripo3DBaseURL(a.baseURL)
	if err != nil {
		return "", err
	}
	if a.action == "" {
		return "", errors.New("missing Tripo3D operation")
	}
	return root + a.path, nil
}

func (a *TripoAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	if len(info.UpstreamIdempotencyKey) != 36 || uuid.Validate(info.UpstreamIdempotencyKey) != nil {
		return errors.New("Tripo3D requires a UUID Idempotency-Key")
	}
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("Idempotency-Key", info.UpstreamIdempotencyKey)
	req.Header.Set("Content-Type", gin.MIMEJSON)
	req.Header.Set("Accept", gin.MIMEJSON)
	return nil
}

func (a *TripoAdaptor) BuildRequestBody(_ *gin.Context, _ *relaycommon.RelayInfo) (io.Reader, error) {
	b, err := common.Marshal(a.request)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}

func (a *TripoAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (*http.Response, error) {
	target, err := a.BuildRequestURL(info)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, target, body)
	if err != nil {
		return nil, err
	}
	if err := a.BuildRequestHeader(c, req, info); err != nil {
		return nil, err
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	// Once a billable submission starts, keep reading the receipt even if
	// the caller disconnects. The client timeout also bounds body reads.
	req = req.WithContext(context.WithoutCancel(req.Context()))
	return sendFluxPortRequest(req, info.ChannelSetting, 2*time.Minute)
}

// DoTripoRequest leaves the upload deadline and cancellation with its caller.
func DoTripoRequest(req *http.Request, settings dto.ChannelSettings) (*http.Response, error) {
	return sendFluxPortRequest(req, settings, 0)
}

func sendFluxPortRequest(req *http.Request, settings dto.ChannelSettings, timeout time.Duration) (*http.Response, error) {
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return nil, err
	}
	fixed := *client
	if timeout > 0 && (fixed.Timeout <= 0 || fixed.Timeout > timeout) {
		fixed.Timeout = timeout
	}
	// Do not replay a billable operation or disclose credentials on redirect.
	fixed.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return fixed.Do(req)
}

// Tripo3DQueryPath selects the status route associated with the operation.
func Tripo3DQueryPath(action, id string) string {
	switch action {
	case constant.TaskActionTripo3DGenerate:
		return "/v1/tripo3d/query/" + url.PathEscape(id)
	case constant.TaskActionTripo3DSegment, constant.TaskActionTripo3DDecimate, constant.TaskActionTripo3DImage2Decimate:
		return "/v1/tripo3d/works/" + url.PathEscape(id)
	}
	return ""
}

func (a *TripoAdaptor) TaskPollingConfig(taskID string) (*model.TaskPollingConfig, error) {
	if !validTaskID.MatchString(taskID) || a.action == "" {
		return nil, errors.New("invalid Tripo3D task")
	}
	root, err := Tripo3DBaseURL(a.baseURL)
	if err != nil {
		return nil, err
	}
	// The provider's query field is untrusted. Construct the documented
	// path from the task kind and ID using the same origin as submission.
	return &model.TaskPollingConfig{
		URL: root + Tripo3DQueryPath(a.action, taskID),
		Headers: http.Header{
			"Authorization": {"Bearer " + a.apiKey},
			"Accept":        {gin.MIMEJSON},
		},
	}, nil
}

func (a *TripoAdaptor) FetchTask(_, _ string, body map[string]any, proxy string) (*http.Response, error) {
	cfg, _ := body["polling_config"].(*model.TaskPollingConfig)
	taskID, _ := body["task_id"].(string)
	action, _ := body["action"].(string)
	if action == "" {
		action = a.action
	}
	query := Tripo3DQueryPath(action, taskID)
	if cfg == nil || query == "" || !validTaskID.MatchString(taskID) || !strings.HasSuffix(cfg.URL, query) || http.Header(cfg.Headers).Get("Authorization") == "" {
		return nil, errors.New("missing or invalid Tripo3D polling configuration")
	}
	a.action = action
	req, err := http.NewRequest(http.MethodGet, cfg.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = http.Header(cfg.Headers).Clone()
	return sendFluxPortRequest(req, dto.ChannelSettings{Proxy: proxy}, 30*time.Second)
}
