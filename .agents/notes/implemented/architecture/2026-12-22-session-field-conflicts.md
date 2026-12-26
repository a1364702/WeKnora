# Agent Note: 字段比较决定能否写入，版本决定列表是否回查

Status: implemented

## Problem

两端分别改标题和描述，不应互相阻塞；同改标题时也不能静默覆盖对方的结果。置顶和活跃时间还会改变列表位置。

## Decision

`37e785e` 引入[字段比较](../../../../internal/application/repository/field_update.go)。每个提交字段以编辑时旧值和目标值比较，当前值已到目标则不重复写；真正冲突时返回当前值并保留草稿。标题、描述和软删除使用内容版本；排序变化不能只依赖版本递增来发现。详见[会话列表写入](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/07-list.md)。

## Alternatives considered

**所有修改都比较整行版本。** 一次无关字段变更也会导致正在编辑的标题冲突，不能区分无关修改和真正的覆盖风险。

## Consequences

不同字段可独立提交，但旧客户端直接提交字符串时没有编辑开始时的旧值。相同版本不保证顺序相同，排序变化需要无版本回查提示。[标题编辑测试](../../../../frontend/src/components/sessionTitleEdit.test.ts)不替代真实双端并发验证。
