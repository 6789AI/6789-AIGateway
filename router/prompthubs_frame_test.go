package router

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type promptHubsCDN http.HandlerFunc

func (cdn promptHubsCDN) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	cdn(rec, r)
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

func TestPromptHubsS25LastFrame(t *testing.T) {
	const body = `{"model":"s25-alias","prompt":"lake","return_last_frame":true}`
	const frameSource = "https://cdn.example.org/private-link?sig=test%2Bframe"
	var posts, frames atomic.Int32
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			posts.Add(1)
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.True(t, gjson.GetBytes(raw, "return_last_frame").Bool())
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":"private-job","status":"completed","charged_amount":42,"last_frame_url":%q}`, frameSource)
		case "GET /v1/videos/private-job/content":
			http.Redirect(w, r, "https://cdn.example.org/private-job?sig=secret", http.StatusFound)
		default:
			assert.Fail(t, "unexpected channel request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	cdn := service.PublicMediaHTTPClient()
	saved := cdn.Transport
	t.Cleanup(func() { cdn.Transport = saved })
	cdn.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Referer"))
		assert.Empty(t, r.Header.Get("Cookie"))
		w.Header().Set("ETag", "private-job")
		w.Header().Set("Content-Disposition", "attachment; filename=private-job")
		switch r.URL.Path {
		case "/private-link":
			assert.Equal(t, frameSource, r.URL.String())
			assert.Empty(t, r.Header)
			http.Redirect(w, r, "/image.png?sig=secret", http.StatusFound)
		case "/image.png":
			frames.Add(1)
			assert.Empty(t, r.Header)
			w.Header().Set("Content-Type", "image/png")
			if r.Method == http.MethodGet {
				_, _ = w.Write(img.Bytes())
			}
		case "/private-job":
			assert.Equal(t, http.Header{"Range": []string{"bytes=0-1"}}, r.Header)
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", "bytes 0-1/24")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, hjmTestMP4[:2])
		default:
			assert.Fail(t, "unexpected CDN request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	created := f.request(t, "/v1/videos", "frame", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	path := "/v1/tasks/" + id + "/artifacts/last_frame/content"
	for _, receipt := range []*httptest.ResponseRecorder{
		created,
		f.request(t, "/v1/videos/"+id, "", "", http.StatusOK),
		f.request(t, "/v1/videos", "frame", body, http.StatusOK),
		f.request(t, videoReceiptPath, "frame", "", http.StatusOK),
	} {
		assert.Equal(t, path, gjson.Get(receipt.Body.String(), "last_frame_url").String(), receipt.Body.String())
	}
	assert.EqualValues(t, 1, posts.Load())
	legacy := f.request(t, "/v1/video/generations/"+id, "", "", http.StatusOK)
	assert.Contains(t, legacy.Body.String(), path)
	artifacts := f.request(t, "/v1/tasks/"+id+"/artifacts", "", "", http.StatusOK)
	assert.Equal(t, "image", gjson.Get(artifacts.Body.String(), `artifacts.#(key=="last_frame").type`).String())
	anonymous := httptest.NewRecorder()
	f.engine.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, path, nil))
	assert.Equal(t, http.StatusUnauthorized, anonymous.Code)
	signed := gjson.Get(artifacts.Body.String(), `artifacts.#(key=="last_frame").content_url`).String()
	require.Contains(t, signed, path+"?access=")
	wrongArtifact := httptest.NewRecorder()
	f.engine.ServeHTTP(wrongArtifact, httptest.NewRequest(http.MethodGet, strings.Replace(signed, "/last_frame/", "/video/", 1), nil))
	assert.Equal(t, http.StatusNotFound, wrongArtifact.Code)
	assert.Zero(t, frames.Load())
	valid := httptest.NewRecorder()
	f.engine.ServeHTTP(valid, httptest.NewRequest(http.MethodGet, signed, nil))
	require.Equal(t, http.StatusOK, valid.Code)
	assert.Equal(t, img.Bytes(), valid.Body.Bytes())

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer sk-videotestkey")
		req.Header.Set("Range", "bytes=7-")
		req.Header.Set("Cookie", "not-for-cdn")
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
		assert.NotContains(t, fmt.Sprint(rec.Header()), "private-job")
		if method == http.MethodGet {
			assert.Equal(t, img.Bytes(), rec.Body.Bytes())
		} else {
			assert.Empty(t, rec.Body.Bytes())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/videos/"+id+"/content", nil)
	req.Header.Set("Authorization", "Bearer sk-videotestkey")
	req.Header.Set("Range", "bytes=0-1")
	req.Header.Set("If-Range", "not-for-cdn")
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusPartialContent, rec.Code, rec.Body.String())
	assert.Equal(t, hjmTestMP4[:2], rec.Body.String())
	assert.NotContains(t, fmt.Sprint(rec.Header()), "private-job")
	f.balance(t, 9900)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", f.userID).Update("remain_quota", 0).Error)
	exhausted := f.request(t, path, "", "", http.StatusOK)
	assert.Equal(t, img.Bytes(), exhausted.Body.Bytes())
	require.NoError(t, model.DB.Create(&model.Token{UserId: f.userID, Name: "other", Key: "othertoken", Status: common.TokenStatusExhausted}).Error)
	other := httptest.NewRequest(http.MethodGet, path, nil)
	other.Header.Set("Authorization", "Bearer sk-othertoken")
	denied := httptest.NewRecorder()
	f.engine.ServeHTTP(denied, other)
	assert.Equal(t, http.StatusUnauthorized, denied.Code)
	assert.EqualValues(t, 4, frames.Load())
}

func TestPromptHubsS25PolledFrameProtection(t *testing.T) {
	f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos":
			fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
		case "GET /v1/videos/private-job":
			fmt.Fprint(w, `{"id":"private-job","status":"completed","outputs":[{"last_frame_url":"https://cdn.example.org/private-link"}]}`)
		default:
			assert.Fail(t, "unexpected channel request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	body := `{"model":"S-2.5-官转","prompt":"lake","return_last_frame":true}`
	created := f.request(t, "/v1/videos", "frame-poll", body, http.StatusOK)
	id := gjson.Get(created.Body.String(), "id").String()
	require.NotEmpty(t, id)
	assert.False(t, gjson.Get(created.Body.String(), "last_frame_url").Exists())
	service.RunTaskPollingOnce(t.Context(), nil)
	query := f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	path := "/v1/tasks/" + id + "/artifacts/last_frame/content"
	assert.Equal(t, path, gjson.Get(query.Body.String(), "last_frame_url").String(), query.Body.String())
	cdn := service.PublicMediaHTTPClient()
	saved := cdn.Transport
	t.Cleanup(func() { cdn.Transport = saved })
	var fetches atomic.Int32
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	require.NoError(t, err)
	cdn.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/private-link", r.URL.Path)
		w.Header().Set("Retry-After", "private-job")
		switch fetches.Add(1) {
		case 1:
			http.Redirect(w, r, "http://cdn.example.org/private-error", http.StatusFound)
		case 2:
			w.Header().Set("Content-Type", "image/jpeg")
			fmt.Fprint(w, `{"error":"private-error","charged_amount":42}`)
		case 3:
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, "private-error")
		case 4:
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webp)
		default:
			assert.Fail(t, "unexpected CDN request")
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for _, status := range []int{http.StatusBadGateway, http.StatusBadGateway, http.StatusServiceUnavailable} {
		rec := f.request(t, path, "", "", status)
		assert.NotContains(t, fmt.Sprint(rec.Header()), "private-job")
	}
	frame := f.request(t, path, "", "", http.StatusOK)
	assert.Equal(t, "image/webp", frame.Header().Get("Content-Type"))
	assert.Equal(t, webp, frame.Body.Bytes())
	disabled := strings.Replace(body, "true", "false", 1)
	created = f.request(t, "/v1/videos", "frame-off", disabled, http.StatusOK)
	id = gjson.Get(created.Body.String(), "id").String()
	service.RunTaskPollingOnce(t.Context(), nil)
	query = f.request(t, "/v1/videos/"+id, "", "", http.StatusOK)
	assert.False(t, gjson.Get(query.Body.String(), "last_frame_url").Exists())
	f.request(t, "/v1/tasks/"+id+"/artifacts/last_frame/content", "", "", http.StatusNotFound)
	assert.EqualValues(t, 4, fetches.Load())
}

func TestPromptHubsS25Delivery(t *testing.T) {
	const direct = "https://cdn.example.org/private-link/official.mp4?sig=a%2Fb&v=1&v=2"
	for _, tc := range []struct {
		name, receipt string
		poll, fromCDN bool
	}{
		{"immediate official", `"outputs":[{"content_url":"` + direct + `"}]`, false, true},
		{"polled official", `"video_url":"` + direct + `"`, true, true},
		{"hosted relative", `"outputs":[{"content_url":"/v1/videos/private-job/content"}]`, false, false},
		{"hosted signed", `"outputs":[{"content_url":"https://api.example/v1/videos/private-job/content?signature=private-link"}]`, true, false},
		{"invalid official URL", `"video_url":"https://127.0.0.1/private-link"`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cdnCount, hostedCount atomic.Int32
			f := setupPromptHubsS25(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer original-secret", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					if tc.poll {
						fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
						return
					}
				case "GET /v1/videos/private-job":
					assert.True(t, tc.poll)
				case "GET /v1/videos/private-job/content":
					hostedCount.Add(1)
					assert.Empty(t, r.URL.RawQuery)
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, hjmTestMP4)
					return
				default:
					assert.Fail(t, "unexpected request", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				fmt.Fprintf(w, `{"id":"private-job","status":"completed",%s}`, tc.receipt)
			})
			client := service.PublicMediaHTTPClient()
			previous := client.Transport
			t.Cleanup(func() { client.Transport = previous })
			client.Transport = promptHubsCDN(func(w http.ResponseWriter, r *http.Request) {
				cdnCount.Add(1)
				assert.Equal(t, direct, r.URL.String())
				assert.Empty(t, r.Header)
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Content-Disposition", "attachment; filename=private-link.mp4")
				fmt.Fprint(w, hjmTestMP4)
			})
			created := f.request(t, "/v1/videos", "direct", `{"model":"s25-alias","prompt":"lake"}`, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			if tc.poll {
				service.RunTaskPollingOnce(t.Context(), nil)
			}
			for _, path := range []string{"/v1/videos/" + id, "/v1/tasks/" + id} {
				rec := f.request(t, path, "", "", http.StatusOK)
				assert.NotContains(t, rec.Body.String(), "cdn.example.org")
			}
			for _, path := range []string{"/v1/videos/" + id + "/content", "/v1/tasks/" + id + "/artifacts/video/content"} {
				rec := f.request(t, path, "", "", http.StatusOK)
				assert.Equal(t, hjmTestMP4, rec.Body.String())
				assert.NotContains(t, fmt.Sprint(rec.Header()), "private-link")
			}
			if tc.fromCDN {
				assert.EqualValues(t, 2, cdnCount.Load())
				assert.Zero(t, hostedCount.Load())
			} else {
				assert.EqualValues(t, 2, hostedCount.Load())
				assert.Zero(t, cdnCount.Load())
			}
		})
	}
}
