package router

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	promptHubsImages    = "/v1/images/generations"
	promptHubsImageBody = `{"model":"mj-alias","prompt":"sunlit lake","size":"16:9","n":1,"response_format":"url"}`
)

func setupPromptHubsImage(t *testing.T, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, constant.ChannelTypeTaskPlugin, upstream, "prompthubs_image",
		"Midjourney-V9-低并发,mj-alias", `{"mj-alias":"Midjourney-V9-低并发"}`)
	SetRelayRouter(f.engine)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"Midjourney-V9-低并发":0.5,"mj-alias":0.25}`))
	return f
}

// A client using an alias should only see its own model, local task number
// and authenticated local download paths, even via legacy task views and logs.
func assertPromptHubsImagePrivate(t *testing.T, response string) {
	t.Helper()
	for _, secret := range []string{"Midjourney-V9-低并发", "prompthubs_image", "private-", "original-secret", "cdn.example.org", "charged_amount", "upstream_model_name"} {
		assert.NotContains(t, response, secret)
	}
}

func TestPromptHubsImageLifecycle(t *testing.T) {
	var posts, polls atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "https://cdn.example.org/private-job")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/images/generations":
			posts.Add(1)
			key := r.Header.Get("Idempotency-Key")
			assert.NotEmpty(t, key)
			assert.NotContains(t, key, "client-key")
			assert.Empty(t, r.Header.Get("Prefer"))
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, strings.Replace(promptHubsImageBody, "mj-alias", "Midjourney-V9-低并发", 1), string(raw))
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"task_id":"private-job","status":"submitted","charged_amount":42}`)
		case "GET /v1/tasks/private-job":
			if polls.Add(1) == 1 {
				fmt.Fprint(w, `{"task_id":"private-job","status":"processing","progress":"30%","info":"private-debug"}`)
				return
			}
			fmt.Fprint(w, `{"task_id":"private-job","status":"completed","charged_amount":99,
				"result":{"data":{"image_urls":[
					"https://cdn.example.org/private-3.png?sig=a%2Bb",
					"https://cdn.example.org/private-1.png?sig=a%2Bb",
					"https://cdn.example.org/private-4.png?sig=a%2Bb",
					"https://cdn.example.org/private-2.png?sig=a%2Bb"],
					"grid_image_url":"https://cdn.example.org/private-grid.png?sig=a%2Bb"}}}`)
		default:
			t.Errorf("unexpected image request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	common.LogConsumeEnabled = true
	body := strings.TrimSuffix(promptHubsImageBody, "}") + `,"async":true}`
	created := f.request(t, promptHubsImages, "client-key", body, http.StatusAccepted)
	id := gjson.Get(created.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	location := promptHubsImages + "/" + id
	require.Equal(t, location, created.Header().Get("Location"))
	assert.Equal(t, id, gjson.Get(created.Body.String(), "id").String())
	assertPromptHubsImagePrivate(t, created.Body.String()+fmt.Sprint(created.Header()))
	f.balance(t, 9750)
	replay := f.request(t, promptHubsImages, "client-key", body, http.StatusAccepted)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
	f.request(t, promptHubsImages, "client-key", strings.Replace(body, "lake", "city", 1), http.StatusConflict)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9750)

	// A queued job belongs to the original account and base URL, even after
	// an administrator rotates this channel for new submissions.
	var channel model.Channel
	require.NoError(t, model.DB.First(&channel, f.channelID).Error)
	require.NoError(t, model.DB.Model(&channel).Updates(&model.Channel{
		Key: "rotated-secret", BaseURL: common.GetPointer(channel.GetBaseURL() + "/rotated"),
	}).Error)
	model.InitChannelCache()
	service.RunTaskPollingOnce(t.Context(), nil)
	progress := f.request(t, location, "", "", http.StatusOK)
	assert.Equal(t, "in_progress", gjson.Get(progress.Body.String(), "status").String())
	assert.EqualValues(t, 30, gjson.Get(progress.Body.String(), "progress").Int())
	assertPromptHubsImagePrivate(t, progress.Body.String())
	artifactsPath := "/v1/tasks/" + id + "/artifacts"
	pending := f.request(t, artifactsPath, "", "", http.StatusOK)
	assert.JSONEq(t, "[]", gjson.Get(pending.Body.String(), "artifacts").Raw)

	// The charge is one batch at the price used for reservation, even if
	// four files and a grid arrive after a change of price.
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"mj-alias":0.75}`))
	service.RunTaskPollingOnce(t.Context(), nil)
	f.balance(t, 9750)
	done := f.request(t, location, "", "", http.StatusOK)
	result := gjson.Parse(done.Body.String())
	assert.Equal(t, "completed", result.Get("status").String())
	assert.Equal(t, "mj-alias", result.Get("model").String())
	require.Len(t, result.Get("data").Array(), 4)
	replay = f.request(t, promptHubsImages, "client-key", body, http.StatusAccepted)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
	for _, resp := range []*httptest.ResponseRecorder{
		done, replay, f.request(t, "/v1/tasks/"+id, "", "", http.StatusOK),
	} {
		assertPromptHubsImagePrivate(t, resp.Body.String()+fmt.Sprint(resp.Header()))
	}
	logs, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, 250, logs[0].Quota)
	raw, err := common.Marshal(logs)
	require.NoError(t, err)
	assertPromptHubsImagePrivate(t, string(raw))

	artifacts := f.request(t, artifactsPath, "", "", http.StatusOK)
	assertPromptHubsImagePrivate(t, artifacts.Body.String())
	items := gjson.Get(artifacts.Body.String(), "artifacts").Array()
	require.Len(t, items, 5)
	dashboard := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(dashboard)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/task/"+id+"/artifacts", nil)
	ctx.AddParam("task_id", id)
	ctx.Set("id", f.userID)
	controller.GetDashboardTaskArtifacts(ctx)
	require.Equal(t, http.StatusOK, dashboard.Code)
	assert.JSONEq(t, artifacts.Body.String(), gjson.Get(dashboard.Body.String(), "data").Raw)
	assert.Equal(t, "private, no-store", dashboard.Header().Get("Cache-Control"))

	// Distinct PNG files verify the order of the original results independently
	// of their filenames. The grid must not replace any one of the four.
	cdn := service.PublicMediaHTTPClient()
	previous := cdn.Transport
	t.Cleanup(func() { cdn.Transport = previous })
	for i, name := range []string{"3", "1", "4", "2", "grid"} {
		path := location + "/assets/" + fmt.Sprint(i)
		if name == "grid" {
			path = location + "/assets/grid"
			assert.Equal(t, path, result.Get("grid_image_url").String())
		} else {
			assert.Equal(t, path, result.Get(fmt.Sprintf("data.%d.url", i)).String())
		}
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.Set(0, 0, color.RGBA{R: uint8(i), A: 255})
		var content bytes.Buffer
		require.NoError(t, png.Encode(&content, img))
		cdn.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "https://cdn.example.org/private-"+name+".png?sig=a%2Bb", r.URL.String())
			assert.Empty(t, r.Header.Get("Authorization"))
			assert.Empty(t, r.Header.Get("Cookie"))
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("ETag", "private-job")
			_, _ = w.Write(content.Bytes())
		})
		asset := f.request(t, path, "", "", http.StatusOK)
		assert.Equal(t, content.Bytes(), asset.Body.Bytes())
		assertPromptHubsImagePrivate(t, fmt.Sprint(asset.Header()))
		artifactKey := fmt.Sprintf("image_%d", i)
		if name == "grid" {
			artifactKey = "grid"
		}
		assert.Equal(t, artifactKey, items[i].Get("key").String())
		assert.Equal(t, "image", items[i].Get("type").String())
		signed := items[i].Get("content_url").String()
		require.Contains(t, signed, artifactsPath+"/"+artifactKey+"/content?access=")
		preview := httptest.NewRecorder()
		f.engine.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, signed, nil))
		require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
		assert.Equal(t, content.Bytes(), preview.Body.Bytes())
		assert.Equal(t, "image/png", preview.Header().Get("Content-Type"))
		assert.Equal(t, "private, no-store", preview.Header().Get("Cache-Control"))
		assertPromptHubsImagePrivate(t, fmt.Sprint(preview.Header()))
	}
	wrongKey := strings.Replace(items[0].Get("content_url").String(), "/image_0/", "/grid/", 1)
	mismatch := httptest.NewRecorder()
	f.engine.ServeHTTP(mismatch, httptest.NewRequest(http.MethodGet, wrongKey, nil))
	assert.Equal(t, http.StatusNotFound, mismatch.Code)
	f.request(t, artifactsPath+"/image_4/content", "", "", http.StatusNotFound)
	assert.EqualValues(t, 1, posts.Load())
	assert.EqualValues(t, 2, polls.Load())
	f.balance(t, 9750)
}

func TestPromptHubsImageImmediateAndLastCredit(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		assert.Equal(t, "POST /v1/images/generations", r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"created":1784300000,"data":[{"url":"https://cdn.example.org/private-1.png"},{"url":"https://cdn.example.org/private-2.png"}]}`)
	})
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Updates(map[string]any{
		"remain_quota": 250, "model_limits_enabled": true, "model_limits": "mj-alias",
	}).Error)
	created := f.request(t, promptHubsImages, "", promptHubsImageBody, http.StatusAccepted)
	require.NotEmpty(t, created.Header().Get("Idempotency-Key"))
	id := gjson.Get(created.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	service.RunTaskPollingOnce(t.Context(), nil)
	location := promptHubsImages + "/" + id
	done := f.request(t, location, "", "", http.StatusOK)
	result := gjson.Parse(done.Body.String())
	assert.Equal(t, "completed", result.Get("status").String())
	require.Len(t, result.Get("data").Array(), 2)
	assert.False(t, result.Get("grid_image_url").Exists())
	assertPromptHubsImagePrivate(t, done.Body.String())
	cdn := service.PublicMediaHTTPClient()
	previous := cdn.Transport
	t.Cleanup(func() { cdn.Transport = previous })
	var content bytes.Buffer
	require.NoError(t, png.Encode(&content, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	cdn.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/private-2.png", r.URL.Path)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(content.Bytes())
	})
	rec := f.request(t, location+"/assets/1", "", "", http.StatusOK)
	assert.Equal(t, content.Bytes(), rec.Body.Bytes())
	listPath := "/v1/tasks/" + id + "/artifacts"
	assetPath := listPath + "/image_1/content"
	list := f.request(t, listPath, "", "", http.StatusOK)
	items := gjson.Get(list.Body.String(), "artifacts").Array()
	require.Len(t, items, 2)
	signed := items[1].Get("content_url").String()
	require.Contains(t, signed, assetPath+"?access=")
	assert.Equal(t, content.Bytes(), f.request(t, assetPath, "", "", http.StatusOK).Body.Bytes())
	head := httptest.NewRecorder()
	f.engine.ServeHTTP(head, httptest.NewRequest(http.MethodHead, signed, nil))
	require.Equal(t, http.StatusOK, head.Code)
	assert.Empty(t, head.Body.Bytes())
	assert.Equal(t, "image/png", head.Header().Get("Content-Type"))
	f.request(t, listPath+"/grid/content", "", "", http.StatusNotFound)
	token, err := model.ValidateTaskQueryToken("videotestkey")
	require.NoError(t, err)
	assert.Zero(t, token.RemainQuota)
	assert.Equal(t, 250, token.UsedQuota)
	// A second, fully funded token of the same account must not inherit
	// permission to read the first token's signed originals.
	require.NoError(t, model.DB.Create(&model.Token{
		UserId: f.userID, Name: "other", Key: "otherkey", RemainQuota: 1000, Status: common.TokenStatusEnabled,
	}).Error)
	recovered := f.request(t, "/v1/images/submissions/lookup", created.Header().Get("Idempotency-Key"), "", http.StatusOK)
	assert.JSONEq(t, done.Body.String(), recovered.Body.String())
	f.request(t, "/v1/images/submissions/lookup", "missing", "", http.StatusNotFound)
	for _, path := range []string{location, location + "/assets/1", "/v1/tasks/" + id, listPath, assetPath, "/v1/images/submissions/lookup"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer sk-otherkey")
		req.Header.Set("Idempotency-Key", created.Header().Get("Idempotency-Key"))
		other := httptest.NewRecorder()
		f.engine.ServeHTTP(other, req)
		assert.Equal(t, http.StatusNotFound, other.Code)
	}
	token.ModelLimits = "different-model"
	require.NoError(t, token.Update())
	f.request(t, location, "", "", http.StatusUnauthorized)
	f.request(t, location+"/assets/1", "", "", http.StatusUnauthorized)
	f.request(t, listPath, "", "", http.StatusUnauthorized)
	f.request(t, assetPath, "", "", http.StatusUnauthorized)
	revoked := httptest.NewRecorder()
	f.engine.ServeHTTP(revoked, httptest.NewRequest(http.MethodGet, signed, nil))
	assert.Equal(t, http.StatusNotFound, revoked.Code)
	assertPromptHubsImagePrivate(t, revoked.Body.String())
	assert.EqualValues(t, 1, posts.Load())
}

