package imaccount

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	pushBatch             = 25
	MaxPushAttempts       = 5
	maxReminderCards      = 10
	reminderInterval      = time.Minute
	lastCardConfirmWindow = 24 * time.Hour
)

type PushDelivery struct {
	ID                  string
	Sender              `gorm:"embedded"`
	OwnerUserID         string
	SourceKey           string
	Content             string
	DueAt               time.Time
	Attempts            int
	ReminderSequence    int
	ReminderConfirmedAt *time.Time
}

func (PushDelivery) TableName() string { return "im_push_outbox" }

type PushRequest struct {
	TenantID    uint64
	OwnerUserID string
	// ChannelID 为空时投递到当前工作区下该账号的所有有效绑定。
	ChannelID           string
	SourceKey           string
	Content             string
	RequireConfirmation bool
	ReminderDetails     string
}

const reminderContentPrefix = "\nWeKnoraReminder:"

type reminderContent struct {
	Title   string `json:"title"`
	Details string `json:"details"`
}

func (delivery PushDelivery) ReminderText() (title, details string) {
	if encoded, ok := strings.CutPrefix(delivery.Content, reminderContentPrefix); ok {
		var card reminderContent
		if json.Unmarshal([]byte(encoded), &card) == nil && card.Title != "" {
			return card.Title, card.Details
		}
	}
	return delivery.Content, ""
}

func pushLinks(db *gorm.DB) *gorm.DB {
	return db.Table("im_account_links AS a").
		Joins(`JOIN im_channels AS c ON c.tenant_id = a.tenant_id AND c.id = a.channel_id
			AND c.platform = a.platform AND c.bot_identity = a.bot_identity`).
		Where(activeChannel).Where(ownerMember).
		Where("c.platform NOT IN ('feishu', 'lark') OR c.mode = 'websocket'").
		Where("c.platform <> 'feishu' OR " + officialFeishu)
}

// ReminderTenant 优先使用待办来源空间；只有唯一可用空间时才跨空间投递。
func ReminderTenant(db *gorm.DB, ownerUserID string, preferred uint64) (uint64, error) {
	var tenants []uint64
	err := pushLinks(db).Where("a.owner_user_id = ?", ownerUserID).
		Group("a.tenant_id").Order(clause.OrderBy{Expression: clause.Expr{
		SQL: "CASE WHEN a.tenant_id = ? THEN 0 ELSE 1 END", Vars: []any{preferred},
	}}).
		Limit(2).Pluck("a.tenant_id", &tenants).Error
	if err != nil || len(tenants) == 0 {
		return 0, err
	}
	if tenants[0] == preferred || len(tenants) == 1 {
		return tenants[0], nil
	}
	return 0, nil
}

func deliveryLink(db *gorm.DB) *gorm.DB {
	return pushLinks(db).Select("1").Where(`a.tenant_id = im_push_outbox.tenant_id
		AND a.channel_id = im_push_outbox.channel_id AND a.platform = im_push_outbox.platform
		AND a.bot_identity = im_push_outbox.bot_identity AND a.sender_id = im_push_outbox.sender_id
		AND a.owner_user_id = im_push_outbox.owner_user_id`)
}

// EnqueuePush 只为当前有效的私聊绑定建立投递记录；调用方可与产生提醒的业务操作共用事务。
func EnqueuePush(tx *gorm.DB, req PushRequest, dueAt time.Time) error {
	if req.TenantID == 0 || req.OwnerUserID == "" || req.SourceKey == "" || len(req.SourceKey) > 100 ||
		strings.TrimSpace(req.Content) == "" || len(req.Content) > 4096 || strings.ContainsRune(req.Content, 0) ||
		len(req.ReminderDetails) > 4096 || strings.ContainsRune(req.ReminderDetails, 0) ||
		(req.ReminderDetails != "" && !req.RequireConfirmation) {
		return errors.New("invalid IM push request")
	}
	content, err := encodePushContent(req.Content, req.ReminderDetails)
	if err != nil {
		return err
	}
	query := pushLinks(tx).Where("a.tenant_id = ? AND a.owner_user_id = ?", req.TenantID, req.OwnerUserID)
	if req.ChannelID != "" {
		query = query.Where("a.channel_id = ?", req.ChannelID)
	}
	if tx.Dialector.Name() == "postgres" {
		query = query.Clauses(clause.Locking{Strength: "KEY SHARE", Table: clause.Table{Name: "a"}})
	}
	var links []Sender
	err = query.Select("a.tenant_id, a.channel_id, a.platform, a.bot_identity, a.sender_id").Scan(&links).Error
	if err != nil {
		return err
	}
	if len(links) == 0 {
		return nil
	}
	deliveries := make([]PushDelivery, 0, len(links))
	for _, link := range links {
		delivery := PushDelivery{
			ID: uuid.NewString(), Sender: link, OwnerUserID: req.OwnerUserID, SourceKey: req.SourceKey,
			Content: content, DueAt: dueAt.UTC(),
		}
		if req.RequireConfirmation {
			delivery.ReminderSequence = 1
		}
		deliveries = append(deliveries, delivery)
	}
	return tx.CreateInBatches(&deliveries, pushBatch).Error
}

