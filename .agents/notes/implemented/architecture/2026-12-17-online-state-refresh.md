# Agent Note: 在线变化提示回查，不为设备维护回放进度

Status: implemented

## Problem

手机离线时，电脑可能先建后删一个会话，也可能连续改名。恢复时侧栏需要的是仍可访问的最终列表，而不是每个中间状态。

## Decision

[同步基线](../../../../docs/design/personal-assistant/08-decisions/004-sync-strategy.md)将业务表作为当前状态的依据。网页可先查列表，不用等待长连接；[账号连接](2026-12-18-centrifuge-resource-notifications.md)就绪或重连后，[列表模块](../../../../frontend/src/composables/useWebSessionList.ts)重查已加载页，暂缓处理初始化期间的变化。此顺序替代基线中必须等连接再首查的要求。

## Alternatives considered

**[持久化每次变化并按游标补收](../../rejected/architecture/2026-12-15-sync-event-store.md)。** 需要维护历史、保留期和补收位置；侧栏仍需按最新权限校准。`3bdd76c` 确定当前状态恢复，`0b3c906` 移除未实现的存储骨架。

## Consequences

首屏不依赖实时服务。离线期间的中间状态不可重放，重查成本随已加载页数上升；连接未断却漏收时不能只靠重连修复。不适用于必须执行的任务、审计或有序回答片段。[双端发现](../../proposed/feature/2026-12-15-web-session-discovery.md)还需要生产投递和端到端验证。
