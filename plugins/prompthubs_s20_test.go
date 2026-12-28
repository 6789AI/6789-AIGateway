package plugins_test

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptHubsS20References(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_video/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_video"})
	require.NoError(t, err)

	const (
		standard = "S-2.0-官转"
		fast     = "S-2.0-Fast"
		mini     = "S-2.0-Mini"
		image    = "https://media.example/i.png?x=1&x=%2B"
		video    = "https://media.example/v.mp4?signature=a%2Fb"
		audio    = "https://media.example/a.wav"
	)
	var media []any
	for _, suffix := range []string{"&clip=3", "&clip=1", "&clip=2"} {
		media = append(media,
			map[string]any{"kind": "image", "role": "reference", "url": image},
			map[string]any{"kind": "video", "role": "reference", "url": video + suffix},
			map[string]any{"kind": "image", "role": "reference", "url": image},
			map[string]any{"kind": "audio", "role": "audio_reference", "url": audio},
			map[string]any{"kind": "image", "role": "reference", "url": image})
	}
	t.Run("full mixed list preserves positions and fractional durations totalling exactly fifteen seconds", func(t *testing.T) {
		// The ordinary binary floating-point sum of these values is just above 15.
		durations := []any{2.2, 5.9, 6.9}
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": standard, "promptHubsS20": true,
			"requestBody": map[string]any{"prompt": "lake", "media_inputs": media, "referenceVideoDurations": durations, "seconds": "15", "resolution": "4k"},
		})
		require.NoError(t, err)
		body := out.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, media, body["media_inputs"])
		assert.Equal(t, durations, body["referenceVideoDurations"])
		assert.Equal(t, "video_to_video", body["operation"])
		assert.EqualValues(t, 15, body["duration_seconds"])
		assert.NotContains(t, body, "aspect_ratio")
	})
	t.Run("paired legacy frames keep roles at the minimum duration", func(t *testing.T) {
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": mini, "promptHubsS20": true,
			"requestBody": map[string]any{"prompt": "lake", "first_frame": image, "last_frame_url": image + "&end=1", "duration": "4", "aspect_ratio": "21:9"},
		})
		require.NoError(t, err)
		body := out.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, []any{
			map[string]any{"kind": "image", "role": "first_frame", "url": image},
			map[string]any{"kind": "image", "role": "last_frame", "url": image + "&end=1"},
		}, body["media_inputs"])
		assert.Equal(t, "image_to_video", body["operation"])
		assert.EqualValues(t, 4, body["duration_seconds"])
		assert.Equal(t, "21:9", body["aspect_ratio"])
	})
	t.Run("unprotected host cannot submit to the new family", func(t *testing.T) {
		_, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": fast, "promptHubsS25": true,
			"requestBody": map[string]any{"prompt": "lake"},
		})
		require.Error(t, err)
	})
	for _, tc := range []struct {
		name, model string
		fields      map[string]any
	}{
		{"ten images", standard, map[string]any{"images": []string{image, image, image, image, image, image, image, image, image, image}}},
		{"four videos", mini, map[string]any{"videos": []string{video, video, video, video}, "referenceVideoDurations": []int{1, 1, 1, 1}}},
		{"four audio tracks", fast, map[string]any{"referenceAudios": []string{audio, audio, audio, audio}}},
		{"sixteen media", mini, map[string]any{"media_inputs": append(media, media[0]), "referenceVideoDurations": []int{1, 2, 3}}},
		{"ambiguous media lists", standard, map[string]any{"media_inputs": media[:2], "videos": []string{video}, "referenceVideoDurations": []int{3}}},
		{"mismatched video role", fast, map[string]any{"media_inputs": []any{map[string]any{"kind": "video", "role": "first_frame", "url": video}}, "referenceVideoDurations": []int{5}}},
		{"incompatible frame and audio", standard, map[string]any{"first_frame_url": image, "last_frame_url": image, "audios": []string{audio}}},
		{"last without first", fast, map[string]any{"last_frame_url": image}},
		{"invalid frame scheme", mini, map[string]any{"first_frame_url": image, "last_frame_url": "ftp://media.example/end.jpg"}},
		{"nonpublic reference", standard, map[string]any{"images": []string{"https://127.0.0.1/img"}}},
		{"embedded image", mini, map[string]any{"images": []string{"data:image/png;base64,YQ=="}}},
		{"no corresponding video", standard, map[string]any{"referenceVideoDurations": []int{4}}},
		{"empty duration list", fast, map[string]any{"videos": []string{video}, "referenceVideoDurations": []int{}}},
		{"extra duration", mini, map[string]any{"referenceVideos": []string{video}, "referenceVideoDurations": []int{3, 3}}},
		{"null duration", standard, map[string]any{"videos": []string{video}, "referenceVideoDurations": []any{nil}}},
		{"string duration", mini, map[string]any{"videos": []string{video}, "referenceVideoDurations": []string{"5"}}},
		{"negative duration", fast, map[string]any{"videos": []string{video, video}, "referenceVideoDurations": []int{7, -1}}},
		{"conflicting duration options", mini, map[string]any{"videos": []string{video}, "referenceVideoDurations": []int{3}, "options": map[string]any{"referenceVideoDurations": []int{4}}}},
		{"under minimum output", mini, map[string]any{"seconds": "3"}},
		{"conflicting output durations", standard, map[string]any{"duration_seconds": 6, "duration": "5"}},
		{"fractional output", fast, map[string]any{"duration_seconds": 5.5}},
		{"unsupported ratio", standard, map[string]any{"aspect_ratio": "3:2"}},
		{"mismatched operation", mini, map[string]any{"operation": "text_to_video", "videos": []string{video}, "referenceVideoDurations": []int{5}}},
		{"unsupported explicit auto", standard, map[string]any{"omni_reference_task_type": "auto"}},
		{"unsupported draft in options", mini, map[string]any{"options": map[string]any{"draft": false}}},
		{"forged host capability", fast, map[string]any{"promptHubsS20": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fields["prompt"] = "lake"
			_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": tc.model, "body": map[string]any{"kind": "json", "value": tc.fields},
			})
			require.Error(t, err)
		})
	}
}
