package openai

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasOpenAIStreamOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data string
		want bool
	}{
		{
			name: "role and empty content keepalive chunk",
			data: `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000005,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
			want: false,
		},
		{
			name: "role only chunk",
			data: `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
			want: false,
		},
		{
			name: "null content and empty tool calls",
			data: `{"choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":null,"tool_calls":[]},"finish_reason":null}]}`,
			want: false,
		},
		{
			name: "usage only chunk with empty choices",
			data: `{"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
			want: false,
		},
		{
			name: "zero output content filter terminal chunk",
			data: `{"choices":[{"index":0,"delta":{"content":""},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
			want: false,
		},
		{
			name: "legacy completions empty text",
			data: `{"choices":[{"index":0,"text":"","finish_reason":null}]}`,
			want: false,
		},
		{
			name: "inline error object",
			data: `{"error":{"message":"upstream failed","type":"server_error"}}`,
			want: false,
		},
		{
			name: "non-json payload",
			data: `not-json`,
			want: false,
		},
		{
			name: "text content token",
			data: `{"choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
			want: true,
		},
		{
			name: "whitespace content token",
			data: `{"choices":[{"index":0,"delta":{"content":" "}}]}`,
			want: true,
		},
		{
			name: "reasoning_content token",
			data: `{"choices":[{"index":0,"delta":{"reasoning_content":"The"}}]}`,
			want: true,
		},
		{
			name: "reasoning alias token",
			data: `{"choices":[{"index":0,"delta":{"reasoning":"Step 1"}}]}`,
			want: true,
		},
		{
			name: "reasoning_details array",
			data: `{"choices":[{"index":0,"delta":{"reasoning_details":[{"type":"reasoning.text","text":"step"}]}}]}`,
			want: true,
		},
		{
			name: "refusal token",
			data: `{"choices":[{"index":0,"delta":{"refusal":"I cannot help with that."}}]}`,
			want: true,
		},
		{
			name: "tool_calls chunk",
			data: `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
			want: true,
		},
		{
			name: "legacy function_call chunk",
			data: `{"choices":[{"index":0,"delta":{"function_call":{"name":"get_weather","arguments":""}}}]}`,
			want: true,
		},
		{
			name: "audio chunk",
			data: `{"choices":[{"index":0,"delta":{"audio":{"id":"audio_1","data":"//uQ"}}}]}`,
			want: true,
		},
		{
			name: "annotations chunk",
			data: `{"choices":[{"index":0,"delta":{"annotations":[{"type":"url_citation"}]}}]}`,
			want: true,
		},
		{
			name: "multimodal content array",
			data: `{"choices":[{"index":0,"delta":{"content":[{"type":"text","text":"Hi"}]}}]}`,
			want: true,
		},
		{
			name: "legacy completions non-empty text",
			data: `{"choices":[{"index":0,"text":"Hello"}]}`,
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, hasOpenAIStreamOutput(tt.data))
		})
	}
}

func TestOaiStreamHandler_FirstResponseTimeSkipsEmptyChunks(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000005,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n")
		time.Sleep(80 * time.Millisecond)
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"Think\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":10,\"total_tokens\":110}}\n\n")
		_, _ = fmt.Fprint(pw, "data: [DONE]\n\n")
	}()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o", Stream: &stream}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
	info.DisablePing = true

	usage, apiErr := OaiStreamHandler(c, info, &http.Response{Body: pr})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 100, usage.PromptTokens)
	assert.Equal(t, 10, usage.CompletionTokens)
	assert.True(t, info.HasSendResponse())
	assert.GreaterOrEqual(t, info.FirstResponseTime.Sub(info.StartTime), 70*time.Millisecond)
	assert.Contains(t, recorder.Body.String(), `"reasoning_content":"Think"`)
	assert.Contains(t, recorder.Body.String(), `"content":"Hello"`)
}

