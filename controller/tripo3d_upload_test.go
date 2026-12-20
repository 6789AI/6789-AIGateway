package controller

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTripo3DUpload(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	oldDB, oldCache, oldLimit := model.DB, common.MemoryCacheEnabled, constant.MaxRequestBodyMB
	model.DB, common.MemoryCacheEnabled, constant.MaxRequestBodyMB = db, false, 128
	t.Cleanup(func() {
		model.DB, common.MemoryCacheEnabled, constant.MaxRequestBodyMB = oldDB, oldCache, oldLimit
		assert.NoError(t, sqlDB.Close())
	})

	const payload = "\x89PNG\r\n\x1a\n\x00\xff"
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "provider.invalid", r.Host)
		assert.Equal(t, "/prefix/v1/tripo3d/upload", r.URL.RequestURI())
		assert.Equal(t, "Bearer channel-key", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Cookie"))
		assert.Positive(t, r.ContentLength)
		if !assert.NoError(t, r.ParseMultipartForm(1<<20)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		src, file, err := r.FormFile("file")
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer src.Close()
		if file.Filename == "limit.png" {
			assert.EqualValues(t, 50<<20, file.Size)
		} else {
			body, err := io.ReadAll(src)
			assert.NoError(t, err)
			assert.Equal(t, payload, string(body))
		}
		assert.Equal(t, "image/png", file.Header.Get("Content-Type"))
		assert.Empty(t, file.Header.Get("X-Untrusted"))
		w.Header().Set("Set-Cookie", "credential=channel-key")
		switch file.Filename {
		case "redirect.png":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "rejected.png":
			http.Error(w, "private channel-key", http.StatusTooManyRequests)
		case "bad-url.png":
			fmt.Fprint(w, `{"url":"file:///tmp/external"}`)
		default:
			version := "v3.1-20260211"
			if file.Filename == "mapped.png" {
				version = "v3.0-20250812"
			}
			assert.Equal(t, []string{version}, r.MultipartForm.Value["model"])
			fmt.Fprintf(w, `{"url":"https://assets.example/%s?sig=a%%2Bb","debug":"channel-key"}`, file.Filename)
		}
	}))
	t.Cleanup(proxy.Close)
	t.Cleanup(func() { service.InvalidateProxyClient(proxy.URL) })
	channel := &model.Channel{
		Id: 51, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Key: "channel-key", BaseURL: common.GetPointer("http://provider.invalid/prefix/v1"),
		ModelMapping: common.GetPointer(`{"low-res":"tripo3d-v3.0-20250812"}`),
	}
	channel.SetSetting(dto.ChannelSettings{Proxy: proxy.URL})
	channel.SetOtherSettings(dto.ChannelOtherSettings{AsyncImageEnabled: true, AsyncImageProvider: dto.AsyncImageProviderFluxPort})
	require.NoError(t, db.Create(channel).Error)

	gateway := gin.New()
	gateway.POST(constant.Tripo3DUploadPath, middleware.DecompressRequestMiddleware(), func(c *gin.Context) {
		service.GetChannelConstraints(c).AddPin(hostdto.ChannelPin{ChannelId: 51, Source: hostdto.PinSourceToken, Rank: hostdto.PinRankToken, RetryMode: hostdto.PinRetrySingleAttempt})
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	}, middleware.Distribute(), Tripo3DUpload)
	for _, tc := range []struct {
		name, filename, version string
		status                  int
		calls                   int32
	}{
		{"default version", "front.png", "", 200, 1},
		{"native version", "rear.png", "v3.1-20260211", 200, 1},
		{"channel mapping", "mapped.png", "low-res", 200, 1},
		{"no file", "", "", 400, 0},
		{"extra file", "duplicate.png", "", 400, 0},
		{"50 MiB excluding form overhead", "limit.png", "", 200, 1},
		{"oversized file", "large.png", "", 413, 0},
		{"refused redirect", "redirect.png", "", 502, 1},
		{"sanitized rejection", "rejected.png", "", 429, 1},
		{"invalid file address", "bad-url.png", "", 502, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := requests.Load()
			// A sparse file exercises the real multipart file limit without
			// allocating the whole request in this fixture.
			body, err := os.CreateTemp(t.TempDir(), "upload-*")
			require.NoError(t, err)
			defer body.Close()
			writer := multipart.NewWriter(body)
			if tc.filename != "" {
				h := textproto.MIMEHeader{}
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, tc.filename))
				h.Set("Content-Type", "image/png")
				h.Set("X-Untrusted", "private")
				part, err := writer.CreatePart(h)
				require.NoError(t, err)
				switch tc.filename {
				case "limit.png":
					_, err = body.Seek(50<<20, io.SeekCurrent)
				case "large.png":
					_, err = body.Seek((50<<20)+1, io.SeekCurrent)
				default:
					_, err = io.WriteString(part, payload)
				}
				require.NoError(t, err)
			}
			if tc.filename == "duplicate.png" {
				_, err = writer.CreateFormFile("file", "extra.png")
				require.NoError(t, err)
			}
			if tc.version != "" {
				require.NoError(t, writer.WriteField("model", tc.version))
			}
			require.NoError(t, writer.Close())
			_, err = body.Seek(0, io.SeekStart)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, constant.Tripo3DUploadPath+"?url=https://elsewhere.invalid", body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			req.Header.Set("Authorization", "Bearer local-token")
			req.Header.Set("Cookie", "client=secret")
			rec := httptest.NewRecorder()
			gateway.ServeHTTP(rec, req)
			if req.MultipartForm != nil {
				require.NoError(t, req.MultipartForm.RemoveAll())
			}
			assert.Equal(t, tc.status, rec.Code, rec.Body.String())
			assert.Equal(t, tc.calls, requests.Load()-before)
			assert.NotContains(t, rec.Body.String(), "channel-key")
			assert.Empty(t, rec.Header().Get("Set-Cookie"))
			assert.Empty(t, rec.Header().Get("Location"))
			if tc.status == http.StatusOK {
				assert.JSONEq(t, fmt.Sprintf(`{"url":"https://assets.example/%s?sig=a%%2Bb"}`, tc.filename), rec.Body.String())
			}
		})
	}
}
