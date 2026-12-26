# 00.00 个人超级助理设计总目录

v1.2 · 2026-12-26 · 设计与实施指引 · [回到产品总纲](../personal-super-assistant.md)

以 WeKnora 为基础，让人换设备后能继续做同一件事，让日常工作留下有出处、可纠正、能带走的个人积累。所有资料归账号，个人空间展示本人资产，共享空间按权限组织同一份原件。本文是设计目录，实施进度见[里程碑](06-roadmap/03-milestones.md)。

多端同步从[施工进度与下一步](06-roadmap/phases/01-multi-platform-sync.md)开始。区分[进程内业务事件](04-framework/02-event.md)和[发给客户端的在线通知](06-roadmap/phases/sync/02-protocol.md)。

## 选一条阅读路径

| 现在想解决什么 | 建议顺序 |
| --- | --- |
| 看懂整个系统 | [用户旅程](01-product/02-user-scenarios.md) → [系统架构图](02-architecture/01-overview.md) → [对象关系](02-architecture/02-domain-model.md) → [现有能力与缺口](02-architecture/07-weknora-gap-analysis.md) |
| 了解谁能修改同一份资料 | [账号与空间](08-decisions/002-workspace-ownership.md) → [资源授权](03-business/03-resource-sharing.md) → [权限判断](04-framework/09-permission.md) |
| 继续多端同步开发 | [同步决策](08-decisions/004-sync-strategy.md) → [公共框架](04-framework/03-sync.md) → [施工单](06-roadmap/phases/01-multi-platform-sync.md) → [现有链路](06-roadmap/phases/sync/01-current.md) → [协议](06-roadmap/phases/sync/02-protocol.md) → [存储边界](06-roadmap/phases/sync/03-storage.md) |
| 理解一篇收藏如何产生价值 | [端到端时序](02-architecture/04-data-flow.md) → [自动关联](03-business/09-context.md) → [当时为什么这样选](03-business/13-decision.md) → [新证据如何提醒](03-business/16-watch.md) |
| 把个人技能给两个团队用 | [资源归属](03-business/03-resource-sharing.md) → [技能发布](03-business/18-skill.md) → [运行与审批](03-business/19-execution.md) → [撤销演练](06-roadmap/phases/10-sharing.md) |

```mermaid
flowchart LR
    A[人、空间、设备与授权] --> B[会话和收件]
    B --> C[业务记录与同步]
    C --> D[证据、经历和记忆]
    D --> E[目标、决策和长期问题]
    E --> F[主动跟进或受控执行]
    F --> G[实际结果与纠正]
    G --> D
    G --> H[可复用的技能]
    H -->|按空间授予使用权| F
```

## 01 产品设计

[01 愿景与长期目标](01-product/01-vision.md) · [02 用户旅程](01-product/02-user-scenarios.md) · [03 完整功能地图](01-product/03-feature-map.md) · [04 个人智能资产](01-product/04-personal-assets.md) · [05 设计原则](01-product/05-product-principles.md)

## 02 总体架构

[01 七层架构](02-architecture/01-overview.md) · [02 业务对象](02-architecture/02-domain-model.md) · [03 模块边界](02-architecture/03-module-boundaries.md) · [04 数据流和生命周期](02-architecture/04-data-flow.md) · [05 部署](02-architecture/05-deployment.md) · [06 安全与隐私](02-architecture/06-security.md) · [07 现状与缺口](02-architecture/07-weknora-gap-analysis.md)

## 03 业务设计

| 主题 | 业务分册 |
| --- | --- |
| 谁能用什么 | [01 身份绑定](03-business/01-identity.md) · [02 空间](03-business/02-workspace.md) · [03 资源授权](03-business/03-resource-sharing.md) · [04 设备](03-business/04-device.md) |
| 换端接着做 | [05 会话与消息](03-business/05-session.md) · [06 项目](03-business/06-project.md) |
| 随手记录 | [07 收件箱](03-business/07-inbox.md) · [08 多平台采集](03-business/08-capture.md) · [09 上下文](03-business/09-context.md) · [10 时间线](03-business/10-timeline.md) |
| 留下可用经验 | [11 知识与 Wiki](03-business/11-knowledge.md) · [12 长期记忆](03-business/12-memory.md) · [13 决策与结果](03-business/13-decision.md) |
| 追踪长期目标 | [14 计划与成长](03-business/14-goal.md) · [15 关系与承诺](03-business/15-relationship.md) · [16 长期问题与机会](03-business/16-watch.md) |
| 让助理做事 | [17 人设与协作](03-business/17-agent.md) · [18 技能](03-business/18-skill.md) · [19 任务执行](03-business/19-execution.md) |
| 主动帮助 | [20 自动化](03-business/20-proactive.md) · [21 注意力与通知](03-business/21-attention.md) · [22 简报与复盘](03-business/22-digest.md) |

## 04 公共框架

| 机制 | 按需查阅 |
| --- | --- |
| 扩展与更新 | [01 模块接入](04-framework/01-module.md) · [02 业务事件](04-framework/02-event.md) · [03 状态同步](04-framework/03-sync.md) |
| 采集与理解 | [04 采集器](04-framework/04-capture.md) · [05 上下文处理](04-framework/05-context-pipeline.md) |
| 行动与送达 | [06 触发规则](04-framework/06-trigger.md) · [07 调度和任务](04-framework/07-scheduler.md) · [08 通知投递](04-framework/08-notification.md) |
| 通用约束 | [09 权限](04-framework/09-permission.md) · [10 存储和清理](04-framework/10-storage.md) · [11 模型适配](04-framework/11-model-provider.md) |

