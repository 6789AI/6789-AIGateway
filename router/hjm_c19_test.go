package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func setupHJMC19(t *testing.T, channelType int, upstream http.HandlerFunc) fluxVideoFixture {
	t.Helper()
	f := setupUploadedHJMVideo(t, channelType, upstream, "hjm_c19", "seedance2.5-C19,c19-alias", `{"c19-alias":"seedance2.5-C19"}`)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"seedance2.5-C19":0.5,"c19-alias":0.5}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.task_duration_multiplier": `{"seedance2.5-C19":true,"c19-alias":true}`,
		"billing_setting.video_resolution_prices": `{
			"seedance2.5-C19":{"480p":0.03,"720p":0.06,"1080p":0.10},
			"c19-alias":{"480p":0.02,"720p":0.05,"1080p":0.08}
		}`,
	}))
	return f
}

func TestHJMC19MediaAndBilling(t *testing.T) {
	const image = `{"type":"image","role":"reference","source":"https://example.com/lake.jpg?sig=a%2Fb&v=2"}`
	const audio = `{"type":"audio","role":"reference","source":"https://example.com/wind.mp3"}`
	const video = `{"type":"video","role":"reference","source":"https://example.com/water.mp4"}`
	const mixed = `"references":[` + audio + "," + image + "," + video + "," + image + `]`
	for _, tc := range []struct {
		name, model, options, want string
		channel, debit             int
	}{
		{"text defaults", "seedance2.5-C19", "",
			`"seconds":5,"resolution":"720p","aspect_ratio":"16:9"`, constant.ChannelTypeTaskPlugin, 300},
		{"four seconds with image", "seedance2.5-C19", `,"seconds":4,"resolution":"480p","references":[` + image + `]`,
			`"seconds":4,"resolution":"480p","aspect_ratio":"16:9","references":[` + image + `]`, constant.ChannelTypeNewAPI, 120},
		{"alias mixed references", "c19-alias", `,"n":1,"seconds":6,"resolution":"1080p","aspect_ratio":"21:9",` + mixed,
			`"seconds":6,"resolution":"1080p","aspect_ratio":"21:9",` + mixed, constant.ChannelTypeTaskPlugin, 480},
		{"separate media lists", "seedance2.5-C19", `,"seconds":30,"resolution":"1080p",
			"reference_images":["https://example.com/lake.jpg?sig=a%2Fb&v=2"],
			"reference_videos":["https://example.com/water.mp4"],"reference_audios":["https://example.com/wind.mp3"]`,
			`"seconds":30,"resolution":"1080p","aspect_ratio":"16:9","references":[` + image + "," + video + "," + audio + `]`, constant.ChannelTypeTaskPlugin, 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, polls atomic.Int32
			f := setupHJMC19(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"model":"seedance2.5-C19","prompt":"lake","n":1,`+tc.want+`}`, string(raw))
					w.WriteHeader(http.StatusAccepted)
					fmt.Fprint(w, `{"id":"private-job","status":"queued","charged_amount":77}`)
				case "GET /v1/videos/private-job":
					polls.Add(1)
					// C19 charges requested output even when the supplier reports different usage.
					fmt.Fprint(w, `{"id":"private-job","status":"completed","seconds":30,"resolution":"480p","charged_amount":77,"url":"https://private-link/file"}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			body := `{"model":"` + tc.model + `","prompt":"lake"` + tc.options + `}`
			created := f.request(t, "/v1/videos", "c19-key", body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-tc.debit)
			lookup := f.request(t, videoReceiptPath, "c19-key", "", http.StatusOK)
			assert.Equal(t, id, gjson.Get(lookup.Body.String(), "id").String())
			replay := f.request(t, "/v1/videos", "c19-key", body, http.StatusOK)
			assert.Equal(t, id, gjson.Get(replay.Body.String(), "id").String())
			service.RunTaskPollingOnce(t.Context(), nil)
			result := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
			assert.Equal(t, tc.model, gjson.Get(result.Body.String(), "model").String())
			assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
			assert.EqualValues(t, 1, posts.Load())
			assert.EqualValues(t, 1, polls.Load())
			f.balance(t, 10000-tc.debit)
		})
	}
}

