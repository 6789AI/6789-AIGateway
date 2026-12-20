package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func allowLegacySoraTestUpstream(t *testing.T) {
	t.Helper()
	settings := system_setting.GetFetchSetting()
	saved, address := *settings, system_setting.ServerAddress
	t.Cleanup(func() {
		*settings, system_setting.ServerAddress = saved, address
		service.InitHttpClient()
	})
	*settings = system_setting.FetchSetting{EnableSSRFProtection: true, AllowPrivateIp: true, AllowedPorts: []string{"1-65535"}}
	system_setting.ServerAddress = "https://gateway.invalid"
	service.InitHttpClient()
}

func TestLegacySoraPollingAndDownloadsStayOnSubmittingChannel(t *testing.T) {
	allowLegacySoraTestUpstream(t)
	for _, channelType := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeSora} {
		t.Run(strconv.Itoa(channelType), func(t *testing.T) {
			var polls, downloads, rotated atomic.Int32
			f := setupFluxVideo(t, channelType, func(w http.ResponseWriter, r *http.Request) {
				rotated.Add(1)
				w.WriteHeader(http.StatusForbidden)
			})
			SetTaskRouter(f.engine)
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).Updates(map[string]any{
				"key": "rotated-key", "header_override": `{"Authorization":"Bearer rotated-key","X-Extra":"private"}`,
			}).Error)

			const pollPath = "/gateway/v1/videos/job%2Fupstream%3Fpart%23one"
			original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("X-Extra"))
				switch r.RequestURI {
				case pollPath:
					assert.Equal(t, http.MethodGet, r.Method)
					w.Header().Set("Content-Type", "application/json")
					switch polls.Add(1) {
					case 1:
						_, _ = io.WriteString(w, `{"status":"pending_confirmation"}`)
					case 2:
						_, _ = io.WriteString(w, `{"status":"completed","video_available":false}`)
					default:
						_, _ = io.WriteString(w, `{"status":"completed","video_available":true}`)
					}
				case pollPath + "/content":
					downloads.Add(1)
					assert.Equal(t, "bytes=2-4", r.Header.Get("Range"))
					assert.Equal(t, `"v1"`, r.Header.Get("If-Range"))
					w.Header().Set("Content-Type", "video/mp4")
					w.Header().Set("Content-Range", "bytes 2-4/8")
					w.Header().Set("Content-Length", "3")
					w.Header().Set("Set-Cookie", "provider=secret")
					w.WriteHeader(http.StatusPartialContent)
					if r.Method != http.MethodHead {
						_, _ = io.WriteString(w, "234")
					}
				default:
					t.Errorf("unexpected upstream path %q", r.RequestURI)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			t.Cleanup(original.Close)
			task := &model.Task{
				TaskID: "task_public", Platform: constant.TaskPlatform(strconv.Itoa(channelType)),
				UserId: f.userID, ChannelId: f.channelID, Properties: model.Properties{OriginModelName: "video-alias"},
				Status: model.TaskStatusQueued, Action: "textGenerate", SubmitTime: time.Now().Unix(),
				PrivateData: model.TaskPrivateData{
					UpstreamTaskID: "job/upstream?part#one",
					PollingConfig: &model.TaskPollingConfig{URL: original.URL + pollPath, VideoProtocol: "openai",
						Headers: http.Header{"Authorization": {"Bearer original-secret"}, "X-Extra": {"private"}}},
				},
			}
			if channelType == constant.ChannelTypeSora {
				task.PrivateData.Key = "original-secret"
			}
			require.NoError(t, task.Insert())
			path := "/v1/videos/" + task.TaskID
			for _, want := range []string{"processing", "processing", "completed"} {
				service.RunTaskPollingOnce(t.Context(), nil)
				rec := f.request(t, path, "", "", http.StatusOK)
				assert.Equal(t, want, gjson.GetBytes(rec.Body.Bytes(), "status").String())
				assert.Equal(t, task.TaskID, gjson.GetBytes(rec.Body.Bytes(), "id").String())
			}
			require.Equal(t, int32(3), polls.Load())
			stored, found, err := model.GetByTaskId(f.userID, task.TaskID)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, taskcommon.BuildProxyURL(task.TaskID), stored.GetResultURL())

			artifact := "/v1/tasks/" + task.TaskID + "/artifacts/video/content"
			for _, tc := range []struct {
				method, route, auth string
				want                int
			}{
				{http.MethodGet, path + "/content", "", http.StatusPartialContent},
				{http.MethodHead, path + "/content", "Bearer sk-videotestkey", http.StatusPartialContent},
				{http.MethodGet, path + "/content", "Bearer sk-invalid", http.StatusUnauthorized},
				{http.MethodGet, artifact, "", http.StatusUnauthorized},
				{http.MethodGet, artifact, "Bearer sk-videotestkey", http.StatusPartialContent},
			} {
				req := httptest.NewRequest(tc.method, tc.route, nil)
				req.Header.Set("Authorization", tc.auth)
				req.Header.Set("Range", "bytes=2-4")
				req.Header.Set("If-Range", `"v1"`)
				rec := httptest.NewRecorder()
				f.engine.ServeHTTP(rec, req)
				assert.Equal(t, tc.want, rec.Code, rec.Body.String())
				assert.NotContains(t, rec.Body.String(), "original-secret")
				if tc.want == http.StatusPartialContent {
					assert.Empty(t, rec.Header().Get("Set-Cookie"))
					assert.Equal(t, "bytes 2-4/8", rec.Header().Get("Content-Range"))
					if tc.method == http.MethodGet {
						assert.Equal(t, "234", rec.Body.String())
					} else {
						assert.Empty(t, rec.Body.String())
					}
				}
			}
			assert.Equal(t, int32(3), downloads.Load())
			assert.Zero(t, rotated.Load())
			f.balance(t, 10000)
		})
	}
}

