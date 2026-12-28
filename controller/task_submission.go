package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func isOpenAIVideoCreation(c *gin.Context, channelType int, settings dto.ChannelOtherSettings) bool {
	if c.Request.Method != http.MethodPost {
		return false
	}
	// Muse also accepts the generic task endpoint. Both entries must take
	// the same reservation, even when a retry arrives through the other one.
	key := c.GetString("task_plugin_key")
	if key == constant.TaskPlatformPromptHubsVideo && c.FullPath() == "/v1/tasks/:key" {
		return true
	}
	if c.Request.URL.Path != "/v1/videos" && c.Request.URL.Path != "/v1/video/generations" {
		return false
	}
	if protocol := strings.TrimSpace(settings.VideoProtocol); protocol != "" && !strings.EqualFold(protocol, dto.VideoProtocolOpenAI) {
		return false
	}
	// A pinned plugin takes precedence over the numeric channel fallback.
	// Other plugins also serve these two public URLs.
	if key != "" {
		return key == "sora" || key == constant.TaskPlatformHJMWan || key == constant.TaskPlatformPromptHubsVideo
	}
	return channelType == constant.ChannelTypeOpenAI || channelType == constant.ChannelTypeSora
}

func taskSubmissionRequestHash(req *http.Request, body io.Reader, openAIVideo bool) (string, error) {
	digest := sha256.New()
	contentType := req.Header.Get("Content-Type")
	var boundary string
	if openAIVideo {
		// Distinguish a protocol change without modifying existing H3 hashes.
		_, _ = io.WriteString(digest, "openai-video\x00"+req.URL.RawQuery+"\x00")
		if mediaType, params, err := mime.ParseMediaType(contentType); err == nil && mediaType == gin.MIMEMultipartPOSTForm {
			boundary = params["boundary"]
			if boundary == "" {
				return "", errors.New("missing video form boundary")
			}
			delete(params, "boundary")
			contentType = mime.FormatMediaType(mediaType, params)
		}
	}
	_, _ = io.WriteString(digest, req.Method+"\x00"+req.URL.Path+"\x00"+contentType+"\x00")
	if boundary == "" {
		if _, err := io.Copy(digest, body); err != nil {
			return "", err
		}
		return fmt.Sprintf("%x", digest.Sum(nil)), nil
	}

	// SDK retries can generate a new multipart boundary. Hash each ordered
	// part's headers and contents without buffering uploaded reference files.
	form := multipart.NewReader(body, boundary)
	for {
		part, err := form.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		// Header.Write sorts names even when the MIME parser populated a map.
		if err := http.Header(part.Header).Write(digest); err != nil {
			return "", err
		}
		_, _ = io.WriteString(digest, "\r\n")
		partDigest := sha256.New()
		if _, err := io.Copy(partDigest, part); err != nil {
			return "", err
		}
		_, _ = digest.Write(partDigest.Sum(nil))
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func submissionBodyHash(c *gin.Context, isOpenAIVideo bool) (string, *taskdto.TaskError) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		status := http.StatusBadRequest
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		return "", service.TaskErrorWrapperLocal(err, "read_request_body_failed", status)
	}
	reader, err := storage.NewReader()
	if err != nil {
		return "", service.TaskErrorWrapperLocal(err, "read_request_body_failed", http.StatusBadRequest)
	}
	requestHash, copyErr := taskSubmissionRequestHash(c.Request, reader, isOpenAIVideo)
	closeErr := reader.Close()
	if copyErr != nil {
		return "", service.TaskErrorWrapperLocal(copyErr, "read_request_body_failed", http.StatusBadRequest)
	}
	if closeErr != nil {
		return "", service.TaskErrorWrapperLocal(closeErr, "read_request_body_failed", http.StatusBadRequest)
	}
	return requestHash, nil
}

// LookupImageSubmission recovers a lost client receipt without a POST or
// a current channel binding. It cannot authorize generation with spent credit.
func LookupImageSubmission(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len([]rune(key)) > 200 {
		videoProxyError(c, http.StatusBadRequest, "invalid_request", "A valid Idempotency-Key is required")
		return
	}
	submission, err := model.FindImageSubmission(c.GetInt("id"), c.GetInt("token_id"), key)
	if err != nil {
		videoProxyError(c, http.StatusServiceUnavailable, "task_idempotency_failed", "Unable to check image submission")
		return
	}
	if submission == nil {
		videoProxyError(c, http.StatusNotFound, "not_found", "Image submission not found")
		return
	}
	if !submission.Completed() {
		c.Header("Retry-After", "5")
		videoProxyError(c, http.StatusConflict, "idempotency_unconfirmed", "Image submission not yet confirmed. Do not resubmit.")
		return
	}
	task, found, err := model.GetByTaskId(c.GetInt("id"), submission.TaskID)
	if err != nil {
		videoProxyError(c, http.StatusServiceUnavailable, "task_idempotency_failed", "Unable to read image submission")
		return
	}
	if !found || !middleware.CanReadPromptHubsImage(c, task) {
		videoProxyError(c, http.StatusNotFound, "not_found", "Image submission not found")
		return
	}
	c.JSON(http.StatusOK, service.PublicImageReceipt(task))
}

