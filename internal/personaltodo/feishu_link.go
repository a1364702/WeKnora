package personaltodo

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
	ErrFeishuInvalidPairingCode = errors.New("invalid or expired Feishu pairing code")
	ErrFeishuAlreadyLinked      = errors.New("Feishu sender is already linked to another owner")
	ErrFeishuNotLinked          = errors.New("Feishu sender is not linked to an active workspace member")
)

type FeishuSender struct {
	TenantID  uint64
	ChannelID string
	SenderID  string
}

func (sender FeishuSender) valid() bool {
	for _, id := range []string{sender.ChannelID, sender.SenderID} {
		if id == "" || len(id) > 255 || strings.ContainsAny(id, "*\x00") || strings.IndexFunc(id, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return sender.TenantID != 0
}

type feishuAccessKey struct{}

func (svc *Service) WithFeishuAccess(ctx context.Context, sender FeishuSender) context.Context {
	return context.WithValue(ctx, feishuAccessKey{}, sender)
}

func FeishuAccessFromContext(ctx context.Context) (FeishuSender, bool) {
	sender, ok := ctx.Value(feishuAccessKey{}).(FeishuSender)
	return sender, ok
}

type FeishuPairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

type feishuPairing struct {
	TenantID    uint64 `gorm:"primaryKey;autoIncrement:false"`
	OwnerUserID string `gorm:"primaryKey"`
	CodeHash    string
	ExpiresAt   time.Time
}

func (feishuPairing) TableName() string { return "personal_todo_feishu_pairings" }

type feishuLink struct {
	TenantID    uint64 `gorm:"primaryKey;autoIncrement:false"`
	ChannelID   string `gorm:"primaryKey"`
	SenderID    string `gorm:"primaryKey"`
	OwnerUserID string
}

func (feishuLink) TableName() string { return "personal_todo_feishu_links" }

func feishuWebOwner(ctx context.Context) (uint64, string, error) {
	principal, ok := types.PrincipalFromContext(ctx)
	_, viaFeishu := FeishuAccessFromContext(ctx)
	caller := types.CallerFromContext(ctx)
	if !ok || viaFeishu || caller.TenantID == 0 || caller.UserID == "" ||
		principal.Type != types.PrincipalWebUser || principal.ID != caller.UserID || principal.ActingVia != "" ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return 0, "", ErrForbidden
	}
	return caller.TenantID, caller.UserID, nil
}

func feishuActiveMember(table string) string {
	return `EXISTS (SELECT 1 FROM tenant_members AS m WHERE m.tenant_id = ` + table + `.tenant_id
		AND m.user_id = ` + table + `.owner_user_id AND m.status = ? AND m.deleted_at IS NULL)`
}

func feishuCodeHash(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}

func (svc *Service) IssueFeishuPairingCode(ctx context.Context) (FeishuPairingCode, error) {
	tenantID, owner, err := feishuWebOwner(ctx)
	if err != nil {
		return FeishuPairingCode{}, err
	}
	db := svc.db.WithContext(ctx)
	var active int64
	if err := db.Model(&types.TenantMember{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND deleted_at IS NULL",
		tenantID, owner, types.TenantMemberStatusActive).Count(&active).Error; err != nil {
		return FeishuPairingCode{}, err
	}
	if active == 0 {
		return FeishuPairingCode{}, ErrForbidden
	}
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return FeishuPairingCode{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(secret[:])
	expiresAt := svc.now().UTC().Add(10 * time.Minute)
	err = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "owner_user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"code_hash", "expires_at"}),
	}).Create(&feishuPairing{TenantID: tenantID, OwnerUserID: owner, CodeHash: feishuCodeHash(code), ExpiresAt: expiresAt}).Error
	if err != nil {
		return FeishuPairingCode{}, err
	}
	return FeishuPairingCode{Code: code, ExpiresAt: expiresAt}, nil
}

func (svc *Service) ConsumeFeishuPairingCode(ctx context.Context, sender FeishuSender, code string) error {
	if !sender.valid() || len(code) != base64.RawURLEncoding.EncodedLen(24) {
		return ErrFeishuInvalidPairingCode
	}
	var conflict bool
	err := svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pairing feishuPairing
		claim := tx.Where("tenant_id = ? AND code_hash = ? AND expires_at > ?", sender.TenantID, feishuCodeHash(code), svc.now().UTC()).
			Where(feishuActiveMember(pairing.TableName()), types.TenantMemberStatusActive).
			Clauses(clause.Returning{Columns: []clause.Column{{Name: "owner_user_id"}}}).Delete(&pairing)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return ErrFeishuInvalidPairingCode
		}
		link := feishuLink{TenantID: sender.TenantID, ChannelID: sender.ChannelID, SenderID: sender.SenderID, OwnerUserID: pairing.OwnerUserID}
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "channel_id"}, {Name: "sender_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"owner_user_id"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
				SQL: "personal_todo_feishu_links.owner_user_id = excluded.owner_user_id",
			}}},
		}).Create(&link)
		conflict = result.Error == nil && result.RowsAffected == 0
		return result.Error
	})
	if err == nil && conflict {
		return ErrFeishuAlreadyLinked
	}
	return err
}

func (svc *Service) LookupFeishuOwner(ctx context.Context, sender FeishuSender) (string, error) {
	if !sender.valid() {
		return "", ErrFeishuNotLinked
	}
	var link feishuLink
	err := svc.db.WithContext(ctx).Select("owner_user_id").
		Where("tenant_id = ? AND channel_id = ? AND sender_id = ?", sender.TenantID, sender.ChannelID, sender.SenderID).
		Where(feishuActiveMember(link.TableName()), types.TenantMemberStatusActive).
		Take(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrFeishuNotLinked
	}
	return link.OwnerUserID, err
}

func (svc *Service) RevokeFeishuLinks(ctx context.Context) error {
	tenantID, owner, err := feishuWebOwner(ctx)
	if err != nil {
		return err
	}
	return svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND owner_user_id = ?", tenantID, owner).Delete(&feishuPairing{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND owner_user_id = ?", tenantID, owner).Delete(&feishuLink{}).Error
	})
}
