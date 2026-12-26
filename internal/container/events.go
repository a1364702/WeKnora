package container

import (
	"fmt"
	"reflect"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/event"
	"go.uber.org/dig"
)

// appContainer 收集直接依赖事件目录的业务服务，实例的创建和复用仍由 Dig 管理。
type appContainer struct {
	*dig.Container
	eventServices []reflect.Type
	eventsBound   bool
}

func (c *appContainer) Provide(constructor any, opts ...dig.ProvideOption) error {
	if err := c.Container.Provide(constructor, opts...); err != nil {
		return err
	}
	t := reflect.TypeOf(constructor)
	for i := range t.NumIn() {
		if t.In(i) != reflect.TypeFor[event.Events]() {
			continue
		}
		if c.eventsBound {
			return fmt.Errorf("依赖事件的服务 %s 须在启动后台任务前提供", t.Out(0))
		}
		if len(opts) > 0 || t.NumOut() > 2 || (t.NumOut() == 2 && t.Out(1) != reflect.TypeFor[error]()) {
			return fmt.Errorf("事件服务须提供单个未命名实例，可附带 error：%s", t)
		}
		c.eventServices = append(c.eventServices, t.Out(0))
		break
	}
	return nil
}

// 启动工作线程前一次性解析这些服务，避免订阅时机取决于首次 HTTP 请求。
func (c *appContainer) bindEvents() error {
	c.eventsBound = true
	if len(c.eventServices) == 0 {
		return nil
	}
	inputs := reflect.FuncOf(c.eventServices, nil, false)
	bind := reflect.MakeFunc(inputs, func(instances []reflect.Value) []reflect.Value {
		for _, instance := range instances {
			service.RegisterEvents(instance.Interface())
		}
		return nil
	})
	if err := c.Invoke(bind.Interface()); err != nil {
		return err
	}
	c.eventServices = nil
	return nil
}
