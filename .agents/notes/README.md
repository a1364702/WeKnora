# WeKnora Agent Notes

笔记回答「为什么这么选、放弃了什么、以后什么条件会改变选择」。[正式文档](../../docs/AGENTS.md)回答「如何使用、现在有什么约束」，路线图记录进度。参考 [DeepSeek Harness Agent Notes](https://github.com/deepseek-ai/deepseek-harness/blob/22f5e5ba5fe4990824a6d5101e75d752763d9ac0/.agents/notes/README.md)，这里使用中文单文件，不要求翻译副本和配对文件。

## 增量更新

先搜索活跃目录和原有设计，不设集中式 `INDEX.md`。在仓库根目录按关键词检索，例如：

```sh
rg -n '会话|SessionEventData' .agents/notes/proposed .agents/notes/implemented .agents/notes/rejected
```

| 情况 | 处理 |
| --- | --- |
| 决定未变，路径、名称、字段或验证依据变化 | 更新负责该决定的笔记和受影响的正式说明，不另写一篇。 |
| 新的长期取舍或重大提案 | 按下方模板创建。只写有依据的备选和未采用原因；查不到就明说，不编造。 |
| 推翻、替换或撤销旧决定 | 另写笔记，明确哪些约定失效、哪些仍有效。活跃新旧笔记互链，不能把旧理由改成相反结论。 |
| 同一提案落地或被否决 | 移动而非复制，保留文件名；调整状态和章节，更新入链。若仅部分落地，原提案不冒充已实施。 |
| 没有新取舍的排版、局部重命名、机械修改 | 修正受影响的事实即可，不写工作日志。 |

只有完全替代且已保留所有独有理由、备选、影响、验证与缺口时，才可合并活跃记录。只替换一种传输或仍有兼容行为不算完全替代。涉及清理或封存时先读[归档流程](../skills/archive-agent-notes/SKILL.md)。

## 路径和分类

路径为 `.agents/notes/{生命周期}/{分类}/YYYY-MM-DD-topic-title.md`。日期是主题首次提出的日期，优先取 Git 可核实的最早记录，不因迁移或状态变化改日期。主题用小写英文、数字和单连字符。按需建目录，引用其他笔记和源码用相对 Markdown 链接。

| 分类 | 适用范围 |
| --- | --- |
| `architecture` | 模块职责、运行机制、持久化或通信约定 |
| `feature` | 面向用户或模型的能力 |
| `bug-fix` | 值得保留修复依据的缺陷 |
| `simplification` | 不新增能力的删减和简化 |
| `process` | 开发工具、协作规则、交付流程 |
| `testing` | 验证策略和测试基础设施 |

## 文件模板

保留英文标题前缀、状态和固定二级标题，正文用中文。模板中的章节均须填写。首节为 `Problem`，描述问题而不是预设答案；允许插入领域专属章节和 `Verification`。验证写行为、证据及未覆盖范围，不粘贴运行日志。

### proposed：尚未实施或部分实施

```markdown
# Agent Note: 提案标题

Status: proposed

## Problem
## Proposal
## Alternatives considered
## Acceptance criteria
## Risks
```

验收条件必须可观察。落地时按[已实施规则](implemented/AGENTS.md)重写为实际决定，把风险和验收结果归入影响或验证，不保留计划清单。

### implemented：已落地的决定

```markdown
# Agent Note: 决策标题

Status: implemented

## Problem
## Decision
## Alternatives considered
## Consequences
```

说明收益和代价。不得保留 `Proposal`、`Plan`、`Migration plan` 或 `Acceptance criteria` 标题。

### rejected：否决理由仍能防止误判

```markdown
# Agent Note: 原提案标题

Status: rejected — 一行说明拒绝原因

## Problem
## Proposal
## Alternatives considered
```

从提案转入时保留原文及原有章节，只在状态行写明理由。不要把未完成或暂缓当成否决。`archived/` 是[已实施记录的冻结快照](archived/AGENTS.md)，不是第四种状态值。

## 校验

仓库根目录执行 `python scripts/verify_agent_notes.py`（Python 3.10+）或 `make notes-check`。默认对照 `HEAD`，跨提交审查用 `--base <基线提交>`。[PR 检查](../../.github/workflows/agent-notes.yml)用目标分支的基线提交核对归档，不以已改动的清单为准。校验范围是目录、状态、章节、本地行内链接的文件路径、代码围栏与归档封印。脚本不能判断是否漏记决定、替代关系是否完整或验收是否充分，仍须人工核对差异。