// LookupVideoSubmission lets a disconnected client recover an existing
// public task ID without retaining signed reference URLs or resending a POST.
func LookupVideoSubmission(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len([]rune(key)) > 200 {
		videoProxyError(c, http.StatusBadRequest, "invalid_request", "A valid Idempotency-Key is required")
		return
	}
	submission, err := model.FindVideoSubmission(c.GetInt("id"), c.GetInt("token_id"), key)
	if err != nil {
		videoProxyError(c, http.StatusServiceUnavailable, "task_idempotency_failed", "Unable to check video submission")
		return
	}
	if submission == nil {
		videoProxyError(c, http.StatusNotFound, "not_found", "Video submission not found")
		return
	}
	if !submission.Completed() {
		c.Header("Retry-After", "3")
		videoProxyError(c, http.StatusConflict, "idempotency_unconfirmed", "Video submission not yet confirmed")
		return
	}
	task := videoSubmissionTask(c, submission)
	if task != nil {
		c.JSON(http.StatusOK, task.ToOpenAIVideo())
	}
}

// ReplayVideoSubmission runs after canonical model spelling is resolved but
// before the controller needs a live upstream channel or any new quota.
func ReplayVideoSubmission(c *gin.Context) {
	value, found := c.Get(middleware.VideoSubmissionReceipt)
	if !found {
		c.Next()
		return
	}
	c.Abort()
	c.Header("Cache-Control", "private, no-store")
	submission := value.(*model.TaskSubmission)
	task := videoSubmissionTask(c, submission)
	if task == nil {
		return
	}
	isFlux := task.Platform == constant.TaskPlatformFluxPortVideo
	hash, hashErr := submissionBodyHash(c, !isFlux)
	if hashErr != nil {
		respondTaskSubmissionError(c, hashErr)
		return
	}
	// An explicit switch of the original channel to/from H3 still conflicts.
	// Removed or disabled channels must not strand a paid-for receipt.
	ch, channelErr := model.GetChannelById(submission.ChannelID, false)
	if _, err := model.RecordExist(channelErr); err != nil {
		videoProxyError(c, http.StatusServiceUnavailable, "task_idempotency_failed", "Unable to check video protocol")
		return
	}
	if hash != submission.RequestHash || (ch != nil && ch.Status == common.ChannelStatusEnabled &&
		model.IsFluxPortVideoChannel(ch.Type, ch.TaskProtocolSettings()) != isFlux) {
		respondTaskSubmissionError(c, service.TaskErrorWrapperLocal(errors.New("Idempotency-Key is already bound to a different request"), "idempotency_conflict", http.StatusConflict))
		return
	}
	c.Header("Idempotency-Key", strings.TrimSpace(c.GetHeader("Idempotency-Key")))
	writeVideoSubmissionReceipt(c, task)
}

func videoSubmissionTask(c *gin.Context, submission *model.TaskSubmission) *model.Task {
	task, found, err := model.GetByTaskId(c.GetInt("id"), submission.TaskID)
	if err != nil {
		videoProxyError(c, http.StatusServiceUnavailable, "task_idempotency_failed", "Unable to read video submission")
		return nil
	}
	if !found || task.PrivateData.TokenId != c.GetInt("token_id") {
		videoProxyError(c, http.StatusGone, "idempotent_task_gone", "Video task is no longer available")
		return nil
	}
	limits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
	if common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) && !middleware.TokenModelLimitAllows(limits, task.Properties.OriginModelName) {
		videoProxyError(c, http.StatusForbidden, "permission_denied", "Model not allowed for this token")
		return nil
	}
	return task
}

func writeVideoSubmissionReceipt(c *gin.Context, task *model.Task) {
	if task.Platform == constant.TaskPlatformFluxPortVideo {
		writeFluxPortVideoResponse(c, task)
		return
	}
	var ratios map[string]float64
	if billing := task.PrivateData.BillingContext; billing != nil {
		ratios = billing.OtherRatios
	}
	writeTaskRatioHeader(c, ratios)
	writeHostTaskReceipt(c, task, task.Properties.OriginModelName, task.Status.ToVideoStatus())
}
