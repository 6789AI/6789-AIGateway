package fluxport

import (
	"context"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const videoTextRequest = `{"model":"alias","prompt":"海面","seconds":3,"resolution":"768p","aspect_ratio":"9:16"}`

func videoContext(t *testing.T, request string) (*gin.Context, *relaycommon.RelayInfo, *VideoAdaptor) {
	t.Helper()
	previous := constant.UpdateTask
	constant.UpdateTask = true
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(request))
	c.Request.Header.Set("Content-Type", "application/json; charset=utf-8")
	t.Cleanup(func() {
		common.CleanupBodyStorage(c)
		constant.UpdateTask = previous
	})
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeVideoSubmit,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: constant.FluxPortH3Model,
			ChannelBaseUrl:    "https://provider.example/proxy/v1/videos/",
			ApiKey:            "original-key",
		},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{UpstreamIdempotencyKey: "local-only"},
	}
	a := &VideoAdaptor{}
	a.Init(info)
	return c, info, a
}

func TestFluxPortVideoRequestAndPrice(t *testing.T) {
	for _, tc := range []struct {
		name, input, resolution, action string
		seconds                         float64
	}{
		{"text", videoTextRequest, "768p", constant.TaskActionTextToVideo, 3},
		{"ordered references", `{"model":"alias","prompt":"图一到图二","seconds":8,"resolution":"1080p","aspect_ratio":"1:1",
			"reference_images":["https://cdn.example/b.png?sig=2%2B&v=5","http://cdn.example/a.png"],
			"reference_audios":["https://cdn.example/z.mp3","https://cdn.example/b.mp3","https://cdn.example/a.mp3"]}`,
			"1080p", constant.TaskActionReferenceToVideo, 8},
		{"empty references", `{"model":"alias","prompt":"海面","seconds":15,"resolution":"1080p","aspect_ratio":"21:9","reference_images":[],"reference_audios":[]}`,
			"1080p", constant.TaskActionTextToVideo, 15},
		{"extended", `{"model":"alias","prompt":"海面","seconds":30,"resolution":"768p","aspect_ratio":"6:9"}`,
			"768p", constant.TaskActionTextToVideo, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := videoContext(t, tc.input)
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			require.Nil(t, a.ValidateMappedTaskRequest(c, info))
			assert.Equal(t, tc.action, info.Action)
			resolution, err := a.VideoBillingResolution(c, info)
			require.NoError(t, err)
			assert.Equal(t, tc.resolution, resolution)
			assert.Equal(t, map[string]float64{"seconds": tc.seconds}, a.EstimateBilling(c, info))
			target, err := a.BuildRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, "https://provider.example/proxy/v1/videos", target)
			body, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			b, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, strings.Replace(tc.input, "alias", "minimax-h3-满血", 1), string(b))
		})
	}
}

