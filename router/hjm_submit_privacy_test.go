package router

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHJMVideoSubmissionPrivacy(t *testing.T) {
	oldErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = oldErrorLog })
	const rejected = `{"error":{"code":"model_not_found","message":"private-error https://private-link/file?sig=private-value"},"task_id":"private-job","charged_amount":99}`
	const unknown = "Check the original task before resubmitting"
	for _, tc := range []struct {
		name, model, key      string
		setup                 func(*testing.T, int, http.HandlerFunc) fluxVideoFixture
		channel, status, want int
		payload, message      string
	}{
		{"Kling rejected", "kling-4.5", "rejected", setupHJMKling,
			constant.ChannelTypeTaskPlugin, 422, 422, rejected, "Check the prompt, parameters and reference media"},
		{"C19 gateway error", "c19-alias", "nested", setupHJMC19,
			constant.ChannelTypeNewAPI, 503, 503, rejected, unknown},
		{"C19 gateway timeout without idempotency key", "c19-alias", "", setupHJMC19,
			constant.ChannelTypeNewAPI, 504, 504, rejected, unknown},
		{"Kling upstream quota", "kling-4.5", "quota", setupHJMKling,
			constant.ChannelTypeNewAPI, 402, 402, `{"error":{"message":"insufficient_quota, private-error","balance":19}}`, common.UpstreamQuotaErrorMessage},
		{"C19 uncertain gateway quota", "c19-alias", "", setupHJMC19,
			constant.ChannelTypeNewAPI, 503, 503, `{"error":{"message":"insufficient_quota, private-error","balance":19}}`, common.UpstreamQuotaErrorMessage},
		{"C19 invalid receipt", "c19-alias", "", setupHJMC19,
			constant.ChannelTypeTaskPlugin, 202, 502, `{"error":"private-error","id":"private-job?secret"}`, unknown},
		{"Kling malformed reply", "kling-4.5", "", setupHJMKling,
			constant.ChannelTypeTaskPlugin, 200, 502, "<html>private-error</html>", unknown},
		{"Kling transport closed", "kling-4.5", "", setupHJMKling,
			constant.ChannelTypeTaskPlugin, 0, 500, "", unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := tc.setup(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				if tc.status == 0 {
					panic(http.ErrAbortHandler)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set(common.RequestIdKey, "private-request-id")
				w.Header().Set("Location", "https://private-link/file?sig=private-value")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.payload)
			})
			body := `{"model":"` + tc.model + `","prompt":"lake"}`
			reply := f.request(t, "/v1/videos", tc.key, body, tc.want)
			assert.Contains(t, gjson.Get(reply.Body.String(), "message").String(), tc.message)
			assert.Empty(t, reply.Header().Get("Location"))
			assert.NotContains(t, fmt.Sprint(reply.Header()), "private-")
			if tc.key != "" {
				f.request(t, "/v1/videos", tc.key, body, http.StatusConflict)
			} else {
				// Unkeyed requests refund the wallet and then the token asynchronously.
				require.Eventually(t, func() bool {
					var token model.Token
					return model.DB.Where("user_id = ?", f.userID).First(&token).Error == nil && token.RemainQuota == 10000
				}, 3*time.Second, 10*time.Millisecond)
			}
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000)

			visible, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeError}, 0, 10)
			require.NoError(t, err)
			require.Len(t, visible, 1)
			raw, err := common.Marshal(visible)
			require.NoError(t, err)
			for _, detail := range []string{"private-", "charged_amount", "original-secret", "model_not_found", "seedance2.5-C19", "hjm_"} {
				assert.NotContains(t, string(raw), detail)
			}
			if tc.status != 0 {
				var internal model.Log
				require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeError).First(&internal).Error)
				assert.Equal(t, "private-request-id", internal.UpstreamRequestId)
				assert.EqualValues(t, tc.want, gjson.Get(internal.Other, "status_code").Int())
			}
		})
	}
}

func TestHJMVideoAliasValidation(t *testing.T) {
	f := setupHJMKling(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid request reached upstream")
		w.WriteHeader(http.StatusBadRequest)
	})
	body := `{"model":"kling-4.5（线路1）","prompt":"lake","resolution":"480p","first_frame":"https://example.com/frame.jpg"}`
	for _, path := range []string{"/v1/videos", "/v1/tasks/hjm_kling"} {
		res := f.request(t, path, "", body, http.StatusBadRequest)
		assert.Contains(t, res.Body.String(), "resolution")
		assert.NotContains(t, res.Body.String(), "kling-4.5-clip-xm")
		assert.NotContains(t, res.Body.String(), "hjm_kling")
	}

	// A request plugin can rewrite the body after the first decode. The
	// final decoder must preserve the same field hint and alias boundary.
	chain, err := taskPluginProtocolHandlers("openai_video", "create")
	require.NoError(t, err)
	dispatch := chain[len(chain)-1]
	chain[len(chain)-1] = func(c *gin.Context) {
		common.CleanupBodyStorage(c)
		storage, err := common.CreateBodyStorage([]byte(body))
		require.NoError(t, err)
		c.Set(common.KeyBodyStorage, storage)
		defer common.CleanupBodyStorage(c)
		require.Nil(t, middleware.RefreshTaskPluginRequest(c))
		dispatch(c)
	}
	f.engine = gin.New()
	f.engine.POST("/v1/videos", chain...)
	res := f.request(t, "/v1/videos", "", strings.Replace(body, "480p", "1080p", 1), http.StatusBadRequest)
	assert.Contains(t, res.Body.String(), "resolution")
	assert.NotContains(t, res.Body.String(), "kling-4.5-clip-xm")
	assert.NotContains(t, res.Body.String(), "hjm_kling")
	f.balance(t, 10000)
}
