package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Exercise distribution, billing, durable client retries and the real poller
// against the two different upstream paths used by FluxPort.
func TestFluxPortImageLifecycle(t *testing.T) {
	previousDB, oldPath := model.DB, common.SQLitePath
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, common.SQLitePath = previousDB, oldPath
		common.SetDatabaseTypes(oldMainType, oldLogType)
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.SQLitePath = ":memory:"
	require.NoError(t, model.InitDBForMaintenance())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, model.DB.AutoMigrate(&model.Task{}, &model.TaskSubmission{}, &model.Channel{}, &model.User{}, &model.Token{}, &model.UserSubscription{}, &model.Log{}))
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	logDB, oldFactory := model.LOG_DB, service.GetTaskAdaptorFunc
	oldUpdate, oldLimit, oldCache := constant.UpdateTask, constant.TaskQueryLimit, common.MemoryCacheEnabled
	oldCount, oldLog, oldBatch := constant.CountToken, common.LogConsumeEnabled, common.BatchUpdateEnabled
	oldPrices, oldUnit := ratio_setting.ModelPrice2JSONString(), common.QuotaPerUnit
	t.Cleanup(func() {
		common.RedisEnabled = oldRedis
		model.LOG_DB, service.GetTaskAdaptorFunc = logDB, oldFactory
		constant.UpdateTask, constant.TaskQueryLimit, common.MemoryCacheEnabled = oldUpdate, oldLimit, oldCache
		constant.CountToken, common.LogConsumeEnabled, common.BatchUpdateEnabled = oldCount, oldLog, oldBatch
		common.QuotaPerUnit = oldUnit
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices))
	})
	model.LOG_DB = model.DB
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }
	constant.UpdateTask, constant.TaskQueryLimit, common.MemoryCacheEnabled = true, 10, false
	constant.CountToken, common.LogConsumeEnabled, common.BatchUpdateEnabled = false, false, false
	common.QuotaPerUnit = 1000
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"mj-alias":0.4,"mj-alias:upscale":0.25,"mj-alias:modal":0.16}`))

	var submitted atomic.Int32
	var polled atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /v1/images/generations":
			submitted.Add(1)
			assert.True(t, strings.HasPrefix(r.Header.Get("Idempotency-Key"), "newapi-"))
			var body map[string]any
			if !assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				w.WriteHeader(400)
				return
			}
			assert.Equal(t, "midjourney-v8.2", body["model"])
			assert.NotContains(t, body, "async")
			assert.Equal(t, float64(1), body["n"])
			id := "imgtask_first"
			switch body["operation"] {
			case "imagine":
				assert.Equal(t, "16:9", body["aspect_ratio"])
				assert.Equal(t, "fast", body["speed"])
			case "upscale":
				assert.Equal(t, "imgtask_first", body["parent_task_id"])
				assert.Equal(t, "select1", body["action_id"])
				id = "imgtask_child"
			case "modal":
				assert.Equal(t, "imgtask_window", body["parent_task_id"])
				assert.Equal(t, "confirm", body["action_id"])
				assert.Equal(t, 1.5, body["zoom"])
				id = "imgtask_confirm"
			default:
				t.Errorf("unexpected operation %v", body["operation"])
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"task_id":"%s","status":"queued","assets":[]}`, id)
		case "GET /v1/images/tasks/imgtask_first?view=summary":
			if polled.Add(1) == 1 {
				fmt.Fprint(w, `{"task_id":"imgtask_other","status":"failed","error":"wrong response"}`)
				return
			}
			fmt.Fprint(w, `{"task_id":"imgtask_first","status":"success","assets":[
				{"url":"/v1/images/tasks/imgtask_first/assets/1.png"},
				{"url":"/v1/images/tasks/imgtask_first/assets/2.png"},
				{"url":"/v1/images/tasks/imgtask_first/assets/3.png"},
				{"url":"/v1/images/tasks/imgtask_first/assets/4.png"}],
				"midjourney":{"operation":"imagine","actions":[{"operation":"upscale","action_id":"select1","label":"U1"}]}}`)
		case "GET /v1/images/tasks/imgtask_child?view=summary":
			fmt.Fprint(w, `{"task_id":"imgtask_child","status":"failed","error":{"message":"cancelled by provider"}}`)
		default:
			t.Errorf("unexpected upstream request %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(mock.Close)

	mapping := `{"mj-alias":"midjourney-v8.2"}`
	ch := &model.Channel{Id: 55, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, BaseURL: &mock.URL, ModelMapping: &mapping, Key: "original"}
	ch.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	require.NoError(t, model.DB.Create(ch).Error)
	require.NoError(t, model.DB.Create(&model.User{Id: 42, Username: "image-owner", Status: common.UserStatusEnabled, Quota: 10000}).Error)
	require.NoError(t, model.DB.Create(&model.Token{Id: 7, UserId: 42, Name: "image-user", Key: "test-token", Status: common.TokenStatusEnabled, RemainQuota: 10000}).Error)

	gateway := gin.New()
	gateway.Use(func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		common.SetContextKey(c, constant.ContextKeyUserId, 42)
		common.SetContextKey(c, constant.ContextKeyTokenId, 7)
		common.SetContextKey(c, constant.ContextKeyTokenKey, "test-token")
		service.GetChannelConstraints(c).AddPin(hostdto.ChannelPin{ChannelId: 55, Source: hostdto.PinSourceToken, Rank: hostdto.PinRankToken, RetryMode: hostdto.PinRetrySingleAttempt})
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		c.Next()
	})
	gateway.POST("/v1/images/generations", middleware.Distribute(), func(c *gin.Context) {
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyAsyncImageRequest))
		RelayImageTask(c)
	})
	gateway.GET("/v1/images/generations/:task_id", RelayImageTaskFetch)
	gateway.GET("/v1/videos/:task_id/content", VideoProxy)
	request := func(path, key, body string, status int) string {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		gateway.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), "imgtask_")
		return rec.Body.String()
	}
	assertBalance := func(want int) {
		t.Helper()
		var user model.User
		var token model.Token
		require.NoError(t, model.DB.First(&user, 42).Error)
		require.NoError(t, model.DB.First(&token, 7).Error)
		assert.Equal(t, want, user.Quota)
		assert.Equal(t, want, token.RemainQuota)
	}

	const path = "/v1/images/generations"
	const imagine = `{"model":"mj-alias","prompt":"a mountain","operation":"imagine","aspect_ratio":"16:9"}`
	var receipt dto.ImageTaskResponse
	require.NoError(t, common.UnmarshalJsonStr(request(path, "first", imagine, 202), &receipt))
	require.True(t, strings.HasPrefix(receipt.TaskID, "task_"))
	duplicate := request(path, "first", imagine, 202)
	assert.Contains(t, duplicate, receipt.TaskID)
	request(path, "first", strings.ReplaceAll(imagine, "mountain", "garden"), 409)
	assert.EqualValues(t, 1, submitted.Load())
	assertBalance(9600)
	service.RunTaskPollingOnce(context.Background(), nil)
	assertBalance(9600)
	assert.Contains(t, request(path+"/"+receipt.TaskID, "", "", 200), `"status":"queued"`)
	service.RunTaskPollingOnce(context.Background(), nil)
	var result dto.ImageTaskResponse
	require.NoError(t, common.UnmarshalJsonStr(request(path+"/"+receipt.TaskID, "", "", 200), &result))
	require.Equal(t, dto.ImageTaskStatusCompleted, result.Status)
	require.Len(t, result.Data, 4)
	assert.Equal(t, path+"/"+receipt.TaskID+"/assets/0", result.Data[0].Url)
	stored, found, err := model.GetByTaskId(42, receipt.TaskID)
	require.NoError(t, err)
	require.True(t, found)
	history := relay.TaskModel2Dto(stored, false)
	assert.NotContains(t, string(history.Data), "imgtask_")
	assert.Contains(t, string(history.Data), result.Data[0].Url)
	request("/v1/videos/"+receipt.TaskID+"/content", "", "", 404)
	assertBalance(9600)

	child := fmt.Sprintf(`{"model":"mj-alias","operation":"upscale","parent_task_id":"%s","action_id":"select1","async":true}`, receipt.TaskID)
	request(path, "fake", strings.ReplaceAll(child, "select1", "missing"), 400)
	assert.EqualValues(t, 1, submitted.Load())
	request(path, "second", child, 202)
	assertBalance(9350)
	service.RunTaskPollingOnce(context.Background(), nil)
	assertBalance(9600)
	assert.EqualValues(t, 2, submitted.Load())

	// The first submit is rejected locally. Correcting it must not consume
	// another window, and changing the client key cannot charge twice.
	window := &model.Task{
		UserId: 42, Group: "default", ChannelId: 55, TaskID: "task_window", Platform: constant.TaskPlatformFluxPort,
		Action: constant.TaskActionImageGenerate, Status: model.TaskStatusSuccess,
		Properties: model.Properties{OriginModelName: "mj-alias", UpstreamModelName: "midjourney-v8.2"},
		PrivateData: model.TaskPrivateData{Key: "original", UpstreamTaskID: "imgtask_window", PollingConfig: &model.TaskPollingConfig{
			URL: mock.URL + "/v1/images/tasks/imgtask_window?view=summary",
		}},
		Data: []byte(`{"status":"success","requires_modal":true,"midjourney":{"operation":"custom_zoom","actions":[{"operation":"modal","action_id":"confirm"}]}}`),
	}
	require.NoError(t, model.DB.Create(window).Error)
	const modal = `{"model":"mj-alias","operation":"modal","parent_task_id":"task_window","action_id":"confirm","prompt":"expand","zoom":1.5}`
	request(path, "invalid", strings.Replace(modal, "confirm", "wrong", 1), 400)
	first := request(path, "valid", modal, 202)
	assert.JSONEq(t, first, request(path, "new-key", modal, 202))
	request(path, "changed", strings.Replace(modal, "1.5", "1.8", 1), 409)
	assert.EqualValues(t, 3, submitted.Load())
	assertBalance(9440)

	// A retry of the first request cannot silently switch protocols, even if
	// the channel's settings changed after acceptance.
	ch.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI})
	require.NoError(t, model.DB.Model(ch).Update("settings", ch.OtherSettings).Error)
	request(path, "first", imagine, 409)
	assert.EqualValues(t, 3, submitted.Load())
}
