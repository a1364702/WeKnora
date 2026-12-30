# 02.02 核心业务对象与关系

v1.0 · L2 目标设计 · [总目录](../README.md) · [个人资产](../01-product/04-personal-assets.md) · [系统结构](01-overview.md) · [存储边界](../04-framework/10-storage.md)

## 先分清「谁在什么地方用谁的东西」

所有资料只归账号。小林获授权为公司代建调研技能，所有者是公司账号，创建人是小林。小周在团队会话里运行技能，本次操作者是小周。分别记录所有者、创建人和每次操作者，另记执行者和结果接收人。代建不自动授予后续编辑或转授权。

```mermaid
erDiagram
    USER ||--o{ IDENTITY : binds
    USER ||--o{ DEVICE : registers
    USER ||--o{ MEMBERSHIP : holds
    WORKSPACE ||--o{ MEMBERSHIP : contains
    USER ||--o{ RESOURCE : owns
    USER ||--o{ RESOURCE : creates
    USER ||--o{ USE : performs
    RESOURCE ||--o{ GRANT : permits
    WORKSPACE ||--o{ GRANT : receives
    USER ||--o{ PROJECT : owns
    USER ||--o{ SESSION : owns
    PROJECT o|--o{ SESSION : groups
    SESSION ||--o{ MESSAGE : contains
    SESSION ||--o{ RUN : records
    RUN ||--o{ ARTIFACT : delivers
    RUN ||--o{ APPROVAL : requests
    RUN ||--o{ USE : invokes
    RESOURCE ||--o{ USE : provides
    GRANT o|--o{ USE : authorizes
```

图为目标关系。`USER` 表示账号，含公司账号。个人空间是本人账号的资料视图，图中的 `WORKSPACE` 是协作空间，只组织成员、原件引用和权限。`Project` 组织上下文，不增加权限。现有 `Tenant` 继续隔离租户；`Session.UserID` 也能指向外部主体，不能假设都是 Web 账号。账号绑定需核验渠道身份；绑定记录不自动改变已存历史的所有者。

`Resource` 为项目、会话、知识、工具、技能或智能体提供稳定引用。`Grant` 让协作空间引用原件，限定版本和动作。每份资源先设全员默认权限，有成员覆盖时优先用覆盖值，两者都受所有者授权上限约束。仅使用可按许可调用，获编辑权的成员可共同修改同一份原件。团队审批不能扩大权限。

`Use` 保留本次使用依据和结果归属。共享不改变会话所有者，新结果默认归调用账号，获授权代建时归委托账号。来源方默认只看到必要的使用审计。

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

[同步通知](../06-roadmap/phases/sync/02-protocol.md)用 `event_id` 去重，用强类型 Key 定位对象，例如 `SessionInfoKey.session_id` 指定会话。只有同一访问范围、同一 Key 的正版本才能比较新旧。[普通网页会话创建](../06-roadmap/phases/sync/06-create.md)用 `client_request_id` 防止重试时重复创建。`run_id` 跟踪一次实际运行，同一个会话可以有多个运行。

检查例子：团队同一技能连续调用两次，应该有两条执行记录、同一授权引用、各自的结果。撤销授权后旧调用记录可按审计策略保留，但从记录发起重跑要重新检查授权。
