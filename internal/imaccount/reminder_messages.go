package imaccount

import (
	"context"
	"time"

	"gorm.io/gorm"
)

type ReminderMessage struct {
	DeliveryID string
	MessageID  string
	Attempts   int
	Sender     `gorm:"embedded"`
}

// RecordReminderMessage 保存实际送达的卡片消息 ID。发送重试可能返回同一 ID，重复记录不重置更新状态。
func (store *Store) RecordReminderMessage(ctx context.Context, deliveryID, messageID string, now time.Time) error {
	return store.db.WithContext(ctx).Exec(`INSERT INTO im_reminder_messages (delivery_id, message_id, retry_at)
		SELECT id, ?, ? FROM im_push_outbox WHERE id = ? ON CONFLICT (delivery_id, message_id) DO NOTHING`,
		messageID, now.UTC(), deliveryID).Error
}

// DueReminderMessages 仅处理当前工作进程可更新的渠道，给平台直接渲染回调响应预留几秒。
func (store *Store) DueReminderMessages(
	ctx context.Context, now time.Time, channelIDs []string,
) ([]ReminderMessage, error) {
	var messages []ReminderMessage
	err := pushLinks(store.db.WithContext(ctx)).
		Joins(`JOIN im_push_outbox p ON p.tenant_id = a.tenant_id AND p.channel_id = a.channel_id
			AND p.platform = a.platform AND p.bot_identity = a.bot_identity
			AND p.sender_id = a.sender_id AND p.owner_user_id = a.owner_user_id`).
		Joins("JOIN im_reminder_messages r ON r.delivery_id = p.id").
		Where("p.channel_id IN ?", channelIDs).
		Where("p.reminder_confirmed_at <= ? AND r.retry_at <= ?", now.UTC().Add(-4*time.Second), now.UTC()).
		Select(`r.delivery_id, r.message_id, r.attempts, p.tenant_id, p.channel_id,
			p.platform, p.bot_identity, p.sender_id`).
		Order("r.retry_at, r.delivery_id, r.message_id").Limit(pushBatch).Scan(&messages).Error
	return messages, err
}

func (store *Store) reminderMessageQuery(ctx context.Context, message ReminderMessage, attempts int) *gorm.DB {
	db := store.db.WithContext(ctx)
	delivery := db.Model(&PushDelivery{}).Select("1").
		Where("im_push_outbox.id = im_reminder_messages.delivery_id AND reminder_confirmed_at IS NOT NULL").
		Where("EXISTS (?)", deliveryLink(store.db))
	return db.Table("im_reminder_messages").
		Where("delivery_id = ? AND message_id = ? AND attempts = ?", message.DeliveryID, message.MessageID, attempts).
		Where("EXISTS (?)", delivery)
}

func (store *Store) ClaimReminderMessage(ctx context.Context, message ReminderMessage, now time.Time) (bool, error) {
	query := store.reminderMessageQuery(ctx, message, message.Attempts).Where("retry_at <= ?", now.UTC())
	if message.Attempts >= MaxPushAttempts {
		return false, query.UpdateColumn("retry_at", nil).Error
	}
	result := query.UpdateColumns(map[string]any{
		"attempts": gorm.Expr("attempts + 1"), "retry_at": now.UTC().Add(time.Minute),
	})
	return result.RowsAffected == 1, result.Error
}

// CanSyncReminderMessage 在加载适配器后复核卡片更新的租约和接收人授权。
func (store *Store) CanSyncReminderMessage(ctx context.Context, message ReminderMessage, now time.Time) (bool, error) {
	var count int64
	err := store.reminderMessageQuery(ctx, message, message.Attempts+1).
		Where("retry_at > ?", now.UTC()).Count(&count).Error
	return count != 0, err
}

func (store *Store) FinishReminderMessage(
	ctx context.Context, message ReminderMessage, now time.Time, retry bool,
) error {
	// retry_at 为空表示同步完成或不再重试；只允许持有该次领取记录的工作进程更新。
	var next *time.Time
	if retry && message.Attempts+1 < MaxPushAttempts {
		retryAt := now.UTC().Add(30 * time.Second << message.Attempts)
		next = &retryAt
	}
	return store.db.WithContext(ctx).Table("im_reminder_messages").
		Where("delivery_id = ? AND message_id = ? AND attempts = ?", message.DeliveryID, message.MessageID,
			message.Attempts+1).
		UpdateColumn("retry_at", next).Error
}
