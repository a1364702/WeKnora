package event

import (
	"context"
	"fmt"
	"reflect"
)

// Signal 将载荷类型和目录中的 wk_event 标签绑定，调用方无需传递事件名。
type Signal[T any] struct {
	bus       *EventBus // 由 NewEvents 注入的应用级总线。
	eventType EventType // 仅在绑定时取自字段标签。
}

type signalBinder interface {
	bind(bus *EventBus, eventType EventType)
}

func (s *Signal[T]) bind(bus *EventBus, eventType EventType) {
	s.bus = bus
	s.eventType = eventType
}

func bindSignals(bus *EventBus, group any) error {
	value := reflect.ValueOf(group).Elem()
	typ := value.Type()

	for i := 0; i < value.Type().NumField(); i++ {
		field := value.Field(i)
		info := typ.Field(i)

		if !info.IsExported() {
			continue
		}

		ptr := field.Addr().Interface()

		if signal, ok := ptr.(signalBinder); ok {
			name := info.Tag.Get("wk_event")
			if name == "" {
				return fmt.Errorf("事件 %s 缺少 wk_event 标签", info.Name)
			}

			signal.bind(bus, EventType(name))
			continue
		}

		if field.Kind() == reflect.Struct {
			if err := bindSignals(bus, ptr); err != nil {
				return err
			}

			continue
		}

		return fmt.Errorf("无效的事件字段 %s", info.Name)
	}

	return nil
}

// Emit 遵循绑定总线的投递模式，应用容器默认使用同步总线。
func (s *Signal[T]) Emit(ctx context.Context, data T) error {
	return s.bus.Emit(ctx, NewEvent(s.eventType, data))
}

// EmitAfterCommit 发布数据库提交成功后的业务事件。
func (s *Signal[T]) EmitAfterCommit(ctx context.Context, data T) {
	s.bus.EmitAfterCommit(ctx, NewEvent(s.eventType, data))
}

// On 在分发时校验载荷，避免把类型不匹配的数据交给业务处理器。
func (s *Signal[T]) On(handler func(context.Context, T) error) {
	s.bus.On(s.eventType, func(ctx context.Context, e Event) error {
		data, ok := e.Data.(T)
		if !ok {
			return fmt.Errorf("事件 %s 数据类型错误", e.Type)
		}

		return handler(ctx, data)
	})
}
