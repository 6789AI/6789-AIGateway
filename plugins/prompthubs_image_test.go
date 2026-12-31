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

func TestPromptHubsMJ82Parameters(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_image/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_image"})
	require.NoError(t, err)
	type fields = map[string]any
	build := func(body, parent fields) (pluginkit.RequestDescriptor, error) {
		return plugin.CallRequestDescriptor(t.Context(), "buildSubmitRequest", fields{
			"baseUrl": "https://mock.example/v1", "apiKey": "fixture", "model": "studio", "upstreamModel": "mj-v8.2",
			"promptHubsImage": true, "idempotencyKey": "gateway-key", "requestBody": body, "imageParent": parent,
		})
	}
	const ref = "https://images.example/1.png"
	const inline = "data:image/jpeg;base64,/9j/2Q=="
	limit := strings.Repeat("🌄", 1023)
	req, err := build(fields{
		"prompt": limit, "aspect_ratio": "21:9", "images": []any{ref, inline, ref, ref, ref}, "quality": "0.25",
		"sref": inline, "sw": 1000, "dref": ref, "dw": 0, "iw": 0.5, "no": "watermark",
		"tile": false, "raw": false, "hd": true, "stylize": 0, "seed": 0, "weird": 3000, "chaos": 100, "stop": 10,
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, fields{
		"model": "mj-v8.2", "prompt": limit, "size": "21:9", "images": []any{ref, inline, ref, ref, ref}, "quality": "0.25",
		"sref": inline, "sw": 1000.0, "dref": ref, "dw": 0.0, "iw": 0.5, "negative_prompt": "watermark",
		"n": 1.0, "tile": false, "raw": false, "hd": true, "stylize": 0.0, "seed": 0.0, "weird": 3000.0, "chaos": 100.0, "stop": 10.0,
	}, req.Body)
	edits, err := build(fields{"action": "edits", "prompt": "snow", "images": []any{ref, inline, ref, inline}, "size": "auto"}, nil)
	require.NoError(t, err)
	assert.Equal(t, fields{"action": "edits", "model": "mj-v8.2", "prompt": "snow", "images": []any{ref, inline, ref, inline}, "size": "auto", "n": 1.0}, edits.Body)

	grid := fields{"taskId": "task_local", "upstreamTaskId": "private-id", "imageCount": 3}
	single := fields{"taskId": "task_local", "upstreamTaskId": "private-id", "imageCount": 1, "action": "upscale"}
	for _, action := range []string{"upscale", "variation", "high_variation", "low_variation", "remix_strong", "remix_subtle", "reroll", "pan", "zoom"} {
		input := fields{"action": action, "task_id": "task_local"}
		parent := grid
		if action != "reroll" {
			input["index"] = 3.0
		}
		switch action {
		case "remix_strong", "remix_subtle":
			input["prompt"] = "winter"
		case "pan":
			parent, input["direction"] = single, "left"
		case "zoom":
			parent, input["zoom_ratio"] = single, 1.5
		}
		req, err := build(input, parent)
		require.NoError(t, err, action)
		input["model"], input["task_id"], input["n"] = "mj-v8.2", "private-id", 1.0
		assert.Equal(t, input, req.Body, action)
	}
	for _, tc := range []struct {
		name   string
		input  fields
		parent fields
	}{
		{"overlong", fields{"prompt": limit + "x"}, nil},
		{"alternate count", fields{"n": 4}, nil},
		{"unsupported nested settings", fields{"parameters": fields{"n": 4}}, nil},
		{"conflicting size", fields{"size": "1:1", "aspect_ratio": "16:9"}, nil},
		{"invalid size", fields{"size": "2048x2048"}, nil},
		{"invalid HD", fields{"hd": 1}, nil},
		{"unsupported quality", fields{"quality": "4"}, nil},
		{"invalid weight", fields{"iw": 3.1}, nil},
		{"invalid depth", fields{"dref": ref, "dw": 101}, nil},
		{"unsupported character reference", fields{"cref": ref}, nil},
		{"unsupported object reference", fields{"oref": ref}, nil},
		{"mismatched media", fields{"media_inputs": []any{fields{"kind": "video", "role": "reference", "url": ref}}}, nil},
		{"ambiguous sources", fields{"images": []any{ref}, "image": inline}, nil},
		{"private URL", fields{"image": "https://localhost/private.png"}, nil},
		{"invalid data", fields{"image": "data:image/png;base64,----"}, nil},
		{"too many images", fields{"images": []any{ref, ref, ref, ref, ref, ref}}, nil},
		{"not enough to blend", fields{"action": "blend", "image": ref}, nil},
		{"too many edits", fields{"action": "edits", "images": []any{ref, ref, ref, ref, ref}}, nil},
		{"invalid action", fields{"action": "inpaint"}, nil},
		{"fake parent", fields{"action": "variation", "task_id": "private-id", "index": 1}, grid},
		{"unbound parent", fields{"action": "variation", "task_id": "task_local", "index": 1}, nil},
		{"missing fourth image", fields{"action": "upscale", "task_id": "task_local", "index": 4}, grid},
		{"unbound button", fields{"action": "upscale", "task_id": "task_local", "custom_id": "another-job"}, grid},
		{"pan of grid", fields{"action": "pan", "task_id": "task_local", "index": 1, "direction": "right"}, grid},
		{"depth with follow-up", fields{"action": "reroll", "task_id": "task_local", "dref": ref}, grid},
		{"invalid zoom", fields{"action": "zoom", "task_id": "task_local", "index": 1, "zoom_ratio": 0}, single},
	} {
		if tc.input["prompt"] == nil {
			tc.input["prompt"] = "mountain"
		}
		_, err := build(tc.input, tc.parent)
		assert.Error(t, err, tc.name)
	}
}

func TestPromptHubsMJ82Receipts(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_image/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_image"})
	require.NoError(t, err)
	receipt, err := plugin.CallParseSubmitResponse(t.Context(), map[string]any{}, pluginkit.SubmitResponse{
		StatusCode: 202, Headers: map[string][]string{"X-Newapi-Task-Id": {"private-parent"}}, Body: "",
	})
	require.NoError(t, err)
	assert.Equal(t, "private-parent", receipt.TaskID)
	assert.Nil(t, receipt.Immediate)

	ctx := map[string]any{"taskId": "private-parent"}
	// A gateway may echo the ID on a lookup error. Only a task receipt
	// can settle a charge or issue a refund.
	_, err = plugin.CallParseTaskResult(t.Context(), ctx, map[string]any{"error": "lookup unavailable"},
		map[string]any{"headers": map[string]any{"X-Newapi-Task-Id": []any{"private-parent"}}})
	require.Error(t, err)
	_, err = plugin.CallParseTaskResult(t.Context(), ctx, map[string]any{
		"id": "different-job", "data": map[string]any{"task_id": "private-parent", "status": "failed"},
	}, nil)
	require.Error(t, err)
	_, err = plugin.CallParseTaskResult(t.Context(), ctx, map[string]any{
		"data": map[string]any{"task_id": "private-parent", "status": "failed"},
	}, map[string]any{"headers": map[string]any{"X-Newapi-Task-Id": []any{"different-job"}}})
	require.Error(t, err)
	poll, err := plugin.CallParseTaskResult(t.Context(), ctx, map[string]any{
		"data": map[string]any{"task_id": "private-parent", "status": "processing", "progress": "42%", "error_code": "0"},
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, "IN_PROGRESS", poll.Status)
	assert.Equal(t, "42%", poll.Progress)
}
