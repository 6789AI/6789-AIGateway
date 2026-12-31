package router

import (
	"fmt"
	"net/http"
	"path"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPromptHubsImageHotUpdateModelRouting(t *testing.T) {
	// The replacement's submit hook deliberately accepts any model. The
	// gateway must enforce the active declaration even for a permissive JS driver.
	const replacement = `
export const meta = {
  apiVersion: 1, key: "prompthubs_image", version: "99.0.0", name: "Fixture",
  author: {name: "Test"}, models: ["Midjourney-V9-低并发", "fixture-next"],
  upstreams: ["vendor"], fetchMode: "per_task"
};
export function buildSubmitRequest(ctx) {
  if (!ctx.promptHubsImage || !ctx.idempotencyKey) throw new Error("missing reservation");
  return {method: "POST", url: ctx.baseUrl + "/v1/images/generations", body: {model:ctx.upstreamModel},
          headers: {"Content-Type":"application/json","Idempotency-Key":ctx.idempotencyKey}};
}
export function parseSubmitResponse(ctx, resp) { return {taskId:resp.body.task_id}; }
export function buildQueryRequest(ctx) { return {method:"GET",url:ctx.baseUrl + "/v1/tasks/" + ctx.taskId}; }
export function parseTaskResult(ctx, body) { return {status:"SUCCESS", state:{images:body.result.data.image_urls}}; }
`
	const alias = `{"model":"studio-next","prompt":"lake"}`
	const v9 = `{"model":"Midjourney-V9-低并发","prompt":"lake","async":true}`
	var posts, polls atomic.Int32
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/images/generations":
			var input struct {
				Model string `json:"model"`
			}
			assert.NoError(t, common.DecodeJson(r.Body, &input))
			assert.NotEmpty(t, r.Header.Get("Idempotency-Key"))
			assert.NotEqual(t, "new-image", r.Header.Get("Idempotency-Key"))
			i := posts.Add(1)
			switch i {
			case 1:
				assert.Equal(t, "fixture-next", input.Model)
			case 2:
				assert.Equal(t, "Midjourney-V9-低并发", input.Model)
			default:
				t.Errorf("unexpected extra submission %d", i)
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"task_id":"private-job-%d"}`, i)
		case "GET /v1/tasks/private-job-1", "GET /v1/tasks/private-job-2":
			polls.Add(1)
			fmt.Fprintf(w, `{"task_id":"%s","status":"completed","result":{"data":{"image_urls":["https://cdn.example.org/private-image.png"]}}}`, path.Base(r.URL.Path))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}, "prompthubs_image", "studio-next,Midjourney-V9-低并发,mj-v8.2", `{"studio-next":"fixture-next"}`)
	SetRelayRouter(f.engine)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"studio-next":0.25,"Midjourney-V9-低并发":0.5,"mj-v8.2":0.5}`))
	previous, err := model.GetTaskPluginVersion("prompthubs_image", "")
	require.NoError(t, err)
	staged := postHJMPluginCommand(t, f, "", map[string]string{"source": replacement})
	require.False(t, staged.Get("plugin.active").Bool())
	f.request(t, promptHubsImages, "new-image", alias, http.StatusServiceUnavailable)
	f.balance(t, 10000)
	assert.Zero(t, posts.Load())

	// No channel reload. Only activation changes the permitted mapped models.
	postHJMPluginCommand(t, f, "/prompthubs_image/activate", map[string]string{"version": "99.0.0"})
	f.request(t, promptHubsImages, "removed", `{"model":"mj-v8.2","prompt":"lake","async":true}`, http.StatusServiceUnavailable)
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
	created := f.request(t, promptHubsImages, "new-image", alias, http.StatusAccepted)
	id := gjson.Get(created.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	assert.Equal(t, "studio-next", gjson.Get(created.Body.String(), "model").String())
	assert.NotContains(t, created.Body.String(), "fixture-next")
	replay := f.request(t, promptHubsImages, "new-image", alias, http.StatusAccepted)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9750)
	f.request(t, promptHubsImages, "v9", v9, http.StatusAccepted)
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9250)

	// A rollback blocks new work but should not prevent the active version
	// from polling accepted jobs using the shared image query protocol.
	postHJMPluginCommand(t, f, "/prompthubs_image/activate", map[string]string{"version": previous.Version})
	f.request(t, promptHubsImages, "rolled-back", alias, http.StatusServiceUnavailable)
	service.RunTaskPollingOnce(t.Context(), nil)
	done := f.request(t, promptHubsImages+"/"+id, "", "", http.StatusOK)
	assert.Equal(t, "completed", gjson.Get(done.Body.String(), "status").String())
	assert.Equal(t, promptHubsImages+"/"+id+"/assets/0", gjson.Get(done.Body.String(), "data.0.url").String())
	assertPromptHubsImagePrivate(t, done.Body.String())
	assert.EqualValues(t, 2, polls.Load())

	// A stale enabled channel must not bring a disabled plugin back to life.
	require.NoError(t, model.SetTaskPluginEnabled("prompthubs_image", false))
	require.NoError(t, controller.SyncTaskPluginsOnceContext(t.Context()))
	f.request(t, promptHubsImages, "disabled", v9, http.StatusServiceUnavailable)
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9250)
}
