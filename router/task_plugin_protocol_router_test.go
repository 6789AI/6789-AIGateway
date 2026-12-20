package router

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHostProtocolRegistryDrivesProtocolRoutesOnce(t *testing.T) {
	engine := gin.New()
	SetTaskPluginProtocolRouter(engine)

	expected := []string{
		"POST /v1/responses",
		"GET /v1/responses/:response_id",
		"POST /v1/videos",
		"GET /v1/videos/:task_id",
		"GET /v1/videos/:task_id/content",
		"HEAD /v1/videos/:task_id/content",
		"POST /v1/images/generations",
		"POST /v1/images/edits",
	}
	actual := make([]string, 0, len(engine.Routes()))
	for _, route := range engine.Routes() {
		actual = append(actual, fmt.Sprintf("%s %s", route.Method, route.Path))
	}
	sort.Strings(expected)
	sort.Strings(actual)
	assert.Equal(t, expected, actual)
}

func TestAsyncImageTaskPlugins(t *testing.T) {
	const endpoint = "/v1/images/generations"
	for _, tc := range []struct {
		name, key, platform, provider string
		channelType                   int
	}{
		{"ali", "alibaba", constant.TaskPlatformAsyncImageAli, dto.AsyncImageProviderAli, constant.ChannelTypeTaskPlugin},
		{"ali legacy", "", constant.TaskPlatformAsyncImageAli, dto.AsyncImageProviderAli, constant.ChannelTypeAli},
		{"newapi", constant.TaskPlatformAsyncImageNewAPI, constant.TaskPlatformAsyncImageNewAPI, dto.AsyncImageProviderNewAPI, constant.ChannelTypeTaskPlugin},
		{"newapi legacy", "", constant.TaskPlatformAsyncImageNewAPI, dto.AsyncImageProviderNewAPI, constant.ChannelTypeOpenAI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ali := tc.provider == dto.AsyncImageProviderAli
			var posts, polls atomic.Int32
			f := setupFluxVideo(t, tc.channelType, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					id := posts.Add(1)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.Equal(t, "wanx-v1", gjson.GetBytes(raw, "model").String())
					if ali {
						assert.Equal(t, "/api/v1/services/aigc/text2image/image-synthesis", r.URL.Path)
						assert.Equal(t, "enable", r.Header.Get("X-DashScope-Async"))
						assert.EqualValues(t, 2, gjson.GetBytes(raw, "parameters.n").Int())
						fmt.Fprintf(w, `{"output":{"task_id":"private-job-%d","task_status":"PENDING"}}`, id)
					} else {
						assert.Equal(t, endpoint, r.URL.Path)
						assert.JSONEq(t, `{"model":"wanx-v1","prompt":"draw","n":2,"async":true,"seed":0,"watermark":false}`, string(raw))
						w.WriteHeader(202)
						fmt.Fprintf(w, `{"id":"private-job-%d","status":"queued"}`, id)
					}
					return
				}
				polls.Add(1)
				base := endpoint + "/"
				if ali {
					base = "/api/v1/tasks/"
				}
				switch r.URL.Path {
				case base + "private-job-1":
					if ali {
						fmt.Fprint(w, `{"output":{"task_id":"private-job-1","task_status":"SUCCEEDED","results":[{"url":"https://example.invalid/a.png"}]},"usage":{"image_count":1}}`)
					} else {
						fmt.Fprint(w, `{"id":"private-job-1","status":"completed","data":[{"url":"https://example.invalid/a.png"}]}`)
					}
				case base + "private-job-2":
					if ali {
						fmt.Fprint(w, `{"output":{"task_id":"private-job-2","task_status":"FAILED","message":"upstream quota exhausted"}}`)
					} else {
						fmt.Fprint(w, `{"id":"private-job-2","status":"failed","error":{"message":"upstream quota exhausted"}}`)
					}
				default:
					assert.Fail(t, "unexpected path", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			var ch model.Channel
			require.NoError(t, model.DB.First(&ch, f.channelID).Error)
			ch.SetSetting(dto.ChannelSettings{TaskPluginKey: tc.key})
			other := dto.ChannelOtherSettings{DisableTaskPollingSleep: true}
			if tc.key == "" {
				other.AsyncImageEnabled, other.AsyncImageProvider = true, tc.provider
			}
			ch.SetOtherSettings(other)
			ch.Models = "image-alias"
			ch.ModelMapping = common.GetPointer(`{"image-alias":"wanx-v1"}`)
			require.NoError(t, model.DB.Save(&ch).Error)
			require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", ch.Id).Update("model", ch.Models).Error)
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"image-alias":0.5}`))
			SetRelayRouter(f.engine)
			var locations []string
			for i, async := range []string{"", `,"async":true`} {
				req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"model":"image-alias","prompt":"draw","n":2,"seed":0,"watermark":false`+async+`}`))
				req.Header.Set("Authorization", "Bearer sk-videotestkey")
				req.Header.Set("Content-Type", "application/json")
				if i == 0 {
					req.Header.Set("Prefer", "respond-async")
				}
				rec := httptest.NewRecorder()
				f.engine.ServeHTTP(rec, req)
				require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
				assert.NotContains(t, rec.Body.String(), "private-job")
				id := gjson.Get(rec.Body.String(), "id").String()
				require.NotEmpty(t, id, rec.Body.String())
				location := rec.Header().Get("Location")
				require.Equal(t, endpoint+"/"+id, location)
				locations = append(locations, location)
				res := f.request(t, location, "", "", http.StatusOK)
				assert.Equal(t, "queued", gjson.Get(res.Body.String(), "status").String())
				task, found, err := model.GetByTaskId(f.userID, id)
				require.NoError(t, err)
				require.True(t, found)
				assert.Equal(t, tc.platform, string(task.Platform))
				require.NotNil(t, task.PrivateData.PollingConfig)
				if tc.channelType == constant.ChannelTypeAli && i == 0 {
					// Earlier releases stored the numeric Ali channel ID on image tasks.
					require.NoError(t, model.DB.Model(&task).UpdateColumn("platform", fmt.Sprint(constant.ChannelTypeAli)).Error)
				}
				f.balance(t, 10000-1000*(i+1))
			}
			assert.EqualValues(t, 2, posts.Load())
			require.NoError(t, model.DB.Model(&ch).Updates(&model.Channel{Key: "rotated", BaseURL: common.GetPointer("http://127.0.0.1:1")}).Error)
			service.RunTaskPollingOnce(context.Background(), nil)
			done := f.request(t, locations[0], "", "", http.StatusOK)
			assert.Equal(t, "completed", gjson.Get(done.Body.String(), "status").String(), done.Body.String())
			assert.Equal(t, "https://example.invalid/a.png", gjson.Get(done.Body.String(), "data.0.url").String())
			failed := f.request(t, locations[1], "", "", http.StatusOK)
			assert.Equal(t, "failed", gjson.Get(failed.Body.String(), "status").String(), failed.Body.String())
			assert.NotContains(t, failed.Body.String(), "quota exhausted")
			service.RunTaskPollingOnce(context.Background(), nil)
			assert.EqualValues(t, 2, polls.Load())
			f.balance(t, 9500)
		})
	}
}
