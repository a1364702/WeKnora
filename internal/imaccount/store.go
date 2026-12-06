package imaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrForbidden     = errors.New("IM account linking requires a logged-in workspace member")
	ErrNotFound      = errors.New("IM channel not found or unavailable for account linking")
	ErrInvalidCode   = errors.New("invalid or expired IM pairing code")
	ErrAlreadyLinked = errors.New("IM sender is already linked to another account")
	ErrNotLinked     = errors.New("IM sender is not linked to an active workspace member")
)

const (
	codeBytes = 24
	codeTTL   = 10 * time.Minute

	OfficialFeishuAPIOrigin = "https://open.feishu.cn"

	activeChannel   = `c.deleted_at IS NULL AND c.enabled = TRUE AND c.bot_identity <> ''`
	officialFeishu  = `rtrim(trim(COALESCE(c.credentials ->> 'api_base_url', '')), '/') IN ('', '` + OfficialFeishuAPIOrigin + `')`
	eligibleChannel = activeChannel + ` AND c.platform = 'feishu' AND c.mode = 'websocket' AND ` + officialFeishu
	activeMember    = `SELECT 1 FROM tenant_members AS m WHERE m.status = 'active' AND m.deleted_at IS NULL`
	activeUser      = `u.is_active = TRUE AND u.deleted_at IS NULL`
	ownerMember     = `EXISTS (` + activeMember + ` AND m.tenant_id = a.tenant_id AND m.user_id = a.owner_user_id)
		AND EXISTS (SELECT 1 FROM users AS u WHERE u.id = a.owner_user_id AND ` + activeUser + `)`
)

// IsOfficialFeishuAPIOrigin 只为官方飞书来源开放个人数据；代理渠道仍可提供普通 IM 功能。
func IsOfficialFeishuAPIOrigin(endpoint string) bool {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	return endpoint == "" || endpoint == OfficialFeishuAPIOrigin
}

// Sender must come from the authenticated IM transport, not message content.
type Sender struct {
	TenantID                                   uint64
	ChannelID, Platform, BotIdentity, SenderID string
}

type PairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// webCaller 用于渠道绑定；账号级操作可以使用不带工作区的 webAccountCaller。
func webCaller(ctx context.Context) (types.Caller, error) {
	caller, err := webAccountCaller(ctx)
	if err != nil || caller.TenantID == 0 {
		return types.Caller{}, ErrForbidden
	}
	return caller, nil
}

func webAccountCaller(ctx context.Context) (types.Caller, error) {
	if types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return types.Caller{}, ErrForbidden
	}
	caller := types.CallerFromContext(ctx)
	principal, ok := types.PrincipalFromContext(ctx)
	if !ok || caller.UserID == "" || principal.Type != types.PrincipalWebUser ||
		principal.ID != caller.UserID || principal.ActingVia != "" {
		return types.Caller{}, ErrForbidden
	}
	return caller, nil
}

func requireActiveMember(db *gorm.DB, caller types.Caller) error {
	var active bool
	if err := db.Raw(`SELECT EXISTS (`+activeMember+` AND m.tenant_id = ? AND m.user_id = ?
		AND EXISTS (SELECT 1 FROM users AS u WHERE u.id = m.user_id AND `+activeUser+`))`,
		caller.TenantID, caller.UserID).Scan(&active).Error; err != nil {
		return err
	}
	if !active {
		return ErrForbidden
	}
	return nil
}

