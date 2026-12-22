package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const soraAliasSubmission = `{"model":"video-alias","prompt":"scene","seconds":8,"aspect_ratio":"16:9","reference_images":["https://example.com/a.jpg"]}`

func setupSoraSubmission(t *testing.T, typ int, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	allowLegacySoraTestUpstream(t)
	f := setupFluxVideo(t, typ, upstream)
	var ch model.Channel
	require.NoError(t, model.DB.First(&ch, f.channelID).Error)
	settings := dto.ChannelOtherSettings{DisableTaskPollingSleep: true}
	if typ == constant.ChannelTypeSora {
		settings.VideoProtocol = dto.VideoProtocolOpenAI
		// Even a channel that copies all client headers must keep the key local.
		ch.HeaderOverride = common.GetPointer(`{"*":true}`)
	}
	if typ == constant.ChannelTypeTaskPlugin || typ == constant.ChannelTypeNewAPI {
		ch.SetSetting(dto.ChannelSettings{TaskPluginKey: "sora"})
	}
	ch.SetOtherSettings(settings)
	ch.Models = "video-alias,sora-2"
	ch.ModelMapping = common.GetPointer(`{"video-alias":"SD2.5-301010-线路1"}`)
	require.NoError(t, model.DB.Save(&ch).Error)
	require.NoError(t, ch.UpdateAbilities(nil))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"video-alias":0.5,"sora-2":0.5}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.task_duration_multiplier": `{"video-alias":false,"sora-2":false}`,
	}))
	return f
}

func TestSoraVideoSubmissionReplay(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		channel          int
		claimed          bool
	}{
		{"unclaimed model", "/v1/videos", soraAliasSubmission, constant.ChannelTypeOpenAI, false},
		{"plugin endpoint", "/v1/videos", `{"model":"sora-2","prompt":"scene","seconds":4}`, constant.ChannelTypeSora, true},
		{"explicit Sora plugin", "/v1/videos", `{"model":"sora-2","prompt":"scene","seconds":4}`, constant.ChannelTypeTaskPlugin, true},
		{"New API Sora binding", "/v1/videos", `{"model":"sora-2","prompt":"scene","seconds":4}`, constant.ChannelTypeNewAPI, true},
		{"legacy endpoint", "/v1/video/generations", soraAliasSubmission, constant.ChannelTypeSora, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupSoraSubmission(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/v1/videos", r.URL.Path)
				assert.Empty(t, r.Header.Get("Idempotency-Key"))
				assert.Empty(t, r.Header.Get("X-Idempotency-Key"))
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
			})
			first := f.request(t, tc.path, "client-key", tc.body, http.StatusOK)
			id := gjson.Get(first.Body.String(), "id").String()
			require.NotEmpty(t, id)
			assert.Equal(t, "client-key", first.Header().Get("Idempotency-Key"))
			if tc.claimed {
				assert.Equal(t, "video", gjson.Get(first.Body.String(), "object").String())
			} else {
				assert.Equal(t, id, gjson.Get(first.Body.String(), "task_id").String())
			}
			replay := f.request(t, tc.path, "client-key", tc.body, http.StatusOK)
			assert.JSONEq(t, first.Body.String(), replay.Body.String())
			assert.JSONEq(t, first.Header().Get("X-New-Api-Other-Ratios"), replay.Header().Get("X-New-Api-Other-Ratios"))
			f.request(t, tc.path, "client-key", strings.Replace(tc.body, "scene", "another", 1), http.StatusConflict)
			if !tc.claimed {
				f.request(t, tc.path, "client-key", strings.Replace(tc.body, "a.jpg", "b.jpg", 1), http.StatusConflict)
			}
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 9500)

			next := f.request(t, tc.path, "new-key", tc.body, http.StatusOK)
			assert.NotEqual(t, id, gjson.Get(next.Body.String(), "id").String())
			assert.EqualValues(t, 2, posts.Load())
			f.balance(t, 9000)
		})
	}
}

func TestSoraVideoGeneratedKeyAndProtocolChange(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Idempotency-Key"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
	})
	const path = "/v1/videos"
	first := f.request(t, path, "", soraAliasSubmission, http.StatusOK)
	key := first.Header().Get("Idempotency-Key")
	require.NotEmpty(t, key)
	f.request(t, "/v1/video/generations", key, soraAliasSubmission, http.StatusConflict)
	retry := f.request(t, path, key, soraAliasSubmission, http.StatusOK)
	assert.JSONEq(t, first.Body.String(), retry.Body.String())
	next := f.request(t, path, "", soraAliasSubmission, http.StatusOK)
	assert.NotEmpty(t, next.Header().Get("Idempotency-Key"))
	assert.NotEqual(t, key, next.Header().Get("Idempotency-Key"))
	assert.NotEqual(t, gjson.Get(first.Body.String(), "id").String(), gjson.Get(next.Body.String(), "id").String())
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
		"settings":      `{"video_protocol":"fluxport"}`,
		"model_mapping": `{"video-alias":"minimax-h3-满血"}`,
	}).Error)
	f.request(t, path, key, soraAliasSubmission, http.StatusConflict)
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9000)
}