func TestFluxPortVideoValidationBeforeBilling(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"missing model", `"model":"alias",`, ""},
		{"empty prompt", "海面", " "},
		{"missing duration", `"seconds":3,`, ""},
		{"zero", `"seconds":3`, `"seconds":0`},
		{"too short", `"seconds":3`, `"seconds":2`},
		{"unsupported duration", `"seconds":3`, `"seconds":16`},
		{"30 seconds at 1080p", `3,"resolution":"768p"`, `30,"resolution":"1080p"`},
		{"oversized", `"seconds":3`, `"seconds":18446744073709551615`},
		{"string seconds", `"seconds":3`, `"seconds":"3"`},
		{"fraction", `"seconds":3`, `"seconds":3.5`},
		{"missing resolution", `"resolution":"768p",`, ""},
		{"standard minimax quality", "768p", "720p"},
		{"missing aspect ratio", `,"aspect_ratio":"9:16"`, ""},
		{"unsupported ratio", "9:16", "16:9"},
		{"duplicate", "}", `,"seconds":8}`},
		{"case alias", "}", `,"Seconds":8}`},
		{"conflicting alias", "}", `,"duration":12}`},
		{"metadata bypass", "}", `,"metadata":{"seconds":99999}}`},
		{"count bypass", "}", `,"n":2}`},
		{"unknown video reference", "}", `,"reference_videos":["https://cdn.example/ref.mp4"]}`},
		{"first frame", "}", `,"first_frame_image":"https://cdn.example/ref.png"}`},
		{"missing image", "}", `,"reference_images":null}`},
		{"inline image", "}", `,"reference_images":["data:image/png;base64,Zm9v"]}`},
		{"invalid audio", "}", `,"reference_audios":[null]}`},
		{"private URL", "}", `,"reference_images":["http://127.0.0.1/ref.png"]}`},
		{"URL authentication", "}", `,"reference_audios":["https://u:p@cdn.example/ref.mp3"]}`},
		{"too many images", "}", `,"reference_images":[` + strings.Repeat(`"https://cdn.example/ref.png",`, 9) + `"https://cdn.example/final.png"]}`},
		{"too many audios", "}", `,"reference_audios":[` + strings.Repeat(`"https://cdn.example/ref.mp3",`, 3) + `"https://cdn.example/final.mp3"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, a := videoContext(t, strings.Replace(videoTextRequest, tc.from, tc.to, 1))
			taskErr := a.ValidateRequestAndSetAction(c, info)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.True(t, taskErr.LocalError)
		})
	}
	c, info, a := videoContext(t, videoTextRequest)
	info.Action = constant.TaskActionRemix
	require.NotNil(t, a.ValidateRequestAndSetAction(c, info))
	info.Action = ""
	c.Request.Header.Set("Content-Type", "multipart/form-data")
	require.NotNil(t, a.ValidateRequestAndSetAction(c, info))
	c.Request.Header.Set("Content-Type", "application/json")
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	info.UpstreamModelName = "minimax-h3"
	require.NotNil(t, a.ValidateMappedTaskRequest(c, info))
	info.UpstreamModelName = constant.FluxPortH3Model
	constant.UpdateTask = false
	require.NotNil(t, a.ValidateMappedTaskRequest(c, info))
}

func TestFluxPortVideoSubmissionAndPolling(t *testing.T) {
	const receipt = `{"id":9007199254740993,"status":"queued","poll_after_ms":9000,"query":"https://other.example"}`
	c, info, a := videoContext(t, videoTextRequest)
	ctx, disconnect := context.WithCancel(c.Request.Context())
	defer disconnect()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		assert.Equal(t, gin.MIMEJSON, r.Header.Get("Accept"))
		assert.Empty(t, r.Header.Get("Idempotency-Key"))
		switch r.URL.Path {
		case "/proxy/v1/videos":
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, gin.MIMEJSON, r.Header.Get("Content-Type"))
			disconnect()
			w.Header().Set("Retry-After", "14")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, receipt)
		case "/proxy/v1/videos/9007199254740993":
			assert.Equal(t, http.MethodGet, r.Method)
			http.Redirect(w, r, "/leak", http.StatusTemporaryRedirect)
		case "/redirect/v1/videos":
			http.Redirect(w, r, "/replay", http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	info.ChannelBaseUrl = server.URL + "/proxy/v1"
	a.Init(info)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	require.Nil(t, a.ValidateMappedTaskRequest(c, info))
	body, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	aborted, cancel := context.WithCancel(ctx)
	cancel()
	c.Request = c.Request.WithContext(aborted)
	_, err = a.DoRequest(c, info, body)
	require.ErrorIs(t, err, context.Canceled)

	c.Request = c.Request.WithContext(ctx)
	resp, err := a.DoRequest(c, info, body)
	require.NoError(t, err)
	_, bounded := resp.Request.Context().Deadline()
	assert.True(t, bounded)
	assert.ErrorIs(t, ctx.Err(), context.Canceled)
	id, data, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "9007199254740993", id)
	assert.Equal(t, receipt, string(data))
	assert.Equal(t, "14", c.Writer.Header().Get("Retry-After"))
	assert.False(t, c.Writer.Written())

	cfg, err := a.TaskPollingConfig(id)
	require.NoError(t, err)
	assert.Equal(t, dto.VideoProtocolFluxPort, cfg.VideoProtocol)
	fresh := &VideoAdaptor{}
	resp, err = fresh.FetchTask("https://rotated.invalid", "rotated", map[string]any{"polling_config": cfg, "task_id": id}, "")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)

	c.Request = c.Request.WithContext(context.Background())
	info.ChannelBaseUrl = server.URL + "/redirect"
	a.Init(info)
	resp, err = a.DoRequest(c, info, strings.NewReader(videoTextRequest))
	require.NoError(t, err)
	_, _, taskErr = a.DoResponse(c, resp, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
}

func TestFluxPortVideoRejectsInvalidReceiptsAndPollingConfig(t *testing.T) {
	c, info, a := videoContext(t, videoTextRequest)
	for _, body := range []string{`{"status":"queued"}`, `{"id":"../wrong"}`, `{"id":true}`, `{"id":"x","task_id":"y"}`} {
		resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
		_, _, taskErr := a.DoResponse(c, resp, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
	}
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"25"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"private","error":"private"}`)),
	}
	_, _, taskErr := a.DoResponse(c, resp, info)
	require.NotNil(t, taskErr)
	assert.NotContains(t, taskErr.Message, "private")
	assert.Equal(t, "25", c.Writer.Header().Get("Retry-After"))
	assert.Equal(t, http.StatusTooManyRequests, taskErr.StatusCode)

	cfg, err := a.TaskPollingConfig("job")
	require.NoError(t, err)
	_, err = VideoPollingRequest(cfg, "wrong")
	assert.Error(t, err)
	for _, value := range []string{"", "Bearer ", "Bearer a, b", "Bearer a\nb", "Basic a"} {
		cfg.Headers["Authorization"] = []string{value}
		_, err = VideoPollingRequest(cfg, "job")
		assert.Error(t, err)
	}
	cfg.Headers["Authorization"] = []string{"Bearer original-key"}
	for _, raw := range []string{"https://u:p@example.com/v1/videos/job", "https://cdn.example/../v1/videos/job", "https://cdn.example?q=/v1/videos/job", "https://api.openai.com/v1/videos/job"} {
		cfg.URL = raw
		_, err = VideoPollingRequest(cfg, "job")
		assert.Error(t, err)
	}
}

