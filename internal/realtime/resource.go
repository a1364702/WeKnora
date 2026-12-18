package realtime

import (
	"context"
	"errors"
	"strings"

	commonv1 "github.com/Tencent/WeKnora/internal/gen/weknora/common/v1"
)

// Resource 描述一次私有资源写入的提交结果，不要求业务实体依赖通信协议。
type Resource struct {
	OwnerID string // 原件所有账号，不能用代为操作的账号替代。
	Type    string // 与客户端约定的资源类型，例如 session。
	ID      string // 原件的稳定标识。
	Version int64  // 本次提交后的版本，从 1 开始。
}

// Created 在新资源提交后通知所有者。
func (p *Publisher) Created(ctx context.Context, resource Resource) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_CREATED, nil)
}

// Updated 仅发送可公开的变更字段名，省略时提示重新读取完整资源。
func (p *Publisher) Updated(ctx context.Context, resource Resource, fields ...string) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_UPDATED, fields)
}

// Deleted 使用删除前的归属和删除后的版本，避免再次查询已删除的行。
func (p *Publisher) Deleted(ctx context.Context, resource Resource) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_DELETED, nil)
}

func (p *Publisher) publishChange(ctx context.Context, resource Resource, action commonv1.ResourceAction, fields []string) error {
	if strings.TrimSpace(resource.Type) == "" || strings.TrimSpace(resource.ID) == "" || resource.Version < 1 {
		return errors.New("realtime: invalid resource reference")
	}
	return p.Publish(ctx, Target{AccountID: resource.OwnerID}, &commonv1.ResourceChanged{
		ResourceType:  resource.Type,
		Resource:      &commonv1.ResourceRef{Id: resource.ID, Version: resource.Version},
		Action:        action,
		ChangedFields: fields,
	})
}
