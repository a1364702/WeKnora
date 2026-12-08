package session

import (
	"fmt"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// WithProjectFiles 为项目路由接入云文件服务。
func (h *Handler) WithProjectFiles(files *service.ProjectFileService) {
	h.projectFiles = files
}

func (h *Handler) requireCloudProject(c *gin.Context) (*types.Project, bool) {
	if h.projectFiles == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("project file storage unavailable"))
		return nil, false
	}
	project, err := h.projectFiles.CloudProject(c.Request.Context(), c.Param("id"))
	if err != nil {
		_ = c.Error(err)
		return nil, false
	}
	return project, true
}

// ListProjectFiles 返回本人当前空间的云项目文件，仅公开显示信息。
// @Router /projects/{id}/files [get]
func (h *Handler) ListProjectFiles(c *gin.Context) {
	project, ok := h.requireCloudProject(c)
	if !ok {
		return
	}
	items, err := h.projectFiles.List(c.Request.Context(), project)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// UploadProjectFile 接收 multipart 表单的单个 file 字段，返回已保存的文件。
// @Router /projects/{id}/files [post]
func (h *Handler) UploadProjectFile(c *gin.Context) {
	project, ok := h.requireCloudProject(c)
	if !ok {
		return
	}
	maxBytes := utils.GetMaxFileSize()
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes+(1<<20))
	err := c.Request.ParseMultipartForm(8 << 20)
	form := c.Request.MultipartForm
	if form != nil {
		defer form.RemoveAll()
	}
	if err != nil && !isUploadTooLarge(err) {
		_ = c.Error(apperrors.NewBadRequestError("expected one multipart file field named file"))
		return
	}
	if err == nil && (len(form.File) != 1 || len(form.File["file"]) != 1 || len(form.Value) != 0) {
		_ = c.Error(apperrors.NewBadRequestError("expected one multipart file field named file"))
		return
	}
	if err != nil || form.File["file"][0].Size > maxBytes {
		tooLarge := apperrors.NewBadRequestError(fmt.Sprintf("file exceeds the %d MB upload limit", utils.GetMaxFileSizeMB()))
		tooLarge.HTTPCode = http.StatusRequestEntityTooLarge
		_ = c.Error(tooLarge)
		return
	}
	item, err := h.projectFiles.Upload(c.Request.Context(), project, form.File["file"][0])
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": item})
}

// DownloadProjectFile 以二进制附件下载本人项目中的文件，禁止浏览器内联打开。
// @Router /projects/{id}/files/{file_id}/download [get]
func (h *Handler) DownloadProjectFile(c *gin.Context) {
	project, ok := h.requireCloudProject(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	item, reader, err := h.projectFiles.Open(ctx, project, c.Param("file_id"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	if err := filetransport.Serve(c.Writer, c.Request, reader, filetransport.Options{
		Filename: item.Name, Download: true, ContentType: "application/octet-stream",
		Disposition: buildAttachmentHeader(item.Name), CacheControl: "private, no-store", Size: item.Size,
	}); err != nil {
		logger.Warnf(ctx, "project download stream failed: file=%s err=%v", item.ID, err)
	}
}