func TestPromptHubsImageFailureRefund(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			fmt.Fprint(w, `{"task_id":"private-job","status":"submitted"}`)
			return
		}
		fmt.Fprint(w, `{"task_id":"private-job","status":"failed","error_code":"private-error","error_message":"private-error https://private-link/file","charged_amount":12}`)
	})
	created := f.request(t, promptHubsImages, "refund", promptHubsImageBody, http.StatusAccepted)
	id := gjson.Get(created.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	f.balance(t, 9750)
	service.RunTaskPollingOnce(t.Context(), nil)
	failed := f.request(t, promptHubsImages+"/"+id, "", "", http.StatusOK)
	assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String())
	assertPromptHubsImagePrivate(t, failed.Body.String())
	f.request(t, "/v1/tasks/"+id, "", "", http.StatusOK)
	replayed := f.request(t, promptHubsImages, "refund", promptHubsImageBody, http.StatusAccepted)
	assert.Equal(t, id, gjson.Get(replayed.Body.String(), "task_id").String())
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
	logs, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeRefund}, 0, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	raw, err := common.Marshal(logs)
	require.NoError(t, err)
	assertPromptHubsImagePrivate(t, string(raw))
}

func TestPromptHubsImageConcurrentReplay(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var posts atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Prefer"))
		if posts.Add(1) == 1 {
			close(entered)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"task_id":"private-job","status":"submitted"}`)
	})
	const body = `{"model":"Midjourney-V9-低并发","prompt":"mountains"}`
	req := httptest.NewRequest(http.MethodPost, promptHubsImages, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Prefer", "respond-async")
	req.Header.Set("Idempotency-Key", "slow")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.engine.ServeHTTP(rec, req)
	}()
	finish := sync.OnceFunc(func() {
		close(release)
		<-done
	})
	defer finish()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("did not reach upstream: %s", rec.Body.String())
	}
	f.request(t, promptHubsImages, "slow", body, http.StatusConflict)
	finish()
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	assert.Equal(t, "respond-async", rec.Header().Get("Preference-Applied"))
	id := gjson.Get(rec.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	replay := f.request(t, promptHubsImages, "slow", body, http.StatusAccepted)
	assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9500)
}

func TestPromptHubsImageAmbiguousSubmission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		response string
	}{
		{"timeout", http.StatusGatewayTimeout, `{"error":{"message":"private-error https://cdn.example.org/private-link"},"charged_amount":75}`},
		{"bad receipt", http.StatusAccepted, `{"task_id":"../private-job","status":"submitted"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "https://cdn.example.org/private-link")
				w.Header().Set(common.RequestIdKey, "private-job")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			})
			rejected := f.request(t, promptHubsImages, "unknown", promptHubsImageBody, http.StatusBadGateway)
			f.balance(t, 10000)
			assertPromptHubsImagePrivate(t, rejected.Body.String()+fmt.Sprint(rejected.Header()))
			again := f.request(t, promptHubsImages, "unknown", promptHubsImageBody, http.StatusConflict)
			assertPromptHubsImagePrivate(t, again.Body.String())
			lookup := f.request(t, "/v1/images/submissions/lookup", "unknown", "", http.StatusConflict)
			assertPromptHubsImagePrivate(t, lookup.Body.String())
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000)
		})
	}
}

