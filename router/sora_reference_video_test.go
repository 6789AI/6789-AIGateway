package router

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAICompatibleVideoReferenceMedia(t *testing.T) {
	allowLegacySoraTestUpstream(t)
	const sdModel = "SD2.5-301010-线路1"
	for _, tc := range []struct {
		name, path, upstream, input, want, action string
		channel                                   int
	}{
		{
			"canvas images", "/v1/videos", sdModel,
			`"seconds":10,"aspect_ratio":"16:9","resolution":"720p","reference_images":["https://example.com/a.jpg","https://example.com/b.jpg","https://example.com/a.jpg"]`,
			`"seconds":10,"aspect_ratio":"16:9","images":["https://example.com/a.jpg","https://example.com/b.jpg","https://example.com/a.jpg"]`,
			constant.TaskActionReferenceToVideo, constant.ChannelTypeOpenAI,
		},
		{
			"documented mixed references", "/v1/videos", sdModel,
			`"seconds":30,"aspect_ratio":"9:16","images":["https://example.com/p.jpg"],"videos":["https://example.com/v.mp4"],"audios":["https://example.com/a.wav"]`,
			`"seconds":30,"aspect_ratio":"9:16","images":["https://example.com/p.jpg"],"videos":["https://example.com/v.mp4"],"audios":["https://example.com/a.wav"]`,
			constant.TaskActionReferenceToVideo, constant.ChannelTypeSora,
		},
		{
			"legacy endpoint", "/v1/video/generations", sdModel,
			`"seconds":5,"aspect_ratio":"1:1","reference_videos":["https://example.com/v.mp4"],"reference_audios":["https://example.com/a.wav"]`,
			`"seconds":5,"aspect_ratio":"1:1","videos":["https://example.com/v.mp4"],"audios":["https://example.com/a.wav"]`,
			constant.TaskActionReferenceToVideo, constant.ChannelTypeOpenAI,
		},
		{
			"text only", "/v1/videos", sdModel,
			`"seconds":"5","aspect_ratio":"4:3"`,
			`"seconds":5,"aspect_ratio":"4:3"`,
			constant.TaskActionTextToVideo, constant.ChannelTypeOpenAI,
		},
		{
			"single reference URL", "/v1/videos", sdModel,
			`"seconds":8,"input_reference":"https://example.com/file.jpg?key=a%2Fb&expires=123"`,
			`"seconds":8,"images":["https://example.com/file.jpg?key=a%2Fb&expires=123"]`,
			constant.TaskActionReferenceToVideo, constant.ChannelTypeOpenAI,
		},
		{
			"other compatible upstream", "/v1/videos", "seedance2.5-C5",
			`"seconds":4,"aspect_ratio":"21:9","resolution":"720p","n":1,"reference_images":["https://example.com/p.jpg"]`,
			`"seconds":4,"aspect_ratio":"21:9","resolution":"720p","n":1,"reference_images":["https://example.com/p.jpg"]`,
			"", constant.ChannelTypeOpenAI,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupFluxVideo(t, tc.channel, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				assert.Equal(t, "/v1/videos", r.URL.Path)
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.JSONEq(t, `{"model":"`+tc.upstream+`","prompt":"scene",`+tc.want+`}`, string(raw))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":"job","status":"queued"}`)
			})
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.task_duration_multiplier": `{"video-alias":false}`,
			}))
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
				"settings":      `{"video_protocol":"openai"}`,
				"model_mapping": `{"video-alias":"` + tc.upstream + `"}`,
			}).Error)
			f.request(t, tc.path, "", `{"model":"video-alias","prompt":"scene",`+tc.input+`}`, http.StatusOK)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 9500)
			var task model.Task
			require.NoError(t, model.DB.Where("user_id = ?", f.userID).First(&task).Error)
			assert.Equal(t, tc.upstream, task.Properties.UpstreamModelName)
			if tc.action != "" {
				assert.Equal(t, tc.action, task.Action)
			}
		})
	}
}

