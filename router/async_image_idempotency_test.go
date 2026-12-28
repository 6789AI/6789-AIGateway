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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func setupMixedAsyncImages(t *testing.T, provider string, handler http.HandlerFunc) (fluxVideoFixture, *model.Channel) {
	t.Helper()
	f := setupPromptHubsImage(t, handler)
	var promptHubs model.Channel
	require.NoError(t, model.DB.First(&promptHubs, f.channelID).Error)
	legacy := model.Channel{
		Type: constant.ChannelTypeOpenAI, Name: "Legacy", BaseURL: promptHubs.BaseURL, Key: "other-secret",
		Status: common.ChannelStatusEnabled, Group: "default", Priority: common.GetPointer(int64(10)),
		Models: "mj-alias", ModelMapping: promptHubs.ModelMapping, HeaderOverride: common.GetPointer(`{"*":true}`),
	}
	if provider == dto.AsyncImageProviderAli {
		legacy.Type = constant.ChannelTypeAli
		legacy.ModelMapping = common.GetPointer(`{"mj-alias":"wanx-v1"}`)
	}
	legacy.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: provider, DisableTaskPollingSleep: true})
	require.NoError(t, legacy.Insert())
	model.InitChannelCache()
	return f, &promptHubs
}

func TestAsyncImageReservationSurvivesProviderSwitch(t *testing.T) {
	const body = `{"model":"mj-alias","prompt":"lake","async":true}`
	for _, provider := range []string{dto.AsyncImageProviderNewAPI, dto.AsyncImageProviderAli} {
		t.Run(provider, func(t *testing.T) {
			var posts atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			f, promptHubs := setupMixedAsyncImages(t, provider, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer other-secret", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Idempotency-Key"))
				assert.Empty(t, r.Header.Get("X-Idempotency-Key"))
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					if posts.Add(1) == 1 {
						close(entered)
						<-release
					}
					if provider == dto.AsyncImageProviderAli {
						fmt.Fprint(w, `{"output":{"task_id":"original","task_status":"PENDING"}}`)
					} else {
						w.WriteHeader(http.StatusAccepted)
						fmt.Fprint(w, `{"task_id":"original","status":"queued"}`)
					}
					return
				}
				if provider == dto.AsyncImageProviderAli {
					fmt.Fprint(w, `{"output":{"task_id":"original","task_status":"SUCCEEDED","results":[{"url":"https://example.org/a.png"}]},"usage":{"image_count":1}}`)
				} else {
					fmt.Fprint(w, `{"task_id":"original","status":"completed","data":[{"url":"https://example.org/a.png"}]}`)
				}
			})

			// A local validation error must not consume the key or the balance.
			f.request(t, promptHubsImages, "image", strings.Replace(body, `"async"`, `"n":129,"async"`, 1), http.StatusBadRequest)
			f.balance(t, 10000)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, promptHubsImages, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer sk-videotestkey")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "image")
			req.Header.Set("X-Idempotency-Key", "alternate")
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
				t.Fatalf("submission did not reach provider: %s", rec.Body)
			}

			// Lose the client after the provider received the POST. The same
			// key must also block another provider before the receipt arrives.
			cancel()
			f.request(t, promptHubsImages, "image", body, http.StatusConflict)
			promptHubs.Priority = common.GetPointer(int64(20))
			require.NoError(t, promptHubs.Update())
			model.InitChannelCache()
			f.request(t, promptHubsImages, "image", body, http.StatusConflict)
			finish()
			require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
			id := gjson.Get(rec.Body.String(), "task_id").String()
			require.NotEmpty(t, id)
			f.balance(t, 9750)
			service.RunTaskPollingOnce(t.Context(), nil)
			f.request(t, promptHubsImages, "image", body, http.StatusConflict)

			promptHubs.Priority = common.GetPointer(int64(1))
			require.NoError(t, promptHubs.Update())
			model.InitChannelCache()
			replay := f.request(t, promptHubsImages, "image", body, http.StatusAccepted)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "task_id").String())
			assert.Equal(t, "completed", gjson.Get(replay.Body.String(), "status").String())
			f.request(t, promptHubsImages, "image", strings.Replace(body, "lake", "river", 1), http.StatusConflict)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 9750)
		})
	}
}

func TestAsyncImageUnconfirmedPostCannotFailOver(t *testing.T) {
	var posts atomic.Int32
	f, promptHubs := setupMixedAsyncImages(t, dto.AsyncImageProviderNewAPI, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	})
	const body = `{"model":"mj-alias","prompt":"lake","async":true}`
	f.request(t, promptHubsImages, "uncertain", body, http.StatusGatewayTimeout)
	f.balance(t, 10000)
	f.request(t, promptHubsImages, "uncertain", body, http.StatusConflict)
	promptHubs.Priority = common.GetPointer(int64(20))
	require.NoError(t, promptHubs.Update())
	model.InitChannelCache()
	f.request(t, promptHubsImages, "uncertain", body, http.StatusConflict)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
}