func TestHJMC19InvalidRequestsNeverCharge(t *testing.T) {
	var posts atomic.Int32
	f := setupHJMC19(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	const video = `"references":[{"type":"video","role":"reference","source":"https://example.com/video.mp4"}]`
	const image = `{"type":"image","role":"reference","source":"https://example.com/image.jpg"}`
	for _, tc := range []struct{ name, fields string }{
		{"video with default duration", video},
		{"video below six seconds", `"seconds":5,` + video},
		{"fractional seconds", `"seconds":4.5`},
		{"above thirty seconds", `"seconds":31`},
		{"multiple outputs", `"n":2`},
		{"unpriced resolution", `"resolution":"4K"`},
		{"unsupported first frame", `"first_frame":"https://example.com/image.jpg"`},
		{"mixed total exceeds thirty", `"references":[` + strings.Repeat(image+",", 30) + `{"type":"audio","role":"reference","source":"https://example.com/audio.mp3"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", "invalid", `{"model":"seedance2.5-C19","prompt":"lake",`+tc.fields+`}`, http.StatusBadRequest)
			f.balance(t, 10000)
		})
	}
	assert.Zero(t, posts.Load())
}

func TestHJMC19HotUpdateAndDownload(t *testing.T) {
	var posts, downloads atomic.Int32
	f := setupHJMC19(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, posts.Add(1))
		case "GET /v1/videos/private-job-1":
			fmt.Fprint(w, `{"id":"private-job-1","status":"completed","video_available":true}`)
		case "GET /v1/videos/private-job-1/content":
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, hjmTestMP4)
		case "GET /v1/videos/private-job-2":
			fmt.Fprint(w, `{"id":"private-job-2","status":"failed","error":{"message":"private-error"},"charged_amount":77}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	// With expression billing, the reserved seconds also come from the
	// normalized request. Neither a hot update nor a refund changes the first bill.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"seedance2.5-C19":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"seedance2.5-C19":"u(\"resolution\") == \"720p\" ? tier(\"hd\", u(\"seconds\")*0.08) : tier(\"base\", u(\"seconds\")*0.03)"}`,
	}))
	const body = `{"model":"seedance2.5-C19","prompt":"lake"}`
	first := f.request(t, "/v1/videos", "first", body, http.StatusOK)
	id := gjson.Get(first.Body.String(), "id").String()
	require.NotEmpty(t, id)
	plugin, err := model.GetTaskPluginVersion("hjm_c19", "")
	require.NoError(t, err)
	const nextVersion = "99.0.0"
	next := postHJMPluginCommand(t, f, "", map[string]string{"source": string(plugin.Source) + "\nmeta.version = '" + nextVersion + "';\n"})
	require.False(t, next.Get("plugin.active").Bool())
	postHJMPluginCommand(t, f, "/hjm_c19/activate", map[string]string{"version": nextVersion})
	second := f.request(t, "/v1/videos", "second", body, http.StatusOK)
	secondID := gjson.Get(second.Body.String(), "id").String()
	require.NotEmpty(t, secondID)
	require.NotEqual(t, id, secondID)
	f.balance(t, 9200)
	for taskID, version := range map[string]string{id: plugin.Version, secondID: nextVersion} {
		task, found, err := model.GetByTaskId(f.userID, taskID)
		require.NoError(t, err)
		require.True(t, found)
		require.NotNil(t, task.PrivateData.Execution)
		require.NotNil(t, task.PrivateData.Execution.TaskPlugin)
		assert.Equal(t, version, task.PrivateData.Execution.TaskPlugin.Version)
	}
	service.RunTaskPollingOnce(t.Context(), nil)
	result := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.Equal(t, "completed", gjson.Get(result.Body.String(), "status").String())
	failed := f.request(t, "/v1/videos/"+secondID, "", "", http.StatusOK)
	assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String())
	downloadURL := "/v1/videos/" + id + "/content"
	anonymous := httptest.NewRecorder()
	f.engine.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, downloadURL, nil))
	assert.Equal(t, http.StatusUnauthorized, anonymous.Code)
	assert.Zero(t, downloads.Load())
	content := f.request(t, downloadURL, "", "", http.StatusOK)
	assert.Equal(t, hjmTestMP4, content.Body.String())
	assert.EqualValues(t, 1, downloads.Load())
	assert.EqualValues(t, 2, posts.Load())
	f.balance(t, 9600)
}