func TestInvalidReferenceVideoNeverSubmitsOrCharges(t *testing.T) {
	var posts atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
		"settings":      `{"video_protocol":"openai"}`,
		"model_mapping": `{"video-alias":"SD2.5-301010-线路1"}`,
	}).Error)
	const url = `"https://example.com/file"`
	for _, tc := range []struct{ name, fields string }{
		{"conflicting images", `"seconds":10,"images":[` + url + `],"reference_images":[` + url + `]`},
		{"invalid URL", `"seconds":10,"reference_images":["http://example.com/private-error"]`},
		{"local URL", `"seconds":10,"images":["https://127.0.0.1/private-error"]`},
		{"invalid array", `"seconds":10,"reference_images":` + url},
		{"empty element", `"seconds":10,"videos":[""]`},
		{"too many images", `"seconds":10,"images":[` + strings.Repeat(url+",", 30) + url + `]`},
		{"too many audio tracks", `"seconds":10,"reference_audios":[` + strings.Repeat(url+",", 10) + url + `]`},
		{"too many videos", `"seconds":10,"videos":[` + strings.Repeat(url+",", 10) + url + `]`},
		{"missing duration", `"images":[` + url + `]`},
		{"invalid duration", `"seconds":5.5`},
		{"duration too short", `"seconds":4`},
		{"duration too long", `"seconds":31`},
		{"multiple outputs", `"seconds":10,"n":2`},
		{"incompatible resolution", `"seconds":10,"resolution":"1080p"`},
		{"unsupported aspect ratio", `"seconds":10,"aspect_ratio":"adaptive"`},
		{"unknown reference field", `"seconds":10,"first_frame":` + url},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", "", `{"model":"video-alias","prompt":"scene",`+tc.fields+`}`, http.StatusBadRequest)
		})
	}
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).
		Update("model_mapping", `{"video-alias":"SD2.5-多尺寸-线路3"}`).Error)
	for _, tc := range []struct{ name, fields string }{
		{"contradictory duration", `"duration":15,"seconds":10`},
		{"out of range alias", `"duration":31`},
		{"contradictory ratios", `"seconds":6,"ratio":"16:9","aspect_ratio":"1:1"`},
		{"wrong resolution", `"seconds":8,"resolution":"4K"`},
		{"wrong size tier", `"seconds":8,"size":"1920x1080","resolution":"480p"`},
		{"wrong size orientation", `"seconds":8,"size":"1080x1920","aspect_ratio":"16:9"`},
		{"wrong first frame", `"seconds":10,"start_frame":["https://example.com/first.jpg"]`},
		{"local last frame", `"seconds":5,"end_frame":"http://localhost/private-error"`},
		{"competing image fields", `"seconds":5,"images":[` + url + `],"reference_images":[` + url + `]`},
	} {
		t.Run("multi-size/"+tc.name, func(t *testing.T) {
			f.request(t, "/v1/videos", "", `{"model":"video-alias","prompt":"scene",`+tc.fields+`}`, http.StatusBadRequest)
		})
	}
	// This model uses the original reference field names. A conflicting
	// duration must not let the upstream render more seconds than we bill.
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).
		Update("model_mapping", `{"video-alias":"seedance2.5-C5"}`).Error)
	f.request(t, "/v1/videos", "", `{"model":"video-alias","prompt":"scene","seconds":5,"duration":30,"reference_images":[`+url+`]}`, http.StatusBadRequest)
	assert.Zero(t, posts.Load())
	f.balance(t, 10000)
}

func TestSD25MultiSizeVideo(t *testing.T) {
	allowLegacySoraTestUpstream(t)
	const upstream = "SD2.5-多尺寸-线路3"
	const mixed = `"seconds":10,"resolution":"1080p","aspect_ratio":"16:9","reference_images":["https://example.com/a.jpg","https://example.com/a.jpg"],"reference_audios":["https://example.com/a.mp3"],"reference_videos":["https://example.com/v.mp4"]`
	const frames = `"seconds":5,"resolution":"480p","aspect_ratio":"9:16","start_frame":"http://example.com/first.jpg","end_frame":"https://example.com/last.jpg"`
	for _, tc := range []struct {
		name, path, input, want, action string
		cost                            int
	}{
		{"canvas mixed", "/v1/videos", mixed, mixed, constant.TaskActionReferenceToVideo, 1100},
		{"first and last frames", "/v1/videos", frames, frames, constant.TaskActionFirstTailToVideo, 250},
		{"canvas adaptive", "/v1/videos", `"seconds":5,"resolution":"720p","aspect_ratio":"adaptive","reference_images":["https://example.com/a.jpg"]`,
			`"seconds":5,"resolution":"720p","aspect_ratio":"adaptive","reference_images":["https://example.com/a.jpg"]`, constant.TaskActionReferenceToVideo, 400},
		{"text defaults", "/v1/videos", `"seconds":5`, `"seconds":5,"resolution":"720p","aspect_ratio":"16:9"`, constant.TaskActionTextToVideo, 400},
		{"size and duration aliases", "/v1/video/generations", `"duration":"8","ratio":"1:1","size":"480x480","images":["https://example.com/a.jpg"]`,
			`"seconds":8,"resolution":"480p","aspect_ratio":"1:1","reference_images":["https://example.com/a.jpg"]`, constant.TaskActionReferenceToVideo, 400},
		{"consistent aliases", "/v1/videos", `"seconds":30,"duration":"30","size":"1920x1080","resolution":"1080p","ratio":"16:9","aspect_ratio":"16:9","start_frame":"https://example.com/frame.jpg"`,
			`"seconds":30,"resolution":"1080p","aspect_ratio":"16:9","start_frame":"https://example.com/frame.jpg"`, constant.TaskActionImageToVideo, 3300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			f := setupFluxVideo(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				assert.Equal(t, "/v1/videos", r.URL.Path)
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.JSONEq(t, `{"model":"`+upstream+`","prompt":"scene",`+tc.want+`}`, string(raw))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":"job","status":"queued"}`)
			})
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.video_resolution_prices":  `{"video-alias":{"480p":0.05,"720p":0.08,"1080p":0.11}}`,
				"billing_setting.task_duration_multiplier": `{"video-alias":true}`,
			}))
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
				"settings": `{"video_protocol":"openai"}`, "model_mapping": `{"video-alias":"` + upstream + `"}`,
			}).Error)
			f.request(t, tc.path, "", `{"model":"video-alias","prompt":"scene",`+tc.input+`}`, http.StatusOK)
			assert.EqualValues(t, 1, posts.Load())
			f.balance(t, 10000-tc.cost)
			var task model.Task
			require.NoError(t, model.DB.Where("user_id = ?", f.userID).First(&task).Error)
			assert.Equal(t, tc.action, task.Action)
		})
	}
}
