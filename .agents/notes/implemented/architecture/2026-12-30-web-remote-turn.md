# Agent Note: 网页按助手消息 ID 跟随远端回答

Status: implemented

## Problem

另一页已打开会话时没有导航动作，仅加载历史无法发现新回答。开始与结束也可能在一次界面刷新之前到达。

## Decision

按 [S09](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/09-streaming.md)，让当前网页同步记住共享运行标记中的待接助手 ID，空闲时读取最近一页，核对会话访问代次后再合并对应轮次。历史恢复与远端跟随共用一次 GET 续流入口。

## Alternatives considered

直接触发整页历史恢复会根据最后一条未完成记录选流，也会更新分页状态。仅跟随通知指定的助手 ID 可以保留已有历史，避免接错另一轮。

## Consequences

主动停止的投递顺序见[单轮停止处理](2026-12-30-web-stop-turn.md)。

旁观端只观察，不重复提交原问题或代答页面操作。漏收时由[网页重连回查](2026-12-31-web-turn-recovery.md)补齐历史并发现本机活跃回答。目标超出最新页和跨进程恢复仍见[跨设备运行恢复](../../proposed/architecture/2026-12-15-cross-device-session-runs.md)。双浏览器真实联动待验证。

## Verification

[聊天页用例](../../../../frontend/src/views/chat/sessionLoad.test.ts)覆盖切换、快速完成和重复通知。[消息处理用例](../../../../frontend/src/composables/useChatStreamHandler.integration.test.ts)覆盖历史合并和回答回放。
