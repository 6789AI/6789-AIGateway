package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/fluxport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Tripo3DQuery returns the durable snapshot, never a client-controlled upstream lookup.
func Tripo3DQuery(c *gin.Context) {
	id := c.Param("task_id")
	task, found, err := model.GetByTaskId(common.GetContextKeyInt(c, constant.ContextKeyUserId), id)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to look up Tripo3D task")
		return
	}
	if !found || task.Platform != constant.TaskPlatformTripo3D ||
		task.PrivateData.TokenId != common.GetContextKeyInt(c, constant.ContextKeyTokenId) ||
		fluxport.Tripo3DQueryPath(task.Action, id) != c.Request.URL.Path {
		videoProxyError(c, http.StatusNotFound, "task_not_exist", "Tripo3D task not found")
		return
	}
	writeTripo3DResponse(c, task, http.StatusOK)
}

func writeTripo3DResponse(c *gin.Context, task *model.Task, status int) {
	body, err := fluxport.Tripo3DResponse(task)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to read Tripo3D task")
		return
	}
	if status == http.StatusAccepted {
		c.Header("Location", fluxport.Tripo3DQueryPath(task.Action, task.TaskID))
	}
	if task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		c.Header("Retry-After", strconv.FormatInt(max(5, task.NextPollAt-time.Now().Unix()), 10))
	}
	c.Header("Cache-Control", "private, no-store")
	c.Data(status, gin.MIMEJSON, body)
}

// replayTripo3DTask runs only after exact request matching and restoration of
// the original credential. The original reservation and charge stay in force.
func replayTripo3DTask(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) *taskdto.TaskError {
	if info.ChannelId != task.ChannelId || info.ApiKey != task.PrivateData.Key || info.OriginModelName != task.Properties.OriginModelName {
		return service.TaskErrorWrapperLocal(errors.New("original Tripo3D channel unavailable"), "idempotency_conflict", http.StatusConflict)
	}
	info.UpstreamModelName = task.Properties.UpstreamModelName
	adaptor := &fluxport.TripoAdaptor{}
	adaptor.Init(info)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return taskErr
	}
	if taskErr := adaptor.ValidateMappedTaskRequest(c, info); taskErr != nil {
		return taskErr
	}
	body, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "build_request_failed", http.StatusBadRequest)
	}
	claimed, err := task.ClaimTripo3DReplay()
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "task_idempotency_failed", http.StatusInternalServerError)
	}
	if !claimed {
		return service.TaskErrorWrapperLocal(errors.New("query the existing Tripo3D task"), "idempotency_in_progress", http.StatusConflict)
	}
	resp, err := adaptor.DoRequest(c, info, body)
	if err != nil {
		return service.TaskErrorWrapper(errors.New("query the original Tripo3D task"), "do_request_failed", http.StatusBadGateway)
	}
	id, data, taskErr := adaptor.DoResponse(c, resp, info)
	if taskErr != nil {
		return taskErr
	}
	if id != task.GetUpstreamTaskID() {
		return service.TaskErrorWrapper(errors.New("unexpected Tripo3D replay task ID"), "invalid_response", http.StatusBadGateway)
	}
	snap := task.Snapshot()
	now := time.Now()
	task.NextPollAt = now.Unix() + service.Tripo3DPollDelay(resp.Header.Get("Retry-After"), now)
	task.Data = data
	updated, err := task.UpdateFromSnapshot(snap)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "update_task_failed", http.StatusInternalServerError)
	}
	if !updated {
		return service.TaskErrorWrapperLocal(errors.New("query the existing Tripo3D task"), "task_status_changed", http.StatusConflict)
	}
	writeTripo3DResponse(c, task, http.StatusAccepted)
	return nil
}
