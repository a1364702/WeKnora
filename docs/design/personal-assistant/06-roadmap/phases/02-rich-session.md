# 06.P02 丰富会话

v1.0 · 目标设计 · [总目录](../../README.md) · [上一阶段](01-multi-platform-sync.md) · [下一阶段](03-unified-inbox.md) · [会话](../../03-business/05-session.md) · [项目](../../03-business/06-project.md)

## 用户故事与开工条件

我在手机上随口聊展览，回到电脑让助理按场馆说明做一份清单，再把预约转成待办。回程时，我想在原会话打开清单，核对预约期限的出处。

先用同一账号在两端接续一次回复，确认断线后能补齐消息。准备一份有权读取的说明、一份无权读取的附件和一个空项目。

## 按顺序施工

1. 从 `frontend/src/views/creatChat/creatChat.vue` 发起无项目、无知识库的对话，沿用 `CreateSession`。连续追问两次，核对侧栏只有一条会话，刷新后顺序不变。
2. 在 `internal/handler/session/qa.go` 的 `parseQARequest` 接收本轮资料和人设。复用 `internal/application/service/session_knowledge_qa.go` 的 `buildSearchTargets` 核对检索范围。发送前列出选择，下一轮恢复默认值。
3. 在 `frontend/src/views/chat/index.vue` 按消息编号展示引用、进度和文件卡。沿用 `internal/types/message.go` 的产物信息，分别从实时回复和历史加载打开同一文件，核对版本。
4. 复用 `internal/types/session.go` 的 `ProjectID` 关联项目，重开时核对项目资料。转待办时调用 `internal/personaltodo/service.go` 的 `Create`，保存原消息定位，用同一操作编号重试只生成一项。
5. 给回答卡加「转为任务」，把原消息和本轮资料范围交给服务端。沿 `internal/router/routes_chat.go` 的 `ListBackgroundWork` 查询进度，关闭电脑页面后在手机核对任务编号和最终产物。

## 两端演练与边界

按故事走一遍，在手机从待办跳回原话，下载电脑生成的清单。再撤掉场馆说明的权限，旧卡片应提示来源不可读；混入无权附件时不得扩大检索范围。删除项目关联后，独立会话仍可打开。

本阶段只登记用户选定的任务。下一阶段接收会话外的资料，指定电脑执行留到阶段 8。
