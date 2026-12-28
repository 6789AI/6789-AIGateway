package router

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPromptHubsS20PrivateDelivery(t *testing.T) {
	const direct = "https://cdn.example.org/private-link/output.mp4?sig=video%2Btoken"
	const frame = "https://cdn.example.org/private-link/output.png?sig=frame%2Btoken"
	const callback = "https://notify.example/status?secret=callback%2Btoken"
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))))

	for _, tc := range []struct {
		alias, upstream, delivery string
		poll                      bool
		wantHosted, wantCDN       int32
	}{
		{"s20-alias", constant.PromptHubsS20Model, "direct", true, 0, 1},
		{"s20-fast", constant.PromptHubsS20FastModel, "hosted", false, 1, 0},
		{"s20-mini", constant.PromptHubsS20MiniModel, "redirect", true, 1, 1},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			var posts, hosted, downloads atomic.Int32
			f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.Equal(t, tc.upstream, gjson.GetBytes(raw, "model").String())
					assert.True(t, gjson.GetBytes(raw, "return_last_frame").Bool())
					assert.NotContains(t, string(raw), "notify.example")
					assert.NotContains(t, string(raw), "callback_url")
					if tc.poll {
						fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
						return
					}
				case "GET /v1/videos/private-job":
					assert.True(t, tc.poll)
				case "GET /v1/videos/private-job/content":
					hosted.Add(1)
					if tc.delivery == "redirect" {
						http.Redirect(w, r, direct, http.StatusFound)
						return
					}
					w.Header().Set("Content-Type", "video/mp4")
					w.Header().Set("Content-Disposition", "attachment; filename=private-job.mp4")
					fmt.Fprint(w, hjmTestMP4)
					return
				default:
					t.Errorf("unexpected vendor request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				video := "/v1/videos/private-job/content"
				if tc.delivery == "direct" {
					video = direct
				}
				fmt.Fprintf(w, `{"id":"private-job","model":%q,"status":"completed","charged_amount":88,
					"outputs":[{"content_url":%q,"last_frame_url":%q}],"metadata":{"account":"private-owner"}}`, tc.upstream, video, frame)
			})

			callbacks := make(chan string, 2)
			client := service.PublicMediaHTTPClient()
			previous := client.Transport
			t.Cleanup(func() { client.Transport = previous })
			client.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
				assert.Empty(t, r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Cookie"))
				assert.Empty(t, r.Header.Get("Referer"))
				w.Header().Set("ETag", "private-job")
				switch r.URL.String() {
				case callback:
					assert.Equal(t, http.MethodPost, r.Method)
					raw, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					callbacks <- string(raw)
					w.WriteHeader(http.StatusNoContent)
				case frame:
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(img.Bytes())
				case direct:
					downloads.Add(1)
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, hjmTestMP4)
				default:
					t.Errorf("unexpected delivery request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			body := fmt.Sprintf(`{"model":%q,"prompt":"lake","return_last_frame":true,"callback_url":%q,
				"videos":["https://ref.example/private-clip.mp4?key=original-secret"],"referenceVideoDurations":[7]}`, tc.alias, callback)
			created := f.request(t, "/v1/videos", "delivery", body, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			if tc.poll {
				service.RunTaskPollingOnce(t.Context(), nil)
			}
			var notification string
			select {
			case notification = <-callbacks:
			case <-time.After(5 * time.Second):
				t.Fatal("missing gateway callback")
			}
			path := "/v1/tasks/" + id + "/artifacts/last_frame/content"
			public := []string{
				notification,
				f.request(t, "/v1/videos/"+id, "", "", http.StatusOK).Body.String(),
				f.request(t, "/v1/videos", "delivery", body, http.StatusOK).Body.String(),
				f.request(t, videoReceiptPath, "delivery", "", http.StatusOK).Body.String(),
			}
			for _, receipt := range public {
				assert.Equal(t, id, gjson.Get(receipt, "id").String())
				assert.Equal(t, tc.alias, gjson.Get(receipt, "model").String())
				assert.Equal(t, path, gjson.Get(receipt, "last_frame_url").String())
			}
			for _, route := range []string{"/v1/tasks/" + id, "/v1/tasks/" + id + "/artifacts", "/v1/video/generations/" + id} {
				public = append(public, f.request(t, route, "", "", http.StatusOK).Body.String())
			}
			for _, receipt := range append(public, created.Body.String()) {
				for _, secret := range []string{tc.upstream, "prompthubs_video", "charged_amount", "private-", "notify.example", "cdn.example.org", "original-secret"} {
					assert.NotContains(t, receipt, secret)
				}
			}
			assert.EqualValues(t, 1, posts.Load())
			require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 0).Error)
			for _, download := range []struct{ path, want string }{{path, img.String()}, {"/v1/videos/" + id + "/content", hjmTestMP4}} {
				anonymous := httptest.NewRecorder()
				f.engine.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, download.path, nil))
				assert.Equal(t, http.StatusUnauthorized, anonymous.Code)
				rec := f.request(t, download.path, "", "", http.StatusOK)
				assert.Equal(t, download.want, rec.Body.String())
				assert.NotContains(t, fmt.Sprint(rec.Header()), "private-job")
			}
			assert.Equal(t, tc.wantHosted, hosted.Load())
			assert.Equal(t, tc.wantCDN, downloads.Load())
		})
	}
}

func TestPromptHubsS20PrivateFailure(t *testing.T) {
	f := setupPromptHubsS20(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
			return
		}
		fmt.Fprint(w, `{"id":"private-job","status":"failed","model":"S-2.0-Mini","error":{"message":"private-error https://private-link/job"},"charged_amount":99}`)
	})
	const body = `{"model":"s20-mini","prompt":"lake","return_last_frame":true,"callback_url":"https://notify.example/result"}`
	callbacks := make(chan string, 1)
	client := service.PublicMediaHTTPClient()
	previous := client.Transport
	t.Cleanup(func() { client.Transport = previous })
	client.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "https://notify.example/result", r.URL.String())
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		callbacks <- string(raw)
		w.WriteHeader(http.StatusNoContent)
	})
	created := f.request(t, "/v1/videos", "error", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	service.RunTaskPollingOnce(t.Context(), nil)
	var notification string
	select {
	case notification = <-callbacks:
	case <-time.After(5 * time.Second):
		t.Fatal("missing gateway failure callback")
	}
	query := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	for _, result := range []string{notification, query.Body.String()} {
		assert.Equal(t, id, gjson.Get(result, "id").String())
		assert.Equal(t, "failed", gjson.Get(result, "status").String())
		assert.Equal(t, "video_generation_failed", gjson.Get(result, "error.code").String())
		assert.False(t, gjson.Get(result, "last_frame_url").Exists())
		for _, secret := range []string{constant.PromptHubsS20MiniModel, "prompthubs_video", "private-", "charged_amount", "notify.example"} {
			assert.NotContains(t, result, secret)
		}
	}
	f.balance(t, 10000)
}
