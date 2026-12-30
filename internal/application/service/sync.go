package service

import (
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/realtime"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type syncService struct {
	events    event.Events                   // 应用级信号目录，只订阅明确允许同步的事件。
	members   interfaces.TenantMemberService // 发送前复查接收者的当前租户权限。
	publisher *realtime.Publisher            // 投递已裁剪的通知，不负责业务授权。
}

// NewSyncService 由容器统一绑定各模块的在线同步，不参与业务写入或离线重放。
func NewSyncService(
	events event.Events,
	members interfaces.TenantMemberService,
	publisher *realtime.Publisher,
) *syncService {
	return &syncService{events: events, members: members, publisher: publisher}
}

func (s *syncService) registerEvents() {
	info := realtime.Handle(s.publisher, s.sessionInfo)
	deleted := realtime.Handle(s.publisher, s.sessionsDeleted)
	runState := realtime.Handle(s.publisher, s.sessionRunStatusUpdate)

	s.events.Session.Created.On(info)
	s.events.Session.Updated.On(info)
	s.events.Session.Deleted.On(deleted)
	s.events.Session.RunStatusChanged.On(runState)
}
