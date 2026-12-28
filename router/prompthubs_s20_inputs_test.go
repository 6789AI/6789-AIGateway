package router

import (
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPromptHubsS20LegacyReferenceSubmission(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/videos", r.URL.Path)
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{
			"model":"S-2.0-Fast","version":"video.v1","operation":"video_to_video","prompt":"lake",
			"duration_seconds":5,"resolution":"720p","seed":0,"generate_audio":false,"watermark":false,"return_last_frame":false,
			"media_inputs":[
				{"kind":"image","role":"reference","url":"https://media.example/pier.png"},
				{"kind":"video","role":"reference","url":"https://media.example/two.mp4?s=a%2Fb&v=1&v=2"},
				{"kind":"video","role":"reference","url":"https://media.example/one.mp4"},
				{"kind":"audio","role":"audio_reference","url":"https://media.example/audio.wav"}
			],"referenceVideoDurations":[3.75,11.25]
		}`, string(raw))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
	})
	f.request(t, "/v1/videos", "legacy", `{
		"model":"s20-fast","prompt":"lake","reference_images":["https://media.example/pier.png"],
		"referenceVideos":["https://media.example/two.mp4?s=a%2Fb&v=1&v=2","https://media.example/one.mp4"],
		"audios":["https://media.example/audio.wav"],"return_last_frame":false,
		"options":{"generate_audio":false,"watermark":false,"seed":0,"referenceVideoDurations":[3.75,11.25]}
	}`, http.StatusOK)
	assert.EqualValues(t, 1, posts.Load())
}

func TestPromptHubsS20RejectsInvalidInputsBeforeCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	const single = `"media_inputs":[{"kind":"video","role":"reference","url":"https://media.example/private-link?signature=secret"}]`
	for _, tc := range []struct{ name, model, fields string }{
		{"missing-duration", "s20-alias", single},
		{"zero-duration", "s20-fast", single + `,"referenceVideoDurations":[0]`},
		{"single-too-long", "s20-mini", single + `,"referenceVideoDurations":[15.001]`},
		{"total-too-long", "s20-alias", `"videos":["https://media.example/a","https://media.example/b"],"referenceVideoDurations":[7.5,7.501]`},
		{"missing-second-duration", "s20-fast", `"reference_videos":["https://media.example/a","https://media.example/b"],"options":{"referenceVideoDurations":[5]}`},
		{"output-too-long", "s20-mini", `"duration_seconds":16`},
		{"unsupported-1080p", "s20-fast", `"resolution":"1080p"`},
		{"unsupported-4k", "s20-mini", `"resolution":"4k"`},
		{"first-frame-alone", "s20-alias", `"first_frame_url":"https://media.example/pier.png"`},
		{"edit", "s20-fast", single + `,"referenceVideoDurations":[5],"options":{"omni_reference_task_type":"edit"}`},
		{"extend", "s20-mini", single + `,"referenceVideoDurations":[5],"omni_reference_task_type":"extend"`},
		{"explicit-draft", "s20-alias", `"draft":false`},
		{"draft-upgrade", "s20-alias", `"draft_task_id":"task_preview","resolution":"1080p"`},
		{"meter-override", "s20-alias", single + `,"referenceVideoDurations":[5],"resolution":"4k","has_video":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"` + tc.model + `","prompt":"lake",` + tc.fields + `}`
			rec := f.request(t, "/v1/videos", tc.name, body, http.StatusBadRequest)
			for _, value := range []string{"S-2.0-", "prompthubs_video", "media.example", "signature=secret"} {
				assert.NotContains(t, rec.Body.String(), value)
			}
			assert.Zero(t, posts.Load())
			f.balance(t, 10000)
		})
	}
}
