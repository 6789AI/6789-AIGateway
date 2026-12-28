package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func setupFluxPortTaskDB(t *testing.T) {
	t.Helper()
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	oldDB, oldLog, oldPath := model.DB, model.LOG_DB, common.SQLitePath
	mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
	redis, cache, batch, logEnabled := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	factory, enabled, limit := service.GetTaskAdaptorFunc, constant.UpdateTask, constant.TaskQueryLimit
	prices, unit := ratio_setting.ModelPrice2JSONString(), common.QuotaPerUnit
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.SQLitePath = oldDB, oldLog, oldPath
		common.SetDatabaseTypes(mainType, logType)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = redis, cache, batch, logEnabled
		service.GetTaskAdaptorFunc, constant.UpdateTask, constant.TaskQueryLimit = factory, enabled, limit
		common.QuotaPerUnit = unit
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
	})
	common.SQLitePath = ":memory:"
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false, false
	require.NoError(t, model.InitDBForMaintenance())
	db := model.DB
	model.LOG_DB = db
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.TaskSubmission{}, &model.UserSubscription{}, &model.Log{}, &model.SystemTask{}, &model.QuotaData{}))
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }
	constant.UpdateTask, constant.TaskQueryLimit = true, 10
	common.QuotaPerUnit = 1000
}

func TestTripo3DTaskLifecycle(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { checkTripoLifecycle(t, constant.ChannelTypeOpenAI) })
	t.Run("plugin", func(t *testing.T) { checkTripoLifecycle(t, constant.ChannelTypeTaskPlugin) })
}

