package helper

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamQuotaErrorVisibility(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{
			"chat error",
			`{"error":{"code":"insufficient_user_quota","message":"need $0.06","metadata":{"cost":0.06}}}`,
			`{"error":{"type":"upstream_error","code":"upstream_error","message":"当前模型故障，请联系6789管理员"}}`,
		},
		{
			"flat error",
			`{"type":"error","message":"预扣费额度失败, 需要预扣费额度: ＄0.060000"}`,
			`{"type":"error","code":"upstream_error","message":"当前模型故障，请联系6789管理员"}`,
		},
		{
			"failed response",
			`{"type":"response.failed","response":{"error":{"message":"余额不足 $0.03"}}}`,
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"当前模型故障，请联系6789管理员"}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			require.NoError(t, StringData(ctx, tc.input))
			assert.JSONEq(t, tc.want, strings.TrimPrefix(rec.Body.String(), "data: "))
		})
	}

	for _, data := range []string{
		`{"choices":[{"delta":{"content":"预扣费额度失败"}}],"error":null}`,
		`{"type":"error","error":{"code":"access_denied","message":"permission denied"}}`,
	} {
		assert.Equal(t, data, ClientStreamData(data))
	}
}