func TestFluxPortVideoAcceptedJobSurvivesIncompleteReceipt(t *testing.T) {
	c, info, a := videoContext(t, videoTextRequest)
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"private","asset_state":{}}`))}
	id, data, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "private", id)
	body, err := VideoResponse(&model.Task{TaskID: "public", Status: model.TaskStatusNotStart, Data: data})
	require.NoError(t, err)
	assert.NotContains(t, string(body), "private")
	var result dto.OpenAIVideo
	require.NoError(t, common.Unmarshal(body, &result))
	assert.Equal(t, "public", result.ID)
	assert.Equal(t, "queued", result.Status)
}

func TestFluxPortVideoRequiresExplicitProviderEndpoint(t *testing.T) {
	c, info, a := videoContext(t, videoTextRequest)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	for _, base := range []string{"", "https://api.openai.com", "https://API.OpenAI.COM.:443/v1", "https://provider.example/%2E%2E/v1"} {
		info.ChannelBaseUrl = base
		a.Init(info)
		taskErr := a.ValidateMappedTaskRequest(c, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, "invalid_base_url", taskErr.Code)
		_, err := a.BuildRequestURL(info)
		assert.ErrorContains(t, err, "https://api.ai-media.vip")
	}
	info.ChannelBaseUrl = "https://api.ai-media.vip"
	a.Init(info)
	require.Nil(t, a.ValidateMappedTaskRequest(c, info))
	endpoint, err := a.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://api.ai-media.vip/v1/videos", endpoint)
}

func TestFluxPortVideoStatusAndPublicResponse(t *testing.T) {
	plugin, ok := jsplugin.DefaultRegistry.Get("fluxport_video")
	require.True(t, ok)
	poll := taskcommon.PluginPoll{Plugin: plugin}

	a := &VideoAdaptor{}
	for _, tc := range []struct {
		name, fields, internal, public string
		available, expired             bool
	}{
		{"queued", `"status":"queued"`, model.TaskStatusQueued, "queued", false, false},
		{"running", `"status":"in_progress"`, model.TaskStatusInProgress, "in_progress", false, false},
		{"paused", `"status":"paused"`, model.TaskStatusInProgress, "paused", false, false},
		{"uncertain", `"status":"pending_confirmation"`, model.TaskStatusInProgress, "pending_confirmation", false, false},
		{"saving", `"status":"completed","asset_state":"saving","video_available":true`, model.TaskStatusInProgress, "in_progress", false, false},
		{"temporarily unavailable", `"status":"completed","video_available":false,"video_unavailable_reason":"private"`, model.TaskStatusInProgress, "in_progress", false, false},
		{"indeterminate availability", `"status":"completed","video_available":null`, model.TaskStatusInProgress, "in_progress", false, false},
		{"ready", `"status":"completed","video_available":true,"video_expires_at":"2099-01-01T00:00:00Z"`, model.TaskStatusSuccess, "completed", true, false},
		{"no availability flag", `"status":"completed"`, model.TaskStatusSuccess, "completed", true, false},
		{"already expired", `"status":"completed","video_expired":true,"video_available":false`, model.TaskStatusSuccess, "completed", false, true},
		{"expired state", `"status":"completed","asset_state":"expired"`, model.TaskStatusSuccess, "completed", false, true},
		{"expiry timestamp", `"status":"completed","video_expires_at":1600000000`, model.TaskStatusSuccess, "completed", false, true},
		{"expiry date", `"status":"completed","video_expires_at":"2020-01-01T00:00:00Z"`, model.TaskStatusSuccess, "completed", false, true},
		{"failed", `"status":"failed"`, model.TaskStatusFailure, "failed", false, false},
		{"canceled", `"status":"canceled"`, model.TaskStatusFailure, "canceled", false, false},
		{"cancelled", `"status":"cancelled"`, model.TaskStatusFailure, "canceled", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"id":"private_id","model":"private_name","error":{"message":"private_key"},"url":"https://private.example",` + tc.fields + `}`)
			info, err := a.ParseTaskResult(poll, data)
			require.NoError(t, err)
			assert.Equal(t, "private_id", info.TaskID)
			assert.Equal(t, tc.internal, info.Status)
			assert.Empty(t, info.Url)
			assert.NotContains(t, info.Reason, "private")
			available, expired, err := VideoAssetStatus(data)
			require.NoError(t, err)
			assert.Equal(t, tc.available, available)
			assert.Equal(t, tc.expired, expired)
			task := &model.Task{
				TaskID: "public", Status: model.TaskStatus(info.Status), Data: data,
				Properties: model.Properties{OriginModelName: "alias"}, NextPollAt: time.Now().Unix() + 15,
			}
			raw, err := a.ConvertToOpenAIVideo(task)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "private")
			var out map[string]any
			require.NoError(t, common.Unmarshal(raw, &out))
			assert.Equal(t, "public", out["id"])
			assert.Equal(t, "alias", out["model"])
			assert.Equal(t, tc.public, out["status"])
			assert.Equal(t, tc.available, out["video_available"])
			assert.Equal(t, tc.expired, out["video_expired"])
			if tc.internal == model.TaskStatusSuccess || tc.internal == model.TaskStatusFailure {
				assert.NotContains(t, out, "poll_after_ms")
				assert.Empty(t, VideoRetryAfter(task))
			} else {
				assert.NotEmpty(t, VideoRetryAfter(task))
				assert.Contains(t, out, "poll_after_ms")
			}
		})
	}
	statusOnly, err := a.ParseTaskResult(poll, []byte(`{"status":"completed"}`))
	require.NoError(t, err)
	assert.Empty(t, statusOnly.TaskID)
	assert.Equal(t, model.TaskStatusSuccess, statusOnly.Status)
	for _, body := range []string{`{"id":"x","status":"unknown"}`, `{"id":"../x","status":"completed"}`, `{"id":null,"status":"failed"}`} {
		_, err := a.ParseTaskResult(poll, []byte(body))
		assert.Error(t, err)
	}
	assert.Equal(t, "5", VideoRetryAfter(&model.Task{Status: model.TaskStatusQueued}))
}