func TestPromptHubsImageRejectsInvalidRequestsBeforeCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, tc := range []struct{ name, fields string }{
		{"zero", `"n":0`},
		{"multiple", `"n":4`},
		{"nested count", `"parameters":{"n":9}`},
		{"unsupported reference", `"images":["https://cdn.example.org/private-link"]`},
		{"unsupported aspect", `"size":"15:1"`},
		{"inline payload", `"response_format":"b64_json"`},
		{"stream", `"stream":true`},
		{"explicit sync", `"async":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"mj-alias","prompt":"lake",` + tc.fields + `}`
			rec := f.request(t, promptHubsImages, tc.name, body, http.StatusBadRequest)
			assertPromptHubsImagePrivate(t, rec.Body.String())
		})
	}
	f.request(t, "/v1/tasks/prompthubs_image", "legacy", promptHubsImageBody, http.StatusBadRequest)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{}`))
	unpriced := f.request(t, promptHubsImages, "no-price", promptHubsImageBody, http.StatusBadRequest)
	assertPromptHubsImagePrivate(t, unpriced.Body.String())
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}

func TestPromptHubsImageLeavesOtherProviderOnSameAlias(t *testing.T) {
	var imagePosts, otherPosts atomic.Int32
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer original-secret" {
			imagePosts.Add(1)
			fmt.Fprint(w, `{"task_id":"private-job","status":"submitted"}`)
			return
		}
		otherPosts.Add(1)
		assert.Equal(t, "Bearer other-secret", r.Header.Get("Authorization"))
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, "other-model", gjson.GetBytes(raw, "model").String())
		assert.True(t, gjson.GetBytes(raw, "async").Bool())
		assert.EqualValues(t, 2, gjson.GetBytes(raw, "n").Int())
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"task_id":"other-id","status":"queued"}`)
	})
	const first = `{"model":"mj-alias","prompt":"lake","async":true}`
	f.request(t, promptHubsImages, "reserved", first, http.StatusAccepted)
	f.balance(t, 9750)
	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	other := model.Channel{
		Type: constant.ChannelTypeOpenAI, Name: "New API", BaseURL: ch.BaseURL, Key: "other-secret",
		Status: common.ChannelStatusEnabled, Group: "default", Priority: common.GetPointer(int64(10)),
		Models: "mj-alias", ModelMapping: common.GetPointer(`{"mj-alias":"other-model"}`),
	}
	other.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderNewAPI})
	require.NoError(t, other.Insert())
	model.InitChannelCache()
	// After a priority change the other provider cannot replay the original
	// submission, but a fresh request still uses its normal per-image price.
	f.request(t, promptHubsImages, "reserved", first, http.StatusConflict)
	f.request(t, promptHubsImages, "fresh", `{"model":"mj-alias","prompt":"lake","async":true,"n":2}`, http.StatusAccepted)
	assert.EqualValues(t, 1, imagePosts.Load())
	assert.EqualValues(t, 1, otherPosts.Load())
	f.balance(t, 9250)
}