func TestLegacySoraSharedUpstreamIDKeepsEachSubmission(t *testing.T) {
	f := setupFluxVideo(t, constant.ChannelTypeSora, func(w http.ResponseWriter, r *http.Request) {
		t.Error("rotated upstream received a legacy poll")
		w.WriteHeader(http.StatusForbidden)
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer account-a":
			_, _ = io.WriteString(w, `{"status":"completed"}`)
		case "Bearer account-b":
			_, _ = io.WriteString(w, `{"status":"processing"}`)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(upstream.Close)
	for _, account := range []string{"account-a", "account-b"} {
		task := &model.Task{
			TaskID: "task_" + account, Platform: "55", UserId: f.userID, ChannelId: f.channelID,
			SubmitTime: time.Now().Unix(), Status: model.TaskStatusQueued, Action: "generate",
			PrivateData: model.TaskPrivateData{UpstreamTaskID: "shared",
				PollingConfig: &model.TaskPollingConfig{
					URL:     upstream.URL + "/v1/videos/shared",
					Headers: http.Header{"Authorization": {"Bearer " + account}},
				}},
		}
		require.NoError(t, task.Insert())
	}
	service.RunTaskPollingOnce(t.Context(), nil)
	for account, want := range map[string]model.TaskStatus{"account-a": model.TaskStatusSuccess, "account-b": model.TaskStatusInProgress} {
		stored, found, err := model.GetByTaskId(f.userID, "task_"+account)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, want, stored.Status)
	}
	rec := f.request(t, "/v1/videos/task_account-b", "", "", http.StatusOK)
	assert.Equal(t, "processing", gjson.GetBytes(rec.Body.Bytes(), "status").String())
}

func TestLegacySoraRejectsUnboundRequests(t *testing.T) {
	allowLegacySoraTestUpstream(t)
	var unexpected atomic.Int32
	f := setupFluxVideo(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
		unexpected.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	ch, err := model.GetChannelById(f.channelID, true)
	require.NoError(t, err)
	system_setting.ServerAddress = ch.GetBaseURL() + "/site"
	const originalID = "private-job"
	task := &model.Task{
		TaskID: "task_public", Platform: "1", UserId: f.userID, ChannelId: f.channelID,
		SubmitTime: time.Now().Unix(), Status: model.TaskStatusSuccess, Action: "textGenerate",
		PrivateData: model.TaskPrivateData{ResultURL: taskcommon.BuildProxyURL("task_public"), UpstreamTaskID: originalID},
	}
	require.NoError(t, task.Insert())
	const path = "/v1/videos/private-job"
	const originalAuth = "Bearer saved-secret"
	adaptor := service.GetTaskAdaptorFunc(task.Platform)
	require.NotNil(t, adaptor)
	for _, tc := range []struct {
		title, suffix, stored string
		auth                  []string
	}{
		{"missing authorization", path, "", nil},
		{"duplicate authorization", path, "", []string{originalAuth, "Bearer other"}},
		{"conflicting key", path, "other", []string{originalAuth}},
		{"wrong task", "/v1/videos/other", "", []string{originalAuth}},
		{"unexpected query", path + "?secret=private", "", []string{originalAuth}},
		{"invalid prefix", "/a/.." + path, "", []string{originalAuth}},
		{"gateway loop", "/site" + path, "", []string{originalAuth}},
	} {
		t.Run(tc.title, func(t *testing.T) {
			task.PrivateData.PollingConfig = &model.TaskPollingConfig{
				URL: ch.GetBaseURL() + tc.suffix, Headers: http.Header{"Authorization": tc.auth}, VideoProtocol: "openai",
			}
			task.PrivateData.Key = tc.stored
			_, err := adaptor.FetchTask(ch.GetBaseURL(), ch.Key, task, "")
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "saved-secret")
			require.NoError(t, model.DB.Save(task).Error)
			rec := f.request(t, "/v1/videos/"+task.TaskID+"/content", "", "", http.StatusBadGateway)
			assert.NotContains(t, rec.Body.String(), "saved-secret")
			assert.Zero(t, unexpected.Load())
		})
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, originalAuth, r.Header.Get("Authorization"))
		http.Redirect(w, r, ch.GetBaseURL()+"/other", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)
	task.PrivateData.Key = ""
	task.PrivateData.PollingConfig = &model.TaskPollingConfig{
		URL: redirect.URL + path, Headers: http.Header{"Authorization": {originalAuth}}, VideoProtocol: "openai",
	}
	_, err = adaptor.FetchTask(ch.GetBaseURL(), ch.Key, task, "")
	require.ErrorContains(t, err, "redirect")
	require.NoError(t, model.DB.Save(task).Error)
	f.request(t, "/v1/videos/"+task.TaskID+"/content", "", "", http.StatusBadGateway)
	task.PrivateData.PollingConfig, task.PrivateData.Key = nil, "orphaned-key"
	_, err = adaptor.FetchTask(ch.GetBaseURL(), ch.Key, task, "")
	require.Error(t, err)
	require.NoError(t, model.DB.Save(task).Error)
	f.request(t, "/v1/videos/"+task.TaskID+"/content", "", "", http.StatusBadGateway)
	task.PrivateData.ResultURL = "data:video/mp4;base64,YWJj"
	require.NoError(t, model.DB.Save(task).Error)
	rec := f.request(t, "/v1/videos/"+task.TaskID+"/content", "", "", http.StatusOK)
	assert.Equal(t, "abc", rec.Body.String())
	assert.Zero(t, unexpected.Load())
}
