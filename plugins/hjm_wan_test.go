package plugins_test

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHJMWanUploadedPlugin(t *testing.T) {
	source, err := os.ReadFile("custom/hjm_wan/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "hjm_wan"})
	require.NoError(t, err)

	t.Run("prompt length counts Unicode characters", func(t *testing.T) {
		prompt := strings.Repeat("🌊", 7000)
		input := map[string]any{"prompt": prompt, "first_frame": "https://media.example/first.jpg"}
		ctx := map[string]any{"model": "wan4.0", "apiKey": "key", "baseUrl": "https://api.example/v1", "requestBody": input}
		value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		require.NoError(t, err)
		descriptor, ok := value.(map[string]any)
		require.True(t, ok)
		body, ok := descriptor["body"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, prompt, body["prompt"])
		assert.Equal(t, input["first_frame"], body["first_frame_image"])
		assert.NotContains(t, body, "last_frame_image")
		assert.NotContains(t, body, "first_frame")
		input["prompt"] = prompt + "水"
		_, err = plugin.Engine.Call(t.Context(), "buildSubmitRequest", ctx)
		require.Error(t, err)
	})

	t.Run("do not drop unsupported fields or forward private references", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"images": []string{"https://127.0.0.1/image"}},
			{"images": []string{"https://u:p@media.example/image"}},
			{"audios": []string{"data:audio/mpeg;base64,YWJj"}},
			{"videos": []string{"https://media.example/clip"}},
			{"references": []any{map[string]any{"type": "image", "role": "start", "source": "https://media.example/image"}}},
			{"images": []string{"https://media.example/a"}, "reference_images": []string{"https://media.example/b"}},
			{"duration": 20},
		} {
			fields["prompt"] = "lake"
			_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": "wan4.0", "body": map[string]any{"kind": "json", "value": fields},
			})
			assert.Error(t, err, "%v", fields)
		}
	})

	t.Run("wait for the matching downloadable result", func(t *testing.T) {
		query := map[string]any{"taskId": "job-1"}
		for _, tc := range []struct {
			body   map[string]any
			status string
		}{
			{map[string]any{"status": "pending_confirmation"}, "IN_PROGRESS"},
			{map[string]any{"status": "completed", "id": "job-1", "video_available": false}, "IN_PROGRESS"},
			{map[string]any{"status": "completed", "id": "job-1", "video_available": true}, "SUCCESS"},
			{map[string]any{"status": "cancelled"}, "FAILURE"},
			{map[string]any{"status": "completed", "task_id": "job-2"}, ""},
			{map[string]any{"status": "unknown"}, ""},
		} {
			result, err := plugin.CallParseTaskResult(t.Context(), query, tc.body, nil)
			if tc.status == "" {
				assert.Error(t, err, "%v", tc.body)
				continue
			}
			require.NoError(t, err)
			assert.Equal(t, tc.status, result.Status)
		}
	})
}
