package plugins_test

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Multipart decoders should identify the invalid field to the host without
// including the submitted value or the underlying parser diagnostics.
func TestMultipartPluginErrorsDoNotEchoMalformedJSON(t *testing.T) {
	const invalidJSON = "private-form-value{"
	const metadataMessage = "metadata must be a JSON object string"
	cases := []struct {
		key, model, path, field, message string
	}{
		{"alibaba", "wan2.6-t2v", "/v1/videos", "metadata", metadataMessage},
		{"doubao", "doubao-seedance-2-0-260128", "/v1/videos", "metadata", metadataMessage},
		{"hailuo", "MiniMax-Hailuo-2.3", "/v1/videos", "metadata", metadataMessage},
		{"jimeng", "jimeng_vgfm_t2v_l20", "/v1/videos", "metadata", metadataMessage},
		{"kling", "kling-v3", "/v1/videos", "metadata", metadataMessage},
		{"sora", "sora-2-pro", "/v1/videos", "metadata", metadataMessage},
		{"vidu", "viduq2-turbo", "/v1/videos", "metadata", metadataMessage},
		{"alibaba", "qwen-image-edit-plus", "/v1/images/edits", "parameters", "parameters must be a JSON object string"},
		{"doubao", "doubao-seedream-4-0-250828", "/v1/images/edits", "optimize_prompt_options", "optimize_prompt_options must be a JSON string"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"/"+tc.field, func(t *testing.T) {
			source, err := builtinplugins.Source(tc.key)
			require.NoError(t, err)
			registry := jsplugin.NewRegistry()
			_, err = registry.RegisterFactory(source, jsplugin.Options{Key: tc.key})
			require.NoError(t, err)
			binding, found := registry.Generation().LookupEndpoint(http.MethodPost, tc.path, tc.model)
			require.True(t, found)

			_, err = binding.Plugin.CallProtocolDecode(t.Context(), 0, binding.Protocol, jsplugin.ProtocolRequestContext{
				RouteRequestContext: jsplugin.RouteRequestContext{
					Method: http.MethodPost,
					Path:   tc.path,
					Body: map[string]any{
						"kind": "multipart",
						"fields": map[string][]string{
							"model":  {tc.model},
							"prompt": {"a sunset"},
							tc.field: {invalidJSON},
						},
					},
				},
				Protocol:  binding.Protocol,
				Operation: binding.Operation.Name,
				Model:     tc.model,
			})
			var hookErr *jsplugin.HookError
			require.ErrorAs(t, err, &hookErr)
			assert.Equal(t, tc.message, hookErr.Message)
			assert.NotContains(t, err.Error(), "private-form-value")
		})
	}
}
