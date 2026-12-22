package realtime

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// RegisterResourceObserver 在应用总线上注册一次，只向当前租户的资源所有者投递。
func RegisterResourceObserver(
	bus *event.EventBus,
	publisher *Publisher,
	members interfaces.TenantMemberService,
	source event.ResourceSource,
) {
	onChange := func(ctx context.Context, e event.Event) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		change, ok, err := source.Resolve(ctx, e)
		if err != nil || !ok || change.OwnerID == "" || change.TenantID == 0 {
			return err
		}
		// 发布时复查成员资格，防止撤权后的旧连接继续收到变化。
		allowed, err := canViewTenant(ctx, members, change.OwnerID, change.TenantID)
		if err != nil || !allowed {
			return err
		}
		switch e.Type {
		case source.Created:
			return publisher.Created(ctx, change.Resource)
		case source.Updated:
			return publisher.Updated(ctx, change.Resource, change.Fields...)
		case source.Deleted:
			return publisher.Deleted(ctx, change.Resource)
		}
		return nil
	}

	bus.On(source.Created, onChange)
	bus.On(source.Updated, onChange)
	bus.On(source.Deleted, onChange)
}
