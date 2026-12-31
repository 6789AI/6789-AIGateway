package router

import (
	"fmt"
	"io"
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

func setupPromptHubsMJ82(t *testing.T, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, upstream, "prompthubs_image",
		"mj-v8.2,art-alias,art-describe", `{"art-alias":"mj-v8.2","art-describe":"mj-v8.2"}`)
	SetRelayRouter(f.engine)
	common.LogConsumeEnabled = true
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"mj-v8.2":0.5,"art-alias":0.25,"art-describe":0.12}`))
	return f
}

func TestPromptHubsMJ82DescribeModelScope(t *testing.T) {
	f := setupPromptHubsMJ82(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("mismatched action and price must not be sent upstream")
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, body := range []string{
		`{"model":"art-describe","prompt":"lake"}`,
		`{"model":"art-alias","action":"describe","image":"https://example.org/private-ref.png"}`,
		`{"model":"mj-v8.2","action":"describe","image":"https://example.org/private-ref.png"}`,
	} {
		response := f.request(t, promptHubsImages, "", body, http.StatusBadRequest)
		assertPromptHubsImagePrivate(t, response.Body.String())
		f.balance(t, 10000)
	}
	charges, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, charges)
}

func TestPromptHubsMJ82Lifecycle(t *testing.T) {
	const draw = `"prompt":"sunlit lake","raw":false,`
	const describe = `"action":"describe","image":"https://example.org/private-ref.png"`
	const descriptions = `["A sunlit lake at dawn --ar 16:9","晨光照亮了平静的湖面。"]`
	const completed = `{"data":{"task_id":"private-job","status":"completed","progress":"100%","result":{"data":{
		"image_urls":["https://cdn.example.org/private-1.png?sig=a%2Bb","https://cdn.example.org/private-2.png",
		"https://cdn.example.org/private-3.png","https://cdn.example.org/private-4.png"],
		"grid_image_url":"https://cdn.example.org/private-grid.png"}},"charged_amount":99}}`
	const failed = `{"data":{"task_id":"private-job","status":"failed","error_code":"private-error",
		"error_message":"https://cdn.example.org/private-link","charged_amount":42}}`
	for _, tc := range []struct {
		name, publicModel, fields, defaults string
		terminal, status, wantTexts         string
		charge                              int
	}{
		{
			name: "alias HD references", publicModel: "art-alias", charge: 250,
			fields: draw + `"size":"16:9","n":1,"images":["https://example.org/private-a.png?sig=a%2Bb","https://example.org/private-b.png"],
				"hd":true,"quality":"2","seed":0,"stylize":0,"iw":0.5`,
			terminal: completed, status: "completed",
		},
		{
			name: "direct model refund", publicModel: "mj-v8.2", charge: 500,
			fields:   draw + `"image":"https://example.org/private-ref.png","hd":false`,
			defaults: `,"size":"9:16","n":1`,
			terminal: failed, status: "failed",
		},
		{
			name: "describe returns only captions", publicModel: "art-describe", charge: 120, fields: describe, defaults: `,"n":1`,
			terminal: `{"data":{"task_id":"private-job","status":"completed","charged_amount":99,
				"result":{"data":{"descriptions":` + descriptions + `,"debug":"private-info"}}}}`,
			status: "completed", wantTexts: descriptions,
		},
		{
			name: "unsafe describe fails and refunds", publicModel: "art-describe", charge: 120, fields: describe, defaults: `,"n":1`,
			terminal: `{"data":{"task_id":"private-job","status":"completed","result":{"data":{
				"descriptions":["A lake at dawn","https://cdn.example.org/private-link"]}}}}`,
			status: "failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const key = "client-key"
			body := `{"model":"` + tc.publicModel + `","async":true,` + tc.fields + `}`
			var posts, polls atomic.Int32
			upstream := func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/midjourney/generations":
					posts.Add(1)
					assert.NotEmpty(t, r.Header.Get("Idempotency-Key"))
					assert.NotContains(t, r.Header.Get("Idempotency-Key"), key)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"model":"mj-v8.2",`+tc.fields+tc.defaults+`}`, string(raw))
					w.Header().Set("X-NewAPI-Task-Id", "private-job")
					w.WriteHeader(http.StatusAccepted)
					fmt.Fprint(w, `{"data":{"task_id":"private-job","status":"submitted","progress":"0%"}}`)
				case "GET /v1/tasks/private-job":
					polls.Add(1)
					fmt.Fprint(w, tc.terminal)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}
			f := setupPromptHubsMJ82(t, upstream)

			created := f.request(t, promptHubsImages, key, body, http.StatusAccepted)
			id := gjson.Get(created.Body.String(), "task_id").String()
			require.NotEmpty(t, id)
			path := promptHubsImages + "/" + id
			require.Equal(t, path, created.Header().Get("Location"))
			retry := f.request(t, promptHubsImages, key, body, http.StatusAccepted)
			assert.Equal(t, id, gjson.Get(retry.Body.String(), "task_id").String())
			f.request(t, promptHubsImages, key, strings.Replace(body, "private-", "changed-", 1), http.StatusConflict)
			f.balance(t, 10000-tc.charge)

			service.RunTaskPollingOnce(t.Context(), nil)
			done := f.request(t, path, "", "", http.StatusOK)
			result := gjson.Parse(done.Body.String())
			require.Equal(t, tc.status, result.Get("status").String())
			assert.Equal(t, tc.publicModel, result.Get("model").String())
			replay := f.request(t, promptHubsImages, key, body, http.StatusAccepted)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
			recovered := f.request(t, "/v1/images/submissions/lookup", key, "", http.StatusOK)
			assert.JSONEq(t, done.Body.String(), recovered.Body.String())
			task := f.request(t, "/v1/tasks/"+id, "", "", http.StatusOK)
			assets := f.request(t, "/v1/tasks/"+id+"/artifacts", "", "", http.StatusOK)
			for _, response := range []*httptest.ResponseRecorder{created, retry, done, replay, recovered, task, assets} {
				public := response.Body.String() + fmt.Sprint(response.Header())
				assertPromptHubsImagePrivate(t, public)
				if tc.publicModel != "mj-v8.2" {
					assert.NotContains(t, public, "mj-v8.2")
				}
			}
			service.RunTaskPollingOnce(t.Context(), nil)
			assert.EqualValues(t, 1, posts.Load())
			assert.EqualValues(t, 1, polls.Load())
			items := gjson.Get(assets.Body.String(), "artifacts").Array()
			refunds, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeRefund}, 0, 10)
			require.NoError(t, err)
			if tc.status == "failed" {
				assert.Empty(t, items)
				assert.False(t, result.Get("texts").Exists())
				require.Len(t, refunds, 1)
				assert.Equal(t, tc.charge, refunds[0].Quota)
				publicLog, err := common.Marshal(refunds)
				require.NoError(t, err)
				assertPromptHubsImagePrivate(t, string(publicLog))
				f.balance(t, 10000)
				return
			}
			assert.Empty(t, refunds)
			charges, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
			require.NoError(t, err)
			require.Len(t, charges, 1)
			assert.Equal(t, tc.charge, charges[0].Quota)
			publicLog, err := common.Marshal(charges)
			require.NoError(t, err)
			assertPromptHubsImagePrivate(t, string(publicLog))
			assert.NotContains(t, string(publicLog), "mj-v8.2")
			f.balance(t, 10000-tc.charge)

			if tc.wantTexts != "" {
				assert.JSONEq(t, tc.wantTexts, result.Get("texts").Raw)
				assert.JSONEq(t, tc.wantTexts, gjson.Get(replay.Body.String(), "texts").Raw)
				assert.JSONEq(t, "[]", result.Get("data").Raw)
				assert.False(t, result.Get("grid_image_url").Exists())
				assert.Empty(t, items)
				f.request(t, path+"/assets/0", "", "", http.StatusNotFound)
				return
			}
			assert.False(t, result.Get("texts").Exists())
			require.Len(t, result.Get("data").Array(), 4)
			require.Len(t, items, 5)
			for i := range 4 {
				assert.Equal(t, fmt.Sprintf("%s/assets/%d", path, i), result.Get(fmt.Sprintf("data.%d.url", i)).String())
				assert.Equal(t, fmt.Sprintf("image_%d", i), items[i].Get("key").String())
			}
			assert.Equal(t, path+"/assets/grid", result.Get("grid_image_url").String())
			assert.Equal(t, "grid", items[4].Get("key").String())
		})
	}
}

