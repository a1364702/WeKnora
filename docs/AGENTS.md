# 正式文档维护

遵循[仓库规则](../AGENTS.md)。一项事实只选一个主要维护位置，其他页面用相对 Markdown 链接指向它。

- `docs/` 解释当前产品、接口、约束和使用方法；未来设计明确标注为目标或提案。合同变化要修正真正受影响的调用示例和图，不把提交历史贴进参考手册。
- [Agent Notes](../.agents/notes/README.md)记录理由、真实备选与后果；改造分册的 `08-decisions/` 是既有设计基线，不再并行编号新增决策。旧约定被取代时，在原位置指向现行说明。
- [施工单](design/personal-assistant/06-roadmap/phases/01-multi-platform-sync.md)记录当前阶段、缺口和下一步；[里程碑](design/personal-assistant/06-roadmap/03-milestones.md)记录验收条件与版本化证据。不要把同一进度复制到产品总纲、架构图和教程。

个人助理知识库按文件首行标题绑定已有文档。不要在分册目录里放规则或笔记模板。变更链接后运行 `python -m unittest discover -s scripts -p test_assistant_kb_links.py`，核对系列外引用能转换为仓库路径。
