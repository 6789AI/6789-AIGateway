package model

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type TaskStatus string

func (t TaskStatus) ToVideoStatus() string {
	var status string
	switch t {
	case TaskStatusNotStart, TaskStatusQueued, TaskStatusSubmitted:
		status = dto.VideoStatusQueued
	case TaskStatusInProgress:
		status = dto.VideoStatusInProgress
	case TaskStatusSuccess:
		status = dto.VideoStatusCompleted
	case TaskStatusFailure:
		status = dto.VideoStatusFailed
	default:
		status = dto.VideoStatusUnknown // Default fallback
	}
	return status
}

const (
	TaskStatusNotStart   TaskStatus = "NOT_START"
	TaskStatusSubmitted             = "SUBMITTED"
	TaskStatusQueued                = "QUEUED"
	TaskStatusInProgress            = "IN_PROGRESS"
	TaskStatusFailure               = "FAILURE"
	TaskStatusSuccess               = "SUCCESS"
	TaskStatusUnknown               = "UNKNOWN"
)

// TaskRefundLegacyCutoff separates tasks created before timeout refunds were
// introduced. Those legacy tasks are failed without an automatic refund.
const TaskRefundLegacyCutoff int64 = 1771718400 // 2026-02-22 00:00:00 UTC

type Task struct {
	ID         int64                 `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt  int64                 `json:"created_at" gorm:"index"`
	UpdatedAt  int64                 `json:"updated_at"`
	TaskID     string                `json:"task_id" gorm:"type:varchar(191);index"` // 第三方id，不一定有/ song id\ Task id
	Platform   constant.TaskPlatform `json:"platform" gorm:"type:varchar(30);index"` // 平台
	UserId     int                   `json:"user_id" gorm:"index"`
	Group      string                `json:"group" gorm:"type:varchar(50)"` // 修正计费用
	ChannelId  int                   `json:"channel_id" gorm:"index"`
	Quota      int                   `json:"quota"`
	Action     string                `json:"action" gorm:"type:varchar(40);index"` // 任务类型, song, lyrics, description-mode
	Status     TaskStatus            `json:"status" gorm:"type:varchar(20);index"` // 任务状态
	FailReason string                `json:"fail_reason"`
	SubmitTime int64                 `json:"submit_time" gorm:"index"`
	StartTime  int64                 `json:"start_time" gorm:"index"`
	FinishTime int64                 `json:"finish_time" gorm:"index"`
	// Only a newly failed task can carry this marker. A zero target means a
	// full refund. NULL leaves historical and already settled failures alone.
	PendingSettlementQuota *int       `json:"-" gorm:"index"`
	NextPollAt             int64      `json:"-"`
	Progress               string     `json:"progress" gorm:"type:varchar(20);index"`
	Properties             Properties `json:"properties" gorm:"type:json"`
	Username               string     `json:"username,omitempty" gorm:"-"`
	// 禁止返回给用户，内部可能包含key等隐私信息
	PrivateData TaskPrivateData `json:"-" gorm:"column:private_data;type:json"`
	Data        json.RawMessage `json:"data" gorm:"type:json"`
}

func (t *Task) SetData(data any) {
	b, _ := common.Marshal(data)
	t.Data = json.RawMessage(b)
}

func (t *Task) GetData(v any) error {
	return common.Unmarshal(t.Data, &v)
}

type Properties struct {
	Input             string `json:"input"`
	UpstreamModelName string `json:"upstream_model_name,omitempty"`
	OriginModelName   string `json:"origin_model_name,omitempty"`
}

func (m *Properties) Scan(val any) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		*m = Properties{}
		return nil
	}
	return common.Unmarshal(bytesValue, m)
}

func (m Properties) Value() (driver.Value, error) {
	if m == (Properties{}) {
		return nil, nil
	}
	// 必须返回 string 而非 []byte:PG simple protocol 下 []byte 按 bytea 编码,
	// 写 json 列会触发 SQLSTATE 22P02。
	b, err := common.Marshal(m)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Pre-rc.53 SQLite readers only decode []byte. Keep those two task columns
// as blobs on SQLite, while PostgreSQL simple protocol must bind JSON as text.
func taskJSONValue(db *gorm.DB, v driver.Valuer) clause.Expr {
	value, err := v.Value()
	if err != nil {
		db.AddError(err)
		return gorm.Expr("NULL")
	}
	if db.Dialector.Name() == "sqlite" {
		return gorm.Expr("CAST(? AS BLOB)", value)
	}
	return gorm.Expr("?", value)
}

func (m Properties) GormValue(_ context.Context, db *gorm.DB) clause.Expr {
	return taskJSONValue(db, m)
}

type TaskPrivateData struct {
	Key            string             `json:"key,omitempty"`
	UpstreamTaskID string             `json:"upstream_task_id,omitempty"` // 上游真实 task ID
	ResultURL      string             `json:"result_url,omitempty"`       // 任务成功后的结果 URL（视频地址等）
	PollingConfig  *TaskPollingConfig `json:"polling_config,omitempty"`
	// Execution records safe, immutable request provenance. It lives next to
	// other private task state so public task DTOs cannot expose it by accident.
	Execution *TaskExecutionSnapshot `json:"execution,omitempty"`
	// 计费上下文：用于异步退款/差额结算（轮询阶段读取）
	BillingSource  string              `json:"billing_source,omitempty"`  // "wallet" 或 "subscription"
	SubscriptionId int                 `json:"subscription_id,omitempty"` // 订阅 ID，用于订阅退款
	TokenId        int                 `json:"token_id,omitempty"`        // 令牌 ID，用于令牌额度退款
	NodeName       string              `json:"node_name,omitempty"`       // 发起任务的节点名，轮询结算阶段据此归属日志而非最后查询节点
	BillingContext *TaskBillingContext `json:"billing_context,omitempty"` // 计费参数快照（用于轮询阶段重新计算）
	// PromotionRequestId keeps an activity-use reservation alive until an
	// asynchronous task reaches a terminal state.
	PromotionRequestId string `json:"promotion_request_id,omitempty"`
	PromotionFreeUsage bool   `json:"promotion_free_usage,omitempty"`
	// ResponsesBackground records that the openai_responses create request
	// asked for background:true. Every task is durable and survives client
	// disconnect regardless; this only echoes the protocol-level request
	// attribute back on retrieval snapshots.
	ResponsesBackground bool `json:"responses_background,omitempty"`
	// PluginState is plugin-owned cross-round data. Unlike Task.Data it is
	// only replaced when a hook explicitly returns state.
	PluginState json.RawMessage `json:"plugin_state,omitempty"`
	// PollFailures counts consecutive unrecognized or transient poll outcomes.
	PollFailures int `json:"poll_failures,omitempty"`
	// ResultDiscarded marks an immediate result delivered inline by openai_image
	// or a route with retainResult: false. Retrieval treats the task as missing.
	ResultDiscarded bool `json:"result_discarded,omitempty"`
	// CredentialAccount is the account of the plugin credential that
	// submitted the task, which polls the task and fetches its content.
	CredentialAccount string `json:"credential_account,omitempty"`
	// RequestPlugins is set when a request plugin instance may report the
	// task: the task reports once, at its final state.
	RequestPlugins *TaskRequestPlugins `json:"request_plugins,omitempty"`
}

// TaskRequestPlugins is what the report of a task needs from its
// submission. The request id and path are in Execution; the model, group,
// user, channel and token are on the task.
type TaskRequestPlugins struct {
	// Instances are the ids of the report instances that matched.
	Instances   []string `json:"instances"`
	Format      string   `json:"format"`
	ChannelType int      `json:"channel_type,omitempty"`
	Attempt     int      `json:"attempt,omitempty"`
	Username    string   `json:"username,omitempty"`
	TokenName   string   `json:"token_name,omitempty"`
	// StartedAt is when the submission started, in Unix milliseconds.
	StartedAt int64 `json:"started_at"`
	// Request is the client body as a report shows it, inline media
	// replaced by references; null when it is not JSON or too large.
	Request json.RawMessage           `json:"request,omitempty"`
	Media   []jsplugin.TransformMedia `json:"media,omitempty"`
	// Record is the submission's public record.
	Record []commonRelay.RequestPluginRecord `json:"record,omitempty"`
}

type TaskExecutionSnapshot struct {
	// Preserve the original response shape across channel changes. Historical
	// receipts without this field use the endpoint detected on the retry.
	OpenAIVideoReceipt *bool               `json:"openai_video_receipt,omitempty"`
	RequestID          string              `json:"request_id,omitempty"`
	RequestPath        string              `json:"request_path,omitempty"`
	TaskPlugin         *TaskPluginSnapshot `json:"task_plugin,omitempty"`
}

// TaskPluginSnapshot contains credential-free identity only. Plugin source,
// request/response payloads, and channel secrets must never be added here.
type TaskPluginSnapshot struct {
	Key        string                    `json:"key"`
	Name       string                    `json:"name"`
	Version    string                    `json:"version"`
	Author     *TaskPluginAuthorSnapshot `json:"author,omitempty"`
	APIVersion int                       `json:"api_version"`
	Generation uint64                    `json:"generation"`
}

type TaskPluginAuthorSnapshot struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type TaskPollingConfig struct {
	URL           string              `json:"url,omitempty"`
	Headers       map[string][]string `json:"headers,omitempty"`
	VideoProtocol string              `json:"video_protocol,omitempty"`
	// Prompt Hubs keeps the original transport and static header templates
	// alongside its endpoint. The selected key lives only in TaskPrivateData.
	Transport      *dto.ChannelSettings `json:"transport,omitempty"`
	HeaderOverride map[string]any       `json:"header_override,omitempty"`
}

// HasUnsupportedVideoProtocol prevents dispatching a stored task through a
// different protocol after its original adapter has been removed.
func (t *Task) HasUnsupportedVideoProtocol() bool {
	cfg := t.PrivateData.PollingConfig
	return cfg != nil && !IsSupportedVideoProtocol(cfg.VideoProtocol)
}

const TaskBillingContextVersion = 1

// TaskBillingContext 记录任务提交时的计费参数，以便轮询阶段可以重新计算额度。
type TaskBillingContext struct {
	Version            int                          `json:"version,omitempty"`              // 快照版本，用于区分历史不完整数据和显式零倍率
	ModelPrice         float64                      `json:"model_price,omitempty"`          // 模型单价
	GroupRatio         float64                      `json:"group_ratio,omitempty"`          // 分组倍率
	ModelRatio         float64                      `json:"model_ratio,omitempty"`          // 模型倍率
	OtherRatios        map[string]float64           `json:"other_ratios,omitempty"`         // 附加倍率（时长、分辨率等）
	OriginModelName    string                       `json:"origin_model_name,omitempty"`    // 模型名称，必须为OriginModelName
	PerCallBilling     bool                         `json:"per_call_billing,omitempty"`     // 按次计费：跳过轮询阶段的 token 差额结算
	MultiplyByDuration *bool                        `json:"multiply_by_duration,omitempty"` // 按次计费是否应用 seconds；nil 表示兼容旧任务并启用
	ResolutionPrice    bool                         `json:"resolution_price,omitempty"`
	VideoResolution    string                       `json:"video_resolution,omitempty"`
	ApplyBillingRatios *bool                        `json:"apply_billing_ratios,omitempty"` // 是否应用任务倍率；nil 表示兼容旧任务并启用
	TieredSnapshot     *billingexpr.BillingSnapshot `json:"tiered_snapshot,omitempty"`
}

// ResultRetrievable reports whether retrieval surfaces (native query routes,
// protocol retrieve endpoints, artifact projection) may serve this task.
func (t *Task) ResultRetrievable() bool {
	return !t.PrivateData.ResultDiscarded
}

// GetUpstreamTaskID 获取上游真实 task ID（用于与 provider 通信）
// 旧数据没有 UpstreamTaskID 时，TaskID 本身就是上游 ID
func (t *Task) GetUpstreamTaskID() string {
	if t.PrivateData.UpstreamTaskID != "" {
		return t.PrivateData.UpstreamTaskID
	}
	return t.TaskID
}

// GetResultURL 获取任务结果 URL（视频地址等）
// 新数据存在 PrivateData.ResultURL 中；旧数据回退到 FailReason（历史兼容）
func (t *Task) GetResultURL() string {
	if t.Platform == constant.TaskPlatformPromptHubsImage {
		return ""
	}
	if t.PrivateData.ResultURL != "" {
		if t.Status == TaskStatusFailure && common.PublicErrorText(t.PrivateData.ResultURL) != t.PrivateData.ResultURL {
			return ""
		}
		return t.PrivateData.ResultURL
	}
	if t.HasLegacyResultURL() {
		return t.FailReason
	}
	return ""
}

// Older successful tasks use FailReason for their result URL.
func (t *Task) HasLegacyResultURL() bool {
	if t.Status == TaskStatusFailure {
		return false
	}
	scheme, rest, ok := strings.Cut(strings.TrimSpace(t.FailReason), ":")
	return ok && (strings.EqualFold(scheme, "data") || strings.HasPrefix(rest, "//") &&
		(strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "http")))
}

// A polling snapshot or result URL alone is not proof of a public video.
// Images, audio and 3D jobs also store those fields.
func (t *Task) IsNonVideoTask() bool {
	switch t.Platform {
	case constant.TaskPlatformSuno, constant.TaskPlatformMidjourney, constant.TaskPlatformAsyncImageAli,
		constant.TaskPlatformAsyncImageNewAPI, constant.TaskPlatformPromptHubsImage, constant.TaskPlatformFluxPort, constant.TaskPlatformTripo3D:
		return true
	}
	return t.Action == constant.TaskActionImageGenerate
}

func (t *Task) IsLegacyVideo() bool {
	if t.PrivateData.Execution != nil || t.IsNonVideoTask() || t.ProtectsVideoProvider() {
		return false
	}
	switch constant.NormalizeTaskAction(t.Action) {
	case constant.TaskActionImageToVideo, constant.TaskActionTextToVideo, constant.TaskActionFirstTailToVideo,
		constant.TaskActionReferenceToVideo, constant.TaskActionRemix:
		return true
	case "":
		// Early Sora records could omit the action or channel type.
		return t.Platform == "" || string(t.Platform) == strconv.Itoa(constant.ChannelTypeSora) ||
			string(t.Platform) == strconv.Itoa(constant.ChannelTypeOpenAI)
	default:
		return false
	}
}

// Public video links predate keyed plugins. A named plugin must use the
// authenticated artifact path unless it implements the H3 public link contract.
func (t *Task) AllowsPublicVideoContent() bool {
	if t.Platform == constant.TaskPlatformFluxPortVideo {
		return true
	}
	if !t.IsLegacyVideo() {
		return false
	}
	if t.Platform == "" {
		return t.Action != "" || t.Status != TaskStatusSuccess
	}
	channelType, err := strconv.Atoi(string(t.Platform))
	return err == nil && channelType > 0
}

func (t *Task) IsUpstreamQuotaFailure() bool {
	return t.Status == TaskStatusFailure && common.IsQuotaError(t.FailReason, string(t.Data))
}

// VideoPlatform also recognizes historical rows where the platform was stored
// as a channel type but the execution snapshot identifies a protected video plugin.
func (t *Task) VideoPlatform() constant.TaskPlatform {
	exec := t.PrivateData.Execution
	if exec != nil && exec.TaskPlugin != nil {
		if p := constant.TaskPlatform(exec.TaskPlugin.Key); p.ProtectsVideoProvider() {
			return p
		}
	}
	return t.Platform
}

func (t *Task) IsHJMVideo() bool {
	return t.VideoPlatform().IsHJMVideo()
}

func (t *Task) ProtectsVideoProvider() bool {
	return t.VideoPlatform().ProtectsVideoProvider()
}

// Resolve the model from the saved plugin and mapping. A public alias must
// never grant another provider access to Prompt Hubs delivery or callbacks.
func (t *Task) promptHubsModel() string {
	if t.VideoPlatform() != constant.TaskPlatformPromptHubsVideo {
		return ""
	}
	if name := t.Properties.UpstreamModelName; name != "" {
		return name
	}
	return t.Properties.OriginModelName
}

func (t *Task) IsPromptHubsS25() bool {
	return t.promptHubsModel() == constant.PromptHubsS25Model
}

func (t *Task) IsPromptHubsSeedance() bool {
	return constant.IsPromptHubsSeedanceModel(t.promptHubsModel())
}

// PromptHubsMediaSource returns a private delivery URL. Only the authenticated
// gateway artifact path may appear in public receipts.
func (t *Task) PromptHubsMediaSource(artifactKey string) string {
	if !t.IsPromptHubsSeedance() || t.Status != TaskStatusSuccess || !t.ResultRetrievable() {
		return ""
	}
	var state struct {
		Requested bool   `json:"returnLastFrame"`
		FrameURL  string `json:"lastFrameUrl"`
		VideoURL  string `json:"videoUrl"`
	}
	if common.Unmarshal(t.PrivateData.PluginState, &state) != nil {
		return ""
	}
	var source string
	switch {
	case artifactKey == "last_frame" && state.Requested:
		source = state.FrameURL
	case artifactKey == "video":
		source = state.VideoURL
	}
	if source == "" || len(source) > 16<<10 {
		return ""
	}
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return ""
	}
	return source
}

// PublicProgress only accepts the percentage generated by the video plugins.
func (t *Task) PublicProgress() string {
	if !t.ProtectsVideoProvider() && t.Platform != constant.TaskPlatformPromptHubsImage {
		return t.Progress
	}
	value := strings.TrimSuffix(t.Progress, "%")
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > 100 || strconv.Itoa(n) != value {
		return ""
	}
	return t.Progress
}

// RequiresVideoReceiptRedaction uses the saved plugin identity. Public model
// aliases alone must never change another provider's response contract.
func (t *Task) RequiresVideoReceiptRedaction() bool {
	if t.ProtectsVideoProvider() {
		return true
	}
	exec := t.PrivateData.Execution
	return constant.IsSD25VideoModel(t.Properties.UpstreamModelName) && !t.IsNonVideoTask() &&
		exec != nil && exec.TaskPlugin != nil && exec.TaskPlugin.Key == "sora" &&
		(exec.RequestPath == "/v1/videos" || exec.RequestPath == "/v1/video/generations")
}

func (t *Task) PublicFailReason() string {
	if t.Platform == constant.TaskPlatformPromptHubsImage {
		if t.Status == TaskStatusFailure {
			return "Image generation failed. Contact support with your task ID."
		}
		return ""
	}
	if t.Status == TaskStatusFailure && t.RequiresVideoReceiptRedaction() {
		return "Video generation failed. Check the prompt and reference media, or contact support with your task ID."
	}
	if t.ProtectsVideoProvider() {
		return ""
	}
	if t.Status == TaskStatusSuccess && t.HasLegacyResultURL() {
		return t.FailReason
	}
	return common.PublicErrorText(t.FailReason)
}

func (t *Task) PublicData() json.RawMessage {
	// The host builds a separate receipt for protected video tasks. Never
	// return the provider payload to a caller that forgot that projection.
	if t.RequiresVideoReceiptRedaction() || t.Platform == constant.TaskPlatformPromptHubsImage {
		return nil
	}
	return t.DiagnosticData()
}

func (t *Task) DiagnosticData() json.RawMessage {
	if t.Status == TaskStatusFailure && len(t.Data) > 0 {
		return json.RawMessage(common.PublicErrorFieldsJSON(string(t.Data)))
	}
	return t.Data
}

// GenerateTaskID 生成对外暴露的 task_xxxx 格式 ID
func GenerateTaskID() string {
	key, _ := common.GenerateRandomCharsKey(32)
	return "task_" + key
}

func (p TaskPrivateData) GormValue(_ context.Context, db *gorm.DB) clause.Expr {
	return taskJSONValue(db, p)
}

func (p *TaskPrivateData) Scan(val any) error {
	bytesValue := jsonScanBytes(val)
	*p = TaskPrivateData{}
	if len(bytesValue) == 0 {
		return nil
	}
	return common.Unmarshal(bytesValue, p)
}

func (p TaskPrivateData) Value() (driver.Value, error) {
	if p.ResultDiscarded {
		// A plugin can return the inline image itself as the result URL.
		// The submit presenter and report still have the in-memory result.
		p.ResultURL = ""
	}
	b, err := common.Marshal(p)
	if err != nil {
		return nil, err
	}
	// Omit only an empty snapshot. A polling or promotion reference alone
	// is sufficient to recover a legacy task.
	if bytes.Equal(b, []byte("{}")) {
		return nil, nil
	}
	return string(b), nil
}

// SyncTaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type SyncTaskQueryParams struct {
	Platform       constant.TaskPlatform
	ChannelID      string
	TaskID         string
	UserID         string
	Action         string
	Status         string
	StartTimestamp int64
	EndTimestamp   int64
	UserIDs        []int
}

func InitTask(platform constant.TaskPlatform, relayInfo *commonRelay.RelayInfo) *Task {
	properties := Properties{}
	privateData := TaskPrivateData{}
	if relayInfo != nil {
		privateData.PromotionFreeUsage = relayInfo.PromotionFreeUsage
	}
	if relayInfo != nil && relayInfo.ChannelMeta != nil {
		if relayInfo.ChannelMeta.ChannelIsMultiKey ||
			platform.IsFluxPort() ||
			platform == constant.TaskPlatformAsyncImageAli ||
			platform == constant.TaskPlatformAsyncImageNewAPI ||
			platform == constant.TaskPlatformPromptHubsImage ||
			platform == constant.TaskPlatformPromptHubsVideo ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeGemini ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeVertexAi ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeNewAPI {
			privateData.Key = relayInfo.ChannelMeta.ApiKey
		}
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeTaskPlugin {
			if credential, ok := jsplugin.ParseCredential(relayInfo.ChannelMeta.ApiKey); ok {
				privateData.CredentialAccount = credential.AccountID
			}
		}
		if relayInfo.UpstreamModelName != "" {
			properties.UpstreamModelName = relayInfo.UpstreamModelName
		}
		if relayInfo.OriginModelName != "" {
			properties.OriginModelName = relayInfo.OriginModelName
		}
	}

	// 使用预生成的公开 ID（如果有），否则新生成
	taskID := ""
	if relayInfo.TaskRelayInfo != nil && relayInfo.TaskRelayInfo.PublicTaskID != "" {
		taskID = relayInfo.TaskRelayInfo.PublicTaskID
	} else {
		taskID = GenerateTaskID()
	}

	t := &Task{
		TaskID:      taskID,
		UserId:      relayInfo.UserId,
		Group:       relayInfo.UsingGroup,
		SubmitTime:  time.Now().Unix(),
		Status:      TaskStatusNotStart,
		Progress:    "0%",
		ChannelId:   relayInfo.ChannelId,
		Platform:    platform,
		Properties:  properties,
		PrivateData: privateData,
	}
	return t
}

func TaskGetAllUserTask(userId int, startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB.Where("user_id = ?", userId)

	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	// Task lists never render the persisted upstream snapshot; the dashboard
	// loads media through the artifacts endpoint instead.
	err = query.Omit("data").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func TaskGetAllTasks(startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Omit("data").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

// unfinishedTasks keeps tasks whose status is neither FAILURE nor SUCCESS.
// It writes the condition as the ranges around the two terminal statuses
// (FAILURE sorts before SUCCESS), so the database reads only unfinished rows
// from the status index instead of scanning every finished task.
func unfinishedTasks(tx *gorm.DB) *gorm.DB {
	return tx.Where("status < ? OR (status > ? AND status < ?) OR status > ?",
		TaskStatusFailure, TaskStatusFailure, TaskStatusSuccess, TaskStatusSuccess)
}

func GetTimedOutUnfinishedTasks(cutoffUnix int64, limit int) []*Task {
	var tasks []*Task
	err := DB.Scopes(unfinishedTasks).
		Where("submit_time < ?", cutoffUnix).
		Order("submit_time").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// Tripo3DReplayAllowed is checked only on explicit, identical client retries.
// A timeout or an uncertain status alone never authorizes a second submission.
func (t *Task) Tripo3DReplayAllowed() bool {
	if t.Platform != constant.TaskPlatformTripo3D || t.Status == TaskStatusSuccess || t.Status == TaskStatusFailure {
		return false
	}
	var receipt struct {
		Retry bool `json:"retry_same_request"`
	}
	return common.Unmarshal(t.Data, &receipt) == nil && receipt.Retry
}

// ClaimTripo3DReplay consumes the retry instruction before sending anything.
// A new instruction must come from a subsequent poll, even on a network error.
func (t *Task) ClaimTripo3DReplay() (bool, error) {
	if !t.Tripo3DReplayAllowed() {
		return false, nil
	}
	next := max(t.NextPollAt+1, time.Now().Unix()+5)
	receipt := json.RawMessage(`{"status":"submitting"}`)
	result := DB.Model(&Task{}).Where("id = ? AND status = ?", t.ID, t.Status).
		Where(taskPollDeadlineMatch, t.NextPollAt).
		Updates(map[string]any{"next_poll_at": next, "data": receipt})
	if result.Error != nil || result.RowsAffected != 1 {
		return false, result.Error
	}
	t.NextPollAt, t.Data = next, receipt
	return true, nil
}

func GetAllUnFinishSyncTasks(limit int) []*Task {
	var tasks []*Task
	var err error
	// Upstream progress can reach 100% before the task enters a terminal state.
	err = DB.Scopes(unfinishedTasks).Where("next_poll_at IS NULL OR next_poll_at <= ?", time.Now().Unix()).Limit(limit).Order("id").Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// A failed task no longer participates in upstream polling. Only explicit
// settlement targets saved by the terminal CAS can wake the billing retry.
func pendingTaskSettlements(tx *gorm.DB) *gorm.DB {
	return tx.Where("pending_settlement_quota IS NOT NULL AND status = ?", TaskStatusFailure)
}

func PendingTaskSettlements(limit int) ([]*Task, error) {
	var tasks []*Task
	err := DB.Scopes(pendingTaskSettlements).Order("updated_at, id").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// FinishSettlement also handles zero-cost tasks and idempotent retries after a
// crash between the funding transaction and this acknowledgement. Rotate a
// failing row behind older ones so it cannot starve the rest of the queue.
func (t *Task) FinishSettlement(done bool) error {
	if t.ID == 0 || t.PendingSettlementQuota == nil {
		return nil
	}
	target := *t.PendingSettlementQuota
	query := DB.Model(&Task{}).Where("id = ? AND status = ? AND pending_settlement_quota = ?", t.ID, TaskStatusFailure, target)
	if !done {
		return query.UpdateColumn("updated_at", time.Now().Unix()).Error
	}
	return query.Where("quota = ?", target).UpdateColumn("pending_settlement_quota", nil).Error
}

// HasUnfinishedSyncTasks gates the async task scheduler. Keep both lookups
// indexable even when virtually every historical task is terminal.
func HasUnfinishedSyncTasks() bool {
	var id int64
	for _, scope := range []func(*gorm.DB) *gorm.DB{unfinishedTasks, pendingTaskSettlements} {
		if err := DB.Model(&Task{}).Scopes(scope).Limit(1).Pluck("id", &id).Error; err == nil && id != 0 {
			return true
		}
	}
	return false
}

func GetByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

// GetUniqueByOnlyTaskId resolves a public task identifier only when exactly one
// row owns it. Historical task identifiers were not globally unique, so
// capability-based reads must fail closed instead of selecting an arbitrary
// tenant's row.
func GetUniqueByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var tasks []*Task
	if err := DB.Where("task_id = ?", taskId).Order("id").Limit(2).Find(&tasks).Error; err != nil {
		return nil, false, err
	}
	if len(tasks) != 1 {
		return nil, false, nil
	}
	return tasks[0], true, nil
}

func GetByTaskId(userId int, taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("user_id = ? and task_id = ?", userId, taskId).
		First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

// GetTaskByPublicID resolves a task for its permanent public content URL.
func GetTaskByPublicID(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	err := DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, nil
}

func GetByTaskIdsForPlatforms(userID int, platforms []constant.TaskPlatform, taskIDs []string) ([]*Task, error) {
	if len(platforms) == 0 || len(taskIDs) == 0 {
		return nil, nil
	}
	var tasks []*Task
	err := DB.
		Where("user_id = ? AND platform IN ? AND task_id IN ?", userID, platforms, taskIDs).
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

// GetTaskForProtocolObservation reloads one public task through the ownership
// boundary used by long-lived plugin protocol observers. A missing task,
// foreign user, and wrong plugin platform are deliberately indistinguishable.
func GetTaskForProtocolObservation(ctx context.Context, userID int, platform constant.TaskPlatform, taskID string) (*Task, bool, error) {
	if taskID == "" {
		return nil, false, nil
	}
	var task Task
	err := DB.WithContext(ctx).
		Where("user_id = ? AND platform = ? AND task_id = ?", userID, platform, taskID).
		First(&task).Error
	exists, err := RecordExist(err)
	if err != nil || !exists {
		return nil, exists, err
	}
	return &task, true, nil
}

func (Task *Task) Insert() error {
	return Task.InsertWithContext(context.Background())
}

// InsertWithContext creates the row. omitColumns are left out of the INSERT
// (for example "data" when the submit route discards the upstream snapshot)
// while the in-memory task keeps its values for presentation.
func (Task *Task) InsertWithContext(ctx context.Context, omitColumns ...string) error {
	tx := DB.WithContext(ctx)
	if len(omitColumns) > 0 {
		tx = tx.Omit(omitColumns...)
	}
	return tx.Create(Task).Error
}

type taskSnapshot struct {
	Status       TaskStatus
	Progress     string
	StartTime    int64
	FinishTime   int64
	NextPollAt   int64
	FailReason   string
	ResultURL    string
	Data         json.RawMessage
	PluginState  json.RawMessage
	PollFailures int
}

func (s taskSnapshot) Equal(other taskSnapshot) bool {
	return s.Status == other.Status &&
		s.Progress == other.Progress &&
		s.StartTime == other.StartTime &&
		s.FinishTime == other.FinishTime &&
		s.NextPollAt == other.NextPollAt &&
		s.FailReason == other.FailReason &&
		s.ResultURL == other.ResultURL &&
		bytes.Equal(s.Data, other.Data) &&
		bytes.Equal(s.PluginState, other.PluginState) &&
		s.PollFailures == other.PollFailures
}

func (t *Task) Snapshot() taskSnapshot {
	return taskSnapshot{
		Status:       t.Status,
		Progress:     t.Progress,
		StartTime:    t.StartTime,
		FinishTime:   t.FinishTime,
		NextPollAt:   t.NextPollAt,
		FailReason:   t.FailReason,
		ResultURL:    t.PrivateData.ResultURL,
		Data:         t.Data,
		PluginState:  t.PrivateData.PluginState,
		PollFailures: t.PrivateData.PollFailures,
	}
}

func (Task *Task) Update() error {
	var err error
	err = DB.Save(Task).Error
	return err
}

// SettleQuota changes the durable reservation and its funding in one transaction.
// A stale retry that sees the same final amount succeeds without another payment,
// cache update, usage adjustment, or log. The caller reports usage only if applied.
func (t *Task) SettleQuota(actualQuota, subscriptionID int) (applied bool, err error) {
	if t.Quota < 0 || actualQuota < 0 {
		return false, errors.New("task quota cannot be negative")
	}
	credit := t.Quota - actualQuota
	if credit == 0 {
		return false, nil
	}
	var tokenKey string
	var subscriptionDelta int64
	err = DB.Transaction(func(tx *gorm.DB) error {
		// Some callers settle an in-memory task before insertion. Once persisted,
		// the original quota is the CAS guard for both refunds and adjustments.
		if t.ID > 0 {
			query := tx.Model(&Task{}).Where("id = ? AND user_id = ? AND quota = ?", t.ID, t.UserId, t.Quota)
			if t.PendingSettlementQuota != nil {
				query = query.Where("status = ? AND pending_settlement_quota = ?", TaskStatusFailure, actualQuota)
			} else {
				query = query.Where("pending_settlement_quota IS NULL")
			}
			result := query.Update("quota", actualQuota)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				var current Task
				if err := tx.Select("quota").Where("id = ? AND user_id = ?", t.ID, t.UserId).First(&current).Error; err != nil {
					return err
				}
				if current.Quota != actualQuota {
					return errors.New("task quota changed during settlement")
				}
				return nil
			}
		}

		var fundingErr error
		switch {
		case subscriptionID > 0:
			subscriptionDelta, fundingErr = settleUserSubscriptionDeltaTx(tx, subscriptionID, -int64(credit))
		case credit > 0:
			fundingErr = increaseUserQuotaTx(tx, t.UserId, credit)
		default:
			fundingErr = decreaseUserQuotaTx(tx, t.UserId, -credit)
		}
		if fundingErr != nil {
			return fundingErr
		}
		var tokenErr error
		tokenKey, tokenErr = adjustTaskTokenQuotaTx(tx, t.PrivateData.TokenId, t.UserId, credit)
		if tokenErr != nil {
			return tokenErr
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	t.Quota = actualQuota
	if !applied {
		return false, nil
	}

	if subscriptionID > 0 {
		logUncoveredSubscriptionQuota(subscriptionID, -int64(credit), subscriptionDelta)
	} else if cacheErr := cacheIncrUserQuota(t.UserId, int64(credit)); cacheErr != nil {
		common.SysLog(common.LogText("failed to sync wallet after task settlement: %s", cacheErr.Error()))
	}
	if tokenKey != "" {
		tokenID := t.PrivateData.TokenId
		if common.RedisEnabled {
			if _, cacheErr := cacheApplyTokenQuotaDelta(tokenID, tokenKey, int64(credit)); cacheErr != nil {
				common.SysLog(common.LogText("failed to sync token after task settlement: %s", cacheErr.Error()))
			}
		}
	}
	return true, nil
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus. MySQL commonly
// reports changed rows rather than matched rows, so a same-value no-op update
// can also return false even when the status predicate still matched.
//
// Uses Model().Select("*").Updates() instead of Save() because GORM's Save
// falls back to INSERT ON CONFLICT when the WHERE-guarded UPDATE matches
// zero rows, which silently bypasses the CAS guard.
func (t *Task) UpdateWithStatus(fromStatus TaskStatus) (bool, error) {
	return t.UpdateFromSnapshot(taskSnapshot{Status: fromStatus, NextPollAt: t.NextPollAt})
}

// Tasks created before the scheduler have a NULL deadline. It scans as
// zero, and must match only the first writer observing that same deadline.
const taskPollDeadlineMatch = "COALESCE(next_poll_at, 0) = ?"

// ReschedulePoll preserves the previous result on a transient query error.
// A concurrent poll that already advanced this task always wins.
func (t *Task) ReschedulePoll(from taskSnapshot) error {
	return DB.Model(t).Where("status = ?", from.Status).Where(taskPollDeadlineMatch, from.NextPollAt).
		UpdateColumn("next_poll_at", t.NextPollAt).Error
}

// UpdateFromSnapshot also checks provider-specific poll schedules. Claiming a replay
// changes the receipt without changing status, so a poll that started before
// the claim must not restore the consumed retry instruction or trigger billing.
func (t *Task) UpdateFromSnapshot(from taskSnapshot) (bool, error) {
	query := DB.Model(t).Where("status = ?", from.Status)
	if t.Platform.UsesPollSchedule() {
		query = query.Where(taskPollDeadlineMatch, from.NextPollAt)
		// A replay can complete in the same second as its claim. Never reuse
		// an older deadline, even when the provider shortens Retry-After.
		t.NextPollAt = max(t.NextPollAt, from.NextPollAt+1)
	}
	result := query.Select("*").Updates(t)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// TaskBulkUpdateByID performs an unconditional bulk UPDATE by primary key IDs.
// WARNING: This function has NO CAS (Compare-And-Swap) guard — it will overwrite
// any concurrent status changes. DO NOT use in billing/quota lifecycle flows
// (e.g., timeout, success, failure transitions that trigger refunds or settlements).
// For status transitions that involve billing, use Task.UpdateWithStatus() instead.
func TaskBulkUpdateByID(ids []int64, params map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("id in (?)", ids).
		Updates(params).Error
}

type TaskQuotaUsage struct {
	Mode  string  `json:"mode"`
	Count float64 `json:"count"`
}

// TaskCountAllTasks returns total tasks that match the given query params (admin usage)
func TaskCountAllTasks(queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// TaskCountAllUserTask returns total tasks for given user
func TaskCountAllUserTask(userId int, queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{}).Where("user_id = ?", userId)
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
func (t *Task) ToOpenAIVideo() *dto.OpenAIVideo {
	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = t.TaskID
	openAIVideo.Status = t.Status.ToVideoStatus()
	openAIVideo.Model = t.Properties.OriginModelName
	openAIVideo.SetProgressStr(t.PublicProgress())
	openAIVideo.CreatedAt = t.CreatedAt
	if t.Status == TaskStatusSuccess {
		if t.PromptHubsMediaSource("last_frame") != "" {
			openAIVideo.LastFrameURL = common.GetPointer("/v1/tasks/" + url.PathEscape(t.TaskID) + "/artifacts/last_frame/content")
		}
		if t.FinishTime != 0 {
			openAIVideo.CompletedAt = t.FinishTime
		} else {
			openAIVideo.CompletedAt = t.UpdatedAt
		}
	}
	return openAIVideo
}