func TestPromptHubsImagePreviewRespectsOriginalToken(t *testing.T) {
	f := setupPromptHubsImage(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"url":"https://cdn.example.org/image.png"}]}`)
	})
	receipt := f.request(t, promptHubsImages, "preview", promptHubsImageBody, http.StatusAccepted)
	id := gjson.Get(receipt.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	list := f.request(t, "/v1/tasks/"+id+"/artifacts", "", "", http.StatusOK)
	signed := gjson.Get(list.Body.String(), "artifacts.0.content_url").String()
	require.Contains(t, signed, "/v1/tasks/"+id+"/artifacts/image_0/content?access=")
	client := service.PublicMediaHTTPClient()
	original := client.Transport
	t.Cleanup(func() { client.Transport = original })
	client.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		t.Error("revoked access should not fetch any image")
		w.WriteHeader(http.StatusForbidden)
	})
	token, err := model.ValidateTaskQueryToken("videotestkey")
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		restrict func(*model.Token)
	}{
		{"disabled", func(token *model.Token) { token.Status = common.TokenStatusDisabled }},
		{"expired", func(token *model.Token) { token.ExpiredTime = 1 }},
		{"other IP", func(token *model.Token) { token.AllowIps = common.GetPointer("203.0.113.5") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := *token
			tc.restrict(&changed)
			require.NoError(t, changed.Update())
			saved := httptest.NewRecorder()
			f.engine.ServeHTTP(saved, httptest.NewRequest(http.MethodGet, signed, nil))
			assert.Equal(t, http.StatusNotFound, saved.Code)
			dashboard := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(dashboard)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/task/"+id+"/artifacts", nil)
			ctx.AddParam("task_id", id)
			ctx.Set("id", f.userID)
			controller.GetDashboardTaskArtifacts(ctx)
			assert.Equal(t, http.StatusNotFound, dashboard.Code)
			assert.NotContains(t, dashboard.Body.String(), "access=")
		})
	}
	f.balance(t, 9750)
}
