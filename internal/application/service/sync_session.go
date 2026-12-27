package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	commonv1 "github.com/Tencent/WeKnora/internal/gen/weknora/common/v1"
	"github.com/Tencent/WeKnora/internal/realtime"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *syncService) onSessionCreated(ctx context.Context, data event.SessionEventData) error {
	return s.publishSessions(ctx, commonv1.ResourceAction_RESOURCE_ACTION_CREATED, []event.SessionEventData{data})
}

func (s *syncService) onSessionUpdated(ctx context.Context, data event.SessionEventData) error {
	// 置顶和最近活跃时间不递增内容版本。只在网络通知里用零版本要求回查。
	if data.OrderOnly && data.Version > 0 {
		data.Version = 0
	}
	return s.publishSessions(ctx, commonv1.ResourceAction_RESOURCE_ACTION_UPDATED, []event.SessionEventData{data})
}

func (s *syncService) onSessionsDeleted(ctx context.Context, rows []event.SessionEventData) error {
	return s.publishSessions(ctx, commonv1.ResourceAction_RESOURCE_ACTION_DELETED, rows)
}

// 每批限于一个租户下的同一所有者。只复查一次成员资格，不跨批缓存授权。
// 网页侧栏依赖服务端筛选和排序，通知仅携带资源引用，不下发会话实体。
func (s *syncService) publishSessions(
	ctx context.Context, action commonv1.ResourceAction, rows []event.SessionEventData,
) error {
	if len(rows) == 0 || rows[0].TenantID == 0 || strings.TrimSpace(rows[0].OwnerID) == "" {
		return nil
	}
	target := realtime.Target{AccountID: rows[0].OwnerID, TenantID: rows[0].TenantID}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var authorized bool
	var sendErr error
	for _, row := range rows {
		if row.Source != types.AuthSourceWeb || row.TenantID != target.TenantID || row.OwnerID != target.AccountID {
			continue
		}
		if strings.TrimSpace(row.SessionID) == "" || row.Version < 0 {
			sendErr = errors.New("同步会话引用无效")
			continue
		}
		if !authorized {
			allowed, err := realtime.CanViewTenant(ctx, s.members, target.AccountID, target.TenantID)
			if err != nil || !allowed {
				return err
			}
			authorized = true
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.publisher.Publish(ctx, target, &commonv1.ResourceChanged{
			ResourceType: "session",
			Resource:     &commonv1.ResourceRef{Id: row.SessionID, Version: row.Version},
			Action:       action,
		})
		if err != nil {
			sendErr = err
		}
	}
	return sendErr
}