func TestSoraVideoKeyIsScopedToToken(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"job-%d","status":"queued"}`, posts.Add(1))
	})
	other := model.Token{UserId: f.userID, Name: "second", Key: "secondkey", RemainQuota: 2500, Status: common.TokenStatusEnabled}
	require.NoError(t, model.DB.Create(&other).Error)
	const path = "/v1/videos"
	f.request(t, path, strings.Repeat("a", 201), soraAliasSubmission, http.StatusBadRequest)
	first := f.request(t, path, "shared", soraAliasSubmission, http.StatusOK)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(soraAliasSubmission))
	req.Header.Set("Authorization", "Bearer sk-secondkey")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "shared")
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotEqual(t, gjson.Get(first.Body.String(), "id").String(), gjson.Get(rec.Body.String(), "id").String())
	replay := f.request(t, path, "shared", soraAliasSubmission, http.StatusOK)
	assert.JSONEq(t, first.Body.String(), replay.Body.String())
	assert.EqualValues(t, 2, posts.Load())
	require.NoError(t, model.DB.First(&other, other.Id).Error)
	assert.Equal(t, 2000, other.RemainQuota)
	var user model.User
	require.NoError(t, model.DB.First(&user, f.userID).Error)
	assert.Equal(t, 9000, user.Quota)
}

func TestUnkeyedVideoLeavesHailuoProtocolUnchanged(t *testing.T) {
	var posts atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeMiniMax, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/video_generation", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"task_id":"hailuo-%d","base_resp":{"status_code":0}}`, posts.Add(1))
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
		"settings": "{}", "model_mapping": `{"video-alias":"T2V-01"}`,
	}).Error)
	const body = `{"model":"video-alias","prompt":"scene","seconds":6}`
	rec := f.request(t, "/v1/videos", "", body, http.StatusOK)
	assert.Empty(t, rec.Header().Get("Idempotency-Key"))
	assert.EqualValues(t, 1, posts.Load())
	var reservations int64
	require.NoError(t, model.DB.Model(&model.TaskSubmission{}).Count(&reservations).Error)
	assert.Zero(t, reservations)
}

func TestSoraVideoRejectsAmbiguousBillingBeforeDispatch(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
	})
	const path = "/v1/videos"
	const key = "fix-invalid-request"
	for _, fields := range []string{
		`"seconds":4,"n":2`,
		`"seconds":4,"duration":8`,
		`"seconds":true`,
		`"duration":4.5`,
	} {
		f.request(t, path, key, `{"model":"sora-2","prompt":"scene",`+fields+`}`, http.StatusBadRequest)
	}
	for _, fields := range []map[string]string{
		{"model": "sora-2", "prompt": "scene", "seconds": "4", "n": "2"},
		{"model": "sora-2", "prompt": "scene", "seconds": "4", "duration": "8"},
	} {
		contentType, body := multipartRequest(t, fields)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-videotestkey")
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	require.Zero(t, posts.Load())
	f.balance(t, 10000)
	// Local validation must not burn the key for a corrected single video.
	f.request(t, path, key, `{"model":"sora-2","prompt":"scene","n":1,"seconds":"4","duration":4}`, http.StatusOK)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9500)
}

func TestSoraVideoMultipartReplay(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		assert.Equal(t, "sora-2", r.FormValue("model"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
	})
	// Each SDK attempt builds a fresh form with a different MIME boundary.
	fields := map[string]string{"model": "sora-2", "prompt": "scene", "seconds": "4"}
	var first string
	for _, tc := range []struct {
		content string
		status  int
	}{
		{"frame A", http.StatusOK},
		{"frame A", http.StatusOK},
		{"frame B", http.StatusConflict},
	} {
		contentType, body := multipartRequest(t, fields, formFile{
			field: "input_reference", filename: "scene.png", contentType: "image/png", content: []byte(tc.content),
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-videotestkey")
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Idempotency-Key", "form")
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		if first == "" {
			first = rec.Body.String()
		} else if tc.status == http.StatusOK {
			assert.JSONEq(t, first, rec.Body.String())
		}
	}
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9500)
}

func TestSoraVideoUnconfirmedSubmission(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	const path = "/v1/video/generations"
	invalid := strings.Replace(soraAliasSubmission, `"seconds":8`, `"seconds":31`, 1)
	f.request(t, path, "retry", invalid, http.StatusBadRequest)
	assert.Zero(t, posts.Load())
	f.request(t, path, "retry", soraAliasSubmission, http.StatusBadGateway)
	f.request(t, path, "retry", soraAliasSubmission, http.StatusConflict)
	f.request(t, videoReceiptPath, "retry", "", http.StatusConflict)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
}

func TestSoraVideoReplayAfterRefund(t *testing.T) {
	var posts atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
			return
		}
		assert.Equal(t, "/v1/videos/private-job", r.URL.Path)
		fmt.Fprint(w, `{"id":"private-job","status":"failed","error":{"message":"private-error"}}`)
	})
	const body = `{"model":"sora-2","prompt":"scene","seconds":4}`
	first := f.request(t, "/v1/videos", "refunded", body, http.StatusOK)
	f.balance(t, 9500)
	service.RunTaskPollingOnce(t.Context(), nil)
	f.balance(t, 10000)
	replay := f.request(t, "/v1/videos", "refunded", body, http.StatusOK)
	assert.Equal(t, gjson.Get(first.Body.String(), "id").String(), gjson.Get(replay.Body.String(), "id").String())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
}

