package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGetUserTaskReturnsChannelIDWithoutProviderPlatform(t *testing.T) {
	oldDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	model.DB = db
	t.Cleanup(func() { model.DB = oldDB })

	require.NoError(t, db.Create([]*model.Task{
		{
			TaskID:    "task_fluxport",
			Platform:  constant.TaskPlatformFluxPort,
			UserId:    42,
			ChannelId: 90,
			Status:    model.TaskStatusSuccess,
		},
		{
			TaskID:    "task_numeric_platform",
			Platform:  constant.TaskPlatform("55"),
			UserId:    42,
			ChannelId: 55,
			Status:    model.TaskStatusSuccess,
		},
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(
		http.MethodGet,
		"/api/task/self?p=1&page_size=20&platform=fluxport",
		nil,
	)
	context.Set("id", 42)

	GetUserTask(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Total int            `json:"total"`
			Items []*dto.TaskDto `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, 2, response.Data.Total)
	require.Len(t, response.Data.Items, 2)

	channelIDs := make([]int, 0, len(response.Data.Items))
	for _, task := range response.Data.Items {
		channelIDs = append(channelIDs, task.ChannelId)
		assert.Empty(t, task.Platform)
	}
	assert.ElementsMatch(t, []int{55, 90}, channelIDs)
}

func TestProtectedVideoTaskDetailsAndHistory(t *testing.T) {
	for _, tc := range []struct {
		key, progress, publicProgress string
		platform                      constant.TaskPlatform
		status                        model.TaskStatus
	}{
		{constant.TaskPlatformHJMKling, "100%", "100%", constant.TaskPlatformHJMKling, model.TaskStatusSuccess},
		{constant.TaskPlatformHJMC19, "private-progress", "", "61", model.TaskStatusFailure},
		{constant.TaskPlatformHJMWan, "32%", "32%", constant.TaskPlatformHJMWan, model.TaskStatusInProgress},
		{constant.TaskPlatformPromptHubsVideo, "private-progress", "", "61", model.TaskStatusSuccess},
	} {
		t.Run(tc.key, func(t *testing.T) {
			task := setupGenericTaskTest(t)
			task.Platform, task.Status, task.Progress = tc.platform, tc.status, tc.progress
			task.Action = constant.TaskActionReferenceToVideo
			task.FailReason = "private-provider-message"
			task.Properties = model.Properties{
				OriginModelName: "published-alias", UpstreamModelName: "private-model", Input: "private-input",
			}
			task.Data = []byte(`{"id":"private-job","charged_amount":42,"url":"https://private-host/video"}`)
			task.PrivateData = model.TaskPrivateData{
				Key: "private-key", UpstreamTaskID: "private-job", ResultURL: "https://private-host/download",
				Execution: &model.TaskExecutionSnapshot{
					TaskPlugin: &model.TaskPluginSnapshot{Key: tc.key, Name: "private-plugin"},
				},
			}
			require.NoError(t, model.DB.Save(task).Error)

			// Self-service routes must never include diagnostics, even for a
			// privileged user's own tasks. The admin list retains its separate view.
			for _, route := range []struct {
				path    string
				handler gin.HandlerFunc
			}{
				{"/v1/tasks/" + task.TaskID, GetTask},
				{"/api/task/self", GetUserTask},
				{"/api/task", GetAllTask},
			} {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Set("id", task.UserId)
				c.Set("role", common.RoleAdminUser)
				c.Params = gin.Params{{Key: "key", Value: task.TaskID}}
				c.Request = httptest.NewRequest(http.MethodGet, route.path, nil)
				route.handler(c)
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
				body := rec.Body.String()
				assert.NotContains(t, body, "private-key")
				assert.NotContains(t, body, "private-job")
				assert.NotContains(t, body, "charged_amount")
				if route.path == "/api/task" {
					assert.Contains(t, body, "private-plugin")
					assert.Contains(t, body, "private-model")
					assert.NotContains(t, body, "root_info")
					continue
				}
				assert.NotContains(t, body, "private-")
				assert.NotContains(t, body, tc.key)
				assert.NotContains(t, body, "admin_info")
				assert.NotContains(t, body, "root_info")
				var item dto.TaskDto
				if route.path == "/api/task/self" {
					var page struct {
						Data struct{ Items []dto.TaskDto }
					}
					require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
					require.Len(t, page.Data.Items, 1)
					item = page.Data.Items[0]
					assert.Equal(t, task.ChannelId, item.ChannelId)
					assert.Empty(t, item.Platform)
					assert.Contains(t, body, "published-alias")
				} else {
					require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &item))
				}
				assert.Equal(t, task.TaskID, item.TaskID)
				assert.Equal(t, string(task.Status), item.Status)
				assert.Equal(t, tc.publicProgress, item.Progress)
				if task.Status == model.TaskStatusFailure {
					assert.NotEmpty(t, item.FailReason)
				} else {
					assert.Empty(t, item.FailReason)
				}
			}
		})
	}
}
