package router

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHJMVideoRejectedSubmission(t *testing.T) {
	for _, tc := range []struct {
		channel, status    int
		errorCode, message string
	}{
		{constant.ChannelTypeTaskPlugin, http.StatusBadRequest, "invalid_image", "Check the prompt, parameters and reference media"},
		{constant.ChannelTypeNewAPI, http.StatusPaymentRequired, "insufficient_quota", common.UpstreamQuotaErrorMessage},
		{constant.ChannelTypeTaskPlugin, http.StatusBadGateway, "gateway_error", "Check the original task before resubmitting"},
	} {
		t.Run(tc.errorCode, func(t *testing.T) {
			var posts atomic.Int32
			f := setupHJMVideo(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"id":"private-job","charged_amount":8,"error":{"code":%q,"message":"private-error https://private-link/file"}}`, tc.errorCode)
			})
			const body = `{"model":"wan4.0","prompt":"lake"}`
			rejected := f.request(t, "/v1/videos", "", body, tc.status)
			assert.Contains(t, gjson.Get(rejected.Body.String(), "message").String(), tc.message)
			key := rejected.Header().Get("Idempotency-Key")
			require.NotEmpty(t, key)
			f.request(t, "/v1/videos", key, body, http.StatusConflict)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000)
		})
	}
}

func TestHJMVideoUploadPreservesOtherChannelUsingSameAlias(t *testing.T) {
	var posts atomic.Int32
	f := setupHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		assert.Equal(t, "/v1/video_generation", r.URL.Path)
		assert.Equal(t, "Bearer hailuo-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"task_id":"hailuo-job","base_resp":{"status_code":0}}`)
	})
	var hjm model.Channel
	require.NoError(t, model.DB.First(&hjm, f.channelID).Error)
	other := model.Channel{
		Type: constant.ChannelTypeMiniMax, Name: "Hailuo", BaseURL: hjm.BaseURL, Key: "hailuo-secret",
		Status: common.ChannelStatusEnabled, Group: "default", Priority: common.GetPointer(int64(10)),
		Models: "wan4.0", ModelMapping: common.GetPointer(`{"wan4.0":"T2V-01"}`),
	}
	require.NoError(t, other.Insert())
	model.InitChannelCache()
	resp := f.request(t, "/v1/videos", "", `{"model":"wan4.0","prompt":"lake","seconds":6}`, http.StatusOK)
	assert.Empty(t, resp.Header().Get("Idempotency-Key"))
	assert.EqualValues(t, 1, posts.Load())
}
