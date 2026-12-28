package plugins_test

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptHubsVideoPlugin(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_video/plugin.js")
	require.NoError(t, err)
	fixture, err := os.ReadFile("custom/prompthubs_video/golden.json")
	require.NoError(t, err)
	_, err = jsplugin.ReplayFixture(t.Context(), string(source), fixture)
	require.NoError(t, err)

	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_video"})
	require.NoError(t, err)
	const model = "muse-video-2-稳定"
	const image = "https://files.example/a.png?a=b%2Fc&v=2&v=3"
	const frame = "data:image/png;base64,YQ=="
	const video = "http://files.example/ref.mp4"
	const audio = "https://files.example/ref.wav"
	build := func(t *testing.T, body map[string]any) map[string]any {
		t.Helper()
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": model, "requestBody": body,
		})
		require.NoError(t, err)
		return out.(map[string]any)["body"].(map[string]any)
	}

	t.Run("maximum mixed inputs keep positions and signed URLs", func(t *testing.T) {
		var media []any
		for range 5 {
			media = append(media,
				map[string]any{"kind": "image", "role": "reference", "url": image},
				map[string]any{"kind": "audio", "role": "audio_reference", "url": audio},
				map[string]any{"kind": "image", "role": "reference", "url": frame},
				map[string]any{"kind": "video", "role": "reference", "url": video},
				map[string]any{"kind": "image", "role": "reference", "url": image},
				map[string]any{"kind": "image", "role": "reference", "url": "YQ=="})
		}
		body := build(t, map[string]any{"prompt": "lake", "media_inputs": media, "duration_seconds": 30, "duration": "30"})
		assert.Equal(t, media, body["media_inputs"])
		assert.Equal(t, "video_to_video", body["operation"])
		assert.EqualValues(t, 30, body["duration_seconds"])
		assert.NotContains(t, body, "aspect_ratio")
	})

	t.Run("frames and legacy lists retain distinct roles", func(t *testing.T) {
		body := build(t, map[string]any{
			"prompt": "lake", "referenceImages": []string{image}, "first_frame_url": frame, "last_frame_url": image,
			"reference_audios": []string{audio}, "generate_audio": false, "aspect_ratio": "2:3",
		})
		assert.Equal(t, "2:3", body["aspect_ratio"])
		assert.Equal(t, false, body["generate_audio"])
		assert.Equal(t, []any{
			map[string]any{"kind": "image", "role": "first_frame", "url": frame},
			map[string]any{"kind": "image", "role": "last_frame", "url": image},
			map[string]any{"kind": "image", "role": "reference", "url": image},
			map[string]any{"kind": "audio", "role": "audio_reference", "url": audio},
		}, body["media_inputs"])
	})

	t.Run("no invented operation for audio alone", func(t *testing.T) {
		body := build(t, map[string]any{"prompt": "lake", "audios": []string{audio}})
		assert.NotContains(t, body, "operation")
		assert.Equal(t, []any{map[string]any{"kind": "audio", "role": "audio_reference", "url": audio}}, body["media_inputs"])
	})

	images := make([]string, 20)
	for i := range images {
		images[i] = image
	}
	first := map[string]any{"kind": "image", "role": "first_frame", "url": image}
	for _, tc := range []struct {
		name   string
		fields map[string]any
	}{
		{"version", map[string]any{"version": "video.v2"}},
		{"text with image", map[string]any{"operation": "text_to_video", "images": []string{image}}},
		{"video without video", map[string]any{"operation": "video_to_video", "images": []string{image}}},
		{"unsupported keyframes", map[string]any{"keyframes": []string{image}}},
		{"two representations", map[string]any{"media_inputs": []any{first}, "reference_images": []string{image}}},
		{"two aliases", map[string]any{"referenceImages": []string{image}, "images": []string{image}}},
		{"duplicate frame", map[string]any{"media_inputs": []any{first, first}}},
		{"last alone", map[string]any{"last_frame_url": image}},
		{"bare base64 frame", map[string]any{"first_frame_url": "YQ=="}},
		{"frame counts towards image limit", map[string]any{"first_frame_url": frame, "images": images}},
		{"video count", map[string]any{"videos": []string{video, video, video, video, video, video}}},
		{"audio count", map[string]any{"audios": []string{audio, audio, audio, audio, audio, audio}}},
		{"wrong audio role", map[string]any{"media_inputs": []any{map[string]any{"kind": "audio", "role": "reference", "url": audio}}}},
		{"unsupported option", map[string]any{"options": map[string]any{"duration_seconds": 4}}},
		{"nested count", map[string]any{"metadata": map[string]any{"n": 2}}},
		{"explicit null duration", map[string]any{"duration_seconds": nil}},
		{"string duration_seconds", map[string]any{"duration_seconds": "10"}},
		{"conflicting audio", map[string]any{"generate_audio": false, "options": map[string]any{"generate_audio": true}}},
		{"string audio", map[string]any{"generate_audio": "false"}},
		{"unsupported resolution", map[string]any{"resolution": "1080p"}},
		{"unsupported aspect", map[string]any{"aspect_ratio": "9:21"}},
		{"private URL", map[string]any{"videos": []string{"http://127.0.0.1/video"}}},
		{"URL with credentials", map[string]any{"images": []string{"https://user:pass@files.example/a.jpg"}}},
		{"data URL audio", map[string]any{"audios": []string{"data:audio/wav;base64,YQ=="}}},
		{"invalid image encoding", map[string]any{"images": []string{"data:image/jpeg;base64,%%%="}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fields["prompt"] = "lake"
			_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": model, "body": map[string]any{"kind": "json", "value": tc.fields},
			})
			require.Error(t, err)
		})
	}
}

