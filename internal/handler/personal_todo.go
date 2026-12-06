package handler

import (
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/gin-gonic/gin"
)

type PersonalTodoHandler struct {
	todos *personaltodo.Service
}

func NewPersonalTodoHandler(todos *personaltodo.Service) *PersonalTodoHandler {
	return &PersonalTodoHandler{todos: todos}
}

func (handler *PersonalTodoHandler) List(c *gin.Context) {
	var query struct {
		View     string `form:"view"`
		Timezone string `form:"timezone"`
		Limit    int    `form:"limit"`
		Offset   int    `form:"offset"`
	}
	if err := c.ShouldBindQuery(&query); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid todo filters"))
		return
	}
	items, err := handler.todos.List(c.Request.Context(), personaltodo.ListFilter{
		View: query.View, Timezone: query.Timezone, Limit: query.Limit, Offset: query.Offset,
	})
	writeTodoResponse(c, http.StatusOK, items, err)
}

func (handler *PersonalTodoHandler) Get(c *gin.Context) {
	todo, err := handler.todos.Get(c.Request.Context(), c.Param("id"))
	writeTodoResponse(c, http.StatusOK, todo, err)
}

func (handler *PersonalTodoHandler) GetPreferences(c *gin.Context) {
	preferences, err := handler.todos.GetPreferences(c.Request.Context())
	writeTodoResponse(c, http.StatusOK, preferences, err)
}

func (handler *PersonalTodoHandler) UpdatePreferences(c *gin.Context) {
	var input struct {
		ReceiveIMReminders *bool `json:"receive_im_reminders"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if err := c.ShouldBindJSON(&input); err != nil || input.ReceiveIMReminders == nil {
		_ = c.Error(errors.NewBadRequestError("receive_im_reminders must be a boolean"))
		return
	}
	preferences, err := handler.todos.SetPreferences(c.Request.Context(), personaltodo.Preferences{
		ReceiveIMReminders: *input.ReceiveIMReminders,
	})
	writeTodoResponse(c, http.StatusOK, preferences, err)
}

func (handler *PersonalTodoHandler) Create(c *gin.Context) {
	var input personaltodo.CreateInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	if err := c.ShouldBindJSON(&input); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid todo request"))
		return
	}
	todo, err := handler.todos.Create(c.Request.Context(), input)
	writeTodoResponse(c, http.StatusCreated, todo, err)
}

func (handler *PersonalTodoHandler) Update(c *gin.Context) {
	var input personaltodo.UpdateInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	if err := c.ShouldBindJSON(&input); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid todo request"))
		return
	}
	todo, err := handler.todos.Update(c.Request.Context(), c.Param("id"), input)
	writeTodoResponse(c, http.StatusOK, todo, err)
}

func (handler *PersonalTodoHandler) Delete(c *gin.Context) {
	var query struct {
		Revision int64 `form:"revision"`
	}
	if err := c.ShouldBindQuery(&query); err != nil {
		_ = c.Error(errors.NewBadRequestError("revision must be positive"))
		return
	}
	if err := handler.todos.Delete(c.Request.Context(), c.Param("id"), query.Revision); err != nil {
		writeTodoResponse(c, http.StatusNoContent, nil, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func writeTodoResponse(c *gin.Context, status int, data any, err error) {
	var invalid personaltodo.InvalidInput
	switch {
	case err == nil:
		c.JSON(status, gin.H{"success": true, "data": data})
	case stderrors.As(err, &invalid):
		_ = c.Error(errors.NewBadRequestError(err.Error()))
	case stderrors.Is(err, personaltodo.ErrForbidden):
		_ = c.Error(errors.NewForbiddenError(err.Error()))
	case stderrors.Is(err, personaltodo.ErrNotFound):
		_ = c.Error(errors.NewNotFoundError(err.Error()))
	case stderrors.Is(err, personaltodo.ErrConflict):
		_ = c.Error(errors.NewConflictError(err.Error()))
	default:
		logger.Errorf(c.Request.Context(), "Personal todo request failed: %v", err)
		_ = c.Error(errors.NewInternalServerError("todo request failed"))
	}
}
