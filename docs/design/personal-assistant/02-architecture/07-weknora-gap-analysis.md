# 02.07 WeKnora 现有能力与改造分析

v1.0 · 2026-12-15 代码快照 · [总目录](../README.md) · [开发顺序](../06-roadmap/01-master-plan.md) · [选型决策](../08-decisions/001-choose-weknora.md)

## 确定先改什么

从同一账号的两端同步开始，复用现有登录和读写接口，保留租户隔离。网页已有 Centrifuge WebSocket 和列表校准，具体以[同步协议](../06-roadmap/phases/sync/02-protocol.md)与[阶段进度](../06-roadmap/phases/01-multi-platform-sync.md)为准。

以下「已有」指代码或项目文档中可定位的能力，运行可用性仍取决于部署选项和用户授权。

| 现有依据 | 能直接用的部分 | 目标差距与首个切入点 |
| --- | --- | --- |
| [会话处理](../../../../internal/handler/session/handler.go)、[仓储](../../../../internal/application/repository/session.go) | 创建不要求知识库；标题和描述按字段比较 `old`、`new`，列表按版本去重 | 1A 补创建幂等，接通创建和自动标题推送；1B 验证排序、删除和分支 |
| [单轮续流](../../../../internal/handler/session/stream.go) | 单轮 SSE 和按消息续流 | 1C 提案：独立详情 SSE 与快照，发现新轮次并合并跨轮状态 |
| [桌面入口](../../../../cmd/desktop/main.go)、[IM 绑定](../../../../internal/im/personal_account.go) | 本地 Lite，已绑定私聊身份 | 1D 增加明确联网模式与来源授权；同步浏览与本机执行分期 |
| [网页剪藏](../../../../website-docs/05-clients/06-chrome-extension.md)、[连接器](../../../../internal/datasource/connector.go) | 剪藏、资源选择、全量与增量读取 | 先有统一收件回执，后续再做材料去重、跨应用经历与来源撤回 |
| [记忆模型](../../../../client/memory.go) | 来源、时效、替代和使用记录 | 决策证据需保留当时选项、约束、实际结果及独立的纠正链 |
| [定时自动化](../../agent-automation.md)、[IM 投递](../../../../internal/imaccount/push.go) | 创建者身份执行、站内通知、绑定私聊的投递队列 | 阶段 4 先串联一次简报；阶段 7 再支持条件发现与跨渠道去重 |
| [子任务协作](../../assistant-agent-collaboration.md)、[技能目录](../../../../website-docs/03-features/22-skills-sandbox.md) | 任务委派、审批、包版本、沙箱 | 分开设计技能建议、历史案例验证和本人发布 |
| [知识授权](../../../../internal/application/service/kbshare.go)、[组织路由](../../../../internal/router/routes_agent.go) | 组织分享知识库和智能体，只读可预览 | 原件归账号，协作空间按资源设置全员默认权限与成员覆盖，均受授权上限约束；分开控制共同编辑、仅问答、工具调用和技能版本执行 |

```mermaid
flowchart LR
    Q[已有会话、账号、资料] --> S[接通会话推送并验证双端同步]
    S --> B[会话引用与统一收件]
    B --> D[复用自动化出第一份简报]
    B --> T[有依据的经历与决策]
    D & T --> W[长期跟进]
    W --> E[受控执行和经验沉淀]
```

重评条件：若原有 API 不能表达归属或恢复语义，就在对应负责层补协议；若只是界面里没有暴露现有能力，先复用原服务。单项上游项目有更好实现时，用相同用户场景比较维护成本、权限和数据可迁移性。
