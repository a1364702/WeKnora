package router

import (
	"github.com/Tencent/WeKnora/internal/desktopdevice"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/gin-gonic/gin"
)

// registerDeviceClientRoutes 在网页认证之前注册独立的设备入口。
func registerDeviceClientRoutes(engine *gin.Engine, h *desktopdevice.Handler) {
	if h == nil {
		return
	}
	devices := engine.Group("/api/v1/devices")
	devices.POST("/pair", middleware.PublicAuthRateLimit(), h.Pair)
	devices.POST("/heartbeat", h.Heartbeat)
	devices.POST("/disconnect", h.Disconnect)
	devices.POST("/project-bindings", h.BindProject)
	devices.POST("/folder-projects", h.CreateFolderProject)
	devices.POST("/project-jobs/claim", h.ClaimRead)
	devices.POST("/project-jobs/:id/result", h.FinishRead)
}

// registerDeviceWebRoutes 复用网页登录、空间角色和 API Key 默认拒绝规则。
func registerDeviceWebRoutes(v1 *gin.RouterGroup, h *desktopdevice.Handler, guards *rbacGuards) {
	if h == nil {
		return
	}
	devices := v1.Group("/devices")
	devices.POST("/register", guards.Contributor(), h.Register)
	devices.POST("/pairings", guards.Contributor(), h.Issue)
	devices.GET("", guards.Viewer(), h.List)
	devices.DELETE("/:id", guards.Viewer(), h.Revoke)

	projects := v1.Group("/local-projects/:id")
	projects.GET("/binding", guards.Viewer(), h.GetProjectBinding)
	projects.DELETE("/binding", guards.Viewer(), h.UnbindProject)
	projects.GET("/jobs", guards.Viewer(), h.ListReads)
	projects.POST("/jobs", guards.Contributor(), h.SubmitRead)
}
