# Agent Note: 同轮显式停止只保存并通知一次

Status: implemented

## Problem

[网页跟随](2026-12-30-web-remote-turn.md)时发起端和后台观察器可能重复处理同一条停止标记。Agent 退出时仍会执行收尾，续流端也可能在停止后继续等待完成帧。

## Decision

按 [S09](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/09-streaming.md)区分请求停止和确认停止。单轮上下文串行决定由哪个终止路径保存消息。快答在停止回调保存，Agent 等执行返回，最终消息写入成功后才发送 `CANCELLED`。首个终态确定后，迟到的停止、失败和快答末段不能再次保存。SSE 读到停止帧时立即结束该轮，观察端保留之前的文字。

## Alternatives considered

在 HTTP 接口直接广播取消会早于实际执行结束和写入结果。把所有上下文取消视作用户停止还会混淆运行租约失效等情况。

## Consequences

沿用单轮流中的停止标记。收尾前再读一次后台观察器尚未处理的增量，缩小轮询窗口。保护范围限于同一运行实例，不能代替跨进程的持久状态和运行编号。正常双浏览器联动仍需实际验证。

## Verification

[问答收尾](../../../../internal/handler/session/qa_run_status_test.go)、[续流回放](../../../../internal/handler/session/continue_stream_coalesce_test.go)和[侧栏运行状态](../../../../frontend/src/composables/useSessionActivitySync.test.ts)覆盖重复停止、发起端离线、保存失败和旧轮次通知。
