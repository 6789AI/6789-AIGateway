package controller

import (
	"github.com/QuantumNous/new-api/service"
	"net/http"
	"net/http/httptest"
	"testing"

	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestShouldRetryAsyncImageCapabilityMismatch(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	taskErr := &taskdto.TaskError{
		Code:       "async_image_not_supported",
		StatusCode: http.StatusBadRequest,
		LocalError: true,
	}

	assert.True(t, decideTaskRetry(c, taskErr, 1).Action == "retry")
	assert.False(t, decideTaskRetry(c, taskErr, 0).Action == "retry")

	service.GetChannelConstraints(c).AddPin(taskdto.ChannelPin{ChannelId: 1, Source: taskdto.PinSourceToken, Rank: taskdto.PinRankToken, RetryMode: taskdto.PinRetrySingleAttempt})
	assert.False(t, decideTaskRetry(c, taskErr, 1).Action == "retry")
}
