package desktopdevice

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Handler 提供个人设备管理、登录登记、配对和心跳接口。
type Handler struct{ devices store }

// NewHandler 创建使用应用数据库的设备接口。
func NewHandler(db *gorm.DB) *Handler { return &Handler{devices: store{db: db}} }

// Issue 给当前网页用户签发配对码；同账号、同空间的新码会替换旧码。
func (h *Handler) Issue(c *gin.Context) {
	result, err := h.devices.issue(c.Request.Context())
	if err != nil {
		deviceError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": result})
}

// Pair 用有效配对码登记设备，凭据只在这次成功响应中返回。
func (h *Handler) Pair(c *gin.Context) {
	var input struct {
		Code string `json:"code"` // 网页生成的配对码。
		Name string `json:"name"` // 设备列表显示的名称。
	}
	if !decodeDeviceRequest(c, &input) {
		return
	}

	name, ok := deviceName(c, input.Name)
	if !ok {
		return
	}
	result, err := h.devices.pair(c.Request.Context(), input.Code, name)
	if err != nil {
		deviceError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": result})
}

// Register 由直接登录的用户给当前空间登记设备，不需要配对码。续租可保留既有设备 ID。
func (h *Handler) Register(c *gin.Context) {
	var input struct {
		Name     string `json:"name"`      // 设备列表中的显示名称。
		DeviceID string `json:"device_id"` // 缺省登记新设备；已有设备 ID 用于原地轮换凭据。
	}
	if !decodeDeviceRequest(c, &input) {
		return
	}
	name, ok := deviceName(c, input.Name)
	if !ok {
		return
	}
	if input.DeviceID != "" {
		id, err := uuid.Parse(input.DeviceID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device id"})
			return
		}
		input.DeviceID = id.String()
	}

	// 复用当前网页认证凭据来关联租约，不采用请求体中的账号或空间。
	webToken, _ := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	result, err := h.devices.register(c.Request.Context(), webToken, input.DeviceID, name)
	if err != nil {
		deviceError(c, err)
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": result})
}

// List 返回当前网页用户在当前空间的设备及在线状态。
func (h *Handler) List(c *gin.Context) {
	devices, err := h.devices.list(c.Request.Context())
	if err != nil {
		deviceError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": devices})
}

// Revoke 撤销当前网页用户在当前空间的指定设备，允许重复撤销。
func (h *Handler) Revoke(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		deviceError(c, errNotFound)
		return
	}
	if err := h.devices.revoke(c.Request.Context(), id.String()); err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Heartbeat 仅接受设备凭据。归属在登记或配对时固定，不读取空间切换头。
func (h *Handler) Heartbeat(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	var input struct {
		Sequence int64 `json:"sequence"` // 设备从 1 开始递增的心跳序号。
	}
	if !decodeDeviceRequest(c, &input) {
		return
	}
	if input.Sequence <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid heartbeat sequence"})
		return
	}
	last, err := h.devices.heartbeat(c.Request.Context(), credential, input.Sequence)
	if errors.Is(err, errReplay) {
		c.JSON(http.StatusConflict, gin.H{"error": errReplay.Error(), "data": gin.H{"last_sequence": last}})
		return
	}
	if err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Disconnect 结束当前设备的登录租约，保留设备 ID 和既有项目绑定。
func (h *Handler) Disconnect(c *gin.Context) {
	credential, ok := deviceCredential(c)
	if !ok {
		return
	}
	if err := h.devices.disconnect(c.Request.Context(), credential); err != nil {
		deviceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func deviceCredential(c *gin.Context) (string, bool) {
	values := c.Request.Header.Values("Authorization")
	if len(values) != 1 {
		deviceError(c, errInvalidCredential)
		return "", false
	}
	credential, ok := strings.CutPrefix(values[0], "Bearer ")
	if !ok || !isDeviceCredential(credential) {
		deviceError(c, errInvalidCredential)
		return "", false
	}
	return credential, true
}

func deviceName(c *gin.Context, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device name"})
		return "", false
	}
	return name, true
}

func decodeDeviceRequest(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device request"})
		return false
	}
	return true
}

func deviceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": errForbidden.Error()})
	case errors.Is(err, errNotFound), errors.Is(err, errProjectNotFound), errors.Is(err, errJobNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, errAlreadyBound), errors.Is(err, errBindingConflict), errors.Is(err, errNotBound), errors.Is(err, errQueueFull):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, errInvalidCode), errors.Is(err, errInvalidCredential):
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
	default:
		logger.Errorf(c.Request.Context(), "[desktop device] request failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "device request failed"})
	}
}
