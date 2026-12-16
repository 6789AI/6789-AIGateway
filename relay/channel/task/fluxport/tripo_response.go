package fluxport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type tripoResult struct {
	ID               json.RawMessage            `json:"id"`
	CreationsID      json.RawMessage            `json:"creationsId"`
	WorksID          json.RawMessage            `json:"worksId"`
	Status           string                     `json:"status"`
	Files            map[string]json.RawMessage `json:"files"`
	RetrySameRequest *bool                      `json:"retry_same_request"`
}

// Keep numeric IDs as their original decimal strings. Converting to float64
// would route queries to the wrong task for IDs above 2^53.
func (t *tripoResult) taskID(action string) (string, error) {
	// Generation and mesh jobs have separate ID namespaces. The same
	// number can be valid in both, so check the kind before accepting it.
	if action != "" {
		incompatible := t.CreationsID
		if action == constant.TaskActionTripo3DGenerate {
			incompatible = t.WorksID
		}
		if common.JsonRawMessageToString(incompatible) != "" {
			return "", errors.New("unexpected Tripo3D task kind")
		}
	}
	id := ""
	for _, v := range []json.RawMessage{t.ID, t.CreationsID, t.WorksID} {
		switch common.GetJsonType(v) {
		case "unknown", "null":
			continue
		case "string", "number":
		default:
			return "", errors.New("invalid Tripo3D task ID")
		}
		next := common.JsonRawMessageToString(v)
		if !validTaskID.MatchString(next) || (id != "" && id != next) {
			return "", errors.New("invalid or conflicting Tripo3D task IDs")
		}
		id = next
	}
	return id, nil
}

func (t *tripoResult) files() map[string]string {
	links := make(map[string]string)
	for _, format := range []string{"glb", "fbx", "obj"} {
		if raw := t.Files[format]; common.GetJsonType(raw) == "string" {
			if link := common.JsonRawMessageToString(raw); ValidTripoURL(link) {
				links[format] = link
			}
		}
	}
	return links
}

func (a *TripoAdaptor) DoResponse(c *gin.Context, resp *http.Response, _ *relaycommon.RelayInfo) (string, []byte, *taskdto.TaskError) {
	defer resp.Body.Close()
	if delay := resp.Header.Get("Retry-After"); delay != "" {
		c.Header("Retry-After", delay)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		return "", nil, service.TaskErrorWrapper(errors.New(http.StatusText(status)), "tripo3d_error", status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusBadGateway)
	}
	var result tripoResult
	if err := common.Unmarshal(body, &result); err != nil {
		return "", nil, service.TaskErrorWrapper(errors.New("invalid Tripo3D response"), "invalid_response", http.StatusBadGateway)
	}
	id, err := result.taskID(a.action)
	if err != nil || id == "" {
		return "", nil, service.TaskErrorWrapper(errors.New("invalid Tripo3D task ID"), "invalid_response", http.StatusBadGateway)
	}
	return id, body, nil
}

func (a *TripoAdaptor) ParseTaskResult(body []byte) (*relaycommon.TaskInfo, error) {
	var t tripoResult
	if err := common.Unmarshal(body, &t); err != nil {
		return nil, err
	}
	id, err := t.taskID(a.action)
	if err != nil {
		return nil, err
	}
	info := &relaycommon.TaskInfo{TaskID: id}
	switch strings.ToLower(t.Status) {
	case "queued":
		info.Status = model.TaskStatusQueued
	case "running", "submitting", "uncertain", "retryable":
		info.Status = model.TaskStatusInProgress
	case "success":
		if len(t.files()) == 0 {
			return nil, errors.New("Tripo3D success without a downloadable model")
		}
		info.Status = model.TaskStatusSuccess
	case "failed":
		info.Status = model.TaskStatusFailure
		info.Reason = "Tripo3D task failed"
	default:
		return nil, errors.New("unknown Tripo3D task status")
	}
	return info, nil
}

// Tripo3DResponse exposes only public IDs and supported result URLs. In
// particular the upstream query link and billing fields remain private.
func Tripo3DResponse(task *model.Task) ([]byte, error) {
	var t tripoResult
	if len(task.Data) > 0 {
		if err := common.Unmarshal(task.Data, &t); err != nil {
			return nil, err
		}
	}
	out := struct {
		ID               string            `json:"id"`
		CreationsID      string            `json:"creationsId,omitempty"`
		WorksID          string            `json:"worksId,omitempty"`
		Query            string            `json:"query"`
		Status           string            `json:"status"`
		Files            map[string]string `json:"files,omitempty"`
		RetrySameRequest *bool             `json:"retry_same_request,omitempty"`
		Error            string            `json:"error,omitempty"`
	}{
		ID:    task.TaskID,
		Query: Tripo3DQueryPath(task.Action, task.TaskID),
	}
	if task.Action == constant.TaskActionTripo3DGenerate {
		out.CreationsID = task.TaskID
	} else {
		out.WorksID = task.TaskID
	}
	switch task.Status {
	case model.TaskStatusSuccess:
		out.Status = "success"
		out.Files = t.files()
	case model.TaskStatusFailure:
		out.Status = "failed"
		out.Error = "Tripo3D task failed"
	default:
		out.RetrySameRequest = t.RetrySameRequest
		switch status := strings.ToLower(t.Status); status {
		case "queued", "submitting", "uncertain", "retryable", "running":
			out.Status = status
		default:
			out.Status = "submitting"
		}
	}
	return common.Marshal(out)
}
