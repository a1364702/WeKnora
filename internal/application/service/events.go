package service

// RegisterEvents 按实际服务类型识别订阅者，业务接口只需暴露业务方法。
func RegisterEvents(instance any) {
	if subscriber, ok := instance.(interface{ registerEvents() }); ok {
		subscriber.registerEvents()
	}
}
