package imaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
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

	eligibleChannel = `c.deleted_at IS NULL AND c.enabled = TRUE AND c.platform = 'feishu'
		AND c.mode = 'websocket' AND c.bot_identity <> ''`
	activeMember = `SELECT 1 FROM tenant_members AS m WHERE m.status = 'active' AND m.deleted_at IS NULL`
	ownerMember  = `EXISTS (` + activeMember + ` AND m.tenant_id = a.tenant_id AND m.user_id = a.owner_user_id)`
)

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

func webCaller(ctx context.Context) (types.Caller, error) {
	if types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return types.Caller{}, ErrForbidden
	}
	caller := types.CallerFromContext(ctx)
	principal, ok := types.PrincipalFromContext(ctx)
	if !ok || caller.TenantID == 0 || caller.UserID == "" || principal.Type != types.PrincipalWebUser ||
		principal.ID != caller.UserID || principal.ActingVia != "" {
		return types.Caller{}, ErrForbidden
	}
	return caller, nil
}

func requireActiveMember(db *gorm.DB, caller types.Caller) error {
	var active bool
	if err := db.Raw(`SELECT EXISTS (`+activeMember+` AND m.tenant_id = ? AND m.user_id = ?)`,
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
		lock = " FOR SHARE OF c"
	}
	result := db.Exec(`INSERT INTO im_account_pairings
		(tenant_id, channel_id, owner_user_id, platform, bot_identity, code_hash, expires_at)
		SELECT c.tenant_id, c.id, ?, c.platform, c.bot_identity, ?, ? FROM im_channels AS c
		WHERE c.tenant_id = ? AND c.id = ? AND `+eligibleChannel+`
		AND EXISTS (`+activeMember+` AND m.tenant_id = c.tenant_id AND m.user_id = ?)`+lock+`
		ON CONFLICT (tenant_id, channel_id, owner_user_id) DO UPDATE SET
			platform = excluded.platform, bot_identity = excluded.bot_identity,
			code_hash = excluded.code_hash, expires_at = excluded.expires_at`,
		caller.UserID, codeHash(code), expiresAt, caller.TenantID, channelID, caller.UserID)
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
		AND a.platform = c.platform AND a.bot_identity = c.bot_identity AND `+ownerMember+`)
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

// Consume claims the code once and links the sender without transferring an
// existing link from another account. A conflicting claim burns the code.
func (store *Store) Consume(ctx context.Context, sender Sender, code string) error {
	if !sender.valid() || len(code) != base64.RawURLEncoding.EncodedLen(codeBytes) {
		return ErrInvalidCode
	}
	var conflict bool
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			channel := tx.Table("im_channels AS c").Select("c.id").Where(eligibleChannel).
				Where("c.tenant_id = ? AND c.id = ? AND c.platform = ? AND c.bot_identity = ?",
					sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity).
				Clauses(clause.Locking{Strength: "SHARE"})
			if err := checkChannel(channel, ErrInvalidCode); err != nil {
				return err
			}
		}
		var owner string
		claim := tx.Raw(`DELETE FROM im_account_pairings AS a
			WHERE a.tenant_id = ? AND a.channel_id = ? AND a.platform = ? AND a.bot_identity = ?
			AND a.code_hash = ? AND a.expires_at > ? AND `+ownerMember+`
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