func encodePushContent(title, details string) (string, error) {
	if details == "" {
		return title, nil
	}
	encoded, err := json.Marshal(reminderContent{Title: title, Details: details})
	return reminderContentPrefix + string(encoded), err
}

// RefreshReminderPush 更新待发卡片正文，不重置重试次数或已送达卡片的确认状态。
func RefreshReminderPush(tx *gorm.DB, ownerUserID, sourceKey, title, details string) error {
	content, err := encodePushContent(title, details)
	if err != nil {
		return err
	}
	return tx.Model(&PushDelivery{}).
		Where("owner_user_id = ? AND source_key = ?", ownerUserID, sourceKey).
		Where("reminder_confirmed_at IS NULL AND reminder_sequence BETWEEN 1 AND ?", maxReminderCards).
		UpdateColumn("content", content).Error
}

func CancelPush(tx *gorm.DB, ownerUserID, sourceKey string) error {
	return tx.Where("owner_user_id = ? AND source_key = ?", ownerUserID, sourceKey).
		Delete(&PushDelivery{}).Error
}

func CancelPendingTodoPushes(tx *gorm.DB, ownerUserID string) error {
	return tx.Where("owner_user_id = ? AND source_key LIKE 'todo:%' AND reminder_confirmed_at IS NULL", ownerUserID).
		Delete(&PushDelivery{}).Error
}

func (store *Store) DuePushes(ctx context.Context, now time.Time) ([]PushDelivery, error) {
	return store.duePushes(store.db.WithContext(ctx), now)
}

// DueOwnedPushes excludes Feishu and Lark work for channels not led by this worker.
func (store *Store) DueOwnedPushes(
	ctx context.Context, now time.Time, ownedChannelIDs []string,
) ([]PushDelivery, error) {
	db := store.db.WithContext(ctx).
		Where("(platform NOT IN ('feishu', 'lark') OR channel_id IN ?)", ownedChannelIDs)
	return store.duePushes(db, now)
}

func (store *Store) duePushes(db *gorm.DB, now time.Time) ([]PushDelivery, error) {
	var deliveries []PushDelivery
	err := db.Where("reminder_confirmed_at IS NULL AND due_at <= ?", now.UTC()).
		Where("EXISTS (?)", deliveryLink(store.db)).Order("due_at, id").Limit(pushBatch).Find(&deliveries).Error
	return deliveries, err
}

// DiscardUnavailableWork removes due undeliverable pushes and retires their confirmed card updates.
// The database, not local adapter availability, determines which routes are invalid.
func (store *Store) DiscardUnavailableWork(ctx context.Context, now time.Time) error {
	db := store.db.WithContext(ctx)
	invalidLink := deliveryLink(db)
	err := db.Where("reminder_confirmed_at IS NULL AND due_at <= ? AND NOT EXISTS (?)", now.UTC(), invalidLink).
		Delete(&PushDelivery{}).Error
	if err != nil {
		return err
	}
	invalidDeliveries := db.Model(&PushDelivery{}).Select("id").
		Where("reminder_confirmed_at IS NOT NULL AND NOT EXISTS (?)", invalidLink)
	return db.Table("im_reminder_messages").Where("retry_at <= ? AND delivery_id IN (?)", now.UTC(), invalidDeliveries).
		UpdateColumn("retry_at", nil).Error
}

// ClaimPush 仅在序号和尝试次数仍匹配时领取工作；领取将 due_at 改为租约截止时间。
func (store *Store) ClaimPush(ctx context.Context, delivery *PushDelivery, now time.Time) (bool, error) {
	query := store.db.WithContext(ctx).Model(&PushDelivery{}).
		Where("id = ? AND reminder_sequence = ? AND attempts = ? AND reminder_confirmed_at IS NULL AND due_at <= ?",
			delivery.ID, delivery.ReminderSequence, delivery.Attempts, now.UTC()).
		Where("EXISTS (?)", deliveryLink(store.db))
	if delivery.ReminderSequence > maxReminderCards || delivery.Attempts >= MaxPushAttempts {
		return false, retirePush(query, delivery.ReminderSequence, now)
	}
	result := query.UpdateColumns(map[string]any{
		"attempts": gorm.Expr("attempts + 1"), "due_at": now.UTC().Add(time.Minute),
	})
	if result.RowsAffected == 1 {
		delivery.Attempts++
	}
	return result.RowsAffected == 1, result.Error
}

func (store *Store) CanPush(ctx context.Context, delivery PushDelivery) (bool, error) {
	var count int64
	err := store.claimedPush(ctx, delivery).Count(&count).Error
	return count != 0, err
}

// ClaimedPushContent 发送前以同一条查询复核授权并读取最新正文，不能发送取队列时的快照。
func (store *Store) ClaimedPushContent(ctx context.Context, delivery PushDelivery) (string, bool, error) {
	var content string
	result := store.claimedPush(ctx, delivery).Select("p.content").Scan(&content)
	return content, result.RowsAffected != 0, result.Error
}

