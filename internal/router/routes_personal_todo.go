package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// RegisterPersonalTodoRoutes 注册个人待办接口。待办按账号授权，不要求空间角色，也不开放给 API Key。
func RegisterPersonalTodoRoutes(routerGroup *gin.RouterGroup, todoHandler *handler.PersonalTodoHandler) {
	if todoHandler == nil {
		return
	}

	todos := routerGroup.Group("/todos")
	{
		todos.GET("", todoHandler.List)
		todos.GET("/preferences", todoHandler.GetPreferences)
		todos.PATCH("/preferences", todoHandler.UpdatePreferences)
		todos.GET("/:id", todoHandler.Get)
		todos.POST("", todoHandler.Create)
		todos.PATCH("/:id", todoHandler.Update)
		todos.DELETE("/:id", todoHandler.Delete)
	}
}