func checkTripoLifecycle(t *testing.T, channelType int) {
	setupFluxPortTaskDB(t)
	db := model.DB
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"tripo3d-v3.1-20260211":0.40,"tripo3d-v3.0-20250812":0.30,"tripo3d-segment":0.25,"tripo3d-decimate":0.12,"tripo3d-image2decimate":0.15}`))
	user := model.User{Username: "tripo-owner", Quota: 10000, Group: "default", Status: common.UserStatusEnabled}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, db.Create(&user).Error)
	const client = "tripotestkey"
	const other = "tripootherkey"
	for _, key := range []string{client, other} {
		require.NoError(t, db.Create(&model.Token{UserId: user.Id, Name: key, Key: key, RemainQuota: 10000, Status: common.TokenStatusEnabled}).Error)
	}
	var posts, polls atomic.Int32
	var creationKey atomic.Value
	const idempotency = "11111111-1111-4111-8111-111111111111"
	const upstreamID = "9007199254740993"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tripo-upstream", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			key := r.Header.Get("Idempotency-Key")
			assert.NoError(t, uuid.Validate(key))
			assert.NotEqual(t, idempotency, key)
			var body map[string]any
			if !assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				w.WriteHeader(400)
				return
			}
			switch r.URL.Path {
			case constant.Tripo3DGeneratePath:
				if prior := creationKey.Load(); prior != nil {
					assert.Equal(t, prior, key)
				} else {
					creationKey.Store(key)
				}
				assert.Equal(t, "v3.1-20260211", body["model"])
				assert.Equal(t, map[string]any{"texRes": "8K", "removeLighting": false}, body["textureOptions"])
				w.Header().Set("Retry-After", "29")
				w.WriteHeader(202)
				fmt.Fprint(w, `{"creationsId":9007199254740993,"status":"submitting","query":"https://untrusted.invalid","charged_amount":41}`)
			case constant.Tripo3DSegmentPath:
				assert.Equal(t, map[string]any{"glbUrl": "https://assets.example/a.glb"}, body)
				w.WriteHeader(202)
				fmt.Fprint(w, `{"worksId":"9007199254740993","status":"running"}`)
			default:
				t.Errorf("unexpected POST %s", r.URL)
				w.WriteHeader(404)
			}
			return
		}
		switch r.URL.Path {
		case "/v1/tripo3d/query/" + upstreamID:
			switch polls.Add(1) {
			case 3:
				// Same numeric ID as the generation, but a mesh response.
				fmt.Fprint(w, `{"worksId":9007199254740993,"status":"failed"}`)
				return
			case 2:
				fmt.Fprint(w, `{"status":"retryable","retry_same_request":true}`)
				return
			case 1:
				w.Header().Set("Retry-After", "45")
				fmt.Fprint(w, `{"status":"uncertain","retry_same_request":false}`)
				return
			}
			fmt.Fprint(w, `{"status":"success","id":9007199254740993,"files":{"glb":"https://assets.example/a.glb","fbx":"https://assets.example/a.fbx","obj":"https://assets.example/a.obj"},"charged_amount":41}`)
		case "/v1/tripo3d/works/" + upstreamID:
			fmt.Fprint(w, `{"status":"failed","worksId":9007199254740993,"message":"private upstream failure"}`)
		default:
			t.Errorf("unexpected query %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	ch := model.Channel{Type: channelType, Name: "Tripo3D", Key: "tripo-upstream", BaseURL: &server.URL, Group: "default", Status: common.ChannelStatusEnabled, Models: constant.Tripo3DV31 + "," + constant.Tripo3DV30 + ",tripo3d-segment,tripo3d-decimate,tripo3d-image2decimate"}
	if channelType == constant.ChannelTypeTaskPlugin {
		ch.SetSetting(dto.ChannelSettings{TaskPluginKey: constant.TaskPlatformTripo3D})
		ch.SetOtherSettings(dto.ChannelOtherSettings{DisableTaskPollingSleep: true})
	} else {
		ch.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort, DisableTaskPollingSleep: true})
	}
	require.NoError(t, ch.Insert())
	engine := gin.New()
	SetRelayRouter(engine)
	send := func(path, token, key, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-"+token)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		for _, secret := range []string{upstreamID, "tripo-upstream", "private upstream", "untrusted.invalid", "charged_amount"} {
			assert.NotContains(t, rec.Body.String(), secret)
		}
		return rec
	}
	balance := func(want int) {
		t.Helper()
		var u model.User
		var tok model.Token
		require.NoError(t, db.First(&u, user.Id).Error)
		require.NoError(t, db.Where("name = ?", client).First(&tok).Error)
		assert.Equal(t, want, u.Quota)
		assert.Equal(t, want, tok.RemainQuota)
	}
	const generate = `{"prompt":"owl figurine","textureOptions":{"texRes":"8K","removeLighting":false}}`
	const segment = `{"glbUrl":"https://assets.example/a.glb"}`
	send(constant.Tripo3DGeneratePath, client, "bad", generate, 400)
	send(constant.Tripo3DGeneratePath, client, "", `{"model":"v3.0-20250812","prompt":"owl","textureOptions":{"texRes":"8K"}}`, 400)
	send(constant.Tripo3DImage2DecimatePath, client, "", `{"imageUrl":"https://assets.example/a.png","numOfFaces":60001}`, 400)
	send(constant.Tripo3DDecimatePath, client, "", `{"fbxUrl":"https://assets.example/a.fbx","numOfFaces":0}`, 400)
	balance(10000)
	receipt := send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202)
	id := gjson.Get(receipt.Body.String(), "creationsId").String()
	require.True(t, strings.HasPrefix(id, "task_"))
	query := "/v1/tripo3d/query/" + id
	assert.Equal(t, query, receipt.Header().Get("Location"))
	assert.Equal(t, query, gjson.Get(receipt.Body.String(), "query").String())
	assert.NotEmpty(t, receipt.Header().Get("Retry-After"))
	assert.JSONEq(t, receipt.Body.String(), send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202).Body.String())
	send(constant.Tripo3DGeneratePath, client, idempotency, `{"prompt":"fox"}`, 409)
	send(constant.Tripo3DSegmentPath, client, idempotency, segment, 409)
	send(query, other, "", "", 404)
	send("/v1/tripo3d/works/"+id, client, "", "", 404)
	send("/v1/images/generations/"+id, client, "", "", 404)
	assert.EqualValues(t, 1, posts.Load())
	balance(9600)
	service.RunTaskPollingOnce(context.Background(), nil)
	assert.Zero(t, polls.Load())
	mesh := send(constant.Tripo3DSegmentPath, client, "", segment, 202)
	require.NoError(t, uuid.Validate(mesh.Header().Get("Idempotency-Key")))
	works := "/v1/tripo3d/works/" + gjson.Get(mesh.Body.String(), "worksId").String()
	assert.Equal(t, works, mesh.Header().Get("Location"))
	balance(9350)
	poll := func() {
		t.Helper()
		require.NoError(t, db.Model(&model.Task{}).Where("platform = ?", constant.TaskPlatformTripo3D).UpdateColumn("next_poll_at", 0).Error)
		service.RunTaskPollingOnce(context.Background(), nil)
	}
	beforePoll := time.Now().Unix()
	poll()
	assert.Equal(t, "failed", gjson.Get(send(works, client, "", "", 200).Body.String(), "status").String())
	balance(9600)
	pending := send(query, client, "", "", 200)
	assert.Equal(t, "uncertain", gjson.Get(pending.Body.String(), "status").String())
	stored, found, err := model.GetByTaskId(user.Id, id)
	require.NoError(t, err)
	require.True(t, found)
	assert.GreaterOrEqual(t, stored.NextPollAt, beforePoll+45)
	assert.JSONEq(t, pending.Body.String(), send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202).Body.String())
	assert.EqualValues(t, 2, posts.Load())
	poll()
	assert.True(t, gjson.Get(send(query, client, "", "", 200).Body.String(), "retry_same_request").Bool())
	replay := send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
	assert.Equal(t, "submitting", gjson.Get(replay.Body.String(), "status").String())
	assert.JSONEq(t, replay.Body.String(), send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202).Body.String())
	balance(9600)
	// A temporarily missing channel is not an upstream rejection. Keep the
	// task and prepayment intact until we can resume polling.
	require.NoError(t, db.Model(&model.Task{}).Where("task_id = ?", id).UpdateColumn("channel_id", ch.Id+1).Error)
	poll()
	assert.EqualValues(t, 2, polls.Load())
	assert.JSONEq(t, replay.Body.String(), send(query, client, "", "", 200).Body.String())
	balance(9600)
	require.NoError(t, db.Model(&model.Task{}).Where("task_id = ?", id).UpdateColumn("channel_id", ch.Id).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", ch.Id).Updates(&model.Channel{Key: "rotated", BaseURL: common.GetPointer("https://changed.invalid")}).Error)
	poll()
	assert.JSONEq(t, replay.Body.String(), send(query, client, "", "", 200).Body.String())
	balance(9600)
	poll()
	complete := send(query, client, "", "", 200)
	assert.JSONEq(t, fmt.Sprintf(`{"id":%q,"creationsId":%q,"query":%q,"status":"success","files":{"glb":"https://assets.example/a.glb","fbx":"https://assets.example/a.fbx","obj":"https://assets.example/a.obj"}}`, id, id, query), complete.Body.String())
	assert.JSONEq(t, complete.Body.String(), send(constant.Tripo3DGeneratePath, client, idempotency, generate, 202).Body.String())
	poll()
	balance(9600)
	assert.EqualValues(t, 3, posts.Load())
	assert.EqualValues(t, 4, polls.Load())
}
