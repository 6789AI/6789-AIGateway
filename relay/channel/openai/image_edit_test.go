package openai

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertImageGenerationPreservesRatio(t *testing.T) {
	var request dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"seedream-5.5","prompt":"draw","ratio":"16:9"}`), &request))

	copied, err := common.DeepCopy(&request)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeImagesGenerations}
	converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, *copied)
	require.NoError(t, err)

	body, err := common.Marshal(converted)
	require.NoError(t, err)
	var forwarded map[string]any
	require.NoError(t, common.Unmarshal(body, &forwarded))
	assert.Equal(t, "16:9", forwarded["ratio"])
	assert.Equal(t, "seedream-5.5", forwarded["model"])
	assert.Equal(t, "draw", forwarded["prompt"])
}

func TestConvertSeedreamGenerationAspectRatioAlias(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantRatio string
	}{
		{
			name:      "aspect ratio alias",
			body:      `{"model":"seedream-5.5","prompt":"draw","aspect_ratio":"16:9"}`,
			wantRatio: "16:9",
		},
		{
			name:      "explicit ratio wins",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"3:2","aspect_ratio":"16:9"}`,
			wantRatio: "3:2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tt.body), &request))
			copied, err := common.DeepCopy(&request)
			require.NoError(t, err)

			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeImagesGenerations}
			converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, *copied)
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			var forwarded map[string]any
			require.NoError(t, common.Unmarshal(body, &forwarded))
			assert.Equal(t, tt.wantRatio, forwarded["ratio"])
			assert.NotContains(t, forwarded, "aspect_ratio")
		})
	}
}

func TestConvertSeedreamHJMGenerationRatioToSize(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		baseURL   string
		wantSize  string
		wantRatio string
		wantError bool
	}{
		{
			name:      "landscape ratio controls upstream size",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"16:9"}`,
			baseURL:   "https://relay.hjm-mb.com",
			wantSize:  "2048x1152",
			wantRatio: "16:9",
		},
		{
			name:      "portrait ratio controls upstream size",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"9:16"}`,
			baseURL:   "https://relay.hjm-mb.com",
			wantSize:  "1152x2048",
			wantRatio: "9:16",
		},
		{
			name:      "alias also controls upstream size",
			body:      `{"model":"seedream-5.5","prompt":"draw","aspect_ratio":"16:9"}`,
			baseURL:   "https://relay.hjm-mb.com",
			wantSize:  "2048x1152",
			wantRatio: "16:9",
		},
		{
			name:      "explicit size is preserved",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"16:9","size":"1024x1024"}`,
			baseURL:   "https://relay.hjm-mb.com",
			wantSize:  "1024x1024",
			wantRatio: "16:9",
		},
		{
			name:      "other upstream is unchanged",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"16:9"}`,
			baseURL:   "https://other.example.com",
			wantRatio: "16:9",
		},
		{
			name:      "unsupported ratio is rejected",
			body:      `{"model":"seedream-5.5","prompt":"draw","ratio":"5:4"}`,
			baseURL:   "https://relay.hjm-mb.com",
			wantError: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(tt.body), &request))
			copied, err := common.DeepCopy(&request)
			require.NoError(t, err)

			info := &relaycommon.RelayInfo{
				RelayMode:   relayconstant.RelayModeImagesGenerations,
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: tt.baseURL},
			}
			converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, *copied)
			if tt.wantError {
				require.ErrorContains(t, err, "unsupported seedream-5.5 ratio")
				return
			}
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			var forwarded map[string]any
			require.NoError(t, common.Unmarshal(body, &forwarded))
			if tt.wantSize == "" {
				assert.NotContains(t, forwarded, "size")
			} else {
				assert.Equal(t, tt.wantSize, forwarded["size"])
			}
			assert.Equal(t, tt.wantRatio, forwarded["ratio"])
		})
	}
}

// TestConvertImageEditRequestMultipart verifies that ConvertImageRequest
// re-serializes multipart image edit requests with all fields (including
// stream) and the file intact, both when the form was already parsed and when
// it must be re-parsed from the reusable body.
func TestConvertImageEditRequestMultipart(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newMultipartContext := func(t *testing.T, prompt string) *gin.Context {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		require.NoError(t, writer.WriteField("model", "gpt-image-1"))
		require.NoError(t, writer.WriteField("prompt", prompt))
		require.NoError(t, writer.WriteField("stream", "true"))
		require.NoError(t, writer.WriteField("partial_images", "3"))
		part, err := writer.CreateFormFile("image", "input.png")
		require.NoError(t, err)
		_, err = part.Write([]byte("fake image"))
		require.NoError(t, err)
		require.NoError(t, writer.WriteField("complexity", "low"))
		for _, name := range []string{"mask", "markup"} {
			part, err := writer.CreateFormFile(name, name+".png")
			require.NoError(t, err)
			_, err = part.Write([]byte("fake " + name))
			require.NoError(t, err)
		}
		require.NoError(t, writer.Close())

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		return c
	}

	convertAndReplay := func(t *testing.T, c *gin.Context, prompt string) {
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeImagesEdits,
		}
		request := dto.ImageRequest{
			Model:  "gpt-image-1",
			Prompt: prompt,
			Stream: common.GetPointer(true),
		}

		converted, err := (&Adaptor{}).ConvertImageRequest(c, info, request)
		require.NoError(t, err)
		convertedBody, ok := converted.(*bytes.Buffer)
		require.True(t, ok)

		replayedRequest := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(convertedBody.Bytes()))
		replayedRequest.Header.Set("Content-Type", c.Request.Header.Get("Content-Type"))
		require.NoError(t, replayedRequest.ParseMultipartForm(32<<20))

		require.Equal(t, "gpt-image-1", replayedRequest.PostForm.Get("model"))
		require.Equal(t, prompt, replayedRequest.PostForm.Get("prompt"))
		require.Equal(t, "true", replayedRequest.PostForm.Get("stream"))
		require.Equal(t, "3", replayedRequest.PostForm.Get("partial_images"))
		require.Len(t, replayedRequest.MultipartForm.File["image"], 1)
		require.Equal(t, "low", replayedRequest.PostForm.Get("complexity"))
		require.Len(t, replayedRequest.MultipartForm.File["mask"], 1)
		require.Len(t, replayedRequest.MultipartForm.File["markup"], 1)

		file, err := replayedRequest.MultipartForm.File["image"][0].Open()
		require.NoError(t, err)
		defer file.Close()
		fileBytes, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, []byte("fake image"), fileBytes)
	}

	t.Run("with pre-parsed form", func(t *testing.T) {
		prompt := "edit this image"
		c := newMultipartContext(t, prompt)
		require.NoError(t, c.Request.ParseMultipartForm(32<<20))

		convertAndReplay(t, c, prompt)
	})

	t.Run("re-parses reusable body when form is missing", func(t *testing.T) {
		prompt := "edit without pre-parsed form"
		c := newMultipartContext(t, prompt)

		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		c.Request.Body = io.NopCloser(storage)
		c.Request.MultipartForm = nil
		c.Request.PostForm = nil

		convertAndReplay(t, c, prompt)
	})
}
