# 02.02 核心业务对象与关系

v1.0 · L2 目标设计 · [总目录](../README.md) · [个人资产](../01-product/04-personal-assets.md) · [系统结构](01-overview.md) · [存储边界](../04-framework/10-storage.md)

## 先分清「谁在什么地方用谁的东西」

小林从个人空间授权一份调研技能给团队。团队成员在团队会话运行技能。所属空间、操作者、资源所有者、执行者和接收结果的人可能各不相同。用一个 `user_id` 同时表示这五件事，会在共享、代办或跨端回放时把结果交给错误的人。

```mermaid
erDiagram
    USER ||--o{ IDENTITY : binds
    USER ||--o{ DEVICE : registers
    USER ||--o{ MEMBERSHIP : holds
    WORKSPACE ||--o{ MEMBERSHIP : contains
    WORKSPACE ||--o{ RESOURCE : owns
    RESOURCE ||--o{ GRANT : permits
    WORKSPACE ||--o{ GRANT : receives
    WORKSPACE ||--o{ PROJECT : contains
    WORKSPACE ||--o{ SESSION : scopes
    PROJECT o|--o{ SESSION : groups
    SESSION ||--o{ MESSAGE : contains
    SESSION ||--o{ RUN : records
    RUN ||--o{ ARTIFACT : delivers
    RUN ||--o{ APPROVAL : requests
    RUN ||--o{ USE : invokes
    RESOURCE ||--o{ USE : provides
    GRANT o|--o{ USE : authorizes
```

图为目标关系，名称表达职责，数据库可沿用现有类型。`Workspace` 对应工作空间 `Tenant`；`Project` 组织上下文，不增加权限。`Session.UserID` 在现有实现中也能指向外部主体，不能假设都是 Web 账号。账号绑定需核验渠道身份；绑定记录不自动改变已存历史的所有者。

`Resource` 为知识、工具、技能或智能体提供稳定引用。`Grant` 从源资源指向一个目标空间，限定版本和动作。`Use` 保留本次使用依据和结果归属。团队审批只能在授权范围内放行动作。跨空间时会话和执行结果仍归调用空间，来源方默认只看到必要的使用审计。

## 再分清「发生过的事」和「认为它意味着什么」

```mermaid
flowchart LR
    S[来源记录或消息] --> O[带时间的观察]
    O --> E[经历]
    S --> K[知识条目]
    E --> C[候选解释]
    C -->|确认或纠正| M[记忆及有效期]
    E & K --> D[决策与备选项]
    G[目标] --> D
    G --> W[长期问题和假设]
    W -->|新证据| D
    D --> T[任务或承诺]
    T --> R[运行与实际结果]
    R --> V[复盘]
    V -->|本人认可| M
    V -->|草稿与验证| SK[技能版本]
```

| 关心的事 | 由谁维护 | 变化时怎样处理 |
| --- | --- | --- |
| 同一文章收藏两次 | 收件记录保存两次意图，正文可在同一授权范围复用 | 删除一条引用不删除其他独立合法来源 |
| 同一句话被两个决策引用 | 决策保存带版本的证据引用 | 源文纠正后两处均标为待复核，旧结论不能充当新授权 |
| 助理发出提醒 | 任务保存执行结果，通知保存接收状态 | 已读不代表承诺已完成；提醒投递与任务重试分开 |
| 新技能替代旧版本 | 技能目录维护可执行版本，授权记录限定版本 | 已完成任务保留旧版本引用；新增能力需要重新授权 |

## 开发时使用的标识

`resource_id` 定位对象，`version` 判断对象新旧；`event_id` 标识一次变化；`cursor` 续接一个获授权的订阅；`client_request_id` 复用同一次用户操作；`run_id` 跟踪一次实际运行。同一个创建请求重发不多建会话，同一个会话以后可以有多个运行。`schema_version` 只描述协议格式。

检查例子：团队同一技能连续调用两次，应该有两条执行记录、同一授权引用、各自的结果。撤销授权后旧调用记录可按审计策略保留，但从记录发起重跑要重新检查授权。
