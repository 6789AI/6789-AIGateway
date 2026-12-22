package relay

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTaskFetchHidesUpstreamQuotaDetails(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	oldDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = oldDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.Channel{}))
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeOpenAI}).Error)

	for _, tc := range []struct {
		id, path, action string
		platform         constant.TaskPlatform
		mode             int
	}{
		{"image", "/v1/images/generations/", constant.TaskActionImageGenerate, constant.TaskPlatformAsyncImageNewAPI, relayconstant.RelayModeImageFetch},
		{"video", "/v1/videos/", constant.TaskActionImageToVideo, constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeOpenAI)), relayconstant.RelayModeVideoFetchByID},
	} {
		t.Run(tc.id, func(t *testing.T) {
			require.NoError(t, db.Create(&model.Task{
				TaskID: tc.id, UserId: 7, ChannelId: 1, Action: tc.action, Platform: tc.platform,
				Status: model.TaskStatusFailure, FailReason: "task failed",
				Data: []byte(`{"status":"failed","error":{"code":"insufficient_user_quota","message":"预扣费额度失败, 需要预扣费额度: ＄0.060000"}}`),
			}).Error)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, tc.path+tc.id, nil)
			c.Params = gin.Params{{Key: "task_id", Value: tc.id}}
			c.Set("id", 7)
			require.Nil(t, RelayTaskFetch(c, tc.mode))

			var body struct {
				ID, Status string
				Error      struct{ Message string }
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tc.id, body.ID)
			assert.Equal(t, "failed", body.Status)
			assert.Equal(t, "当前模型故障，请联系6789管理员", body.Error.Message)
			assert.NotContains(t, rec.Body.String(), "0.060000")
			assert.NotContains(t, rec.Body.String(), "insufficient_user_quota")
		})
	}
}

func TestTaskQuotaDetailsAreAdminOnly(t *testing.T) {
	task := &model.Task{Status: model.TaskStatusFailure, FailReason: "用户额度不足, 剩余额度: ＄0.030000", Data: []byte(`{"cost":0.06}`)}
	public := TaskModel2Dto(task, false)
	assert.Equal(t, "当前模型故障，请联系6789管理员", public.FailReason)
	assert.Empty(t, public.ResultURL)
	assert.Empty(t, public.Data)
	admin := TaskModel2Dto(task, true)
	assert.Equal(t, "用户额度不足, 剩余额度: ＄0.030000", admin.FailReason)
	assert.JSONEq(t, `{"cost":0.06}`, string(admin.Data))

	task.FailReason = "invalid image dimensions"
	task.Data = []byte(`{"error":"invalid image dimensions"}`)
	public = TaskModel2Dto(task, false)
	assert.Equal(t, task.FailReason, public.FailReason)
	assert.Equal(t, task.Data, public.Data)
}

func TestHJMVideoTaskHistoryProtectsProviderReceipt(t *testing.T) {
	task := &model.Task{
		TaskID: "public-job", Platform: constant.TaskPlatformHJMWan, Status: model.TaskStatusSuccess,
		Properties:  model.Properties{OriginModelName: "public-alias", UpstreamModelName: "wan4.0", Input: "private-input"},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: "private-job", ResultURL: "https://private-link/file"},
		Data:        []byte(`{"id":"private-job","url":"https://private-link/file","charged_amount":78}`),
	}
	public := TaskModel2Dto(task)
	raw, err := common.Marshal(public)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "private-")
	assert.NotContains(t, string(raw), "charged_amount")
	assert.NotContains(t, string(raw), "wan4.0")
	assert.Contains(t, string(public.Data), "public-alias")
	assert.Contains(t, public.ResultURL, "/v1/videos/public-job/content")
	admin := TaskModel2Dto(task, true)
	assert.Equal(t, task.Data, admin.Data)
	assert.Equal(t, task.PrivateData.ResultURL, admin.ResultURL)

	// An unrelated plugin can use the same model name and its own receipt.
	task.Platform = "other_video"
	task.Data = []byte(`{"provider_field":"example"}`)
	assert.Equal(t, task.Data, TaskModel2Dto(task).Data)
}
