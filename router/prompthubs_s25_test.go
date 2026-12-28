package router

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type promptHubsCallbackTransport func(*http.Request) (*http.Response, error)

func (fn promptHubsCallbackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestPromptHubsS25EditingAndCallback(t *testing.T) {
	for _, mode := range []string{"edit", "extend"} {
		t.Run(mode, func(t *testing.T) {
			const media = `"media_inputs":[
				{"kind":"video","role":"reference","url":"https://media.example/sample.mp4?part=1&sig=a%2Fb"},
				{"kind":"image","role":"reference","url":"https://media.example/pier.jpg"},
				{"kind":"audio","role":"audio_reference","url":"https://media.example/lake.wav"}]`
			callbacks := make(chan string, 2)
			var posts atomic.Int32
			client := service.PublicMediaHTTPClient()
			previous := client.Transport
			t.Cleanup(func() { client.Transport = previous })
			client.Transport = promptHubsCallbackTransport(func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, "https://notify.example/status?secret=a%2Fb", req.URL.String())
				assert.Equal(t, http.MethodPost, req.Method)
				assert.Empty(t, req.Header.Get("Authorization"))
				raw, err := io.ReadAll(req.Body)
				assert.NoError(t, err)
				callbacks <- string(raw)
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{}}, nil
			})
			f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					data, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"model":"S-2.5-官转","version":"video.v1","operation":"video_to_video",
					   "omni_reference_task_type":"`+mode+`","prompt":"沿用@视频1的镜头","seed":0,"watermark":false,
					   "generate_audio":false,"resolution":"4k","duration_seconds":5,`+media+`}`, string(data))
					if mode == "extend" {
						fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
						return
					}
				case "GET /v1/videos/private-job":
					assert.Equal(t, "extend", mode)
				default:
					t.Errorf("unexpected upstream request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				fmt.Fprint(w, `{"id":"private-job","status":"completed","charged_amount":99,"video_url":"https://private-link/output","duration_seconds":4}`)
			})
			body := `{"model":"s25-alias","prompt":"沿用@视频1的镜头","resolution":"4k",
				"options":{"callback_url":"https://notify.example/status?secret=a%2Fb","generate_audio":false,"watermark":false,"seed":0,"omni_reference_task_type":"` + mode + `"},` + media + `}`
			created := f.request(t, "/v1/videos", mode, body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			if mode == "extend" {
				f.balance(t, 9700)
				service.RunTaskPollingOnce(t.Context(), nil)
			}
			select {
			case receipt := <-callbacks:
				assert.Equal(t, id, gjson.Get(receipt, "id").String())
				assert.Equal(t, "completed", gjson.Get(receipt, "status").String())
				assert.Equal(t, "s25-alias", gjson.Get(receipt, "model").String())
				for _, field := range []string{"private-", "charged_amount", "secret", "notify.example", "S-2.5-官转", "original-secret", "media.example"} {
					assert.NotContains(t, receipt, field)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("gateway did not deliver the terminal receipt")
			}
			f.request(t, "/v1/videos", mode, body, http.StatusOK)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 9760)
		})
	}
}

func TestPromptHubsS25ValidationBeforeSubmission(t *testing.T) {
	var posts atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, fields := range []string{
		`"omni_reference_task_type":"edit"`,
		`"omni_reference_task_type":"extend","images":["https://media.example/i"]`,
		`"reference_videos":["https://media.example/v"],"referenceVideoDurations":[31]`,
		`"draft":true,"resolution":"4k"`,
		`"draft_task_id":"task_invalid","resolution":"1080p"`,
		`"resolution":"4k","callback_url":"http://notify.example/hook"`,
		`"first_frame_url":"https://media.example/i","audios":["https://media.example/a"]`,
		`"resolution":"2k"`,
		`"options":{"seed":1.5}`,
		`"options":{"generate_audio":false},"generate_audio":true`,
		`"metadata":{"duration_seconds":500}`,
	} {
		body := `{"model":"s25-alias","prompt":"lake",` + fields + `}`
		res := f.request(t, "/v1/videos", "bad", body, http.StatusBadRequest)
		assert.NotContains(t, strings.ToLower(res.Body.String()), "prompthubs")
		assert.NotContains(t, res.Body.String(), "S-2.5-官转")
	}
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}
