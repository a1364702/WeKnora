package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (handler *PersonalTodoHandler) IssueFeishuPairingCode(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	code, err := handler.todos.IssueFeishuPairingCode(ctx.Request.Context())
	writeTodoResponse(ctx, http.StatusCreated, code, err)
}

func (handler *PersonalTodoHandler) RevokeFeishuLinks(ctx *gin.Context) {
	err := handler.todos.RevokeFeishuLinks(ctx.Request.Context())
	if err != nil {
		writeTodoResponse(ctx, http.StatusNoContent, nil, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}
