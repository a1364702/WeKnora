package desktopdevice

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	maxReadContentBytes = 64 << 10
	maxDirectoryEntries = 100
)

// CreateFolderProject 接收已登录桌面端的项目登记请求。设备先持久化目录授权，服务端只登记项目和对应的授权代次。
func (handler *Handler) CreateFolderProject(ctx *gin.Context) {
	credential, ok := deviceCredential(ctx)
	if !ok {
		return
	}

	var project folderProjectSpec
	if !decodeDeviceRequest(ctx, &project) {
		return
	}
	name, valid := types.NormalizeProjectName(project.Name)
	if !valid || !isCanonicalFolderID(project.ProjectID) || !isCanonicalFolderID(project.BindingID) {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid folder project request"})
		return
	}
	project.Name = name

	created, err := handler.devices.createFolderProject(ctx.Request.Context(), credential, project)
	if err != nil {
		deviceError(ctx, err)
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	readResponse(ctx, status, gin.H{
		"project_id": project.ProjectID,
		"binding_id": project.BindingID,
	})
}

// BindProject 绑定当前设备，只接受本机持久授权的绑定代次。
func (h *Handler) BindProject(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	var input struct {
		ProjectID string `json:"project_id"` // 本机已授权目录对应的项目 ID。
		BindingID string `json:"binding_id"` // 本机持久授权代次。
	}
	if !decodeReadRequest(c, &input, 4<<10) {
		return
	}
	projectID, ok := readID(c, input.ProjectID, errProjectNotFound)
	if !ok {
		return
	}
	if !isCanonicalBindingID(input.BindingID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid binding id"})
		return
	}
	if err := h.devices.bindProject(c.Request.Context(), credential, projectID, input.BindingID); err != nil {
		deviceError(c, err)
		return
	}
	readResponse(c, http.StatusOK, gin.H{"binding_id": input.BindingID})
}

func isCanonicalFolderID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.Version() == 4 && id.String() == value
}

func isCanonicalBindingID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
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

// SubmitRead 只接受网页用户明确提交的一个只读操作；会话范围不会回落到项目范围。
func (h *Handler) SubmitRead(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	var input struct {
		Path        string          `json:"path"`         // 项目相对路径；列表根目录使用 .。
		Operation   *readOperation  `json:"operation"`    // 缺省为兼容旧接口的单文件读取。
		SessionID   json.RawMessage `json:"session_id"`   // 缺省仅归项目；显式值必须是当前项目的普通会话。
		DeviceID    json.RawMessage `json:"device_id"`    // 提交时预期的设备；不匹配时不改投其他设备。
		DirectoryID json.RawMessage `json:"directory_id"` // 缺省使用当前主目录。
	}
	if !decodeReadRequest(c, &input, 8<<10) {
		return
	}

	operation := operationRead
	if input.Operation != nil {
		operation = *input.Operation
	}
	if (operation != operationRead && operation != operationList) ||
		(!validReadPath(input.Path) && !(operation == operationList && input.Path == ".")) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid file operation or relative path"})
		return
	}
	sessionID, ok := optionalReadID(c, input.SessionID, errSessionNotFound)
	if !ok {
		return
	}
	deviceID, ok := optionalReadID(c, input.DeviceID, errNotBound)
	if !ok {
		return
	}
	directoryID, ok := optionalReadID(c, input.DirectoryID, errDirectoryNotFound)
	if !ok {
		return
	}

	job, err := h.devices.enqueueRead(c.Request.Context(), projectID, deviceID, projectReadJob{
		Path:        input.Path,
		Operation:   operation,
		SessionID:   sessionID,
		DirectoryID: directoryID,
	})
	if err != nil {
		projectJobError(c, err)
		return
	}
	readResponse(c, http.StatusCreated, job)
}

// ListReads 返回当前会话或无会话范围内的最近 20 条记录，两个范围互不相交。
func (h *Handler) ListReads(c *gin.Context) {
	projectID, ok := readID(c, c.Param("id"), errProjectNotFound)
	if !ok {
		return
	}
	var sessionID string
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		projectJobError(c, errSessionNotFound)
		return
	}
	if values, present := query["session_id"]; present {
		if len(values) != 1 {
			projectJobError(c, errSessionNotFound)
			return
		}
		if sessionID, ok = readID(c, values[0], errSessionNotFound); !ok {
			return
		}
	}
	jobs, err := h.devices.listReads(c.Request.Context(), projectID, sessionID)
	if err != nil {
		projectJobError(c, err)
		return
	}
	readResponse(c, http.StatusOK, jobs)
}

// ClaimRead 一次领取一个当前设备支持的未过期任务；未声明能力时只能领取读取任务。
func (h *Handler) ClaimRead(c *gin.Context) {
	credential, ok := deviceCredential(c)
	var input struct {
		Operations []readOperation `json:"operations"` // 缺省为旧客户端的读取能力，不领取目录列表。
	}
	if !ok || !decodeReadRequest(c, &input, 4<<10) {
		return
	}
	if input.Operations == nil {
		input.Operations = []readOperation{operationRead}
	}
	if len(input.Operations) == 0 || len(input.Operations) > 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device operations"})
		return
	}
	for _, operation := range input.Operations {
		if operation != operationRead && operation != operationList {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device operations"})
			return
		}
	}
	// 用能力头隔离新任务；新设备连接旧服务时，原 JSON 请求仍可解析。
	job, err := h.devices.claimRead(c.Request.Context(), credential, input.Operations, c.GetHeader("X-WeKnora-Directory-Jobs") == "1")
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

// FinishRead 校验原任务的结果类型；目录结果仅接受有界的直接子项元数据。
func (h *Handler) FinishRead(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	jobID, ok := readID(c, c.Param("id"), errJobNotFound)
	if !ok {
		return
	}
	var input readResult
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
		input = readResult{Status: "failed"}
	} else if input.Entries != nil || input.Truncated != nil {
		// 目录结果只接受单层名称；必须显式区分空目录和未返回列表。
		if input.Content != nil || input.Entries == nil || input.Truncated == nil || len(*input.Entries) > maxDirectoryEntries {
			projectJobError(c, errInvalidJobResult)
			return
		}
		names := make(map[string]struct{}, len(*input.Entries))
		for _, entry := range *input.Entries {
			_, duplicate := names[entry.Name]
			if duplicate || strings.ContainsRune(entry.Name, '/') || !validReadPath(entry.Name) ||
				(entry.Kind != "file" && entry.Kind != "directory") {
				projectJobError(c, errInvalidJobResult)
				return
			}
			names[entry.Name] = struct{}{}
		}
	}

	if err := h.devices.finishRead(c.Request.Context(), credential, jobID, input); err != nil {
		projectJobError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func readID(c *gin.Context, raw string, missing error) (string, bool) {
	id, err := uuid.Parse(raw)
	if err != nil {
		projectJobError(c, missing)
		return "", false
	}
	return id.String(), true
}

func optionalReadID(c *gin.Context, raw json.RawMessage, missing error) (string, bool) {
	if raw == nil {
		return "", true
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		projectJobError(c, missing)
		return "", false
	}
	return readID(c, value, missing)
}

func projectJobError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errSessionNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": errSessionNotFound.Error()})
	case errors.Is(err, errInvalidJobResult):
		c.JSON(http.StatusBadRequest, gin.H{"error": errInvalidJobResult.Error()})
	default:
		deviceError(c, err)
	}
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
	if err != nil || len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) ||
		decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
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
