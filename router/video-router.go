package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-gonic/gin"
)

func SetVideoRouter(router *gin.Engine) {
	videoSharedRouter := router.Group("/v1")
	videoSharedRouter.Use(middleware.RouteTag("relay"))
	videoSharedRouter.Use(middleware.VideoSubmissionAuth)
	videoSharedRouter.Use(middleware.SystemPerformanceCheck())
	videoSharedRouter.POST(
		"/video/generations",
		middleware.PinTaskPluginEndpoint(),
		controller.ReplayVideoSubmission,
		middleware.TaskPluginEndpointOnly(middleware.ModelRequestRateLimit()),
		middleware.PrepareTaskPluginEndpoint(),
		middleware.Distribute(),
		func(c *gin.Context) {
			controller.RelayTaskPluginEndpoint(c, controller.RelayTask)
		},
	)

	router.GET("/v1/video/submissions/lookup", middleware.RouteTag("relay"), middleware.TaskQueryTokenAuth(), controller.LookupVideoSubmission)

	videoQueries := router.Group("/v1", middleware.RouteTag("relay"), middleware.VideoTaskQueryAuth, middleware.Distribute())

	videoQueries.GET("/video/generations/:task_id", controller.RelayTaskFetch)

	videoV1Router := router.Group("/v1")
	videoV1Router.Use(middleware.RouteTag("relay"))
	videoV1Router.Use(middleware.TokenAuth(), middleware.Distribute())
	{

		videoV1Router.POST("/videos/:video_id/remix", controller.RelayTask)
	}
}