func TestPromptHubsS25References(t *testing.T) {
	source, err := os.ReadFile("custom/prompthubs_video/plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{Key: "prompthubs_video"})
	require.NoError(t, err)
	const image = "https://media.example/i.png?x=1&x=%2B"
	const video = "https://media.example/v.mp4"
	const audio = "http://media.example/s.wav"
	const name = "S-2.5-官转"
	var media []any
	var durations []int
	for range 10 {
		media = append(media, map[string]any{"kind": "video", "role": "reference", "url": video})
		for range 3 {
			media = append(media, map[string]any{"kind": "image", "role": "reference", "url": image})
		}
		media = append(media, map[string]any{"kind": "audio", "role": "audio_reference", "url": audio})
		durations = append(durations, 3)
	}
	t.Run("50 ordered references with exact time limit", func(t *testing.T) {
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": name, "promptHubsS25": true,
			"requestBody": map[string]any{"prompt": "lake", "media_inputs": media, "referenceVideoDurations": durations, "omni_reference_task_type": "reference"},
		})
		require.NoError(t, err)
		body := out.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, media, body["media_inputs"])
		assert.Len(t, body["referenceVideoDurations"], len(durations))
		assert.Equal(t, "video_to_video", body["operation"])
		assert.NotContains(t, body, "aspect_ratio")
	})
	t.Run("legacy paired frames", func(t *testing.T) {
		out, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl": "https://mock.example", "apiKey": "fixture", "model": name, "promptHubsS25": true,
			"requestBody": map[string]any{"prompt": "lake", "first_frame_url": image, "last_frame_url": image + "&end=true"},
		})
		require.NoError(t, err)
		body := out.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, []any{
			map[string]any{"kind": "image", "role": "first_frame", "url": image},
			map[string]any{"kind": "image", "role": "last_frame", "url": image + "&end=true"},
		}, body["media_inputs"])
	})
	var images, videos, audios []string
	for range 31 {
		images = append(images, image)
	}
	for range 11 {
		videos = append(videos, video)
		audios = append(audios, audio)
	}
	for _, tc := range []struct {
		name   string
		fields map[string]any
	}{
		{"31 images", map[string]any{"images": images}},
		{"11 videos", map[string]any{"videos": videos}},
		{"11 audios", map[string]any{"audios": audios}},
		{"combined overflow", map[string]any{"media_inputs": append(media, media[0])}},
		{"ambiguous inputs", map[string]any{"media_inputs": media, "videos": []string{}}},
		{"role mismatch", map[string]any{"media_inputs": []any{map[string]any{"kind": "video", "role": "first_frame", "url": video}}}},
		{"mixed frames", map[string]any{"first_frame": image, "referenceImages": []string{image}}},
		{"insecure frame", map[string]any{"first_frame": "http://media.example/start.jpg"}},
		{"inline reference", map[string]any{"images": []string{"data:image/png;base64,YQ=="}}},
		{"reference count mismatch", map[string]any{"videos": videos[:2], "referenceVideoDurations": []int{3}}},
		{"negative reference duration", map[string]any{"videos": videos[:2], "referenceVideoDurations": []int{32, -2}}},
		{"wrong aspect for this model", map[string]any{"aspect_ratio": "3:2"}},
		{"ambiguous mode", map[string]any{"omni_reference_task_type": "remix"}},
		{"empty reference", map[string]any{"omni_reference_task_type": "reference"}},
		{"invalid flag", map[string]any{"draft": "false"}},
		{"private notification", map[string]any{"callback_url": "https://127.0.0.1/hook"}},
		{"callback port", map[string]any{"callback_url": "https://notify.example:8443/hook"}},
		{"forged host capability", map[string]any{"promptHubsS25": true}},
		{"forged price", map[string]any{"has_video": false, "videos": videos[:1]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fields["prompt"] = "lake"
			_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": name, "body": map[string]any{"kind": "json", "value": tc.fields},
			})
			require.Error(t, err)
		})
	}
}
