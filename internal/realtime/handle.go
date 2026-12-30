package realtime

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	syncv1 "github.com/Tencent/WeKnora/internal/gen/weknora/sync/v1"
)

// Delivery 表示业务已核权并裁剪好的一条在线通知。
type Delivery struct {
	Target  Target        // 服务端确定的接收账号及可选租户。
	Message proto.Message // 仅包含该目标有权接收的协议字段。
}

// Handle 把业务回调适配成 Signal.On 的处理函数。核权与整批发送共用两秒预算；
// 回调失败时禁止发送，即使它同时返回了部分结果。
func Handle[T any](
	publisher *Publisher,
	prepare func(context.Context, T) ([]Delivery, error),
) func(context.Context, T) error {
	return func(ctx context.Context, data T) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		if err := ctx.Err(); err != nil {
			return err
		}
		deliveries, err := prepare(ctx, data)
		if err != nil {
			return err
		}

		return publisher.deliver(ctx, deliveries)
	}
}

// 单条发送失败不影响其他通知，取消后停止整个批次。
func (p *Publisher) deliver(ctx context.Context, deliveries []Delivery) error {
	var failures []error
	for _, delivery := range deliveries {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}

		if err := p.Publish(ctx, delivery.Target, delivery.Message); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Invalidate 为 Handle 构造一条回查通知。业务负责校验 Key 的具体字段及目标权限。
func Invalidate(target Target, key proto.Message, version int64) ([]Delivery, error) {
	if key == nil || !key.ProtoReflect().IsValid() || version < 0 {
		return nil, errors.New("失效通知缺少有效定位键或版本无效")
	}

	packed, err := anypb.New(key)
	if err != nil {
		return nil, err
	}

	return []Delivery{{
		Target:  target,
		Message: &syncv1.Invalidation{Target: packed, Version: version},
	}}, nil
}
