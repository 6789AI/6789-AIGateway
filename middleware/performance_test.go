package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGatewayOverloadBackoffAndRecovery(t *testing.T) {
	before, writer := common.GetPerformanceMonitorConfig(), gin.DefaultWriter
	t.Cleanup(func() {
		common.SetPerformanceMonitorConfig(before)
		gin.DefaultWriter = writer
	})
	common.SetPerformanceMonitorConfig(common.PerformanceMonitorConfig{
		Enabled: true, CPUThreshold: 90, MemoryThreshold: 90, DiskThreshold: 95,
	})
	for _, tc := range []struct {
		name, code string
		sample     common.SystemStatus
	}{
		{"CPU", "system_cpu_overloaded", common.SystemStatus{CPUUsage: 98, CPUOverloaded: true}},
		{"memory", "system_memory_overloaded", common.SystemStatus{MemoryUsage: 96, MemoryOverloaded: true}},
		{"disk", "system_disk_overloaded", common.SystemStatus{DiskUsage: 99, DiskOverloaded: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			gin.DefaultWriter = &log
			sample := tc.sample
			sample.SampledAt = time.Now()
			router := gin.New()
			SetUpLogger(router)
			router.Use(RequestId(), systemPerformanceCheck(func() common.SystemStatus { return sample }))
			calls := 0
			router.Any("/*path", func(c *gin.Context) { calls++; c.Status(http.StatusOK) })

			const query = "/v1/images/generations/task_test"
			blocked := httptest.NewRecorder()
			router.ServeHTTP(blocked, httptest.NewRequest(http.MethodGet, query, nil))
			require.Equal(t, http.StatusServiceUnavailable, blocked.Code)
			assert.Equal(t, "5", blocked.Header().Get("Retry-After"))
			assert.Equal(t, "no-store", blocked.Header().Get("Cache-Control"))
			var body struct {
				Error struct{ Code, Message, Type string }
			}
			require.NoError(t, common.Unmarshal(blocked.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body.Error.Code)
			assert.NotEmpty(t, body.Error.Message)
			assert.NotContains(t, body.Error.Message, "%")
			id := blocked.Header().Get(common.RequestIdKey)
			require.NotEmpty(t, id)
			assert.Contains(t, log.String(), id)
			assert.Contains(t, log.String(), "reason="+tc.code)
			assert.Contains(t, log.String(), "threshold=")

			claude := httptest.NewRecorder()
			router.ServeHTTP(claude, httptest.NewRequest(http.MethodPost, "/v1/messages", nil))
			require.Equal(t, http.StatusServiceUnavailable, claude.Code)
			assert.Equal(t, "5", claude.Header().Get("Retry-After"))
			assert.NotContains(t, claude.Body.String(), `"code"`)
			assert.Contains(t, claude.Body.String(), `"type":"new_api_error"`)
			assert.NotContains(t, claude.Body.String(), "%")
			require.Zero(t, calls)

			log.Reset()
			sample = common.SystemStatus{SampledAt: time.Now()}
			retry := httptest.NewRecorder()
			router.ServeHTTP(retry, httptest.NewRequest(http.MethodGet, query, nil))
			assert.Equal(t, http.StatusOK, retry.Code)
			assert.Equal(t, 1, calls)
			assert.Empty(t, retry.Header().Get("Retry-After"))
			assert.NotContains(t, log.String(), "reason=")
		})
	}
}
