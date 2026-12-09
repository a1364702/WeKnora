package desktopdevice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	credentialBytes         = 32
	registeredPrefix        = "wd2_"
	registeredDigestPrefix  = "wd2:"
	registeredDigestPattern = registeredDigestPrefix + "%"
	onlineTTL               = 90 * time.Second
	loginTokenGrace         = 6 * 24 * time.Hour
)

// 已停用的旧登记只保留历史和撤销入口，不再授权设备操作。
const activeDevice = `d.revoked_at IS NULL AND d.credential_digest LIKE '` + registeredDigestPattern + `'`

// 登录登记绑定原 access token 行。静默刷新不会撤销该行，退出和改密会；原记录丢失或超过最长续租期限时重新登记。
const deviceLeaseCondition = `d.last_seen_at > ?
	AND EXISTS (SELECT 1 FROM auth_tokens AS a WHERE a.id = d.login_token_id AND a.user_id = d.user_id
		AND a.token_type = 'access_token' AND a.is_revoked = FALSE AND a.expires_at > ?)`

var (
	errForbidden         = errors.New("an active workspace member is required")
	errNotFound          = errors.New("device not found")
	errInvalidCredential = errors.New("invalid or revoked device credential")
	errReplay            = errors.New("heartbeat sequence already passed")
	connectRoles         = []types.TenantRole{types.TenantRoleContributor, types.TenantRoleAdmin, types.TenantRoleOwner}
)

// Device 是设备接口返回的公开资料，不含凭据。
type Device struct {
	ID              string     `json:"id"`           // 设备登记 ID，用于撤销。
	Name            string     `json:"name"`         // 桌面客户端提供的显示名称。
	CreatedAt       time.Time  `json:"created_at"`   // 首次登记时间。
	LastSeenAt      *time.Time `json:"last_seen_at"` // 最近一次有效心跳或登录登记的时间。
	Online          bool       `json:"online"`       // 当前仍有资格，且最近连接未超过心跳时限。
	RevokedAt       *time.Time `json:"revoked_at"`   // 撤销时间；未撤销时为空。
	ExecutionKind   string     `json:"execution_kind,omitempty"`
	ExecutionOnline bool       `json:"execution_online"`
}

type registeredDevice struct {
	Device     Device `json:"device"`     // 设备公开资料。
	Credential string `json:"credential"` // 仅签发时返回；只用于设备接口。
	UserID     string `json:"user_id"`    // 服务端验证的登录账号，用于隔离本机授权。
	TenantID   uint64 `json:"tenant_id"`  // 服务端解析出的当前空间。
}

type store struct{ db *gorm.DB }

// Web 操作只认直接登录的用户；API Key、代理身份和服务端代调不能签发或管理设备。
func webOwner(ctx context.Context) (types.Caller, error) {
	caller := types.CallerFromContext(ctx)
	principal, ok := types.PrincipalFromContext(ctx)
	_, dispatch := types.InternalDispatchFromContext(ctx)
	if dispatch || !ok || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb ||
		caller.TenantID == 0 || caller.UserID == "" || principal.Type != types.PrincipalWebUser ||
		principal.ID != caller.UserID || principal.ActingVia != "" {
		return types.Caller{}, errForbidden
	}
	return caller, nil
}

// 在登记和心跳的写入语句中检查当前资格，避免沿用过期的登录角色或单独检查后的旧结果。
const activeMemberQuery = `SELECT m.role FROM tenant_members AS m
	JOIN users AS u ON u.id = m.user_id
	JOIN tenants AS t ON t.id = m.tenant_id
	WHERE m.deleted_at IS NULL AND m.status = 'active'
	AND u.deleted_at IS NULL AND u.is_active = TRUE AND t.deleted_at IS NULL AND t.status = 'active'`

