package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const mj82ParentUpscale = `{"model":"mj-v8.2","action":"upscale","index":2,"task_id":"%s"}`

func setupPromptHubsMJ82Parent(t *testing.T) (fluxVideoFixture, string, *atomic.Int32) {
	t.Helper()
	var posts atomic.Int32
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/midjourney/generations":
			var body map[string]any
			if !assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			assert.Equal(t, "mj-v8.2", body["model"])
			w.Header().Set("Location", "https://cdn.example.org/private-job")
			w.WriteHeader(http.StatusAccepted)
			switch posts.Add(1) {
			case 1:
				assert.Equal(t, "lake", body["prompt"])
				assert.NotContains(t, body, "task_id")
				fmt.Fprint(w, `{"task_id":"private-parent","status":"submitted"}`)
			case 2:
				assert.Equal(t, "upscale", body["action"])
				assert.Equal(t, 2.0, body["index"])
				assert.Equal(t, "private-parent", body["task_id"])
				assert.NotContains(t, body, "prompt")
				fmt.Fprint(w, `{"task_id":"private-child","status":"submitted","charged_amount":42}`)
			case 3:
				assert.Equal(t, "pan", body["operation"])
				assert.Equal(t, "left", body["direction"])
				assert.Equal(t, 2.0, body["index"])
				assert.Equal(t, "private-child", body["task_id"])
				fmt.Fprint(w, `{"data":{"task_id":"private-pan","status":"submitted"}}`)
			default:
				t.Error("unexpected additional submission")
			}
		case "GET /v1/tasks/private-parent":
			fmt.Fprint(w, `{"task_id":"private-parent","status":"completed","result":{"data":{"image_urls":[
				"https://cdn.example.org/private-1.png","https://cdn.example.org/private-2.png",
				"https://cdn.example.org/private-3.png","https://cdn.example.org/private-4.png"]}}}`)
		case "GET /v1/tasks/private-child":
			fmt.Fprint(w, `{"task_id":"private-child","status":"completed","result":{"data":{"image_urls":["https://cdn.example.org/private-upscaled.png"]}}}`)
		case "GET /v1/tasks/private-pan":
			fmt.Fprint(w, `{"data":{"task_id":"private-pan","status":"completed","result":{"data":{"image_url":"https://cdn.example.org/private-pan.png"}}}}`)
		default:
			t.Errorf("unexpected image request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}, "prompthubs_image", "mj-v8.2", `{}`)
	SetRelayRouter(f.engine)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"mj-v8.2":0.25}`))
	common.LogConsumeEnabled = true
	parent := f.request(t, promptHubsImages, "parent", `{"model":"mj-v8.2","prompt":"lake"}`, http.StatusAccepted)
	assertPromptHubsImagePrivate(t, parent.Body.String()+fmt.Sprint(parent.Header()))
	id := gjson.Get(parent.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	f.balance(t, 9750)
	return f, id, &posts
}

func TestPromptHubsMJ82ParentUpscale(t *testing.T) {
	f, parent, posts := setupPromptHubsMJ82Parent(t)
	body := fmt.Sprintf(mj82ParentUpscale, parent)
	// A pending job cannot authorize an action. Its rejected request must
	// leave the key available for the same action once the originals exist.
	pending := f.request(t, promptHubsImages, "upscale", body, http.StatusBadRequest)
	assertPromptHubsImagePrivate(t, pending.Body.String()+fmt.Sprint(pending.Header()))
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9750)
	service.RunTaskPollingOnce(t.Context(), nil)
	done := f.request(t, promptHubsImages+"/"+parent, "", "", http.StatusOK)
	require.Equal(t, "completed", gjson.Get(done.Body.String(), "status").String())
	require.Len(t, gjson.Get(done.Body.String(), "data").Array(), 4)

	created := f.request(t, promptHubsImages, "upscale", body, http.StatusAccepted)
	child := gjson.Get(created.Body.String(), "task_id").String()
	require.NotEmpty(t, child)
	require.NotEqual(t, parent, child)
	f.balance(t, 9500)
	replay := f.request(t, promptHubsImages, "upscale", body, http.StatusAccepted)
	assert.Equal(t, child, gjson.Get(replay.Body.String(), "task_id").String())
	f.request(t, promptHubsImages, "upscale", strings.Replace(body, `"index":2`, `"index":1`, 1), http.StatusConflict)
	service.RunTaskPollingOnce(t.Context(), nil)
	result := f.request(t, promptHubsImages+"/"+child, "", "", http.StatusOK)
	assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
	assert.Equal(t, promptHubsImages+"/"+child+"/assets/0", gjson.Get(result.Body.String(), "data.0.url").String())
	for _, rec := range []*httptest.ResponseRecorder{done, created, replay, result, f.request(t, "/v1/tasks/"+child, "", "", http.StatusOK)} {
		assertPromptHubsImagePrivate(t, rec.Body.String()+fmt.Sprint(rec.Header()))
	}
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9500)
	// The stored action distinguishes an enlarged original from the first
	// grid. Only the enlarged image can be the parent of the next pan.
	const pan = `{"model":"mj-v8.2","operation":"pan","direction":"left","index":2,"task_id":"%s"}`
	f.request(t, promptHubsImages, "invalid-pan", fmt.Sprintf(pan, parent), http.StatusBadRequest)
	accepted := f.request(t, promptHubsImages, "pan", fmt.Sprintf(pan, child), http.StatusAccepted)
	panID := gjson.Get(accepted.Body.String(), "task_id").String()
	require.NotEmpty(t, panID)
	service.RunTaskPollingOnce(t.Context(), nil)
	panned := f.request(t, promptHubsImages+"/"+panID, "", "", http.StatusOK)
	assert.Equal(t, promptHubsImages+"/"+panID+"/assets/0", gjson.Get(panned.Body.String(), "data.0.url").String())
	assertPromptHubsImagePrivate(t, accepted.Body.String()+fmt.Sprint(accepted.Header())+panned.Body.String())
	assert.EqualValues(t, 3, posts.Load())
	f.balance(t, 9250)
	logs, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
	require.NoError(t, err)
	require.Len(t, logs, 3)
	for _, entry := range logs {
		assert.Equal(t, 250, entry.Quota)
	}
	raw, err := common.Marshal(logs)
	require.NoError(t, err)
	assertPromptHubsImagePrivate(t, string(raw))
}

func TestPromptHubsMJ82RejectsUnboundParent(t *testing.T) {
	f, parent, posts := setupPromptHubsMJ82Parent(t)
	service.RunTaskPollingOnce(t.Context(), nil)
	done := f.request(t, promptHubsImages+"/"+parent, "", "", http.StatusOK)
	require.Equal(t, "completed", gjson.Get(done.Body.String(), "status").String())
	for _, tc := range []struct{ key, body string }{
		{"missing", `{"model":"mj-v8.2","action":"upscale","index":2}`},
		{"unknown", fmt.Sprintf(mj82ParentUpscale, model.GenerateTaskID())},
		{"upstream-id", fmt.Sprintf(mj82ParentUpscale, "private-parent")},
	} {
		rejected := f.request(t, promptHubsImages, tc.key, tc.body, http.StatusBadRequest)
		assertPromptHubsImagePrivate(t, rejected.Body.String()+fmt.Sprint(rejected.Header()))
	}

	// A second token from the same account cannot spend against this parent.
	token := model.Token{UserId: f.userID, Key: "otherkey", Name: "other", Status: common.TokenStatusEnabled, RemainQuota: 1000}
	require.NoError(t, model.DB.Create(&token).Error)
	body := fmt.Sprintf(mj82ParentUpscale, parent)
	req := httptest.NewRequest(http.MethodPost, promptHubsImages, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-otherkey")
	req.Header.Set("Idempotency-Key", "other-token")
	other := httptest.NewRecorder()
	f.engine.ServeHTTP(other, req)
	assert.Equal(t, http.StatusBadRequest, other.Code, other.Body.String())
	assertPromptHubsImagePrivate(t, other.Body.String()+fmt.Sprint(other.Header()))
	require.NoError(t, model.DB.First(&token, token.Id).Error)
	assert.Equal(t, 1000, token.RemainQuota)

	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Update("key", "rotated-secret").Error)
	model.InitChannelCache()
	rejected := f.request(t, promptHubsImages, "rotated", body, http.StatusBadRequest)
	assertPromptHubsImagePrivate(t, rejected.Body.String()+fmt.Sprint(rejected.Header()))
	assert.NotContains(t, rejected.Body.String()+fmt.Sprint(rejected.Header()), "rotated-secret")
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9750)
	charges, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
	require.NoError(t, err)
	require.Len(t, charges, 1)
	assert.Equal(t, 250, charges[0].Quota)
}
