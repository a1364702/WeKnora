package realtime

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/event"
	commonv1 "github.com/Tencent/WeKnora/internal/gen/weknora/common/v1"
)

// Resource 与业务事件共用同一份提交结果。
type Resource = event.Resource

// Created 在新资源提交后通知所有者。
func (p *Publisher) Created(ctx context.Context, resource Resource) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_CREATED, nil)
}

// Updated 仅发送可公开的变更字段名，省略时提示重新读取完整资源。
func (p *Publisher) Updated(ctx context.Context, resource Resource, fields ...string) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_UPDATED, fields)
}

// Deleted 按删除前的归属通知所有者，可携带删除后的版本。
func (p *Publisher) Deleted(ctx context.Context, resource Resource) error {
	return p.publishChange(ctx, resource, commonv1.ResourceAction_RESOURCE_ACTION_DELETED, nil)
}

func (p *Publisher) publishChange(
	ctx context.Context, resource Resource, action commonv1.ResourceAction, fields []string,
) error {
	if strings.TrimSpace(resource.Type) == "" || strings.TrimSpace(resource.ID) == "" || resource.Version < 0 {
		return errors.New("realtime: invalid resource reference")
	}
	return p.Publish(
		ctx,
		Target{AccountID: resource.OwnerID, TenantID: resource.TenantID},
		&commonv1.ResourceChanged{
			ResourceType:  resource.Type,
			Resource:      &commonv1.ResourceRef{Id: resource.ID, Version: resource.Version},
			Action:        action,
			ChangedFields: fields,
		},
	)
}
