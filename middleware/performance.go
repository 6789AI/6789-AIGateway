package middleware

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const overloadLogKey = "system_overload"

// SystemPerformanceCheck rejects new work while the gateway is overloaded.
func SystemPerformanceCheck() gin.HandlerFunc {
	return systemPerformanceCheck(common.GetSystemStatus)
}

func systemPerformanceCheck(sample func() common.SystemStatus) gin.HandlerFunc {
	return func(c *gin.Context) {
		overload := common.CheckSystemOverload(sample(), common.GetPerformanceMonitorConfig(), time.Now())
		if overload == nil {
			c.Next()
			return
		}

		// This guard runs before authentication. Keep host metrics in the access log.
		c.Set(overloadLogKey, overload)
		c.Header("Retry-After", strconv.Itoa(int(common.SystemMonitorInterval/time.Second)))
		c.Header("Cache-Control", "no-store")
		err := types.NewErrorWithStatusCode(errors.New("Gateway temporarily overloaded. Please retry later."), types.ErrorCode(overload.Code), http.StatusServiceUnavailable)
		if strings.HasPrefix(c.Request.URL.Path, "/v1/messages") {
			c.AbortWithStatusJSON(err.StatusCode, gin.H{"error": err.ToClaudeError()})
			return
		}
		c.AbortWithStatusJSON(err.StatusCode, gin.H{"error": err.ToOpenAIError()})
	}
}