func TestOaiStreamHandler_ZeroOutputDoesNotSetFirstResponseTime(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1700000005,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":""},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o-mini", Stream: &stream}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o-mini"}
	info.DisablePing = true

	usage, apiErr := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.False(t, info.HasSendResponse())
}

func TestStreamUpstreamQuotaBeforeOutput(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	const failure = `{"error":{"message":"insufficient balance: private-balance","code":"insufficient_quota"}}`
	for _, tc := range []struct {
		name, path string
		format     types.RelayFormat
		handler    func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		events     []string
		partial    bool
	}{
		{"chat", "/v1/chat/completions", types.RelayFormatOpenAI, OaiStreamHandler, []string{failure}, false},
		{"chat role only", "/v1/chat/completions", types.RelayFormatOpenAI, OaiStreamHandler, []string{`{"choices":[{"delta":{"role":"assistant","content":""}}]}`, failure}, false},
		{"image", "/v1/images/generations", types.RelayFormatOpenAI, OpenaiImageStreamHandler, []string{`{"type":"error","message":"余额不足 private-balance"}`}, false},
		{"responses", "/v1/responses", types.RelayFormatOpenAIResponses, OaiResponsesStreamHandler, []string{`{"type":"response.created","response":{"status":"in_progress"}}`, `{"type":"response.failed","response":{"error":{"message":"余额不足 private-balance"}}}`}, false},
		{"chat with output", "/v1/chat/completions", types.RelayFormatOpenAI, OaiStreamHandler, []string{`{"choices":[{"delta":{"content":"sample output"}}]}`, failure}, true},
		{"image with output", "/v1/images/generations", types.RelayFormatOpenAI, OpenaiImageStreamHandler, []string{`{"type":"image_generation.completed","b64_json":"sample output"}`, failure}, true},
		{"responses with output", "/v1/responses", types.RelayFormatOpenAIResponses, OaiResponsesStreamHandler, []string{`{"type":"response.output_text.delta","delta":"sample output"}`, failure}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "data: " + strings.Join(tc.events, "\n\ndata: ") + "\n\ndata: [DONE]\n\n"
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o", IsStream: true, DisablePing: true, StartTime: time.Now(), RelayFormat: tc.format, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
			info.SetEstimatePromptTokens(7)
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"text/event-stream"}}}
			usage, apiErr := tc.handler(c, info, resp)
			assert.NotContains(t, rec.Body.String(), "private-balance")
			if tc.partial {
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
				assert.Contains(t, rec.Body.String(), "sample output")
				assert.Contains(t, rec.Body.String(), common.UpstreamQuotaErrorMessage)
				return
			}
			require.NotNil(t, apiErr)
			assert.True(t, service.IsUpstreamQuotaError(apiErr))
			assert.NotContains(t, apiErr.Error(), "private-balance")
			assert.Nil(t, usage)
			assert.NotContains(t, rec.Body.String(), "[DONE]")
			if tc.format == types.RelayFormatOpenAIResponses {
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
				assert.Contains(t, rec.Body.String(), common.UpstreamQuotaErrorMessage)
			}
			if rec.Body.Len() > 0 {
				assert.True(t, types.IsSkipRetryError(apiErr))
			}
		})
	}
}

func TestOpenAIUntypedQuotaErrorInHTTP200(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		handler    func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"chat", "/v1/chat/completions", OpenaiHandler},
		{"responses", "/v1/responses", OaiResponsesHandler},
		{"image", "/v1/images/generations", OpenaiImageHandler},
		{"image stream fallback", "/v1/images/generations", OpenaiImageStreamHandler},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "lab"}, IsStream: tc.name == "image stream fallback"}
			body := `{"error":{"code":"insufficient_quota","message":"private-balance"}}`
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}}
			usage, apiErr := tc.handler(c, info, resp)
			require.NotNil(t, apiErr)
			assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
			assert.True(t, service.IsUpstreamQuotaError(apiErr))
			assert.Nil(t, usage)
			assert.Empty(t, rec.Body.String())
		})
	}
}
