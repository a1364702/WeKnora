package desktopdevice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	pairingBytes            = 24
	credentialBytes         = 32
	credentialPrefix        = "wd1_"
	registeredPrefix        = "wd2_"
	registeredDigestPrefix  = "wd2:"
	registeredDigestPattern = registeredDigestPrefix + "%"
	pairingTTL              = 5 * time.Minute
	onlineTTL               = 90 * time.Second
	loginTokenGrace         = 6 * 24 * time.Hour
)

// 登录登记绑定原 access token 行。静默刷新不会撤销该行，退出和改密会；原记录丢失或超过最长续租期限时重新登记。
// 显式配对凭据不绑定网页登录态，离线后仍可用原凭据重新连接。
const deviceLeaseCondition = `(d.credential_digest NOT LIKE '` + registeredDigestPattern + `' OR (d.last_seen_at > ?
	AND EXISTS (SELECT 1 FROM auth_tokens AS a WHERE a.id = d.login_token_id AND a.user_id = d.user_id
		AND a.token_type = 'access_token' AND a.is_revoked = FALSE AND a.expires_at > ?)))`

var (
	errForbidden         = errors.New("an active workspace member is required")
	errNotFound          = errors.New("device not found")
	errInvalidCode       = errors.New("invalid or expired pairing code")
	errInvalidCredential = errors.New("invalid or revoked device credential")
	errReplay            = errors.New("heartbeat sequence already passed")
	connectRoles         = []types.TenantRole{types.TenantRoleContributor, types.TenantRoleAdmin, types.TenantRoleOwner}
)

// Device 是设备接口返回的公开资料，不含凭据。
type Device struct {
	ID         string     `json:"id"`           // 设备登记 ID，用于撤销。
	Name       string     `json:"name"`         // 桌面客户端提供的显示名称。
	CreatedAt  time.Time  `json:"created_at"`   // 首次登记或配对的时间。
	LastSeenAt *time.Time `json:"last_seen_at"` // 最近一次有效心跳或登录登记的时间。
	Online     bool       `json:"online"`       // 当前仍有资格，且最近连接未超过心跳时限。
	RevokedAt  *time.Time `json:"revoked_at"`   // 撤销时间；未撤销时为空。
}

type pairing struct {
	Code      string    `json:"code"`       // 仅签发时返回的一次性配对码。
	ExpiresAt time.Time `json:"expires_at"` // 配对码失效时间。
}

type pairedDevice struct {
	Device     Device `json:"device"`     // 设备公开资料。
	Credential string `json:"credential"` // 仅签发时返回；只用于设备接口。
}

