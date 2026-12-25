package plugins_test

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHJMKlingUploadedPlugin(t *testing.T) {
	source, err := os.ReadFile("custom/hjm_kling/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "hjm_kling"})
	require.NoError(t, err)

	const seconds = "kling-4.5"
	const clip = "kling-4.5-clip-xm"
	const url = "https://media.example:8443/a.png?sig=b%2Fc&x=1&x=2"
	first := map[string]any{"type": "image", "role": "first_frame", "source": url}
	last := map[string]any{"type": "image", "role": "last_frame", "source": url}
	t.Run("signed frames and Unicode prompt at limit", func(t *testing.T) {
		prompt := strings.Repeat("🌊", 20000)
		body := map[string]any{"prompt": prompt, "seconds": 45, "first_frame": url, "last_frame": url, "aspect_ratio": "3:4"}
		ctx := map[string]any{"model": "public", "upstreamModel": seconds, "apiKey": "fixture", "baseUrl": "https://mock.example/v1/videos/", "requestBody": body}
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		require.NoError(t, err)
		descriptor, ok := out.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "https://mock.example/v1/videos", descriptor["url"])
		sent, ok := descriptor["body"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, seconds, sent["model"])
		assert.Equal(t, prompt, sent["prompt"])
		assert.EqualValues(t, 45, sent["seconds"])
		assert.EqualValues(t, 1, sent["n"])
		assert.Equal(t, "3:4", sent["aspect_ratio"])
		assert.Equal(t, []any{first, last}, sent["references"])
		assert.NotContains(t, sent, "first_frame")
		assert.NotContains(t, sent, "last_frame")
		body["prompt"] = prompt + "水"
		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		assert.Error(t, err)
	})

	t.Run("ambiguous inputs never degrade to a different generation", func(t *testing.T) {
		for _, tc := range []struct {
			name, model string
			fields      map[string]any
		}{
			{"retired clip", "kling-4.5-clip", map[string]any{"first_frame": url}},
			{"clip aspect ratio", clip, map[string]any{"first_frame": url, "aspect_ratio": "1:1"}},
			{"missing first", clip, map[string]any{"last_frame": url}},
			{"conflicting frame lists", seconds, map[string]any{"images": []string{url}, "references": []any{first}}},
			{"named and role frames", clip, map[string]any{"first_frame": url, "references": []any{first, last}}},
			{"reversed roles", seconds, map[string]any{"references": []any{last, first}}},
			{"extra reference option", seconds, map[string]any{"references": []any{map[string]any{"type": "image", "role": "first_frame", "source": url, "weight": 0}}}},
			{"too many frames", clip, map[string]any{"images": []string{url, url, url}}},
			{"unsupported reference type", seconds, map[string]any{"references": []any{map[string]any{"type": "video", "role": "first_frame", "source": url}}}},
			{"empty frames", seconds, map[string]any{"images": []any{}}},
			{"embedded image", clip, map[string]any{"first_frame": "data:image/png;base64,YQ=="}},
			{"insecure URL", seconds, map[string]any{"images": []string{"http://media.example/image"}}},
			{"URL credentials", seconds, map[string]any{"images": []string{"https://user:pass@media.example/image"}}},
			{"private last frame", clip, map[string]any{"first_frame": url, "last_frame": "https://192.168.0.5/a.jpg"}},
			{"zero count", seconds, map[string]any{"n": 0}},
			{"fractional seconds", seconds, map[string]any{"seconds": 4.5}},
			{"unexpected duration", seconds, map[string]any{"duration": 10}},
			{"nested arguments", clip, map[string]any{"first_frame": url, "metadata": map[string]any{"seconds": 55}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tc.fields["prompt"] = "lake"
				_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
					"model": tc.model, "body": map[string]any{"kind": "json", "value": tc.fields},
				})
				assert.Error(t, err)
			})
		}
	})

	t.Run("query confirmation and identity", func(t *testing.T) {
		ctx := map[string]any{"taskId": "job-1"}
		_, err := plugin.Engine.Call(t.Context(), "parseTaskResult", ctx, map[string]any{"id": "job-2", "status": "completed"})
		assert.Error(t, err)
		_, err = plugin.Engine.Call(t.Context(), "parseSubmitResponse", map[string]any{}, map[string]any{"body": map[string]any{"id": "job?x=1"}})
		assert.Error(t, err)
		for _, s := range []string{"unknown", "accepted_unconfirmed", "pending_confirmation"} {
			data := map[string]any{"id": "job-1", "status": s, "charged_amount": 100, "url": "https://private.example/"}
			state, err := plugin.Engine.Call(t.Context(), "parseTaskResult", ctx, data)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"status": "IN_PROGRESS"}, state)
			got, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "render"}, ctx, map[string]any{"status": "IN_PROGRESS", "data": data})
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"video_available": false, "metadata": map[string]any{"reconciliation_required": true}}, got)
		}
	})
}
