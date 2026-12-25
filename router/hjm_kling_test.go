package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func setupHJMKling(t *testing.T, channelType int, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, channelType, upstream, "hjm_kling",
		"kling-4.5,kling-4.5-clip-xm,kling-4.5（线路1）", `{"kling-4.5（线路1）":"kling-4.5-clip-xm"}`)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"kling-4.5":0.5,"kling-4.5-clip-xm":0.6,"kling-4.5（线路1）":0.4}`))
	// The default duration switch stays on. Only the per-second model
	// should expose seconds as a multiplier, even when routed by an alias.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.task_duration_multiplier": `{}`,
		"billing_setting.video_resolution_prices":  `{"kling-4.5":{"480p":0.03,"1080p":0.07}}`,
	}))
	return f
}

func TestHJMKlingFramesAndBilling(t *testing.T) {
	const start = `"https://example.com/start.jpg?sig=a%2Fb&v=1&v=2"`
	const end = `"https://example.com/end.jpg"`
	const refs = `"references":[{"type":"image","role":"first_frame","source":` + start + `},{"type":"image","role":"last_frame","source":` + end + `}]`
	const frames = `"first_frame":` + start + `,"last_frame":` + end
	for _, tc := range []struct {
		name, model, target, options, want string
		channel, debit                     int
	}{
		{"text defaults", "kling-4.5", "kling-4.5", "",
			`"seconds":5,"resolution":"1080p","aspect_ratio":"16:9"`, constant.ChannelTypeTaskPlugin, 350},
		{"ordered images at sample price", "kling-4.5", "kling-4.5",
			`,"seconds":4,"resolution":"480p","aspect_ratio":"21:9","images":[` + start + `,` + end + `]`,
			`"seconds":4,"resolution":"480p","aspect_ratio":"21:9",` + refs, constant.ChannelTypeNewAPI, 120},
		{"clip defaults via legacy alias", "kling-4.5（线路1）", "kling-4.5-clip-xm", `,"first_frame":` + start,
			`"seconds":10,"resolution":"1080p","aspect_ratio":"16:9","first_frame":` + start, constant.ChannelTypeTaskPlugin, 400},
		{"short clip with roles", "kling-4.5-clip-xm", "kling-4.5-clip-xm", `,"seconds":3,` + refs,
			`"seconds":3,"resolution":"1080p","aspect_ratio":"16:9",` + refs, constant.ChannelTypeTaskPlugin, 600},
		{"long clip with explicit frames", "kling-4.5-clip-xm", "kling-4.5-clip-xm", `,"seconds":45,"aspect_ratio":"9:16",` + frames,
			`"seconds":45,"resolution":"1080p","aspect_ratio":"9:16",` + frames, constant.ChannelTypeTaskPlugin, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupHJMKling(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"model":"`+tc.target+`","prompt":"lake","n":1,`+tc.want+`}`, string(raw))
					w.WriteHeader(http.StatusAccepted)
					fmt.Fprint(w, `{"id":"private-job","status":"queued","charged_amount":99}`)
				case "GET /v1/videos/private-job":
					// Upstream metadata must not reprice the requested output.
					fmt.Fprint(w, `{"id":"private-job","status":"completed","video_available":true,"seconds":20,"resolution":"480p","charged_amount":99,"url":"https://private-link/file"}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			body := `{"model":"` + tc.model + `","prompt":"lake"` + tc.options + `}`
			created := f.request(t, "/v1/videos", "kling-key", body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-tc.debit)
			service.RunTaskPollingOnce(t.Context(), nil)
			result := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
			assert.Equal(t, tc.model, gjson.Get(result.Body.String(), "model").String())
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000-tc.debit)
		})
	}
}

func TestHJMKlingInvalidRequestsNeverCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupHJMKling(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	const start = `"first_frame":"https://example.com/start.jpg"`
	for _, tc := range []struct{ name, model, fields string }{
		{"below minimum", "kling-4.5", `,"seconds":3`},
		{"unsupported resolution", "kling-4.5", `,"resolution":"720p"`},
		{"multiple outputs", "kling-4.5", `,"n":2`},
		{"clip without first frame", "kling-4.5（线路1）", ""},
		{"clip duration overflow", "kling-4.5-clip-xm", `,"seconds":18446744073709551615,` + start},
		{"clip with sample price", "kling-4.5-clip-xm", `,"resolution":"480p",` + start},
		{"clip with audio disabled", "kling-4.5-clip-xm", `,"audio":false,` + start},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", tc.name, `{"model":"`+tc.model+`","prompt":"lake"`+tc.fields+`}`, http.StatusBadRequest)
			f.balance(t, 10000)
		})
	}
	assert.Zero(t, posts.Load())
}

func TestHJMKlingMixedProfilesAndRefund(t *testing.T) {
	var posts, downloads atomic.Int32
	f := setupHJMKling(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
		case "GET /v1/videos/private-job-1":
			fmt.Fprint(w, `{"id":"private-job-1","status":"completed","video_available":true,"charged_amount":33}`)
		case "GET /v1/videos/private-job-1/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, hjmTestMP4)
		case "GET /v1/videos/private-job-2":
			fmt.Fprint(w, `{"id":"private-job-2","status":"failed","error":{"message":"private-error"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"kling-4.5":"tiered_expr","kling-4.5-clip-xm":"tiered_expr"}`,
		"billing_setting.billing_expr": `{
			"kling-4.5":"u(\"resolution\") == \"480p\" ? tier(\"480p\", u(\"seconds\") * 0.04) : tier(\"1080p\", u(\"seconds\") * 0.08)",
			"kling-4.5-clip-xm":"tier(\"1080p\", u(\"clips\") * 0.9)"
		}`,
	}))
	const draft = `{"model":"kling-4.5","prompt":"lake","resolution":"480p","seconds":10}`
	const clip = `{"model":"kling-4.5-clip-xm","prompt":"lake","first_frame":"https://example.com/start.jpg","seconds":45}`
	first := f.request(t, "/v1/videos", "draft", draft, http.StatusOK)
	id := gjson.Get(first.Body.String(), "id").String()
	require.NotEmpty(t, id)
	f.balance(t, 9600)
	second := f.request(t, "/v1/videos", "clip", clip, http.StatusOK)
	clipID := gjson.Get(second.Body.String(), "id").String()
	require.NotEmpty(t, clipID)
	require.NotEqual(t, id, clipID)
	f.balance(t, 8700)
	lookup := f.request(t, videoReceiptPath, "clip", "", http.StatusOK)
	assert.Equal(t, clipID, gjson.Get(lookup.Body.String(), "id").String())
	service.RunTaskPollingOnce(t.Context(), nil)
	failed := f.request(t, "/v1/videos/"+clipID, "", "", http.StatusOK)
	assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String())
	f.balance(t, 9600)

	// Even a failed, refunded clip stays bound to its original submission.
	replay := f.request(t, "/v1/videos", "clip", clip, http.StatusOK)
	assert.Equal(t, clipID, gjson.Get(replay.Body.String(), "id").String())
	assert.EqualValues(t, 2, posts.Load())
	url := "/v1/videos/" + id + "/content"
	anon := httptest.NewRecorder()
	f.engine.ServeHTTP(anon, httptest.NewRequest(http.MethodGet, url, nil))
	assert.Equal(t, http.StatusUnauthorized, anon.Code)
	assert.Zero(t, downloads.Load())
	content := f.request(t, url, "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, content.Body.String())
	assert.EqualValues(t, 1, downloads.Load())
	f.balance(t, 9600)
}
