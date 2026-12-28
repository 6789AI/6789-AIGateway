package controller

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newImageIdempotencyContext(t *testing.T, userID, tokenID int) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"model":"midjourney-v8.2","prompt":"test","async":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("Idempotency-Key", "client-operation")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, relaykitdto.ChannelOtherSettings{
		AsyncImageEnabled: true, AsyncImageProvider: relaykitdto.AsyncImageProviderFluxPort,
	})
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	return c, &relaycommon.RelayInfo{
		UserId: userID, TokenId: tokenID, OriginModelName: "midjourney-v8.2",
		RelayMode: relayconstant.RelayModeImageSubmit, TaskRelayInfo: &relaycommon.TaskRelayInfo{},
	}
}

func setupTaskIdempotencyControllerDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	// SQLite :memory: creates a new database for every connection.
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.TaskSubmission{}))
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
	})
}

func TestPrepareFluxPortImageSubmissionIsolatesUsersAndBlocksConcurrentDuplicates(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	c1, info1 := newImageIdempotencyContext(t, 10, 20)
	handled, taskErr := prepareTaskSubmission(c1, info1)
	assert.False(t, handled)
	require.Nil(t, taskErr)
	assert.NotEmpty(t, info1.TaskSubmissionScope)

	cDuplicate, duplicateInfo := newImageIdempotencyContext(t, 10, 20)
	handled, taskErr = prepareTaskSubmission(cDuplicate, duplicateInfo)
	assert.False(t, handled)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusConflict, taskErr.StatusCode)
	assert.Equal(t, "idempotency_in_progress", taskErr.Code)

	cOtherUser, otherInfo := newImageIdempotencyContext(t, 11, 21)
	handled, taskErr = prepareTaskSubmission(cOtherUser, otherInfo)
	assert.False(t, handled)
	require.Nil(t, taskErr)
	assert.NotEqual(t, info1.TaskSubmissionScope, otherInfo.TaskSubmissionScope)
	assert.NotEqual(t, info1.UpstreamIdempotencyKey, otherInfo.UpstreamIdempotencyKey)
}

func TestPrepareOpenAIVideoReservesLocallyAndRejectsProtocolChange(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewBufferString(`{"model":"video-alias","prompt":"sky","seconds":8}`))
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("Idempotency-Key", "ordinary-video")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeSora)
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, relaykitdto.ChannelOtherSettings{VideoProtocol: relaykitdto.VideoProtocolOpenAI})
	info := &relaycommon.RelayInfo{UserId: 10, TokenId: 20, RelayMode: relayconstant.RelayModeVideoSubmit, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	handled, taskErr := prepareTaskSubmission(c, info)
	require.Nil(t, taskErr)
	assert.False(t, handled)
	assert.NotEmpty(t, info.TaskSubmissionScope)
	assert.Empty(t, info.UpstreamIdempotencyKey)

	// A simultaneous request routed to H3 must not acquire a second lease,
	// even before the ordinary submission has bound a channel.
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, relaykitdto.ChannelOtherSettings{VideoProtocol: relaykitdto.VideoProtocolFluxPort})
	retry := &relaycommon.RelayInfo{UserId: 10, TokenId: 20, RelayMode: relayconstant.RelayModeVideoSubmit, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	_, taskErr = prepareTaskSubmission(c, retry)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusConflict, taskErr.StatusCode)
	assert.Equal(t, "idempotency_conflict", taskErr.Code)
	assert.Empty(t, retry.TaskSubmissionScope)
}

func TestPrepareFluxPortImageSubmissionRestoresBoundChannelMetadataAndKey(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	baseURL := "https://image.example"
	channel := &model.Channel{
		Id:      321,
		Type:    constant.ChannelTypeOpenAI,
		Status:  common.ChannelStatusEnabled,
		Key:     "first-key\nsecond-key",
		BaseURL: &baseURL,
		ChannelInfo: model.ChannelInfo{
			IsMultiKey: true,
		},
	}
	channel.SetOtherSettings(relaykitdto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: relaykitdto.AsyncImageProviderFluxPort})
	require.NoError(t, model.DB.Create(channel).Error)

	firstContext, firstInfo := newImageIdempotencyContext(t, 10, 20)
	handled, taskErr := prepareTaskSubmission(firstContext, firstInfo)
	assert.False(t, handled)
	require.Nil(t, taskErr)
	_, err := model.BindTaskSubmissionChannel(
		firstInfo.TaskSubmissionScope,
		firstInfo.PublicTaskID,
		firstInfo.TaskSubmissionLeaseToken,
		channel.Id,
		1,
		model.TaskChannelFingerprint(firstInfo.TaskSubmissionScope, baseURL, "second-key"),
	)
	require.NoError(t, err)
	require.NoError(t, model.FailTaskSubmission(
		firstInfo.TaskSubmissionScope,
		firstInfo.PublicTaskID,
		firstInfo.TaskSubmissionLeaseToken,
	))

	retryContext, retryInfo := newImageIdempotencyContext(t, 10, 20)
	common.SetContextKey(retryContext, constant.ContextKeyChannelId, channel.Id)
	handled, taskErr = prepareTaskSubmission(retryContext, retryInfo)

	assert.False(t, handled)
	require.Nil(t, taskErr)
	assert.True(t, retryInfo.TaskSubmissionChannelBound)
	assert.Equal(t, channel.Id, retryInfo.ChannelId)
	assert.Equal(t, constant.ChannelTypeOpenAI, retryInfo.ChannelType)
	assert.Equal(t, baseURL, retryInfo.ChannelBaseUrl)
	assert.Equal(t, "second-key", retryInfo.ApiKey)
	assert.Equal(t, 1, retryInfo.ChannelMultiKeyIndex)
	assert.Equal(t, relaykitdto.AsyncImageProviderFluxPort, retryInfo.ChannelOtherSettings.AsyncImageProvider)
}

func TestPersistAcceptedTaskPropagatesInsertFailure(t *testing.T) {
	setupTaskIdempotencyControllerDB(t)
	rejectErr := errors.New("task insert rejected")
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("test:reject_task_insert", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.Task); ok {
			tx.AddError(rejectErr)
		}
	}))

	info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	err := persistAcceptedTask(&model.Task{TaskID: "task_unpersisted"}, info)

	require.ErrorIs(t, err, rejectErr)
	assert.False(t, info.TaskSubmissionCompleted)
}