// 保留已登记凭据的摘要格式；数据库只存摘要，不存可用凭据。
func deviceCredentialDigest(credential string) string {
	digest := sha256.Sum256([]byte(credential))
	return registeredDigestPrefix + base64.RawURLEncoding.EncodeToString(digest[:])
}

func deviceLeaseCutoff(now time.Time) time.Time {
	return now.UTC().Add(-onlineTTL)
}

// register 从当前网页会话取得归属；恢复租约时不更换设备 ID，也不恢复已撤销的设备。
func (s store) register(ctx context.Context, webToken, id, name string) (registeredDevice, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return registeredDevice{}, err
	}
	var secret [credentialBytes]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return registeredDevice{}, err
	}

	credential := registeredPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := deviceCredentialDigest(credential)
	now := time.Now().UTC()
	device := Device{ID: id, Name: name, CreatedAt: now, LastSeenAt: &now, Online: true}
	db := s.db.WithContext(ctx)
	const eligibleOwner = `EXISTS (` + activeMemberQuery + ` AND m.tenant_id = ? AND m.user_id = ? AND m.role IN ?)`

	// 只持久化已验证的令牌记录 ID。关闭此查询的 SQL 日志，避免把登录令牌写入日志。
	var loginTokenID string
	lookup := db.Session(&gorm.Session{Logger: gormlogger.Discard}).Raw(`SELECT id FROM auth_tokens
		WHERE token = ? AND user_id = ? AND token_type = 'access_token' AND is_revoked = FALSE AND expires_at > ?`,
		webToken, owner.UserID, now).Scan(&loginTokenID)
	if lookup.Error != nil {
		return registeredDevice{}, errors.New("could not verify registration login token")
	}
	if loginTokenID == "" {
		return registeredDevice{}, errInvalidCredential
	}

	var result *gorm.DB
	if id == "" {
		device.ID = uuid.NewString()
		result = db.Exec(`INSERT INTO desktop_devices (id, tenant_id, user_id, name, credential_digest, created_at, last_seen_at, login_token_id)
			SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE `+eligibleOwner,
			device.ID, owner.TenantID, owner.UserID, name, digest, now, now, loginTokenID,
			owner.TenantID, owner.UserID, connectRoles,
		)
	} else {
		result = db.Raw(`UPDATE desktop_devices SET name = ?, credential_digest = ?, last_seen_at = ?, login_token_id = ?, last_sequence = 0,
			execution_kind = '', execution_poll_at = NULL
			WHERE id = ? AND tenant_id = ? AND user_id = ? AND revoked_at IS NULL AND credential_digest LIKE '`+registeredDigestPattern+`'
			AND `+eligibleOwner+` RETURNING created_at`,
			name, digest, now, loginTokenID, id, owner.TenantID, owner.UserID,
			owner.TenantID, owner.UserID, connectRoles,
		).Scan(&device.CreatedAt)
	}

	if result.Error != nil {
		return registeredDevice{}, result.Error
	}
	if result.RowsAffected == 0 {
		if id != "" {
			return registeredDevice{}, errNotFound
		}
		return registeredDevice{}, errForbidden
	}
	return registeredDevice{
		Device:     device,
		Credential: credential,
		UserID:     owner.UserID,
		TenantID:   owner.TenantID,
	}, nil
}

