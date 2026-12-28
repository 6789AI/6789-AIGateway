package router

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPromptHubsMuseSharedVideoSubmission(t *testing.T) {
	const generic = "/v1/tasks/prompthubs_video"
	const standard = "/v1/videos"
	const body = `{"model":"muse-video-2-稳定","prompt":"lake","duration_seconds":10}`
	for _, tc := range []struct {
		name, first, other string
	}{
		{"generic first", generic, standard},
		{"standard first", standard, generic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "POST /v1/videos", r.Method+" "+r.URL.Path)
				assert.Empty(t, r.Header.Get("Idempotency-Key"))
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"private-job-%d","status":"completed","duration_seconds":10}`, posts.Add(1))
			})
			created := f.request(t, tc.first, "muse-one", body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 9400)
			replay := f.request(t, tc.first, "muse-one", body, http.StatusOK)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
			assert.Equal(t, "muse-one", replay.Header().Get("Idempotency-Key"))
			f.request(t, tc.other, "muse-one", body, http.StatusConflict)
			f.request(t, tc.first, "muse-one", strings.Replace(body, "lake", "ocean", 1), http.StatusConflict)
			lookup := f.request(t, videoReceiptPath, "muse-one", "", http.StatusOK)
			assert.Equal(t, id, gjson.Get(lookup.Body.String(), "id").String())
			assert.EqualValues(t, 1, posts.Load())
			var tasks []model.Task
			require.NoError(t, model.DB.Find(&tasks).Error)
			require.Len(t, tasks, 1)
			assert.EqualValues(t, model.TaskStatusSuccess, tasks[0].Status)
			f.balance(t, 9400)
		})
	}
}

func TestPromptHubsMuseGenericLostReceipt(t *testing.T) {
	const path = "/v1/tasks/prompthubs_video"
	const body = `{"model":"muse-video-2-稳定","prompt":"lake"}`
	var posts atomic.Int32
	f := setupPromptHubsVideo(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `{"error":"private-error"}`)
	})
	f.request(t, path, "lost", body, http.StatusBadGateway)
	f.request(t, path, "lost", body, http.StatusConflict)
	f.request(t, "/v1/videos", "lost", body, http.StatusConflict)
	assert.EqualValues(t, 1, posts.Load())
	f.balance(t, 10000)
}
