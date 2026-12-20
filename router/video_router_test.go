package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUnsupportedVideoProtocolDoesNotSubmitOrCharge(t *testing.T) {
	var calls atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).
		Updates(&model.Channel{OtherSettings: `{"video_protocol":"retired"}`}).Error)

	for _, path := range []string{"/v1/videos", "/v1/video/generations"} {
		rec := f.request(t, path, "", `{"model":"video-alias","prompt":"sunrise"}`, http.StatusBadRequest)
		assert.Contains(t, rec.Body.String(), "unsupported_video_protocol")
	}
	assert.Zero(t, calls.Load())
	f.balance(t, 10000)
}

func TestUnsupportedVideoSnapshotCannotUseReconfiguredChannel(t *testing.T) {
	var calls atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	ch, err := model.GetChannelById(f.channelID, true)
	require.NoError(t, err)
	task := &model.Task{
		TaskID: "task_previous", Platform: constant.TaskPlatform(strconv.Itoa(ch.Type)),
		UserId: f.userID, ChannelId: ch.Id, Properties: model.Properties{OriginModelName: "video-alias"},
		Status: model.TaskStatusInProgress, Action: constant.TaskActionGenerate, SubmitTime: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "private-job",
			PollingConfig:  &model.TaskPollingConfig{URL: ch.GetBaseURL() + "/v1/videos/private-job", VideoProtocol: "retired"},
		},
	}
	require.NoError(t, task.Insert())
	summary := service.RunTaskPollingOnce(context.Background(), nil)
	require.Equal(t, 1, summary.UnfinishedTasks)
	require.NoError(t, model.DB.Model(task).Update("status", model.TaskStatusSuccess).Error)

	path := "/v1/videos/" + task.TaskID
	f.request(t, path, "", "", http.StatusGone)
	f.request(t, path+"/content", "", "", http.StatusGone)
	f.request(t, path+"/remix", "", `{"prompt":"sunrise"}`, http.StatusGone)
	assert.Zero(t, calls.Load())
	f.balance(t, 10000)
}

func TestVideoContentRouteSupportsGetAndHeadWithoutAuthentication(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	require.NoError(t, db.Create(&model.Task{
		TaskID: "task_public_preview",
		UserId: 42,
		Status: model.TaskStatusFailure,
	}).Error)

	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
	})

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetVideoRouter(engine)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			request := httptest.NewRequest(method, "/v1/videos/task_public_preview/content", nil)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)

			assert.Equal(t, http.StatusBadRequest, response.Code)
			if method == http.MethodGet {
				assert.Contains(t, response.Body.String(), "current status: FAILURE")
			}
		})
	}
}
