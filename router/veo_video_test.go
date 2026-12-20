package router

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestVeoTerminalVideoQueriesReadSettledResult(t *testing.T) {
	for _, channelType := range []int{constant.ChannelTypeGemini, constant.ChannelTypeVertexAi} {
		t.Run(strconv.Itoa(channelType), func(t *testing.T) {
			var requests atomic.Int32
			f := setupFluxVideo(t, channelType, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"message":"operation expired"}}`))
			})
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{"settings": "{}", "model_mapping": "{}"}).Error)
			for _, tc := range []struct {
				status             model.TaskStatus
				query, openAI, url string
				quota              int
			}{
				{model.TaskStatusSuccess, "succeeded", "completed", "https://fixture.invalid/result.mp4", 1000},
				{model.TaskStatusFailure, "failed", "failed", "", 0},
			} {
				task := &model.Task{TaskID: "veo-" + tc.query, UserId: f.userID, ChannelId: f.channelID, Platform: constant.TaskPlatform(strconv.Itoa(channelType)),
					Action: constant.TaskActionImageToVideo, Status: tc.status, Progress: "100%", Quota: tc.quota, FinishTime: time.Now().Unix(),
					PrivateData: model.TaskPrivateData{Key: "original-secret", UpstreamTaskID: taskcommon.EncodeLocalTaskID("operations/task-1"), ResultURL: tc.url},
					Data:        []byte(`{"name":"operations/task-1","done":true}`),
				}
				require.NoError(t, task.Insert())
				rec := f.request(t, "/v1/video/generations/"+task.TaskID, "", "", http.StatusOK)
				assert.Equal(t, tc.query, gjson.GetBytes(rec.Body.Bytes(), "data.status").String())
				assert.Equal(t, tc.url, gjson.GetBytes(rec.Body.Bytes(), "data.url").String())
				assert.Equal(t, task.TaskID, gjson.GetBytes(rec.Body.Bytes(), "data.task_id").String())
				rec = f.request(t, "/v1/videos/"+task.TaskID, "", "", http.StatusOK)
				assert.Equal(t, tc.openAI, gjson.GetBytes(rec.Body.Bytes(), "status").String())
				var stored model.Task
				require.NoError(t, model.DB.First(&stored, task.ID).Error)
				assert.Equal(t, tc.status, stored.Status)
				assert.Equal(t, tc.url, stored.GetResultURL())
				assert.Equal(t, tc.quota, stored.Quota)
			}
			assert.Zero(t, requests.Load())
			f.balance(t, 10000)
		})
	}
}

func TestVeoRealtimeQueryReturnsConcurrentPollersSettledResult(t *testing.T) {
	// The first lookup races a scheduler poll. Finish the poll before sending
	// the stale failure so both the response and the ledger can be checked.
	var requests atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeGemini, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if requests.Add(1) == 1 {
			assert.Equal(t, 1, service.RunTaskPollingOnce(r.Context(), nil).UnfinishedTasks)
			_, _ = w.Write([]byte(`{"name":"operations/task-1","done":true,"error":{"message":"stale failure"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"name":"operations/task-1","done":true,"response":{}}`))
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{"settings": "{}", "model_mapping": "{}"}).Error)
	task := &model.Task{
		TaskID: "veo-race", Platform: constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeGemini)),
		UserId: f.userID, ChannelId: f.channelID, Action: constant.TaskActionImageToVideo,
		Status: model.TaskStatusInProgress, SubmitTime: time.Now().Unix(), Quota: 1000, Progress: "50%",
		PrivateData: model.TaskPrivateData{Key: "original-secret", UpstreamTaskID: taskcommon.EncodeLocalTaskID("operations/task-1")},
	}
	require.NoError(t, task.Insert())
	rec := f.request(t, "/v1/video/generations/"+task.TaskID, "", "", http.StatusOK)
	assert.Equal(t, "succeeded", gjson.GetBytes(rec.Body.Bytes(), "data.status").String())
	assert.Equal(t, taskcommon.BuildProxyURL(task.TaskID), gjson.GetBytes(rec.Body.Bytes(), "data.url").String())
	assert.EqualValues(t, 2, requests.Load())
	var stored model.Task
	require.NoError(t, model.DB.First(&stored, task.ID).Error)
	assert.EqualValues(t, model.TaskStatusSuccess, stored.Status)
	assert.Equal(t, task.Quota, stored.Quota)
	f.balance(t, 10000)
}