func (store *Store) claimedPush(ctx context.Context, delivery PushDelivery) *gorm.DB {
	return pushLinks(store.db.WithContext(ctx)).
		Joins(`JOIN im_push_outbox AS p ON p.tenant_id = a.tenant_id AND p.channel_id = a.channel_id
			AND p.platform = a.platform AND p.bot_identity = a.bot_identity AND p.sender_id = a.sender_id
			AND p.owner_user_id = a.owner_user_id`).
		Where(`p.id = ? AND p.reminder_sequence = ? AND p.attempts = ?
			AND p.attempts > 0 AND p.reminder_confirmed_at IS NULL AND p.due_at > ?`,
			delivery.ID, delivery.ReminderSequence, delivery.Attempts, time.Now().UTC())
}

func (store *Store) FinishPush(ctx context.Context, delivery PushDelivery, now time.Time, sent, retry bool) error {
	// 发送期间收到确认，或租约被新工作进程领取后，旧进程不能覆盖新状态。
	query := store.db.WithContext(ctx).Model(&PushDelivery{}).
		Where("id = ? AND reminder_sequence = ? AND attempts = ? AND reminder_confirmed_at IS NULL",
			delivery.ID, delivery.ReminderSequence, delivery.Attempts)
	if sent && delivery.ReminderSequence > 0 {
		if delivery.ReminderSequence == maxReminderCards {
			return retirePush(query, delivery.ReminderSequence, now)
		}
		return query.UpdateColumns(map[string]any{
			"reminder_sequence": delivery.ReminderSequence + 1,
			"attempts":          0,
			"due_at":            now.UTC().Add(reminderInterval),
		}).Error
	}
	if !retry || delivery.Attempts >= MaxPushAttempts {
		return retirePush(query, delivery.ReminderSequence, now)
	}
	return query.UpdateColumn("due_at", now.UTC().Add(15*time.Second<<delivery.Attempts)).Error
}

func retirePush(query *gorm.DB, sequence int, now time.Time) error {
	// 序号大于 1 表示已有卡片送达。停止重发后清空正文，仅保留旧卡片的确认窗口。
	// 序号超过上限表示已经进入该窗口，到期后可直接删除。
	if sequence <= 1 || sequence > maxReminderCards {
		return query.Delete(&PushDelivery{}).Error
	}
	return query.UpdateColumns(map[string]any{
		"reminder_sequence": maxReminderCards + 1, "attempts": 0,
		"due_at": now.UTC().Add(lastCardConfirmWindow), "content": "",
	}).Error
}

// ConfirmReminder 先校验点击者仍是原私聊绑定的接收人，再确认同工作区、同账号、同来源的所有提醒投递。
func (store *Store) ConfirmReminder(ctx context.Context, sender Sender, reminderID string) (bool, error) {
	if _, err := uuid.Parse(reminderID); err != nil || !sender.valid() {
		return false, nil
	}
	db := store.db.WithContext(ctx)
	now := time.Now().UTC()
	clicked := pushLinks(db).Select("1").
		Joins(`JOIN im_push_outbox AS clicked ON clicked.tenant_id = a.tenant_id AND clicked.channel_id = a.channel_id
			AND clicked.platform = a.platform AND clicked.bot_identity = a.bot_identity
			AND clicked.sender_id = a.sender_id AND clicked.owner_user_id = a.owner_user_id`).
		Where(`clicked.id = ? AND clicked.tenant_id = ? AND clicked.channel_id = ? AND clicked.platform = ?
			AND clicked.bot_identity = ? AND clicked.sender_id = ? AND clicked.reminder_sequence > 0`,
			reminderID, sender.TenantID, sender.ChannelID, sender.Platform, sender.BotIdentity, sender.SenderID).
		Where(`(clicked.reminder_sequence > 1 OR clicked.attempts > 0)
			AND (clicked.reminder_sequence <= ? OR clicked.due_at > ? OR clicked.reminder_confirmed_at IS NOT NULL)`,
			maxReminderCards, now).
		Where(`clicked.tenant_id = im_push_outbox.tenant_id AND clicked.owner_user_id = im_push_outbox.owner_user_id
			AND clicked.source_key = im_push_outbox.source_key`)
	result := db.Model(&PushDelivery{}).
		Where("tenant_id = ? AND reminder_sequence > 0 AND EXISTS (?)", sender.TenantID, clicked).
		UpdateColumns(map[string]any{
			"reminder_confirmed_at": gorm.Expr("COALESCE(reminder_confirmed_at, ?)", now), "content": "",
		})
	return result.RowsAffected > 0, result.Error
}

func ReminderConfirmedAt(db *gorm.DB, tenantID uint64, ownerUserID, sourceKey string) (*time.Time, error) {
	var receipt PushDelivery
	query := db.Select("reminder_confirmed_at").Where(
		"owner_user_id = ? AND source_key = ? AND reminder_confirmed_at IS NOT NULL", ownerUserID, sourceKey)
	if tenantID != 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	err := query.Order("reminder_confirmed_at DESC").Take(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return receipt.ReminderConfirmedAt, err
}
