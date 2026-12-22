package event

import (
	"context"

	"github.com/Tencent/WeKnora/internal/logger"
)

// Resource 记录原件提交后的归属和版本，不能用发起请求的身份代替。
type Resource struct {
	TenantID uint64
	OwnerID  string
	Type     string
	ID       string
	Version  int64 // 0 提示回查，正数供业务按同一资源的版本去重，负数无效。
}

// ResourceChange 只携带可公开的字段名，不向观察者共享业务实体。
type ResourceChange struct {
	Resource
	Fields []string
}

// ResourceSource 将业务事件映射为可通知所有者的变化。业务规则不允许通知时，Resolve 返回 false。
type ResourceSource struct {
	Created EventType
	Updated EventType
	Deleted EventType
	Resolve func(context.Context, Event) (ResourceChange, bool, error)
}

// EmitAfterCommit 等待所有观察者处理完毕。请求取消或个别观察者失败不影响已提交的写入。
func (eb *EventBus) EmitAfterCommit(ctx context.Context, e Event) {
	if eb == nil || !eb.HasHandlers(e.Type) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err := eb.EmitAndWait(ctx, e); err != nil {
		logger.Warnf(ctx, "Resource observer failed after commit (%s): %v", e.Type, err)
	}
}