// Reading an older saved result must not depend on the currently installed
// plugin's checks, nor let a public model alias authorize a text response.
func TestPromptHubsMJ82DescribeReceipt(t *testing.T) {
	task := model.Task{
		TaskID: "public-job", Action: constant.TaskActionImageGenerate, Status: model.TaskStatusSuccess,
		Platform:   constant.TaskPlatformPromptHubsImage,
		Properties: model.Properties{OriginModelName: "art-describe", UpstreamModelName: "mj-v8.2"},
		PrivateData: model.TaskPrivateData{
			Key: "hidden-credential", UpstreamTaskID: "hidden-job",
			PluginState: []byte(`{"action":"describe","texts":["Sunrise."],"images":["https://cdn.example.org/private.png"]}`),
		},
	}
	receipt := service.PublicImageReceipt(&task)
	assert.Equal(t, []string{"Sunrise."}, receipt["texts"])
	assert.Empty(t, receipt["data"])

	discarded := task
	discarded.PrivateData.ResultDiscarded = true
	assert.NotContains(t, service.PublicImageReceipt(&discarded), "texts")
	future := task
	future.Properties.UpstreamModelName = "test-caption-v2"
	assert.Equal(t, []string{"Sunrise."}, service.PublicImageReceipt(&future)["texts"])
	future.PrivateData.PluginState = []byte(`{"action":"describe","texts":["debug TEST-CAPTION-v2"]}`)
	assert.NotContains(t, service.PublicImageReceipt(&future), "texts")
	wrongModel := task
	wrongModel.Properties = model.Properties{OriginModelName: "mj-v8.2", UpstreamModelName: constant.PromptHubsMJModel}
	assert.NotContains(t, service.PublicImageReceipt(&wrongModel), "texts")
	other := task
	other.Platform = constant.TaskPlatformFluxPort
	assert.NotContains(t, service.PublicImageReceipt(&other), "texts")
	pending := task
	pending.Status = model.TaskStatusInProgress
	assert.NotContains(t, service.PublicImageReceipt(&pending), "texts")

	for _, state := range []string{
		`{"action":"blend","texts":["Sunrise."]}`,
		`{"action":"describe","texts":["1","2","3","4","5"]}`,
		`{"action":"describe","texts":[{"url":"https://cdn.example.org/private.png"}]}`,
	} {
		task.PrivateData.PluginState = []byte(state)
		assert.NotContains(t, service.PublicImageReceipt(&task), "texts")
	}
	for _, unsafe := range []string{
		" ", strings.Repeat("图", 8001), "https://cdn.example.org/private.png",
		"cdn.example.org", "192.0.2.1", `{"token":"sample"}`, "Authorization: abc",
		"key hidden-credential", "job hidden-job", "Bearer abc", "api_key=x", "token=abc",
		"Prompt Hubs", "卡藏", "mj-v8.2", "余额 40", "charged_amount: 12",
	} {
		state, err := common.Marshal(map[string]any{"action": "describe", "texts": []string{"Sunrise.", unsafe}})
		require.NoError(t, err)
		task.PrivateData.PluginState = state
		assert.NotContains(t, service.PublicImageReceipt(&task), "texts")
	}
}
