package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CreateOnce 在租户和本人范围内占用创建请求号。只从已校验的网页创建字段重建回执，
// 不复制调用方附带的其他状态，也不把会话后续的修改带回首次响应。
func (r *sessionRepository) CreateOnce(
	ctx context.Context, session *types.Session, requestID string,
) (*types.Session, bool, error) {
	if session == nil || session.TenantID == 0 || strings.TrimSpace(session.UserID) == "" ||
		session.OwnerAuthSource != types.AuthSourceWeb || session.Kind != "" || session.DeletedAt.Valid ||
		types.SessionRequiresAdminConsoleRead(session, session.IMPlatform) {
		return nil, false, apperrors.ErrSessionNotFound
	}

	// 固定字段顺序和 JSON 边界，避免拼接歧义；回执表不再保存标题、描述或目录明文。
	params, err := json.Marshal([4]string{session.Kind, session.Title, session.Description, session.HostWorkspaceDir})
	if err != nil {
		return nil, false, err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(params))
	created := &types.Session{
		TenantID:         session.TenantID,
		UserID:           session.UserID,
		OwnerAuthSource:  session.OwnerAuthSource,
		Kind:             session.Kind,
		Title:            session.Title,
		Description:      session.Description,
		HostWorkspaceDir: session.HostWorkspaceDir,
		Version:          1,
	}
	var inserted bool
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 首条语句即写入，避免 SQLite 并发读账号后升级写锁。占位失败或账号已删时整笔回滚。
		claim := tx.Exec(`INSERT INTO session_create_requests (tenant_id, user_id, client_request_id)
			VALUES (?, ?, ?) ON CONFLICT (tenant_id, user_id, client_request_id) DO NOTHING`,
			created.TenantID, created.UserID, requestID)
		if claim.Error != nil {
			return claim.Error
		}
		if err := lockLiveWebUser(tx, created.UserID); err != nil {
			if errors.Is(err, errWebUserDeleted) {
				return apperrors.ErrSessionNotFound
			}
			return err
		}

		// 数据库的 LIKE 规则与 Go 前缀判断不完全相同。首次写回和重放都要求实际记录
		// 可在本人网页列表中看到，不能沿用旧会话对空归属的兼容条件。
		visible := tx.Table("sessions AS s").
			Joins("LEFT JOIN im_channel_sessions ics ON ics.session_id = s.id").
			Where("s.tenant_id = ? AND s.user_id = ?", created.TenantID, created.UserID).
			Where("s.deleted_at IS NULL AND s.kind = '' AND s.owner_auth_source = ?", types.AuthSourceWeb).
			Where("s.description NOT LIKE ?", types.SkillMaintenanceSessionMarker+"%").
			Where(webSessionPredicate, webSessionPredicateArgs()...)
		if claim.RowsAffected == 0 {
			return replaySessionCreate(visible, created, requestID, hash)
		}

		// 两端均能无损保存微秒，首次响应与数据库读回的时区、精度一致。
		created.CreatedAt = tx.NowFunc().UTC().Truncate(time.Microsecond)
		created.UpdatedAt = created.CreatedAt
		write := tx.Create(created)
		if write.Error != nil {
			return write.Error
		}
		if write.RowsAffected != 1 {
			return errors.New("session was not inserted")
		}
		result := tx.Table("session_create_requests").
			Where("tenant_id = ? AND user_id = ? AND client_request_id = ?", created.TenantID, created.UserID, requestID).
			Where("EXISTS (?)", visible.Select("1").Where("s.id = ?", created.ID)).
			UpdateColumns(map[string]any{"session_id": created.ID, "request_hash": hash, "created_at": created.CreatedAt})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return apperrors.ErrSessionNotFound
		}
		inserted = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return created, inserted, nil
}

func replaySessionCreate(visible *gorm.DB, created *types.Session, requestID, hash string) error {
	// 只锁会话，不锁外连接的 IM 行。先核实现有权限，再比较参数，避免冲突泄露不可见会话。
	var originalHash string
	err := visible.
		Select("r.session_id, r.created_at, r.request_hash").
		Joins("JOIN session_create_requests AS r ON r.session_id = s.id AND r.tenant_id = s.tenant_id AND r.user_id = s.user_id").
		Where("r.client_request_id = ?", requestID).
		Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "s"}}).
		Row().Scan(&created.ID, &created.CreatedAt, &originalHash)
	if errors.Is(err, sql.ErrNoRows) {
		return apperrors.ErrSessionNotFound
	}
	if err != nil {
		return err
	}
	if originalHash != hash {
		return apperrors.ErrSessionCreateConflict
	}
	created.CreatedAt = created.CreatedAt.UTC()
	created.UpdatedAt = created.CreatedAt
	return nil
}
