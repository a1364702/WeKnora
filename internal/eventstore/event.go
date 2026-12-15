package eventstore

import (
	"encoding/json"
	"time"
)

const (
	ScopeWorkspace ScopeType = "workspace" // 工作空间
	ScopeSession   ScopeType = "session"   // 会话
)

const (
	DeliveryInvalidate DeliveryMode = "invalidate" // 通知对象变化
	DeliverySnapshot   DeliveryMode = "snapshot"   // 完整对象快照
	DeliveryPatch      DeliveryMode = "patch"      // 部分字段变化
	DeliveryDelta      DeliveryMode = "delta"      // 流式增量内容
)

const (
	VisibilityPrivate   VisibilityType = "private"   // 仅资源所属用户
	VisibilityWorkspace VisibilityType = "workspace" // 工作空间成员
	VisibilityResource  VisibilityType = "resource"  // 按资源权限判断
)

const (
	ResourceSession       ResourceType = "session"
	ResourceMessage       ResourceType = "message"
	ResourceProject       ResourceType = "project"
	ResourceDevice        ResourceType = "device"
	ResourceKnowledgeBase ResourceType = "knowledge_base"
)

// EventType 业务事件类型。
type EventType string

// ScopeType 事件流所属范围。
type ScopeType string

// ResourceType 业务资源类型。
type ResourceType string

// DeliveryMode 事件数据投递方式。
type DeliveryMode string

// VisibilityType 事件可见范围。
type VisibilityType string

// StreamScope 标识事件所属的事件流。
type StreamScope struct {
	Type ScopeType // 范围类型
	ID   string    // 范围ID
}

// EventSubject 标识发生变化的业务对象。
type EventSubject struct {
	Type    ResourceType `json:"type"`              // 资源类型
	ID      string       `json:"id"`                // 资源ID
	Version int64        `json:"version,omitempty"` // 对象版本
}

// Event 描述一次业务变化。
type Event struct {
	// 事件基本信息
	ID            string    `json:"event_id"`       // 事件唯一ID
	Seq           int64     `json:"-"`              // 当前事件流内的序号
	Type          EventType `json:"type"`           // 业务事件类型
	SchemaVersion int       `json:"schema_version"` // 事件格式版本
	OperationID   string    `json:"-"`              // 关联同一次业务操作
	OccurredAt    time.Time `json:"occurred_at"`    // 事件发生时间

	// 事件归属和可见范围
	TenantID   uint64         `json:"-"` // 所属工作空间
	UserID     string         `json:"-"` // 资源所属用户
	Visibility VisibilityType `json:"-"` // 事件可见范围

	// 事件关联对象
	Scope   StreamScope  `json:"-"`       // 所属事件流
	Subject EventSubject `json:"subject"` // 发生变化的对象

	// 事件投递内容
	DeliveryMode DeliveryMode    `json:"delivery_mode"`  // 数据投递方式
	Data         json.RawMessage `json:"data,omitempty"` // 业务数据
}
