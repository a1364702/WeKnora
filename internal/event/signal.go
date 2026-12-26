package event

import (
	"context"
	"fmt"
	"reflect"
)

type Signal[T any] struct {
	bus       *EventBus
	EventType EventType
}

type signalBinder interface {
	bind(bus *EventBus, eventType EventType)
}

func (s *Signal[T]) bind(bus *EventBus, eventType EventType) {
	s.bus = bus
	s.EventType = eventType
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

func (s *Signal[T]) Emit(ctx context.Context, data T) error {
	e := NewEvent(s.EventType, data)
	return s.bus.Emit(ctx, e)
}

// EmitAfterCommit 发布数据库提交成功后的业务事件。
func (s *Signal[T]) EmitAfterCommit(ctx context.Context, data T) {
	e := NewEvent(s.EventType, data)
	s.bus.EmitAfterCommit(ctx, e)
}

func (s *Signal[T]) On(handler func(context.Context, T) error) {
	s.bus.On(s.EventType, func(ctx context.Context, e Event) error {
		data, ok := e.Data.(T)
		if !ok {
			return fmt.Errorf("事件 %s 数据类型错误", e.Type)
		}

		return handler(ctx, data)
	})
}
