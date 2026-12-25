package plugins_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHJMC19UploadedPlugin(t *testing.T) {
	source, err := os.ReadFile("custom/hjm_c19/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "hjm_c19"})
	require.NoError(t, err)
	const model = "seedance2.5-C19"
	const image = "https://media.example/scene.jpg?sig=Q%2Fa%3D&v=2&v=3"
	const video = "https://media.example/part.mp4"
	const audio = "https://media.example/part.mp3"
	t.Run("full mixed request preserves signed links and positions", func(t *testing.T) {
		prompt := strings.Repeat("🌊", 7000)
		input := map[string]any{
			"prompt": prompt, "seconds": 6,
			"images": slices.Repeat([]string{image}, 10),
			"videos": slices.Repeat([]string{video}, 10),
			"audios": slices.Repeat([]string{audio}, 10),
		}
		ctx := map[string]any{"model": model, "apiKey": "key", "baseUrl": "https://api.example/v1/videos/", "requestBody": input}
		value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		require.NoError(t, err)
		descriptor, ok := value.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "https://api.example/v1/videos", descriptor["url"])
		body, ok := descriptor["body"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, prompt, body["prompt"])
		refs, ok := body["references"].([]any)
		require.True(t, ok)
		require.Len(t, refs, 30)
		for i, media := range []struct{ kind, url string }{{"image", image}, {"video", video}, {"audio", audio}} {
			for _, ref := range refs[i*10 : (i+1)*10] {
				assert.Equal(t, map[string]any{"role": "reference", "type": media.kind, "source": media.url}, ref)
			}
		}
		input["prompt"] = prompt + "水"
		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		assert.Error(t, err)
	})

	t.Run("explicit empty references remain text only", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model": model, "body": map[string]any{"kind": "json", "value": map[string]any{"prompt": "lake", "references": []any{}}},
		})
		require.NoError(t, err)
		decoded, ok := value.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "text_to_video", decoded["action"])
	})

	t.Run("reject unsupported or ambiguous input without dropping media", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			fields map[string]any
		}{
			{"too many videos", map[string]any{"videos": slices.Repeat([]string{video}, 11)}},
			{"too many audio files", map[string]any{"audios": slices.Repeat([]string{audio}, 11)}},
			{"not an array", map[string]any{"references": image}},
			{"null list", map[string]any{"videos": nil}},
			{"raw and typed", map[string]any{"images": []string{image}, "references": []any{}}},
			{"ambiguous arrays", map[string]any{"videos": []string{video}, "reference_videos": []string{video}}},
			{"unknown type", map[string]any{"references": []any{map[string]any{"role": "reference", "type": "file", "source": image}}}},
			{"frame role", map[string]any{"references": []any{map[string]any{"role": "first_frame", "type": "image", "source": image}}}},
			{"extra reference option", map[string]any{"references": []any{map[string]any{"role": "reference", "type": "audio", "source": audio, "duration": 3}}}},
			{"data URI", map[string]any{"images": []string{"data:image/png;base64,AA=="}}},
			{"insecure URL", map[string]any{"videos": []string{"http://media.example/a"}}},
			{"loopback", map[string]any{"audios": []string{"https://127.0.0.1/a"}}},
			{"credentials", map[string]any{"images": []string{"https://user:pass@media.example/a"}}},
			{"native face", map[string]any{"native_face": true}},
			{"quality", map[string]any{"quality": "HD"}},
			{"frame rate", map[string]any{"fps": 24}},
			{"unsupported aspect ratio", map[string]any{"aspect_ratio": "adaptive"}},
			{"explicit zero", map[string]any{"n": 0}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tc.fields["prompt"] = "lake"
				tc.fields["seconds"] = 6
				_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
					"model": model, "body": map[string]any{"kind": "json", "value": tc.fields},
				})
				assert.Error(t, err)
			})
		}
	})

	t.Run("unconfirmed and unavailable results remain pending", func(t *testing.T) {
		query := map[string]any{"taskId": "job-1"}
		for _, tc := range []struct {
			body map[string]any
			want string
		}{
			{map[string]any{"status": "queued"}, "QUEUED"},
			{map[string]any{"status": "unknown"}, "IN_PROGRESS"},
			{map[string]any{"status": "accepted_unconfirmed"}, "IN_PROGRESS"},
			{map[string]any{"status": "completed", "video_available": false}, "IN_PROGRESS"},
			{map[string]any{"status": "cancelled"}, "FAILURE"},
		} {
			parsed, err := plugin.CallParseTaskResult(t.Context(), query, tc.body, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.want, parsed.Status)
		}
		_, err := plugin.CallParseTaskResult(t.Context(), query, map[string]any{"status": "completed", "id": "another-job"}, nil)
		assert.Error(t, err)
	})

	t.Run("show pending review without returning the raw provider receipt", func(t *testing.T) {
		rendered, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "render"}, map[string]any{}, map[string]any{
			"status": "IN_PROGRESS",
			"data":   map[string]any{"status": "unknown", "id": "private-job", "charged_amount": 99, "url": image},
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"metadata": map[string]any{"reconciliation_required": true}, "video_available": false}, rendered)
	})
}
