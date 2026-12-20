package fluxport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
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
	"github.com/tidwall/gjson"
)

const videoPath = "/v1/videos"

type VideoAdaptor struct {
	taskcommon.BaseBilling
	baseURL string
	apiKey  string
	request videoRequest
}

type videoRequest struct {
	Model           string    `json:"model"`
	Prompt          string    `json:"prompt"`
	Seconds         int       `json:"seconds"`
	Resolution      string    `json:"resolution"`
	AspectRatio     string    `json:"aspect_ratio"`
	ReferenceImages *[]string `json:"reference_images,omitempty"`
	ReferenceAudios *[]string `json:"reference_audios,omitempty"`
}

func (a *VideoAdaptor) Init(info *relaycommon.RelayInfo) {
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

func (a *VideoAdaptor) GetChannelName() string { return "FluxPort Video" }
func (a *VideoAdaptor) GetModelList() []string { return []string{constant.FluxPortH3Model} }

func (r *videoRequest) validate(raw json.RawMessage) error {
	// Check original keys as Go accepts case-insensitive matches and silently
	// replaces duplicate fields. Pricing and the provider must see one value.
	seen := make(map[string]bool)
	var fieldErr error
	gjson.ParseBytes(raw).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		switch name {
		case "model", "prompt", "seconds", "resolution", "aspect_ratio", "reference_images", "reference_audios":
			if seen[name] || value.Type == gjson.Null {
				fieldErr = fmt.Errorf("duplicate or null FluxPort video field %q", name)
			}
			seen[name] = true
		default:
			fieldErr = fmt.Errorf("unsupported FluxPort video field %q", name)
		}
		return fieldErr == nil
	})
	if fieldErr != nil {
		return fieldErr
	}
	if strings.TrimSpace(r.Model) == "" || strings.TrimSpace(r.Prompt) == "" {
		return errors.New("model and prompt are required")
	}
	if r.Resolution != "768p" && r.Resolution != "1080p" {
		return errors.New("resolution must be 768p or 1080p")
	}
	switch r.AspectRatio {
	case "6:9", "9:16", "1:1", "21:9":
	default:
		return errors.New("aspect_ratio must be 6:9, 9:16, 1:1 or 21:9")
	}
	extended := r.Seconds == 30 && r.Resolution == "768p"
	if r.Seconds < 3 || r.Seconds > relaycommon.MaxTaskDurationSeconds || (r.Seconds > 15 && !extended) {
		return errors.New("seconds must be an integer from 3 to 15, or 30 for 768p")
	}
	if err := validateVideoReferences("reference_images", r.ReferenceImages, 9); err != nil {
		return err
	}
	return validateVideoReferences("reference_audios", r.ReferenceAudios, 3)
}

func validateVideoReferences(name string, refs *[]string, limit int) error {
	if refs == nil {
		return nil
	}
	if len(*refs) > limit {
		return fmt.Errorf("%s accepts at most %d URLs", name, limit)
	}
	// Reject private IP literals without resolving or fetching user URLs.
	// FluxPort checks the media type, accessibility and audio duration.
	var policy common.SSRFProtection
	for i, ref := range *refs {
		u, err := url.Parse(ref)
		if err != nil || u.User != nil || strings.ContainsAny(ref, " \t\r\n\\") || policy.ValidateURL(ref) != nil ||
			strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "localhost") {
			return fmt.Errorf("%s[%d] must be a public HTTP(S) URL without credentials", name, i)
		}
	}
	return nil
}

func (a *VideoAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.RelayMode != relayconstant.RelayModeVideoSubmit || c.Request.Method != http.MethodPost || c.ContentType() != gin.MIMEJSON {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort video creation requires a JSON POST"), "invalid_video_request", http.StatusBadRequest)
	}
	if info.Action == constant.TaskActionRemix || info.OriginTaskID != "" || strings.HasSuffix(c.Request.URL.Path, "/remix") {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort video does not support remix"), "invalid_video_request", http.StatusBadRequest)
	}
	var raw json.RawMessage
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_video_request", http.StatusBadRequest)
	}
	var req videoRequest
	if err := common.Unmarshal(raw, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_video_request", http.StatusBadRequest)
	}
	if err := req.validate(raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_video_request", http.StatusBadRequest)
	}
	a.request = req
	info.Action = constant.TaskActionTextGenerate
	task := relaycommon.TaskSubmitReq{
		Model: req.Model, Prompt: req.Prompt, Seconds: strconv.Itoa(req.Seconds), Duration: req.Seconds,
	}
	if req.ReferenceImages != nil {
		task.Images = *req.ReferenceImages
	}
	if len(task.Images) > 0 || (req.ReferenceAudios != nil && len(*req.ReferenceAudios) > 0) {
		info.Action = constant.TaskActionReferenceGenerate
	}
	c.Set("task_request", task)
	return nil
}

