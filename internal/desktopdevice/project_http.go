package desktopdevice

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const maxReadContentBytes = 64 << 10

// BindProject 将当前设备绑定到其账号和空间下的本地项目。
func (h *Handler) BindProject(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	var input struct {
		ProjectID string `json:"project_id"` // 本机已授权目录对应的项目 ID。
	}
	if !decodeReadRequest(c, &input, 4<<10) {
		return
	}
	projectID, ok := readID(c, input.ProjectID, errProjectNotFound)
	if !ok {
		return
	}
	if err := h.devices.bindProject(c.Request.Context(), credential, projectID); err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// GetProjectBinding 返回当前网页用户的本地项目绑定；从未绑定或已解绑时返回 null。
func (h *Handler) GetProjectBinding(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	binding, err := h.devices.projectBinding(c.Request.Context(), projectID)
	if err != nil {
		deviceError(c, err)
		return
	}
	readResponse(c, http.StatusOK, binding)
}

// UnbindProject 解除本地项目的绑定，使原绑定下的未完成任务失效。
func (h *Handler) UnbindProject(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	if err := h.devices.unbindProject(c.Request.Context(), projectID); err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// SubmitRead 只接受网页用户明确提交的一个相对文件名。
func (h *Handler) SubmitRead(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	var input struct {
		Path string `json:"path"` // 使用斜杠分段的项目内相对文件名。
	}
	if !decodeReadRequest(c, &input, 8<<10) {
		return
	}
	if !validReadPath(input.Path) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid relative file path"})
		return
	}
	job, err := h.devices.enqueueRead(c.Request.Context(), projectID, input.Path)
	if err != nil {
		deviceError(c, err)
		return
	}
	readResponse(c, http.StatusCreated, job)
}

// ListReads 返回有权查看的本地项目最近 20 条读取记录和成功结果。
func (h *Handler) ListReads(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	jobs, err := h.devices.listReads(c.Request.Context(), projectID)
	if err != nil {
		deviceError(c, err)
		return
	}
	readResponse(c, http.StatusOK, jobs)
}

// ClaimRead 一次领取一个当前设备所绑定项目的未过期任务，无任务时返回 204。
func (h *Handler) ClaimRead(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok || !decodeReadRequest(c, &struct{}{}, 4<<10) {
		return
	}
	job, err := h.devices.claimRead(c.Request.Context(), credential)
	if err != nil {
		deviceError(c, err)
		return
	}
	if job == nil {
		c.Status(http.StatusNoContent)
		return
	}
	readResponse(c, http.StatusOK, job)
}

// FinishRead 只接受原设备在期限内交付的结果，失败时不保存客户端详情。
func (h *Handler) FinishRead(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	jobID, ok := readID(c, c.Param("id"), errJobNotFound)
	if !ok {
		return
	}
	var input struct {
		Status  string  `json:"status"`  // completed 或 failed。
		Content *string `json:"content"` // 成功读取的文本，最多 64 KiB。
	}
	// 一个正文字符最多可占六个 JSON 字节，例如被转义的换行。
	if !decodeReadRequest(c, &input, 6*maxReadContentBytes+4096) {
		return
	}
	if input.Status != "completed" && input.Status != "failed" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid read result status"})
		return
	}
	if input.Content != nil && (len(*input.Content) > maxReadContentBytes || strings.ContainsRune(*input.Content, 0)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid read result content"})
		return
	}
	if input.Status == "failed" {
		input.Content = nil
	}
	if err := h.devices.finishRead(c.Request.Context(), credential, jobID, input.Status, input.Content); err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func readID(c *gin.Context, raw string, missing error) (string, bool) {
	id, err := uuid.Parse(raw)
	if err != nil {
		deviceError(c, missing)
		return "", false
	}
	return id.String(), true
}

func readResponse(c *gin.Context, status int, data any) {
	c.Header("Cache-Control", "private, no-store")
	c.JSON(status, gin.H{"success": true, "data": data})
}

func decodeReadRequest(c *gin.Context, target any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	raw, err := io.ReadAll(c.Request.Body)
	raw = bytes.TrimSpace(raw)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err != nil || len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid local project request"})
		return false
	}
	return true
}

// 同时拒绝跨目录写法和 Windows 特殊设备名。设备仍须用本机句柄限制实际读取范围。
func validReadPath(path string) bool {
	if len(path) > 1024 || path == "." || !fs.ValidPath(path) ||
		strings.ContainsAny(path, `\:<>"|?*`) || strings.ContainsFunc(path, unicode.IsControl) {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if len(part) > 255 || part != strings.TrimSpace(part) || strings.HasSuffix(part, ".") {
			return false
		}
		base, _, _ := strings.Cut(part, ".")
		base = strings.ToUpper(strings.TrimRight(base, " "))
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		for _, prefix := range []string{"COM", "LPT"} {
			if suffix, ok := strings.CutPrefix(base, prefix); ok {
				switch suffix {
				case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
					return false
				}
			}
		}
	}
	return true
}
