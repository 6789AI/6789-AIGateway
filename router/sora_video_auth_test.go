package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSoraVideoReadAfterFinalQuotaReservation(t *testing.T) {
	var downloads atomic.Int32
	f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprint(w, `{"id":"job-42","status":"queued"}`)
		case "GET /v1/videos/job-42":
			fmt.Fprint(w, `{"id":"job-42","status":"completed","seconds":8,"video_available":true,
				"charged_amount":45,"request":{"reference_images":["https://internal.invalid/ref"]},
				"video_url":"https://internal.invalid/job-42?sig=private","upstream_id":"job-42"}`)
		case "GET /v1/videos/job-42/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "video-bytes")
		default:
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Updates(map[string]any{
		"remain_quota": 500, "model_limits_enabled": true, "model_limits": "video-alias",
	}).Error)
	receipt := f.request(t, "/v1/videos", "last", soraAliasSubmission, http.StatusOK)
	id := gjson.Get(receipt.Body.String(), "id").String()
	require.NotEmpty(t, id)
	query := "/v1/videos/" + id
	f.request(t, query, "", "", http.StatusOK)

	// An unrelated paid request can persist exhaustion before the job finishes.
	_, err := model.ValidateUserToken("videotestkey")
	require.ErrorIs(t, err, model.ErrTokenInvalid)
	service.RunTaskPollingOnce(t.Context(), nil)
	for _, path := range []string{query, "/v1/video/generations/" + id} {
		body := f.request(t, path, "", "", http.StatusOK).Body.String()
		video := gjson.Parse(body)
		if path != query {
			assert.Equal(t, id, video.Get("data.task_id").String())
			video = video.Get("data.data")
		}
		assert.Equal(t, "completed", video.Get("status").String())
		assert.Equal(t, id, video.Get("id").String())
		assert.EqualValues(t, 8, video.Get("seconds").Int())
		assert.Contains(t, video.Get("video_url").String(), query+"/content")
		assert.NotContains(t, body, "job-42")
		assert.NotContains(t, body, "internal.invalid")
		assert.NotContains(t, body, "charged_amount")
	}
	saved, found, err := model.GetByTaskId(f.userID, id)
	require.NoError(t, err)
	require.True(t, found)
	public, err := common.Marshal(relay.TaskModel2Dto(saved))
	require.NoError(t, err)
	assert.NotContains(t, string(public), "internal.invalid")
	assert.NotContains(t, string(public), "charged_amount")
	assert.NotContains(t, string(public), constant.FluxPortSD25Line1)
	assert.Contains(t, string(relay.TaskModel2Dto(saved, true).Data), "charged_amount")
	content := f.request(t, query+"/content", "", "", http.StatusOK)
	assert.Equal(t, "video-bytes", content.Body.String())

	owner, err := model.ValidateTaskQueryToken("videotestkey")
	require.NoError(t, err)
	assert.Equal(t, common.TokenStatusExhausted, owner.Status)
	assert.Zero(t, owner.RemainQuota)
	assert.Equal(t, 500, owner.UsedQuota)
	other := model.Token{UserId: f.userID, Key: "differentkey", Status: common.TokenStatusExhausted}
	require.NoError(t, model.DB.Create(&other).Error)
	for _, path := range []string{query, query + "/content"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer sk-"+other.Key)
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	}

	foreign := model.Task{TaskID: "not-sora", UserId: f.userID, Platform: "35", Action: constant.TaskActionTextToVideo,
		PrivateData: model.TaskPrivateData{TokenId: owner.Id}}
	require.NoError(t, model.DB.Create(&foreign).Error)
	f.request(t, "/v1/videos/not-sora", "", "", http.StatusUnauthorized)
	for _, tc := range []struct {
		name       string
		status     int
		expires    int64
		model, ips string
		want       int
	}{
		{"disabled", common.TokenStatusDisabled, -1, "video-alias", "", http.StatusUnauthorized},
		{"expired", common.TokenStatusExhausted, 1, "video-alias", "", http.StatusUnauthorized},
		{"different model", common.TokenStatusExhausted, -1, "sora-2", "", http.StatusUnauthorized},
		{"IP restriction", common.TokenStatusExhausted, -1, "video-alias", "127.0.0.1", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := *owner
			token.Status, token.ExpiredTime, token.ModelLimits, token.AllowIps = tc.status, tc.expires, tc.model, &tc.ips
			require.NoError(t, token.Update())
			f.request(t, query, "", "", tc.want)
			f.request(t, query+"/content", "", "", tc.want)
		})
	}
	assert.EqualValues(t, 1, downloads.Load())
}

func TestSoraVideoRefundRestoresExhaustedToken(t *testing.T) {
	f := setupSoraSubmission(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"id":"job-42","status":"queued"}`)
			return
		}
		fmt.Fprint(w, `{"id":"job-42","status":"failed","error":{"message":"internal error for job-42 at https://internal.invalid"},"charged_amount":45}`)
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).
		Update("model_mapping", `{"video-alias":"SD2.5-多尺寸-线路3"}`).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 500).Error)
	receipt := f.request(t, "/v1/video/generations", "last", soraAliasSubmission, http.StatusOK)
	id := gjson.Get(receipt.Body.String(), "id").String()
	require.NotEmpty(t, id)
	_, err := model.ValidateUserToken("videotestkey")
	require.ErrorIs(t, err, model.ErrTokenInvalid)
	f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)

	service.RunTaskPollingOnce(t.Context(), nil)
	token, err := model.ValidateUserToken("videotestkey")
	require.NoError(t, err)
	assert.Equal(t, common.TokenStatusEnabled, token.Status)
	assert.Equal(t, 500, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
	query := "/v1/videos/" + id
	for _, path := range []string{query, "/v1/video/generations/" + id} {
		body := f.request(t, path, "", "", http.StatusOK).Body.String()
		video := gjson.Parse(body)
		if path != query {
			video = video.Get("data.data")
		}
		assert.Equal(t, "failed", video.Get("status").String())
		assert.NotEmpty(t, video.Get("error.message").String())
		assert.NotContains(t, body, "job-42")
		assert.NotContains(t, body, "internal.invalid")
		assert.NotContains(t, body, "charged_amount")
	}
}
