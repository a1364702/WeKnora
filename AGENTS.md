# WeKnora 仓库协作规则

## 编码规范

1. **沿用仓库结构。** 修改前阅读相邻的同类实现，遵循现有的目录划分、文件命名和入口组织方式。不要把业务实现堆进入口文件，也不要引入不必要的抽象。
2. **优先使用已有扩展点。** 先沿一个同类功能查清注册位置、调用方和约定。能按原有方式注册时保持通用层不感知具体业务。若不适用，先查项目或框架已有的其他接入方式；只有都无法承接时才新增扩展点，并说明解决的问题、调用方和使用约束。
3. **按逻辑分段。** 参数、条件和字段较多时，按相邻代码的风格换行。用空行区分校验、准备、执行和结果处理。简单代码保持简洁，不为排版拆函数，不重排无关代码。
4. **用中文说明意图和约束。** 新增或修改公开接口、复杂回调及关键权限逻辑时，说明用途、设计原因和适用边界，不复述代码。明确区分「尚未实现」「按策略禁止」和「平台不支持」，只写能核实的事实。
5. **新增结构体逐字段写中文注释。** 每个字段都要明确用途和使用限制，包括适用时的取值范围、零值含义、归属或可见范围。不能用结构体总说明代替字段说明。
6. **Vue 文件按职责归位。** `frontend/src/components/` 放界面组件及其私有辅助逻辑。可独立调用的 Vue 组合式函数放在 `frontend/src/composables/useXxx.ts`，即使目前只有一个组件调用。独立用例与被测模块同目录，页面和组件的交互用例跟随页面和组件。跨组件共享状态、实时通信和工具函数按[前端目录分工](docs/design/personal-assistant/05-engineering/01-code-structure.md)放置。

## 开发技能入口

新增或扩展业务功能时加载 [feature-development](.agents/skills/feature-development/SKILL.md)。涉及跨端同步时，在选择协议和投递范围前加载 [realtime-sync](.agents/skills/realtime-sync/SKILL.md)；只改同步行为可直接使用后者。工具未列出技能时读取对应文件。纯解释、局部排版和样式调整不启动整套开发流程。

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
