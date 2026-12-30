# Agent Note: 独立的 Vue 组合式函数统一放在 composables

Status: implemented

## Problem

会话创建逻辑同时供新对话和智能体页面使用，列表同步由侧栏启动。按第一个调用组件放置文件，后续开发者很难区分可复用的逻辑和组件私有实现。

## Decision

按[仓库规则](../../../../AGENTS.md)和[前端目录分工](../../../../docs/design/personal-assistant/05-engineering/01-code-structure.md)，独立的 Vue 组合式函数及其直接用例放在 `frontend/src/composables/`。组件和页面的交互用例与各自入口一起维护。

## Alternatives considered

把逻辑与调用组件放在一起便于修改组件私有行为，但多个页面共享创建逻辑时没有唯一的组件归属。仅按 `use` 前缀搬迁还会拆散实时通信框架自己的扩展点。

## Consequences

新增独立组合式函数时可参考[会话创建](../../../../frontend/src/composables/useWebSessionCreate.ts)与[会话列表](../../../../frontend/src/composables/useWebSessionList.ts)。移动文件时要同步更新业务导入、用例中直接读取源码的路径和文档链接。
