# 07.01 WeKnora：复用现有业务基础

v1.0 · 选型调研 · [总目录](../README.md) · [改造清单](../02-architecture/07-weknora-gap-analysis.md)

## 研究问题

一次私人收藏如何从网页进入后台，并在用户关闭浏览器之后产生结果？先识别当前仓库中已经运行的机制，再决定哪些部分需要扩展。

| 当前源码 | 可借鉴的约束 | 用在助理哪里 |
| --- | --- | --- |
| [Connector](../../../../internal/datasource/connector.go) | `FetchIncremental` 使用来源游标；`StreamingConnector` 按需提供流式读取和进度保存 | 接入大批资料时，确认写入后再推进该来源位置 |
| [IM 提醒入队](../../../../internal/imaccount/push.go) | `EnqueuePush` 接受调用方事务，按仍有效的私聊绑定创建记录 | 把已保存的结果和待投递意图关联起来，后续独立重试 |
| [自动化](../../agent-automation.md) | 任务有执行身份、错过策略与审批 | 生成明早简报，先落站内结果，再考虑外部渠道 |

现有连接器用来源游标记录外部资料读到了哪里。现有 IM 提醒有自身字段和筛选条件，扩展前要核对接收范围与载荷长度。网页另用[账号实时连接](../06-roadmap/phases/sync/02-protocol.md)，不复用外部连接器的来源游标。

建议演练：同一来源记录提交两次，关闭网页后再启动任务。预期只有一条收件记录；取消渠道绑定后仍有站内结果，外部不再发送。对照 [Tencent/WeKnora](https://github.com/Tencent/WeKnora) 与仓库 [MIT 许可](../../../../LICENSE)，引入第三方组件时另核对条件。
