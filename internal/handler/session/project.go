package session

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/gin-gonic/gin"
)

type createProjectRequest struct {
	// Name 是项目在界面上显示的名称。
	Name string `json:"name"`
	// StorageMode 记录用户选择将文件放在云端或本机。
	StorageMode string `json:"storage_mode" enums:"cloud,local"`
}

// ListProjects 返回当前登录用户在当前空间下的个人项目。
// @Summary      获取个人项目列表
// @Tags         项目
// @Produce      json
// @Success      200 {object} map[string]interface{} "项目列表"
// @Security     Bearer
// @Router       /projects [get]
func (h *Handler) ListProjects(c *gin.Context) {
	projects, err := h.sessionService.ListProjects(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": projects})
}

// CreateProject 在当前空间为登录用户创建项目，仅保存文件存储选择。
// @Summary      创建个人项目
// @Tags         项目
// @Accept       json
// @Produce      json
// @Param        request body createProjectRequest true "项目资料"
// @Success      201 {object} map[string]interface{} "创建的项目"
// @Security     Bearer
// @Router       /projects [post]
func (h *Handler) CreateProject(c *gin.Context) {
	var request createProjectRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	project, err := h.sessionService.CreateProject(c.Request.Context(), request.Name, request.StorageMode)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": project})
}

type setSessionProjectRequest struct {
	// ProjectID 是目标项目编号，必须显式传入；传 null 时移出项目。
	ProjectID json.RawMessage `json:"project_id" swaggertype:"string"`
}

// SetSessionProject 修改本人普通网页会话的项目归属，不移动文件或修改消息。
// @Summary      移动普通网页会话
// @Tags         会话
// @Accept       json
// @Produce      json
// @Param        id path string true "会话ID"
// @Param        request body setSessionProjectRequest true "目标项目，project_id 为 null 时移出"
// @Success      200 {object} map[string]interface{} "更新后的归属"
// @Security     Bearer
// @Router       /sessions/{id}/project [patch]
func (h *Handler) SetSessionProject(c *gin.Context) {
	var request setSessionProjectRequest
	var projectID *string
	if err := c.ShouldBindJSON(&request); err != nil || len(request.ProjectID) == 0 ||
		json.Unmarshal(request.ProjectID, &projectID) != nil || (projectID != nil && *projectID == "") {
		_ = c.Error(errors.NewBadRequestError("project_id must be a non-empty string or null"))
		return
	}
	id := c.Param("id")
	if strings.ContainsRune(id, 0) {
		_ = c.Error(errors.NewNotFoundError("session not found"))
		return
	}
	if err := h.sessionService.SetSessionProject(c.Request.Context(), id, projectID); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"id": id, "project_id": projectID}})
}