## 05 工程实施

[01 代码分层](05-engineering/01-code-structure.md) · [02 数据库](05-engineering/02-database.md) · [03 通信协议](05-engineering/03-api-contract.md) · [04 客户端](05-engineering/04-client-architecture.md) · [05 故障恢复](05-engineering/05-reliability.md) · [06 运行监控与成本](05-engineering/06-observability.md)

## 06 开发路线

[01 总体顺序](06-roadmap/01-master-plan.md) · [02 依赖图](06-roadmap/02-dependencies.md) · [03 里程碑](06-roadmap/03-milestones.md)

| 使用目标 | P 系列：各阶段怎么交付 |
| --- | --- |
| 先做日用版 | [P01 多端同步](06-roadmap/phases/01-multi-platform-sync.md) · [P02 丰富会话](06-roadmap/phases/02-rich-session.md) · [P03 收件箱](06-roadmap/phases/03-unified-inbox.md) · [P04 日常助理](06-roadmap/phases/04-daily-assistant.md) |
| 再理解与跟进 | [P05 时间线](06-roadmap/phases/05-timeline.md) · [P06 决策](06-roadmap/phases/06-decision.md) · [P07 持续关注](06-roadmap/phases/07-watch.md) |
| 受控执行和复用 | [P08 授权执行](06-roadmap/phases/08-execution.md) · [P09 技能成长](06-roadmap/phases/09-skills.md) · [P10 跨空间使用](06-roadmap/phases/10-sharing.md) · [P11 长期运营](06-roadmap/phases/11-operations.md) |

| 第一阶段 | S 系列：同步技术细节 |
| --- | --- |
| 框架与 1A 发现新会话 | [S01 现状](06-roadmap/phases/sync/01-current.md) · [S02 协议](06-roadmap/phases/sync/02-protocol.md) · [S03 存储边界](06-roadmap/phases/sync/03-storage.md) · [S04 订阅服务](06-roadmap/phases/sync/04-server.md) · [S05 客户端](06-roadmap/phases/sync/05-client.md) · [S06 创建和自动标题](06-roadmap/phases/sync/06-create.md) |
| 1B～1D 扩展与恢复 | [S07 列表](06-roadmap/phases/sync/07-list.md) · [S08 消息](06-roadmap/phases/sync/08-messages.md) · [S09 流式运行](06-roadmap/phases/sync/09-streaming.md) · [S10 故障恢复](06-roadmap/phases/sync/10-recovery.md) · [S11 真实平台](06-roadmap/phases/sync/11-platforms.md) |

## 07 开源研究

[01 WeKnora](07-research/weknora.md) · [02 Home Assistant](07-research/home-assistant.md) · [03 MineContext](07-research/minecontext.md) · [04 OpenJarvis](07-research/openjarvis.md) · [05 Hermes Agent](07-research/hermes-agent.md) · [06 OpenClaw](07-research/06-openclaw.md) · [07 QwenPaw](07-research/07-qwenpaw.md) · [08 Hindsight](07-research/08-hindsight.md) · [09 Graphiti](07-research/09-graphiti.md) · [10 Karakeep](07-research/10-karakeep.md)

## 08 架构决策

以下四份为初始设计基线。后续决策按 [Agent Notes](../../../.agents/notes/README.md) 增量维护，按主题搜索，不在本目录继续编号。现行接口以对应工程分册、施工单和实现为准。

[01 选择 WeKnora](08-decisions/001-choose-weknora.md) · [02 空间与所有权](08-decisions/002-workspace-ownership.md) · [03 模块化单体](08-decisions/003-modular-monolith.md) · [04 同步策略](08-decisions/004-sync-strategy.md)

## 使用与维护

在个人知识库搜「个人超级助理」加编号，例如 `06.S06`。L1 讲需求与使用结果，L2 讲职责、对象、时序和异常，L3 对应当前实施协议。产品顺序看 06.01，首期 API 看 06.S02，设备与运行的完整背景见[多设备技术方案](../multi-device-session-execution-technical-plan.md)。有冲突先记录取舍，再同时更新两处对应编号的正文、图和示例。只有实际演练通过后才能标记已交付。

### 发布到知识库时如何保留链接

仓库保留相对路径。知识库里的总纲、目录和各篇分册按文档 ID 互相跳转；源码和库外设计稿指向已推送的 GitHub 版本，访问私有仓库需相应权限。

1. 先在目标库建齐手工文档。总纲用原题，其他文档用「个人超级助理 」加一级标题。将 MCP `list_documents` 的同库所有分页合并为一个 JSON，保留 `knowledge_base_id` 和 `documents` 数组，每项包含 `id`、`title`、`file_type`。
2. 在仓库根目录用 Python 3.10 以上运行 `python scripts/assistant_kb_links.py <清单路径> --repo <所有者/仓库名> --commit <已推送的完整提交号>`。工具只向标准输出写出含 `knowledge_id` 和 `content` 的 JSON 数组。清单和输出保存在仓库外。
3. 按 ID 对照原文，遇到知识库单独编辑过的内容先合并。使用 `update_document` 更新原条目，保留原 ID。抽查总纲、总目录、分册返回目录和源码链接。不要直接将仓库 Markdown 覆盖到知识库。
