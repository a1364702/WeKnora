# WeKnora 仓库协作规则

## 决策变更必须增量记录

每次新增、修改、替换或撤销产品、架构、协议、数据、权限、部署、流程、测试策略或实施顺序等决策，**必须在同一次变更中更新对应文档**。只确定方案、暂不写代码也适用。聊天、提交说明、代码注释和待办不能代替决策记录。

1. **开工先查。** 阅读相关实现、测试和正式文档，按主题搜索 `.agents/notes/{proposed,implemented,rejected}`。区分提案、已实施决定和临时缺口。归档只供查历史。
2. **记录取舍。** 每个非平凡变更都检查是否产生长期决策。按 [Agent Notes 规则](.agents/notes/README.md)新增或更新负责该决策的笔记；仅实现事实变化就原地修正，改变决定或理由则另写并互链。已有依据完整且决定不变时不重复建档。无决策变化的机械修改、局部排版无需笔记。
3. **按职责更新。** [正式文档](docs/AGENTS.md)描述当前行为或明确标注的目标。只改受影响的正文、图、示例和链接，不向各分册重复追加历史。协议变更同时核对服务端、客户端、兼容措施和测试。
4. **交付前复核。** 检查 `git diff HEAD` 和未跟踪文件，按[维护流程](.agents/skills/doc-standards/SKILL.md)验证链接、示例与笔记。说明决策依据、验证结果及遗留项。检查通过不等于未漏记决策，也不能代替实际验收。

## 个人超级助理改造

从[产品总纲](docs/design/personal-super-assistant.md)和[分册目录](docs/design/personal-assistant/README.md)定位受影响的内容，按需同步以下位置：

| 变更内容 | 维护位置 |
| --- | --- |
| 产品范围、业务规则和权限 | 总纲、`01-product/`、`03-business/` 及相应权限设计 |
| 架构边界、技术选型和替代方案 | `08-decisions/` 保留原四份设计基线，后续取舍写入 `.agents/notes/`；`02-architecture/`、`04-framework/` 说明现行职责 |
| 数据库、API、事件及客户端行为 | `05-engineering/` 与 `06-roadmap/phases/` 对应施工单；同步协议以 [S02](docs/design/personal-assistant/06-roadmap/phases/sync/02-protocol.md) 为准 |
| 进度、依赖和验收 | [总体顺序](docs/design/personal-assistant/06-roadmap/01-master-plan.md)、[依赖图](docs/design/personal-assistant/06-roadmap/02-dependencies.md)、对应阶段施工单及[里程碑](docs/design/personal-assistant/06-roadmap/03-milestones.md) |

编号目录相对于 `docs/design/personal-assistant/`，`.agents/` 位于仓库根目录。进度注明核对版本，区分已实现、待接入、待验证和已验收。只有实际验收通过并留下证据，才能标记已交付。
