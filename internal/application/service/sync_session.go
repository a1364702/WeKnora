package service

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/event"
	sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/realtime"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *syncService) sessionInfo(ctx context.Context, data event.SessionEventData) ([]realtime.Delivery, error) {
	target, allowed, err := s.authorizeSession(ctx, data.SessionScope)
	if err != nil || !allowed {
		return nil, err
	}

	// 置顶和最近活跃时间不递增内容版本。只在网络通知里用零版本要求回查。
	if data.OrderOnly && data.Version > 0 {
		data.Version = 0
	}

	key := &sessionv1.SessionInfoKey{SessionId: data.SessionID}
	return realtime.Invalidate(target, key, data.Version)
}

// 已提交的删除要逐条通知，供客户端立即拦截迟到的分页和创建回执。
func (s *syncService) sessionsDeleted(
	ctx context.Context, rows []event.SessionEventData,
) ([]realtime.Delivery, error) {
	visible, err := filterDeletedSessions(ctx, rows)
	if err != nil || len(visible) == 0 {
		return nil, err
	}

	// 已逐条核对归属，只需为同一所有者复查一次成员资格。
	target, allowed, err := s.authorizeSession(ctx, visible[0].SessionScope)
	if err != nil || !allowed {
		return nil, err
	}

	deliveries := make([]realtime.Delivery, 0, len(visible))
	for _, row := range visible {
		message := &sessionv1.SessionDeleted{
			Key:     &sessionv1.SessionInfoKey{SessionId: row.SessionID},
			Version: row.Version,
		}
		deliveries = append(deliveries, realtime.Delivery{Target: target, Message: message})
	}
	return deliveries, nil
}

// 运行状态使用本轮消息标识和独立版本，不参与会话摘要的排序与版本判断。
func (s *syncService) sessionRunStatusUpdate(
	ctx context.Context, data event.SessionRunEventData,
) ([]realtime.Delivery, error) {
	target, allowed, err := s.authorizeSession(ctx, data.SessionScope)
	if err != nil || !allowed {
		return nil, err
	}

	_, known := sessionv1.SessionRunStatus_name[int32(data.Status)]
	if !known || data.Status == sessionv1.SessionRunStatus_SESSION_RUN_STATUS_UNSPECIFIED {
		return nil, errors.New("同步会话运行状态无效")
	}
	if strings.TrimSpace(data.AssistantMessageID) == "" || data.Revision < 0 {
		return nil, errors.New("同步会话助手消息 ID 或版本无效")
	}

	message := &sessionv1.SessionRunState{
		SessionId:          data.SessionID,
		UserMessageId:      data.UserMessageID,
		AssistantMessageId: data.AssistantMessageID,
		Status:             data.Status,
		Revision:           data.Revision,
	}
	return []realtime.Delivery{{Target: target, Message: message}}, nil
}

// authorizeSession 只允许普通网页会话的实际所有者在所属租户内接收通知。
func (s *syncService) authorizeSession(ctx context.Context, scope event.SessionScope) (realtime.Target, bool, error) {
	if scope.Source != types.AuthSourceWeb || scope.TenantID == 0 || strings.TrimSpace(scope.OwnerID) == "" {
		return realtime.Target{}, false, nil
	}

	if strings.TrimSpace(scope.SessionID) == "" {
		return realtime.Target{}, false, errors.New("同步会话 ID 为空")
	}

	allowed, err := realtime.CanViewTenant(ctx, s.members, scope.OwnerID, scope.TenantID)
	if err != nil || !allowed {
		return realtime.Target{}, false, err
	}
	return realtime.Target{AccountID: scope.OwnerID, TenantID: scope.TenantID}, true, nil
}

// 删除按首条记录确定批次归属，不能让其他账号或租户共享该批次的授权结果。
func filterDeletedSessions(ctx context.Context, rows []event.SessionEventData) ([]event.SessionEventData, error) {
	if len(rows) == 0 || rows[0].TenantID == 0 || strings.TrimSpace(rows[0].OwnerID) == "" {
		return nil, nil
	}

	owner := rows[0].SessionScope
	visible := make([]event.SessionEventData, 0, len(rows))
	invalid := 0
	for _, row := range rows {
		if row.Source != types.AuthSourceWeb || row.TenantID != owner.TenantID || row.OwnerID != owner.OwnerID {
			continue
		}
		if strings.TrimSpace(row.SessionID) == "" || row.Version < 0 {
			invalid++
			continue
		}
		visible = append(visible, row)
	}

	if invalid == 0 {
		return visible, nil
	}
	if len(visible) == 0 {
		return nil, errors.New("同步会话 ID 或版本无效")
	}

	logger.Warnf(ctx, "已跳过 %d 条 ID 或版本无效的会话通知", invalid)
	return visible, nil
}