func (s store) list(ctx context.Context) ([]Device, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var role types.TenantRole
	if err := db.Raw(activeMemberQuery+` AND m.tenant_id = ? AND m.user_id = ?`, owner.TenantID, owner.UserID).
		Scan(&role).Error; err != nil {
		return nil, err
	}
	if !role.IsValid() {
		return nil, errForbidden
	}
	devices := make([]Device, 0)
	now := time.Now().UTC()
	if err := db.Table("desktop_devices AS d").Select(`id, name, created_at, last_seen_at, revoked_at, execution_kind,
		CASE WHEN `+activeDevice+` AND `+deviceLeaseCondition+` THEN TRUE ELSE FALSE END AS online,
		CASE WHEN `+activeDevice+` AND `+deviceLeaseCondition+` AND `+readyExecution+` THEN TRUE ELSE FALSE END AS execution_online`,
		deviceLeaseCutoff(now), now.Add(-loginTokenGrace), deviceLeaseCutoff(now), now.Add(-loginTokenGrace), now.Add(-executionPollTTL)).
		Where("d.tenant_id = ? AND d.user_id = ?", owner.TenantID, owner.UserID).
		Order("created_at DESC, id DESC").Scan(&devices).Error; err != nil {
		return nil, err
	}
	if !role.HasPermission(types.TenantRoleContributor) {
		for i := range devices {
			devices[i].Online = false
			devices[i].ExecutionOnline = false
		}
	}
	return devices, nil
}

func (s store) revoke(ctx context.Context, id string) error {
	owner, err := webOwner(ctx)
	if err != nil {
		return err
	}
	// 只能撤销自己的设备。撤销时清掉凭据，保留首次撤销时间和显示资料。
	result := s.db.WithContext(ctx).Exec(`UPDATE desktop_devices AS d SET credential_digest = NULL, login_token_id = NULL, revoked_at = COALESCE(revoked_at, ?)
		WHERE d.id = ? AND d.tenant_id = ? AND d.user_id = ?
		AND EXISTS (`+activeMemberQuery+` AND m.tenant_id = d.tenant_id AND m.user_id = d.user_id)`,
		time.Now().UTC(), id, owner.TenantID, owner.UserID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errNotFound
	}
	return nil
}

func isDeviceCredential(credential string) bool {
	return strings.HasPrefix(credential, registeredPrefix) &&
		len(credential) == len(registeredPrefix)+base64.RawURLEncoding.EncodedLen(credentialBytes)
}

const eligibleDevice = `d.credential_digest = ? AND ` + activeDevice + ` AND ` + deviceLeaseCondition + `
	AND EXISTS (` + activeMemberQuery + ` AND m.tenant_id = d.tenant_id AND m.user_id = d.user_id AND m.role IN ?)`

func (s store) heartbeat(ctx context.Context, credential string, sequence int64) (int64, error) {
	db := s.db.WithContext(ctx)
	digest := deviceCredentialDigest(credential)
	now := time.Now().UTC()
	cutoff := deviceLeaseCutoff(now)
	// 序号比较和更新时间在同一条语句里；旧请求不会把离线设备刷成在线。
	result := db.Exec(`UPDATE desktop_devices AS d SET last_sequence = ?,
		last_seen_at = CASE WHEN last_seen_at > ? THEN last_seen_at ELSE ? END WHERE `+eligibleDevice+` AND d.last_sequence < ?`,
		sequence, now, now, digest, cutoff, now.Add(-loginTokenGrace), connectRoles, sequence)
	if result.Error != nil || result.RowsAffected != 0 {
		return 0, result.Error
	}
	var lastSequence int64
	result = db.Raw(`SELECT d.last_sequence FROM desktop_devices AS d WHERE `+eligibleDevice+` AND d.last_sequence >= ?`,
		digest, cutoff, now.Add(-loginTokenGrace), connectRoles, sequence).Scan(&lastSequence)
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 0 {
		return lastSequence, errReplay
	}
	return 0, errInvalidCredential
}

func (s store) disconnect(ctx context.Context, credential string) error {
	// 用不可用的标记替换摘要并结束在线状态；原设备仍可由登录用户重新登记。
	now := time.Now().UTC()
	result := s.db.WithContext(ctx).Exec(`UPDATE desktop_devices AS d
		SET credential_digest = ? || d.id, last_seen_at = NULL, login_token_id = NULL WHERE `+eligibleDevice,
		registeredDigestPrefix+"offline:", deviceCredentialDigest(credential), deviceLeaseCutoff(now), now.Add(-loginTokenGrace), connectRoles)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errInvalidCredential
	}
	return nil
}
