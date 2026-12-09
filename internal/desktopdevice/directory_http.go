package desktopdevice

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// AddProjectDirectory 仅接受当前设备在本机保存授权后提交的目录代次和末级名称。
func (h *Handler) AddProjectDirectory(ctx *gin.Context) {
	credential, ok := deviceCredential(ctx)
	if !ok {
		return
	}
	var spec projectDirectorySpec
	if !decodeReadRequest(ctx, &spec, 4<<10) {
		return
	}
	if !isCanonicalBindingID(spec.ProjectID) || !isCanonicalFolderID(spec.ID) || !validProjectDirectoryName(spec.Name) {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid project directory request"})
		return
	}
	directory, created, err := h.devices.addProjectDirectory(ctx.Request.Context(), credential, spec)
	if err != nil {
		deviceError(ctx, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	readResponse(ctx, status, directory)
}

// GetDevicePrimaryDirectory 只为当前设备解析已授权的主目录，不返回本机路径。
func (h *Handler) GetDevicePrimaryDirectory(ctx *gin.Context) {
	credential, ok := deviceCredential(ctx)
	if !ok {
		return
	}
	projectID, ok := readID(ctx, ctx.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	directory, err := h.devices.currentDevicePrimaryDirectory(ctx.Request.Context(), credential, projectID)
	if err != nil {
		deviceError(ctx, err)
		return
	}
	readResponse(ctx, http.StatusOK, gin.H{
		"directory_id": directory.Directory.ID,
		"device_id":    directory.Directory.DeviceID,
		"legacy":       directory.Legacy,
	})
}

// ListProjectDirectories 列出当前用户项目的目录资料，并标记唯一主目录。
func (h *Handler) ListProjectDirectories(ctx *gin.Context) {
	projectID, ok := readID(ctx, ctx.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	directories, err := h.devices.listProjectDirectories(ctx.Request.Context(), projectID)
	if err != nil {
		deviceError(ctx, err)
		return
	}
	readResponse(ctx, http.StatusOK, directories)
}

// SetPrimaryProjectDirectory 只接受属于该项目的目录作为默认授权。
func (h *Handler) SetPrimaryProjectDirectory(ctx *gin.Context) {
	h.changeProjectDirectory(ctx, false)
}

// RemoveProjectDirectory 只撤销指定代次，不递归处理本机文件或其他目录。
func (h *Handler) RemoveProjectDirectory(ctx *gin.Context) {
	h.changeProjectDirectory(ctx, true)
}

func (h *Handler) changeProjectDirectory(ctx *gin.Context, remove bool) {
	projectID, ok := readID(ctx, ctx.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	directoryID, ok := readID(ctx, ctx.Param("directoryID"), errDirectoryNotFound)
	if !ok {
		return
	}
	if err := h.devices.updateProjectDirectory(ctx.Request.Context(), projectID, directoryID, remove); err != nil {
		deviceError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

func validProjectDirectoryName(name string) bool {
	normalized, ok := types.NormalizeProjectName(name)
	return ok && name == normalized && name != "." && name != ".." &&
		!strings.ContainsAny(name, `/\:<">|?*`) && !strings.ContainsFunc(name, unicode.IsControl)
}