func TestSoraVideoLateReceiptSurvivesRetry(t *testing.T) {
	var posts atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		if posts.Add(1) == 1 {
			close(entered)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
	})
	const path = "/v1/videos"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(soraAliasSubmission))
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Content-Type", "application/json")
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
		// The client disconnects after the provider has received the POST.
		cancel()
	case <-done:
		t.Fatalf("first request never reached the provider: %s", rec.Body.String())
	}
	f.request(t, videoReceiptPath, "slow", "", http.StatusConflict)
	busy := f.request(t, path, "slow", soraAliasSubmission, http.StatusConflict)
	assert.Contains(t, busy.Body.String(), "idempotency_in_progress")
	// Advance only the lease clock. The original POST is still awaiting a receipt.
	expire := model.DB.Model(&model.TaskSubmission{}).Where("user_id = ?", f.userID).UpdateColumn("lease_expires_at", 1)
	require.NoError(t, expire.Error)
	require.EqualValues(t, 1, expire.RowsAffected)
	late := f.request(t, path, "slow", soraAliasSubmission, http.StatusConflict)
	assert.Contains(t, late.Body.String(), "idempotency_uncertain")
	finish()
	replay := f.request(t, path, "slow", soraAliasSubmission, http.StatusOK)
	task, found, err := model.GetByTaskId(f.userID, gjson.Get(replay.Body.String(), "id").String())
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "private-job", task.GetUpstreamTaskID())
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 9500)
}

const videoReceiptPath = "/v1/video/submissions/lookup"

