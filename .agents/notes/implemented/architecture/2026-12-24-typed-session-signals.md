# Agent Note: 会话写入方发出强类型信号，订阅方负责后续处理

Status: implemented

## Problem

删除会话与清空消息都要清理建议。让每个写入方直接依赖建议仓储会重复清理规则；订阅如果取决于服务首次被请求，后台写入可能先于监听器运行。

## Decision

`bbe07c2`、`e7fb5fc`、`b3bd7b2` 将[会话信号](../../../../internal/event/session.go)绑定到统一总线。写入方在提交成功后发布，所有者取自实际记录。[容器](../../../../internal/container/events.go)在启动后台工作和 HTTP 入口前集中绑定订阅。[建议服务](../../../../internal/application/service/message_suggestion_events.go)自行处理删除和清空消息。

## Alternatives considered

**由会话及消息服务直接清理。** 业务依赖沿每条写路径扩散。**在内部更新事件携带字段新旧值或网络资源对象。** 已有用例只需要标识，绑定网络格式还会混淆业务事实和可对外披露的字段。

## Consequences

订阅者彼此独立，但发布方等待处理完成，失败记录日志，不保证持久重试。信号没有来源和版本，接到[账号通知](2026-12-18-centrifuge-resource-notifications.md)前仍要确认可见性，尤其是删除前的范围。`37e785e` 的旧适配在 `bbe07c2` 被移除是[待恢复的接入](../../proposed/feature/2026-12-15-web-session-discovery.md)，不是取消双端同步的决定。