type registeredDevice struct {
	pairedDevice        // 设备和本次签发的凭据；沿用配对接口的字段格式。
	UserID       string `json:"user_id"`   // 服务端验证的登录账号，用于隔离本机授权。
	TenantID     uint64 `json:"tenant_id"` // 服务端解析出的当前空间，不从请求体读取。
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

// 在签发、核销和心跳的写入语句中检查当前资格，避免沿用过期的登录角色或单独检查后的旧结果。
const activeMemberQuery = `SELECT m.role FROM tenant_members AS m
	JOIN users AS u ON u.id = m.user_id
	JOIN tenants AS t ON t.id = m.tenant_id
	WHERE m.deleted_at IS NULL AND m.status = 'active'
	AND u.deleted_at IS NULL AND u.is_active = TRUE AND t.deleted_at IS NULL AND t.status = 'active'`

func newSecret(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// 数据库只存随机码和设备凭据的摘要；读库不能直接拿到可用凭据。
func secretDigest(secret string) string {
	digest := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(digest[:])
}

// 用带标记的完整摘要区分心跳租约和旧配对，不需要更改现有摘要列。
func deviceCredentialDigest(credential string) string {
	if strings.HasPrefix(credential, registeredPrefix) {
		digest := sha256.Sum256([]byte(credential))
		return registeredDigestPrefix + base64.RawURLEncoding.EncodeToString(digest[:])
	}
	return secretDigest(credential)
}

func deviceLeaseCutoff(now time.Time) time.Time {
	return now.UTC().Add(-onlineTTL)
}

func (s store) issue(ctx context.Context) (pairing, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return pairing{}, err
	}
	code, err := newSecret(pairingBytes)
	if err != nil {
		return pairing{}, err
	}
	expires := time.Now().UTC().Add(pairingTTL)
	result := s.db.WithContext(ctx).Exec(`INSERT INTO desktop_device_pairings (tenant_id, user_id, code_digest, expires_at)
		SELECT ?, ?, ?, ? WHERE EXISTS (`+activeMemberQuery+` AND m.tenant_id = ? AND m.user_id = ? AND m.role IN ?)
		ON CONFLICT (tenant_id, user_id) DO UPDATE SET code_digest = excluded.code_digest, expires_at = excluded.expires_at`,
		owner.TenantID, owner.UserID, secretDigest(code), expires, owner.TenantID, owner.UserID, connectRoles)
	if result.Error != nil {
		return pairing{}, result.Error
	}
	if result.RowsAffected == 0 {
		return pairing{}, errForbidden
	}
	return pairing{Code: code, ExpiresAt: expires}, nil
}

func (s store) pair(ctx context.Context, code, name string) (pairedDevice, error) {
	if len(code) != base64.RawURLEncoding.EncodedLen(pairingBytes) {
		return pairedDevice{}, errInvalidCode
	}
	secret, err := newSecret(credentialBytes)
	if err != nil {
		return pairedDevice{}, err
	}
	credential := credentialPrefix + secret
	device := Device{ID: uuid.NewString(), Name: name, CreatedAt: time.Now().UTC()}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 原子删除并取回签发时的归属。并发核销只有一次能成功；登记失败则一并回滚。
		var owner types.Caller
		claim := tx.Raw(`DELETE FROM desktop_device_pairings AS p WHERE p.code_digest = ? AND p.expires_at > ?
			AND EXISTS (`+activeMemberQuery+` AND m.tenant_id = p.tenant_id AND m.user_id = p.user_id AND m.role IN ?)
			RETURNING tenant_id, user_id`, secretDigest(code), device.CreatedAt, connectRoles).Scan(&owner)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return errInvalidCode
		}
		return tx.Exec(`INSERT INTO desktop_devices (id, tenant_id, user_id, name, credential_digest, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, device.ID, owner.TenantID, owner.UserID, device.Name,
			secretDigest(credential), device.CreatedAt).Error
	})
	if err != nil {
		return pairedDevice{}, err
	}
	return pairedDevice{Device: device, Credential: credential}, nil
}

// register 从当前网页会话取得归属；恢复租约时不更换设备 ID，也不恢复已撤销的设备。
func (s store) register(ctx context.Context, webToken, id, name string) (registeredDevice, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return registeredDevice{}, err
	}
	secret, err := newSecret(credentialBytes)
	if err != nil {
		return registeredDevice{}, err
	}

	credential := registeredPrefix + secret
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
		result = db.Raw(`UPDATE desktop_devices SET name = ?, credential_digest = ?, last_seen_at = ?, login_token_id = ?, last_sequence = 0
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
		pairedDevice: pairedDevice{Device: device, Credential: credential},
		UserID:       owner.UserID,
		TenantID:     owner.TenantID,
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
	if err := db.Table("desktop_devices AS d").Select(`id, name, created_at, last_seen_at, revoked_at,
		CASE WHEN d.revoked_at IS NULL AND d.last_seen_at > ? AND `+deviceLeaseCondition+` THEN TRUE ELSE FALSE END AS online`,
		deviceLeaseCutoff(now), deviceLeaseCutoff(now), now.Add(-loginTokenGrace)).
		Where("d.tenant_id = ? AND d.user_id = ?", owner.TenantID, owner.UserID).
		Order("created_at DESC, id DESC").Scan(&devices).Error; err != nil {
		return nil, err
	}
	if !role.HasPermission(types.TenantRoleContributor) {
		for i := range devices {
			devices[i].Online = false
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
	return (strings.HasPrefix(credential, credentialPrefix) || strings.HasPrefix(credential, registeredPrefix)) &&
		len(credential) == len(credentialPrefix)+base64.RawURLEncoding.EncodedLen(credentialBytes)
}

const eligibleDevice = `d.credential_digest = ? AND d.revoked_at IS NULL AND ` + deviceLeaseCondition + `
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
	if !strings.HasPrefix(credential, registeredPrefix) {
		return errInvalidCredential
	}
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
