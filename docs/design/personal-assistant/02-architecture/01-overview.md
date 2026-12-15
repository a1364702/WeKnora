# 02.01 个人超级助理总体架构

v1.0 · L2 目标设计 · [总目录](../README.md) · 上游：[产品愿景](../01-product/01-vision.md) · 下游：[模块边界](03-module-boundaries.md)、[数据流](04-data-flow.md)

## 用户的一件事，系统里的三条路径

小林要在周五决定是否换一个开发工具。周二他在手机分享了一篇测评，晚上在电脑继续研究，周四收到助理整理的证据。无论哪一步失败，原件都能找回，额外分析可以重做，发给别人的内容须另行授权。同一个平台既要响应眼前的操作，又要在用户离线后推进已授权的工作。

```mermaid
flowchart TB
    subgraph clients[终端和外部世界]
        Web[网页和联网桌面]
        Mobile[手机和 IM]
        Source[扩展、设备与连接器]
    end
    subgraph gateway[接入与身份]
        Auth[服务地址、登录主体、空间、设备与来源授权]
    end
    subgraph app[用户业务]
        Chat[会话、项目、任务]
        Inbox[收件箱]
        Today[今天与通知中心]
    end
    subgraph assets[个人智能资产]
        Sources[原件、引用与经历]
        Memory[知识、记忆与关系]
        Goal[目标、决策、问题与技能版本]
    end
    subgraph understanding[理解与主动服务]
        Understand[上下文整理与证据核对]
        Plan[关注、规划与复盘]
        Attention[优先级和投递选择]
    end
    subgraph execution[智能体执行]
        Agent[角色、工具和技能]
        Gate[授权与审批]
        Runner[服务端、沙箱或指定设备]
    end
    subgraph infra[共用基础能力]
        Persist[事务存储、文件、变化日志]
        Queue[调度、后台任务、投递队列]
        Sync[授权查询和增量同步]
        Models[模型与检索]
    end
    Web & Mobile & Source --> Auth
    Auth --> Chat & Inbox & Today
    Chat & Inbox --> Persist
    Persist --> Sync --> Web & Mobile
    Persist --> Queue --> Understand
    Sources --> Understand --> Memory
    Persist --> Sources
    Memory & Goal --> Plan
    Understand & Plan --> Models
    Plan --> Agent --> Gate --> Runner
    Runner --> Persist
    Plan --> Attention --> Today
    Attention --> Queue
    Today -->|用户反馈| Goal
```

图中箭头表示信息流。模块之间以服务接口、已提交的变化或有身份的任务沟通，代码依赖方向见 02.03。后台执行与跨端读取也要鉴权，不能沿用当初接收数据时的权限结论。

| 路径 | 等到哪一步就可返回 | 后续谁负责 | 对用户的保证 |
| --- | --- | --- | --- |
| 交互 | 业务和必要变化记录提交 | 客户端按回执合并，其他端从流中发现 | 显示「已保存」后能用 ID 查回，模型不可用也能收件 |
| 理解 | 接收已提交的来源引用 | 后台提取事实、建立候选关系、按授权写回 | 能查看依据、纠正错误；识别失败不丢原件 |
| 行动 | 触发条件成立且任务被接收 | 调度器重新鉴权，执行端回报，通知服务决定投递 | 能暂停、拒绝、查看结果；一次投递失败不会重新执行工具 |

## 如何在 WeKnora 中落地

沿用 Gin 路由、服务层、仓储和已有依赖注入。一个 Go 服务先承载业务，独立 Lite 保持本地数据。终端只缓存获准内容。PostgreSQL 或 SQLite 保存业务事实和进度，文件存储保留原件，索引从可用来源重建，Redis 负责加快唤醒。服务端保管模型凭据；本地路径和设备权限只在必要操作中使用。

第一条路径只需打通会话创建、列表查询、订阅和更新。第三阶段才把收件引入同一同步机制。若两种资源需要的读取行为不同，分别提供读取适配；不要让通用层解析会话标题或猜测文章可见范围。

## 如何检验边界

关闭模型，手机仍可保存；关闭实时连接，重连可追上；取消来源授权，未生成的简报不再读它；切换团队，个人任务不出现在团队工作台。四项可以分别演练。若新增一个来源需要重写权限、连接和所有终端，先检查接口分工，再引入新服务。
