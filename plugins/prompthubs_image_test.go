package plugins_test

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pluginkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptHubsImage(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_image/plugin.js")
	require.NoError(t, err)
	fixture, err := os.ReadFile("custom/prompthubs_image/golden.json")
	require.NoError(t, err)
	_, err = jsplugin.ReplayFixture(t.Context(), string(source), fixture)
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_image"})
	require.NoError(t, err)

	t.Run("text only V9 request boundaries", func(t *testing.T) {
		limit := strings.Repeat("🌄", 8000)
		build := func(body map[string]any) (pluginkit.RequestDescriptor, error) {
			return plugin.CallRequestDescriptor(t.Context(), "buildSubmitRequest", map[string]any{
				"baseUrl": "https://mock.example", "apiKey": "fixture", "model": "studio-v9", "upstreamModel": "Midjourney-V9-低并发",
				"promptHubsImage": true, "idempotencyKey": "gateway-01", "requestBody": body,
			})
		}
		for _, size := range []string{"14:1", "1:14", "999:998"} {
			request, err := build(map[string]any{"prompt": limit, "size": size, "stream": false})
			require.NoError(t, err)
			assert.Equal(t, map[string]any{
				"model": "Midjourney-V9-低并发", "size": size, "n": 1.0, "response_format": "url", "prompt": limit,
			}, request.Body)
		}
		for _, tc := range []struct {
			name, field string
			value       any
		}{
			{"empty prompt", "prompt", "  "},
			{"overlong prompt", "prompt", limit + "x"},
			{"inline flags", "prompt", "a lake --ar 1:1"},
			{"permutations", "prompt", "a {red,blue} sky"},
			{"landscape ratio", "size", "141:10"},
			{"portrait ratio", "size", "10:141"},
			{"dimension over 999", "size", "1000:999"},
			{"zero dimension", "size", "16:0"},
			{"pixel size", "size", "1024x1024"},
			{"null count", "n", nil},
			{"zero count", "n", 0},
			{"string count", "n", "1"},
			{"alternative count", "parameters", map[string]any{"n": 2}},
			{"unsupported fields", "image", "https://images.example/x.png"},
			{"inline images", "response_format", "b64_json"},
			{"unsupported streaming", "stream", true},
			{"explicit sync", "async", false},
			{"client defined key", "idempotencyKey", "forged"},
			{"client defined capability", "promptHubsImage", true},
		} {
			input := map[string]any{"prompt": "lake"}
			input[tc.field] = tc.value
			_, err := build(input)
			assert.Error(t, err, tc.name)
		}
	})

	t.Run("direct and polled results use the same private state", func(t *testing.T) {
		const image1 = "https://cdn.example/i%2B1.png?sig=a%2Fb&token=c&token=d"
		const image2 = "https://cdn.example/2.png"
		input := map[string]any{
			"id": "job-2", "status": "completed", "account": "supplier account", "amount": 9876,
			"result": map[string]any{"data": map[string]any{"image_urls": []any{image1, image2}, "grid_image_url": "https://127.0.0.1/secret"}},
		}
		direct, err := plugin.CallParseSubmitResponse(t.Context(), map[string]any{}, pluginkit.SubmitResponse{StatusCode: 200, Body: input})
		require.NoError(t, err)
		require.NotNil(t, direct.Immediate)
		assert.Equal(t, "SUCCESS", direct.Immediate.Status)
		assert.Equal(t, map[string]any{"status": "completed"}, direct.TaskData)
		assert.Empty(t, direct.Immediate.URL)
		assert.Empty(t, direct.Immediate.RemoteURL)
		poll, err := plugin.CallParseTaskResult(t.Context(), map[string]any{"taskId": "job-2"}, input, nil)
		require.NoError(t, err)
		assert.Equal(t, "SUCCESS", poll.Status)
		assert.Empty(t, poll.URL)
		assert.Empty(t, poll.RemoteURL)
		var expected = map[string]any{"images": []any{image1, image2}}
		for _, value := range [][]byte{direct.State, poll.State} {
			var stored map[string]any
			require.NoError(t, common.Unmarshal(value, &stored))
			assert.Equal(t, expected, stored)
		}
	})

	t.Run("invalid or partial sets cannot produce a paid success", func(t *testing.T) {
		const good = "https://cdn.example/one.png"
		for _, urls := range [][]any{
			{}, {good, good, good, good, good}, {good, nil}, {good, ""},
			{good, "https://127.0.0.1/hidden"}, {"http://cdn.example/plain.png"},
			{"https://user:pass@cdn.example/image.png"}, {"https://cdn.example:8000/image.png"},
			{"https://cdn.example/i.png#fragment"}, {"https://cdn.example/%xx"},
			{"https://cdn.example/" + strings.Repeat("x", 16384)},
		} {
			body := map[string]any{"task_id": "job-3", "status": "completed", "result": map[string]any{"data": map[string]any{"image_urls": urls}}}
			result, err := plugin.CallParseTaskResult(t.Context(), map[string]any{"taskId": "job-3"}, body, nil)
			require.NoError(t, err)
			assert.Equal(t, "FAILURE", result.Status)
			assert.Empty(t, result.State)
			assert.Empty(t, result.URL)
			assert.NotContains(t, result.Reason, "https")
		}
	})
}
