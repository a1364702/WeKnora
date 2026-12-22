package realtime

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/centrifugal/centrifuge"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	realtimev1 "github.com/Tencent/WeKnora/internal/gen/weknora/realtime/v1"
)

// Target 只用于服务端路由，不进入事件正文。
type Target struct {
	TenantID  uint64 // 仅向正在访问该租户的本人连接发送，零值用于账号级消息。
	AccountID string // 已核权的接收账号，由服务端确定，不能直接使用客户端输入。
}

// Publisher 向在线连接发布已经提交的变化，不提供离线回放。
type Publisher struct {
	node *centrifuge.Node // 与账号连接共享同一节点及其生命周期。
}

// NewPublisher 将业务发布入口绑定到当前实时节点。
func NewPublisher(node *centrifuge.Node) *Publisher {
	return &Publisher{node: node}
}

// Publish 向指定账号的所有在线端发送同一条业务消息。投递失败不应重做业务写入。
func (p *Publisher) Publish(ctx context.Context, target Target, message proto.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(target.AccountID) == "" {
		return errors.New("realtime: missing target account")
	}
	if message == nil || !message.ProtoReflect().IsValid() {
		return errors.New("realtime: missing event payload")
	}

	payload, err := anypb.New(message)
	if err != nil {
		return err
	}
	data, err := proto.Marshal(&realtimev1.Event{
		EventId:    uuid.NewString(),
		OccurredAt: timestamppb.Now(),
		Payload:    payload,
	})
	if err != nil {
		return err
	}

	_, err = p.node.Publish(target.channel(), data)
	return err
}

func (t Target) channel() string {
	channel := "account:" + t.AccountID
	if t.TenantID != 0 {
		channel += ":tenant:" + strconv.FormatUint(t.TenantID, 10)
	}
	return channel
}
