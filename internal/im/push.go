package im

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const accountPushPollInterval = 5 * time.Second

type accountReminderConfirmerKey struct{}

// AccountReminderConfirmer 使用适配器已认证的接收人确认提醒；回调数据不能指定接收人身份。
type AccountReminderConfirmer func(ctx context.Context, recipientID, reminderID string) (bool, error)

// AccountReminderConfirmerFromContext returns the channel's reminder callback, if configured.
func AccountReminderConfirmerFromContext(ctx context.Context) AccountReminderConfirmer {
	confirm, _ := ctx.Value(accountReminderConfirmerKey{}).(AccountReminderConfirmer)
	return confirm
}

// StartAccountPushWorker processes due IM work until ctx is cancelled.
func (s *Service) StartAccountPushWorker(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(accountPushPollInterval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.deliverAccountPushes(ctx); err != nil && ctx.Err() == nil {
				logger.Warnf(ctx, "[IM] Process push outbox: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

func (s *Service) deliverAccountPushes(ctx context.Context) error {
	now := time.Now()
	cleanupErr := s.accounts.DiscardUnavailableWork(ctx, now)
	if cleanupErr != nil {
		cleanupErr = fmt.Errorf("discard unavailable push work: %w", cleanupErr)
	}
	owned, cards, err := s.accountPushChannels(ctx)
	if err != nil {
		return errors.Join(cleanupErr, fmt.Errorf("list push channel leaders: %w", err))
	}
	var deliveries []imaccount.PushDelivery
	if s.redis == nil {
		deliveries, err = s.accounts.DuePushes(ctx, now)
	} else {
		deliveries, err = s.accounts.DueOwnedPushes(ctx, now, owned)
	}
	if err != nil {
		err = fmt.Errorf("list due pushes: %w", err)
	}
	failures := []error{cleanupErr, err}
	for _, delivery := range deliveries {
		if ctx.Err() != nil {
			break
		}
		if err := s.deliverAccountPush(ctx, delivery); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(append(failures, s.syncConfirmedReminderMessages(ctx, cards))...)
}

func (s *Service) accountPushChannels(ctx context.Context) (owned, cards []string, err error) {
	// 有本地适配器不等于仍持有长连接租约；按当前领导权过滤后再取数据库批次。
	s.mu.RLock()
	var candidates []string
	cardChannels := make(map[string]bool)
	for id, state := range s.channels {
		_, supportsCards := state.Adapter.(AccountReminderSender)
		if s.redis != nil && (state.Channel.Platform == "feishu" || state.Channel.Platform == "lark") {
			candidates = append(candidates, id)
			cardChannels[id] = supportsCards
		} else if supportsCards {
			cards = append(cards, id)
		}
	}
	s.mu.RUnlock()
	if len(candidates) == 0 {
		return owned, cards, nil
	}
	keys := make([]string, len(candidates))
	for index, id := range candidates {
		keys[index] = RedisKeyLeader + id
	}
	leaders, err := s.redis.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, cards, err
	}
	for index, leader := range leaders {
		if leader == s.instanceID {
			id := candidates[index]
			owned = append(owned, id)
			if cardChannels[id] {
				cards = append(cards, id)
			}
		}
	}
	return owned, cards, nil
}

func (s *Service) ownsAccountPushChannel(ctx context.Context, sender imaccount.Sender) (bool, error) {
	if s.redis == nil || (sender.Platform != "feishu" && sender.Platform != "lark") {
		return true, nil
	}
	leader, err := s.redis.Get(ctx, RedisKeyLeader+sender.ChannelID).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return leader == s.instanceID, err
}

func (s *Service) deliverAccountPush(ctx context.Context, delivery imaccount.PushDelivery) error {
	owned, err := s.ownsAccountPushChannel(ctx, delivery.Sender)
	if err != nil {
		return fmt.Errorf("check push channel leader: %w", err)
	}
	if !owned {
		return nil
	}
	claimed, err := s.accounts.ClaimPush(ctx, &delivery, time.Now())
	if err != nil {
		return fmt.Errorf("claim push: %w", err)
	}
	if !claimed {
		return nil
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	sent, retry, failure := s.sendAccountPush(sendCtx, delivery)
	cancel()
	if failure != "" && ctx.Err() == nil {
		logger.Warnf(ctx, "[IM] Account push failed: platform=%s sequence=%d attempt=%d retryable=%t reason=%s",
			delivery.Platform, delivery.ReminderSequence, delivery.Attempts, retry, failure)
	}
	if err := s.accounts.FinishPush(ctx, delivery, time.Now(), sent, retry); err != nil {
		return fmt.Errorf("finish push: %w", err)
	}
	return nil
}

// sendAccountPush 返回投递结果和固定的失败原因，不把接收人、消息正文或请求 URL 带入日志。
func (s *Service) sendAccountPush(
	ctx context.Context,
	delivery imaccount.PushDelivery,
) (sent, retry bool, failure string) {
	allowed, err := s.accounts.CanPush(ctx, delivery)
	if err != nil {
		return false, true, "check claimed push"
	}
	if !allowed {
		return false, false, "claim or binding no longer valid"
	}

	adapter, channel, err := s.EnsureChannelAdapter(delivery.ChannelID)
	if err != nil {
		retry := !errors.Is(err, ErrChannelDisabled) && !errors.Is(err, gorm.ErrRecordNotFound)
		return false, retry, "resolve channel adapter"
	}
	if !matchesAccountPushChannel(channel, delivery.Sender) {
		return false, false, "channel identity changed"
	}

	// 适配器初始化期间绑定、成员资格或租约都可能失效，发送前必须再次校验。
	content, allowed, err := s.accounts.ClaimedPushContent(ctx, delivery)
	if err != nil {
		return false, true, "recheck claimed push"
	}
	if !allowed {
		return false, false, "claim or binding no longer valid"
	}
	delivery.Content = content

	if delivery.ReminderSequence > 0 {
		sender, ok := adapter.(AccountReminderSender)
		if !ok {
			return false, false, "adapter does not support reminder cards"
		}
		// 同一序号重试复用平台去重键；下一张卡片使用新键，但回调仍指向同一提醒。
		messageKey := delivery.ID + ":" + strconv.Itoa(delivery.ReminderSequence)
		messageID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(messageKey)).String()
		title, details := delivery.ReminderText()
		remoteID, err := sender.SendAccountReminder(ctx, delivery.SenderID, messageID, delivery.ID, title, details)
		if err != nil {
			return false, true, "send reminder card"
		}
		if err := s.accounts.RecordReminderMessage(ctx, delivery.ID, remoteID, time.Now()); err != nil {
			return false, true, "record sent reminder card"
		}
	} else {
		sender, ok := adapter.(AccountPushSender)
		if !ok {
			return false, false, "adapter does not support account push"
		}
		if err := sender.SendAccountPush(ctx, delivery.SenderID, delivery.ID, delivery.Content); err != nil {
			return false, true, "send private message"
		}
	}
	return true, false, ""
}

func matchesAccountPushChannel(channel *IMChannel, sender imaccount.Sender) bool {
	if channel == nil || channel.TenantID != sender.TenantID || channel.Platform != sender.Platform ||
		channel.BotIdentity != sender.BotIdentity {
		return false
	}
	if channel.Platform == string(PlatformFeishu) {
		creds, err := ParseCredentials(channel.Credentials)
		return err == nil && imaccount.IsOfficialFeishuAPIOrigin(GetString(creds, "api_base_url"))
	}
	return true
}

func (s *Service) syncConfirmedReminderMessages(ctx context.Context, channelIDs []string) error {
	if len(channelIDs) == 0 {
		return nil
	}
	messages, err := s.accounts.DueReminderMessages(ctx, time.Now(), channelIDs)
	if err != nil {
		return fmt.Errorf("list due reminder card updates: %w", err)
	}
	var failures []error
	for _, message := range messages {
		if ctx.Err() != nil {
			break
		}
		owned, err := s.ownsAccountPushChannel(ctx, message.Sender)
		if err != nil {
			failures = append(failures, fmt.Errorf("check reminder card channel leader: %w", err))
			continue
		}
		if !owned {
			continue
		}
		claimed, err := s.accounts.ClaimReminderMessage(ctx, message, time.Now())
		if err != nil {
			failures = append(failures, fmt.Errorf("claim reminder card update: %w", err))
			continue
		}
		if !claimed {
			continue
		}
		adapter, channel, err := s.EnsureChannelAdapter(message.ChannelID)
		updater, supported := adapter.(AccountReminderSender)
		failure := "resolve channel adapter"
		if err == nil && supported && matchesAccountPushChannel(channel, message.Sender) {
			var allowed bool
			allowed, err = s.accounts.CanSyncReminderMessage(ctx, message, time.Now())
			failure = "recheck reminder card update"
			if err == nil && allowed {
				updateCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				err = updater.MarkAccountReminderConfirmed(updateCtx, message.MessageID)
				cancel()
				failure = "update reminder card"
			}
		}
		retry := err != nil && !errors.Is(err, ErrChannelDisabled) && !errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && ctx.Err() == nil {
			logger.Warnf(ctx, "[IM] Reminder card update failed: platform=%s attempt=%d retryable=%t reason=%s",
				message.Platform, message.Attempts+1, retry, failure)
		}
		if finishErr := s.accounts.FinishReminderMessage(ctx, message, time.Now(), retry); finishErr != nil {
			failures = append(failures, fmt.Errorf("finish reminder card update: %w", finishErr))
		}
	}
	return errors.Join(failures...)
}
