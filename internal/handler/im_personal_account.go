package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
)

func (handler *IMHandler) IssuePersonalAccountCode(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	code, err := handler.imService.Accounts().Issue(ctx.Request.Context(), ctx.Param("id"))
	writePersonalAccountResponse(ctx, http.StatusCreated, code, err)
}

func (handler *IMHandler) RevokePersonalAccount(ctx *gin.Context) {
	err := handler.imService.Accounts().Revoke(ctx.Request.Context(), ctx.Param("id"))
	writePersonalAccountResponse(ctx, http.StatusNoContent, nil, err)
}

func (handler *IMHandler) PersonalAccountStatus(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	linked, err := handler.imService.Accounts().Status(ctx.Request.Context(), ctx.Param("id"))
	writePersonalAccountResponse(ctx, http.StatusOK, gin.H{"linked": linked}, err)
}

func writePersonalAccountResponse(ctx *gin.Context, status int, data any, err error) {
	switch {
	case err == nil && status == http.StatusNoContent:
		ctx.Status(status)
	case err == nil:
		ctx.JSON(status, gin.H{"success": true, "data": data})
	case errors.Is(err, imaccount.ErrForbidden):
		ctx.JSON(http.StatusForbidden, gin.H{"error": "personal account access forbidden"})
	case errors.Is(err, imaccount.ErrNotFound):
		ctx.JSON(http.StatusNotFound, gin.H{"error": "eligible IM channel not found"})
	default:
		logger.Warnf(ctx.Request.Context(), "[IM] Personal account request failed")
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "personal account request failed"})
	}
}
