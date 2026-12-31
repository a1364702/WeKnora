# Agent Note: 网页重连从消息最新页发现本机回答

Status: implemented

## Problem

浏览器休眠可能错过整轮开始与结束。旧的未完成消息可能属于等待确认或已经中断的执行，仅读取最后一条占位无法判断是否应接流。

## Decision

普通网页会话在[在线按轮跟随](2026-12-30-web-remote-turn.md)之外，使用[消息最新页](../../../../docs/design/personal-assistant/05-engineering/03-api-contract.md)核对内容和活跃助手 ID。会话服务按已核实的账号、租户和会话登记本进程正在输出的快答或 Agent，按每次登记的独立引用清理。同一助手批准后再次运行，旧执行退出也不能清掉它。读取结果还必须通过消息历史授权并命中本页可接续的记录。

网页收到连接就绪或唤醒信号后按 [S10](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/10-recovery.md) 回查。单轮跟随与历史核对共用待读目标，已在接流时延后。读取失败保留可见消息；失去读取权限时隐藏。SSE 只用 GET 接续。

## Alternatives considered

追加提问的运行标记只覆盖支持追加的 Agent，快答没有对应的消费循环。把活跃 ID 附在最新页可共用已有授权、轮次和分页，也能在读取期间遇到终态时直接采用持久消息。

## Consequences

前台定期读取增加查询量，阅读旧消息时可能需要补查多页。标记只代表最近登记的本机轮次，不跨进程，重启后仅能恢复已保存内容。独立运行记录、按请求号防重与分段快照仍按[跨设备提案](../../proposed/architecture/2026-12-15-cross-device-session-runs.md)推进。

## Verification

[登记与隔离](../../../../internal/application/service/session_events_test.go)、[消息读取](../../../../internal/handler/message_session_not_found_test.go)和[生成退出](../../../../internal/handler/session/qa_run_status_test.go)覆盖身份、分页和收尾。[网页唤醒](../../../../frontend/src/composables/usePageRecovery.test.ts)、[当前会话](../../../../frontend/src/views/chat/sessionLoad.test.ts)与[续流](../../../../frontend/src/api/chat/streameOverlap.test.ts)覆盖断线、旧请求迟到、前台核对和只读接续。双浏览器和手机实机演练待做。