func (sender Sender) valid() bool {
	if sender.TenantID == 0 || sender.Platform != "feishu" {
		return false
	}
	for _, id := range []string{sender.ChannelID, sender.BotIdentity, sender.SenderID} {
		if id == "" || len(id) > 255 || strings.ContainsAny(id, "*\x00") || strings.IndexFunc(id, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return true
}

func codeHash(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}

// Issue replaces the caller's outstanding code for this channel only.
func (store *Store) Issue(ctx context.Context, channelID string) (PairingCode, error) {
	caller, err := webCaller(ctx)
	if err != nil {
		return PairingCode{}, err
	}
	db := store.db.WithContext(ctx)
	if err := requireActiveMember(db, caller); err != nil {
		return PairingCode{}, err
	}
	var secret [codeBytes]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return PairingCode{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(secret[:])
	expiresAt := time.Now().UTC().Add(codeTTL)
	lock := ""
	if db.Dialector.Name() == "postgres" {
		lock = " FOR SHARE OF c, u"
	}
	result := db.Exec(`INSERT INTO im_account_pairings
		(tenant_id, channel_id, owner_user_id, platform, bot_identity, code_hash, expires_at)
		SELECT c.tenant_id, c.id, u.id, c.platform, c.bot_identity, ?, ?
		FROM im_channels AS c JOIN users AS u ON u.id = ?
		WHERE c.tenant_id = ? AND c.id = ? AND `+eligibleChannel+` AND `+activeUser+`
		AND EXISTS (`+activeMember+` AND m.tenant_id = c.tenant_id AND m.user_id = u.id)`+lock+`
		ON CONFLICT (tenant_id, channel_id, owner_user_id) DO UPDATE SET
			platform = excluded.platform, bot_identity = excluded.bot_identity,
			code_hash = excluded.code_hash, expires_at = excluded.expires_at`,
		codeHash(code), expiresAt, caller.UserID, caller.TenantID, channelID)
	if result.Error != nil {
		return PairingCode{}, result.Error
	}
	if result.RowsAffected == 0 {
		return PairingCode{}, ErrNotFound
	}
	return PairingCode{Code: code, ExpiresAt: expiresAt}, nil
}

// Revoke removes only the caller's links and outstanding code, even if the
// channel is disabled or the caller's membership is no longer active.
func (store *Store) Revoke(ctx context.Context, channelID string) error {
	caller, err := webCaller(ctx)
	if err != nil {
		return err
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel := tx.Table("im_channels AS c").Select("c.id").
			Where("c.tenant_id = ? AND c.id = ? AND c.deleted_at IS NULL", caller.TenantID, channelID)
		postgres := tx.Dialector.Name() == "postgres"
		if postgres {
			if err := checkChannel(channel.Clauses(clause.Locking{Strength: "UPDATE"}), ErrNotFound); err != nil {
				return err
			}
		}
		if err := tx.Exec(`DELETE FROM im_account_pairings WHERE tenant_id = ? AND channel_id = ? AND owner_user_id = ?`,
			caller.TenantID, channelID, caller.UserID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM im_account_links WHERE tenant_id = ? AND channel_id = ? AND owner_user_id = ?`,
			caller.TenantID, channelID, caller.UserID).Error; err != nil {
			return err
		}
		if !postgres {
			return checkChannel(channel, ErrNotFound)
		}
		return nil
	})
}

// Status reports whether the caller is linked to the current bot, even if
// the channel no longer allows issuing or using links.
func (store *Store) Status(ctx context.Context, channelID string) (bool, error) {
	caller, err := webCaller(ctx)
	if err != nil {
		return false, err
	}
	db := store.db.WithContext(ctx)
	if err := requireActiveMember(db, caller); err != nil {
		return false, err
	}
	var linked bool
	result := db.Raw(`SELECT EXISTS (SELECT 1 FROM im_account_links AS a
		WHERE a.tenant_id = c.tenant_id AND a.channel_id = c.id AND a.owner_user_id = ?
		AND a.platform = c.platform AND a.bot_identity = c.bot_identity AND `+ownerMember+`
		AND (c.platform <> 'feishu' OR `+officialFeishu+`))
		FROM im_channels AS c WHERE c.tenant_id = ? AND c.id = ? AND c.deleted_at IS NULL`,
		caller.UserID, caller.TenantID, channelID).Scan(&linked)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, ErrNotFound
	}
	return linked, nil
}

func checkChannel(query *gorm.DB, missing error) error {
	var row struct{ ID string }
	err := query.Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return missing
	}
	return err
}

// Consume 只消费一次验证码；仅在原绑定者不再是活跃成员时允许重新绑定。
// 若原绑定者仍有效，拒绝转移但提交验证码的删除，避免冲突码再次使用。
func (store *Store) Consume(ctx context.Context, sender Sender, code string) error {
	if !sender.valid() || len(code) != base64.RawURLEncoding.EncodedLen(codeBytes) {
		return ErrInvalidCode
	}
	var conflict bool
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lockOwner := ""
		if tx.Dialector.Name() == "postgres" {
			channel := tx.Table("im_channels AS c").Select("c.id").Where(eligibleChannel).
				Where("c.tenant_id = ? AND c.id = ? AND c.platform = ? AND c.bot_identity = ?",
					sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity).
				Clauses(clause.Locking{Strength: "SHARE"})
			if err := checkChannel(channel, ErrInvalidCode); err != nil {
				return err
			}
			// 先锁住有效账号，再删除验证码，与停用事务的撤销顺序一致。
			lockOwner = ` AND EXISTS (SELECT 1 FROM users AS u WHERE u.id = a.owner_user_id AND ` + activeUser + ` FOR SHARE OF u)`
		}
		var owner string
		claim := tx.Raw(`DELETE FROM im_account_pairings AS a
			WHERE a.tenant_id = ? AND a.channel_id = ? AND a.platform = ? AND a.bot_identity = ?
			AND a.code_hash = ? AND a.expires_at > ? AND `+ownerMember+lockOwner+`
			AND EXISTS (SELECT 1 FROM im_channels AS c WHERE c.tenant_id = a.tenant_id AND c.id = a.channel_id
				AND c.platform = a.platform AND c.bot_identity = a.bot_identity AND `+eligibleChannel+`)
			RETURNING owner_user_id`, sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity,
			codeHash(code), time.Now().UTC()).Scan(&owner)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return ErrInvalidCode
		}
		result := tx.Exec(`INSERT INTO im_account_links (tenant_id, channel_id, platform, bot_identity, sender_id, owner_user_id)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (tenant_id, channel_id, platform, bot_identity, sender_id) DO UPDATE
			SET owner_user_id = excluded.owner_user_id WHERE im_account_links.owner_user_id = excluded.owner_user_id`,
			sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity, sender.SenderID, owner)
		if result.Error != nil || result.RowsAffected != 0 {
			return result.Error
		}

		// UPSERT 已锁住冲突的绑定行。PostgreSQL 复查成员资格时还要阻止成员写入，
		// 因为恢复成员可能是插入新行，无现有行可锁。SQLite 的 DELETE 已开启写事务。
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec(`LOCK TABLE tenant_members IN SHARE MODE`).Error; err != nil {
				return fmt.Errorf("lock workspace membership for binding reclaim: %w", err)
			}
		}
		if err := requireActiveMember(tx, types.Caller{TenantID: sender.TenantID, UserID: owner}); err != nil {
			if errors.Is(err, ErrForbidden) {
				return ErrInvalidCode
			}
			return err
		}
		result = tx.Exec(`UPDATE im_account_links AS a SET owner_user_id = ?
			WHERE a.tenant_id = ? AND a.channel_id = ? AND a.platform = ? AND a.bot_identity = ? AND a.sender_id = ?
			AND NOT (`+ownerMember+`)`,
			owner, sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity, sender.SenderID)
		conflict = result.RowsAffected == 0
		return result.Error
	})
	if err == nil && conflict {
		return ErrAlreadyLinked
	}
	return err
}

// Resolve returns the linked owner only for the current channel/bot and an
// active membership in that workspace.
func (store *Store) Resolve(ctx context.Context, sender Sender) (string, error) {
	if !sender.valid() {
		return "", ErrNotLinked
	}
	var owner string
	result := store.db.WithContext(ctx).Raw(`SELECT a.owner_user_id FROM im_account_links AS a
		JOIN im_channels AS c ON c.tenant_id = a.tenant_id AND c.id = a.channel_id
			AND c.platform = a.platform AND c.bot_identity = a.bot_identity
		WHERE a.tenant_id = ? AND a.channel_id = ? AND a.platform = ? AND a.bot_identity = ? AND a.sender_id = ?
		AND `+eligibleChannel+` AND `+ownerMember,
		sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity, sender.SenderID).Scan(&owner)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", ErrNotLinked
	}
	return owner, nil
}
