package repository

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type messageSuggestionRepository struct {
	db *gorm.DB
}

func NewMessageSuggestionRepository(db *gorm.DB) interfaces.MessageSuggestionRepository {
	return &messageSuggestionRepository{db: db}
}

func (r *messageSuggestionRepository) GetByCacheKey(
	ctx context.Context,
	tenantID uint64,
	assistantMessageID string,
	placement string,
	configHash string,
	locale string,
) (*types.MessageSuggestionSet, error) {
	var set types.MessageSuggestionSet
	err := r.db.WithContext(ctx).
		Where(
			"tenant_id = ? AND assistant_message_id = ? AND placement = ? AND config_hash = ? AND locale = ?",
			tenantID, assistantMessageID, placement, configHash, locale,
		).
		First(&set).Error
	if err != nil {
		return nil, err
	}
	return &set, nil
}

func (r *messageSuggestionRepository) GetByID(
	ctx context.Context,
	tenantID uint64,
	sessionID string,
	id string,
) (*types.MessageSuggestionSet, error) {
	var set types.MessageSuggestionSet
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND session_id = ?", id, tenantID, sessionID).
		First(&set).Error
	if err != nil {
		return nil, err
	}
	return &set, nil
}

// AcquireGeneration 只在取得生成资格的短事务内锁定会话和消息，防止清理后又插入建议。
// 顺序与会话写入一致；模型调用在事务外执行。
func (r *messageSuggestionRepository) AcquireGeneration(
	ctx context.Context, candidate *types.MessageSuggestionSet, regenerate bool,
) (*types.MessageSuggestionSet, bool, error) {
	var set *types.MessageSuggestionSet
	var acquired bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "SHARE"}
		if err := tx.Clauses(lock).Select("id").Where("id = ? AND tenant_id = ?",
			candidate.SessionID, candidate.TenantID).Take(&types.Session{}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(lock).Select("id").Where("session_id = ? AND id = ?",
			candidate.SessionID, candidate.AssistantMessageID).Take(&types.Message{}).Error; err != nil {
			return err
		}
		var err error
		set, acquired, err = (&messageSuggestionRepository{db: tx}).acquire(ctx, candidate, regenerate)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return set, acquired, nil
}

func (r *messageSuggestionRepository) acquire(
	ctx context.Context,
	candidate *types.MessageSuggestionSet,
	regenerate bool,
) (*types.MessageSuggestionSet, bool, error) {
	// PostgreSQL 时间精度为微秒，回写时使用同一精度的租约标识。
	now := time.Now().UTC().Truncate(time.Microsecond)
	leaseUntil := now.Add(3 * time.Minute)
	candidate.Status = types.SuggestionStatusGenerating
	candidate.LeaseUntil = &leaseUntil
	candidate.Questions = types.SuggestionItems{}

	result := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(candidate)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected == 1 {
		return candidate, true, nil
	}

	existing, err := r.GetByCacheKey(
		ctx,
		candidate.TenantID,
		candidate.AssistantMessageID,
		candidate.Placement,
		candidate.ConfigHash,
		candidate.Locale,
	)
	if err != nil {
		return nil, false, err
	}
	if existing.Status == types.SuggestionStatusReady && !regenerate {
		return existing, false, nil
	}
	if existing.Status == types.SuggestionStatusSuppressed && !regenerate {
		return existing, false, nil
	}
	if existing.Status == types.SuggestionStatusGenerating && existing.LeaseUntil != nil && existing.LeaseUntil.After(now) {
		return existing, false, nil
	}

	query := r.db.WithContext(ctx).Model(&types.MessageSuggestionSet{}).
		Where("id = ?", existing.ID).
		Where("status <> ? OR lease_until IS NULL OR lease_until <= ?", types.SuggestionStatusGenerating, now)
	if existing.Status == types.SuggestionStatusReady && regenerate {
		query = r.db.WithContext(ctx).Model(&types.MessageSuggestionSet{}).
			Where("id = ? AND status = ?", existing.ID, types.SuggestionStatusReady)
	}
	updates := map[string]interface{}{
		"status":             types.SuggestionStatusGenerating,
		"lease_until":        leaseUntil,
		"suppression_reason": "",
		"questions":          types.SuggestionItems{},
		"error_code":         "",
		"generated_at":       nil,
		"updated_at":         now,
	}
	result = query.Updates(updates)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected == 0 {
		current, getErr := r.GetByCacheKey(
			ctx,
			candidate.TenantID,
			candidate.AssistantMessageID,
			candidate.Placement,
			candidate.ConfigHash,
			candidate.Locale,
		)
		return current, false, getErr
	}
	existing.Status = types.SuggestionStatusGenerating
	existing.LeaseUntil = &leaseUntil
	existing.Questions = types.SuggestionItems{}
	return existing, true, nil
}

// FinishGeneration 不用 Save：它在更新零行时会重新插入，导致已删除的建议复活。
func (r *messageSuggestionRepository) FinishGeneration(ctx context.Context, set *types.MessageSuggestionSet) error {
	if set == nil || set.LeaseUntil == nil || set.ID == "" {
		return errors.New("missing suggestion generation lease")
	}
	result := r.db.WithContext(ctx).Model(&types.MessageSuggestionSet{}).
		Where("id = ? AND tenant_id = ? AND session_id = ? AND assistant_message_id = ?",
			set.ID, set.TenantID, set.SessionID, set.AssistantMessageID).
		Where("status = ? AND lease_until = ? AND lease_until > ?",
			types.SuggestionStatusGenerating, *set.LeaseUntil, time.Now().UTC()).
		Updates(map[string]any{
			"status": set.Status, "lease_until": nil, "questions": set.Questions,
			"generated_at": set.GeneratedAt, "model_id": set.ModelID, "latency_ms": set.LatencyMs,
			"prompt_tokens": set.PromptTokens, "completion_tokens": set.CompletionTokens,
			"suppression_reason": set.SuppressionReason, "error_code": set.ErrorCode,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	set.LeaseUntil = nil
	return nil
}

func (r *messageSuggestionRepository) CreateEvent(
	ctx context.Context,
	event *types.MessageSuggestionEvent,
) error {
	return r.db.WithContext(ctx).Create(event).Error
}

// 为 SQLite 的 999 个绑定参数上限预留租户和会话条件。
const suggestionDeleteBatchSize = 900

// DeleteByMessageIDs 单删与回退共用按消息限定的清理，避免在回退锁内逐条访问数据库。
func (r *messageSuggestionRepository) DeleteByMessageIDs(
	ctx context.Context,
	tenantID uint64,
	sessionID string,
	messageIDs []string,
) error {
	var err error
	for batch := range slices.Chunk(messageIDs, suggestionDeleteBatchSize) {
		result := r.db.WithContext(ctx).
			Where("tenant_id = ? AND session_id = ? AND assistant_message_id IN ?", tenantID, sessionID, batch).
			Delete(&types.MessageSuggestionSet{})
		err = errors.Join(err, result.Error)
	}
	return err
}

// DeleteBySessionIDs 按租户批量清理；单批失败不阻止其他已提交会话的清理。
func (r *messageSuggestionRepository) DeleteBySessionIDs(
	ctx context.Context, tenantID uint64, sessionIDs []string,
) error {
	var err error
	for batch := range slices.Chunk(sessionIDs, suggestionDeleteBatchSize) {
		result := r.db.WithContext(ctx).
			Where("tenant_id = ? AND session_id IN ?", tenantID, batch).
			Delete(&types.MessageSuggestionSet{})
		err = errors.Join(err, result.Error)
	}
	return err
}