var videoBearerKey = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func (a *VideoAdaptor) ValidateMappedTaskRequest(_ *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info.UpstreamModelName != constant.FluxPortH3Model {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort video requires "+constant.FluxPortH3Model), "invalid_video_request", http.StatusBadRequest)
	}
	if !constant.UpdateTask {
		return service.TaskErrorWrapperLocal(errors.New("asynchronous task polling is disabled"), "async_task_polling_disabled", http.StatusServiceUnavailable)
	}
	if _, err := a.BuildRequestURL(info); err != nil {
		return service.TaskErrorWrapperLocal(errors.New("ask the administrator to configure the FluxPort video base URL"), "invalid_base_url", http.StatusBadRequest)
	}
	if !videoBearerKey.MatchString(a.apiKey) {
		return service.TaskErrorWrapperLocal(errors.New("FluxPort video requires a single API key"), "invalid_channel_key", http.StatusBadRequest)
	}
	a.request.Model = info.UpstreamModelName
	return nil
}

func (a *VideoAdaptor) VideoBillingResolution(_ *gin.Context, _ *relaycommon.RelayInfo) (string, error) {
	return a.request.Resolution, nil
}

func (a *VideoAdaptor) EstimateBilling(_ *gin.Context, _ *relaycommon.RelayInfo) map[string]float64 {
	return map[string]float64{"seconds": float64(a.request.Seconds)}
}

func validVideoEndpoint(u *url.URL) bool {
	if !model.ValidFluxPortVideoEndpoint(u) {
		return false
	}
	prefix := strings.TrimRight(u.Path, "/")
	return (prefix == "" || prefix == path.Clean(prefix)) && !strings.ContainsAny(prefix, "%\\") &&
		!strings.Contains(strings.ToLower(u.EscapedPath()), "%2f")
}

func (a *VideoAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	u, err := url.Parse(strings.TrimSpace(a.baseURL))
	if err != nil || !validVideoEndpoint(u) {
		return "", errors.New("configure the FluxPort video base URL as https://api.ai-media.vip or a trusted reverse proxy")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, videoPath) {
		u.Path = strings.TrimSuffix(u.Path, "/v1") + videoPath
	}
	return u.String(), nil
}

func (a *VideoAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	// No upstream idempotency contract. In particular do not mark a billable
	// POST replayable by Go's transport by forwarding Idempotency-Key.
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("Content-Type", gin.MIMEJSON)
	req.Header.Set("Accept", gin.MIMEJSON)
	return nil
}

func (a *VideoAdaptor) BuildRequestBody(_ *gin.Context, _ *relaycommon.RelayInfo) (io.Reader, error) {
	body, err := common.Marshal(a.request)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(body), nil
}

func (a *VideoAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (*http.Response, error) {
	target, err := a.BuildRequestURL(info)
	if err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Recover the receipt once a billable request is in flight, even if the
	// downstream client disconnects. The HTTP timeout still bounds body reads.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodPost, target, body)
	if err != nil {
		return nil, err
	}
	if err := a.BuildRequestHeader(c, req, info); err != nil {
		return nil, err
	}
	return sendFluxPortRequest(req, info.ChannelSetting, 2*time.Minute)
}

func (a *VideoAdaptor) TaskPollingConfig(id string) (*model.TaskPollingConfig, error) {
	if !validTaskID.MatchString(id) || !videoBearerKey.MatchString(a.apiKey) {
		return nil, errors.New("invalid FluxPort video task or API key")
	}
	base, err := a.BuildRequestURL(nil)
	if err != nil {
		return nil, err
	}
	return &model.TaskPollingConfig{
		URL:           base + "/" + id,
		VideoProtocol: dto.VideoProtocolFluxPort,
		Headers:       http.Header{"Authorization": {"Bearer " + a.apiKey}},
	}, nil
}

// VideoPollingRequest binds polling and downloads to the original endpoint
// and credential. Never fall back to a different key after channel rotation.
func VideoPollingRequest(cfg *model.TaskPollingConfig, taskID string) (*http.Request, error) {
	if cfg == nil || cfg.VideoProtocol != dto.VideoProtocolFluxPort || !validTaskID.MatchString(taskID) {
		return nil, errors.New("invalid FluxPort video polling configuration")
	}
	auth := http.Header(cfg.Headers).Values("Authorization")
	if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || !videoBearerKey.MatchString(strings.TrimPrefix(auth[0], "Bearer ")) {
		return nil, errors.New("invalid FluxPort video authorization")
	}
	req, err := http.NewRequest(http.MethodGet, cfg.URL, nil)
	if err != nil {
		return nil, errors.New("invalid FluxPort video polling URL")
	}
	if !validVideoEndpoint(req.URL) || !strings.HasSuffix(req.URL.EscapedPath(), videoPath+"/"+taskID) {
		return nil, errors.New("invalid FluxPort video polling URL")
	}
	req.Header.Set("Authorization", auth[0])
	return req, nil
}

func (a *VideoAdaptor) FetchTask(_, _ string, body map[string]any, proxy string) (*http.Response, error) {
	cfg, _ := body["polling_config"].(*model.TaskPollingConfig)
	taskID, _ := body["task_id"].(string)
	req, err := VideoPollingRequest(cfg, taskID)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", gin.MIMEJSON)
	return sendFluxPortRequest(req, dto.ChannelSettings{Proxy: proxy}, 30*time.Second)
}