func TestVideoReceiptRequiresOriginalTokenWithoutRequiringQuotaOrChannel(t *testing.T) {
	for _, path := range []string{"/v1/videos", "/v1/video/generations"} {
		t.Run(path, func(t *testing.T) {
			var posts atomic.Int32
			f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"private-job","status":"queued","url":"https://private-link","charged_amount":99}`)
			})
			const key = "canvas-video-recover"
			f.request(t, videoReceiptPath, "", "", http.StatusBadRequest)
			f.request(t, videoReceiptPath, key, "", http.StatusNotFound)
			require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 500).Error)
			first := f.request(t, path, key, soraAliasSubmission, http.StatusOK)
			id := gjson.Get(first.Body.String(), "id").String()
			require.NotEmpty(t, id)
			// Reading a paid receipt must work even if a prior request has
			// already persisted the exhausted status on the token.
			_, err := model.ValidateUserToken("videotestkey")
			require.ErrorIs(t, err, model.ErrTokenInvalid)
			receipt := f.request(t, videoReceiptPath, key, "", http.StatusOK)
			assert.Equal(t, "private, no-store", receipt.Header().Get("Cache-Control"))
			assert.Equal(t, id, gjson.Get(receipt.Body.String(), "id").String())
			assert.Equal(t, "video-alias", gjson.Get(receipt.Body.String(), "model").String())
			assert.Equal(t, "queued", gjson.Get(receipt.Body.String(), "status").String())
			assert.NotContains(t, receipt.Body.String(), "https://example.com")
			f.request(t, path, "new-key", soraAliasSubmission, http.StatusUnauthorized)
			f.request(t, path, "", soraAliasSubmission, http.StatusUnauthorized)
			f.request(t, path, key, strings.Replace(soraAliasSubmission, "scene", "other", 1), http.StatusConflict)
			dup := f.request(t, path, key, soraAliasSubmission, http.StatusOK)
			assert.JSONEq(t, first.Body.String(), dup.Body.String())

			// Disable the only channel. Neither the new lookup nor a matching
			// retry may depend on successful routing or contact the provider.
			ch, err := model.GetChannelById(f.channelID, true)
			require.NoError(t, err)
			ch.Status = common.ChannelStatusManuallyDisabled
			require.NoError(t, model.DB.Save(ch).Error)
			require.NoError(t, ch.UpdateAbilities(nil))
			after := f.request(t, path, key, soraAliasSubmission, http.StatusOK)
			assert.JSONEq(t, first.Body.String(), after.Body.String())
			found := f.request(t, videoReceiptPath, key, "", http.StatusOK)
			assert.JSONEq(t, receipt.Body.String(), found.Body.String())

			other := model.Token{UserId: f.userID, Key: "otherkey", Name: "other", Status: common.TokenStatusEnabled, RemainQuota: 5000}
			require.NoError(t, model.DB.Create(&other).Error)
			req := httptest.NewRequest(http.MethodGet, videoReceiptPath, nil)
			req.Header.Set("Authorization", "Bearer sk-otherkey")
			req.Header.Set("Idempotency-Key", key)
			rec := httptest.NewRecorder()
			f.engine.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusNotFound, rec.Code)
			assert.NotContains(t, rec.Body.String(), id)
			for _, tc := range []struct {
				updates map[string]any
				code    int
			}{
				{map[string]any{"model_limits_enabled": true, "model_limits": "different-model"}, http.StatusForbidden},
				{map[string]any{"model_limits_enabled": false, "status": common.TokenStatusDisabled}, http.StatusUnauthorized},
				{map[string]any{"status": common.TokenStatusExhausted, "expired_time": 1}, http.StatusUnauthorized},
			} {
				require.NoError(t, model.DB.Model(&model.Token{}).Where("name = ?", "video").Updates(tc.updates).Error)
				f.request(t, videoReceiptPath, key, "", tc.code)
				f.request(t, path, key, soraAliasSubmission, tc.code)
			}
			assert.EqualValues(t, 1, posts.Load())
			var user model.User
			var token model.Token
			require.NoError(t, model.DB.First(&user, f.userID).Error)
			require.NoError(t, model.DB.Where("name = ?", "video").First(&token).Error)
			assert.Equal(t, 9500, user.Quota)
			assert.Zero(t, token.RemainQuota)
			assert.Equal(t, 500, token.UsedQuota)
		})
	}
}

func TestVideoSubmissionKeyAcrossHailuoAndSora(t *testing.T) {
	allowLegacySoraTestUpstream(t)
	var hailuo, sora atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	f := setupFluxVideo(t, constant.ChannelTypeMiniMax, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/video_generation":
			if hailuo.Add(1) == 1 {
				close(started)
				<-release
			}
			fmt.Fprint(w, `{"task_id":"hailuo-1","base_resp":{"status_code":0}}`)
		case "/v1/videos":
			sora.Add(1)
			fmt.Fprint(w, `{"id":"new-sora","status":"queued"}`)
		default:
			t.Errorf("unexpected POST %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	firstChannel, err := model.GetChannelById(f.channelID, true)
	require.NoError(t, err)
	firstChannel.SetOtherSettings(dto.ChannelOtherSettings{})
	firstChannel.ModelMapping = common.GetPointer(`{"video-alias":"T2V-01"}`)
	require.NoError(t, model.DB.Save(firstChannel).Error)
	const path = "/v1/videos"
	const body = `{"model":"video-alias","prompt":"scene","seconds":6}`
	const key = "same-creation"
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.engine.ServeHTTP(first, req)
	}()
	finish := sync.OnceFunc(func() { close(release); <-done })
	defer finish()
	select {
	case <-started:
	case <-done:
		t.Fatalf("first request did not reach Hailuo: %s", first.Body.String())
	}
	firstChannel.Status = common.ChannelStatusManuallyDisabled
	require.NoError(t, model.DB.Save(firstChannel).Error)
	require.NoError(t, firstChannel.UpdateAbilities(nil))
	second := &model.Channel{Type: constant.ChannelTypeSora, Name: "Sora fallback", Key: "testkey", BaseURL: firstChannel.BaseURL, Group: "default", Status: common.ChannelStatusEnabled, Models: "video-alias", ModelMapping: common.GetPointer(`{"video-alias":"SD2.5-301010-线路1"}`)}
	require.NoError(t, second.Insert())
	f.request(t, path, key, body, http.StatusConflict)
	finish()
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	assert.Empty(t, first.Header().Get("Idempotency-Key"))
	saved := f.request(t, path, key, body, http.StatusOK)
	assert.Equal(t, gjson.Get(first.Body.String(), "id").String(), gjson.Get(saved.Body.String(), "id").String())
	f.request(t, path, key, strings.Replace(body, "scene", "new", 1), http.StatusConflict)
	assert.EqualValues(t, 1, hailuo.Load())
	assert.Zero(t, sora.Load())
	f.balance(t, 9500)
	// With an intentionally new key the new provider must still work.
	f.request(t, path, "fresh", body, http.StatusOK)
	assert.EqualValues(t, 1, sora.Load())
	f.balance(t, 6500)
}
