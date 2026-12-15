# 07.02 Home Assistant：让状态变化触发行动

v1.0 · 选型调研 · [总目录](../README.md) · [触发器与规则](../04-framework/06-trigger.md)

## 一个规则怎样替代多处分支

[核心架构](https://developers.home-assistant.io/docs/architecture/core/)将状态机、事件总线、服务注册与计时分开。结合[自动化规则](https://www.home-assistant.io/docs/automation/basics/)，可以把「收到新文章后告诉我」拆成三个可分别判断的问题。

```mermaid
flowchart LR
    T[触发：文章解析完成] --> C{有未解决的问题且证据有变化吗}
    C -->|否| S[记录本轮已检查]
    C -->|是| A[动作：提交简报候选]
    A --> N[按时间和偏好安排投递]
```

来源模块只报告已处理版本。关注模块负责判断证据与旧结论的关系。通知服务才决定现在打不打扰用户。用户关闭一条规则后，不影响继续收件。原始事件、当前状态与规则执行记录有不同的保留期。

在 WeKnora 中先沿用自动化的任务身份、暂停、过期和审批。新增触发器时只交出规则 ID、来源引用与本次触发标识，执行前重新获取当前状态。先用同一次变化重复投递两次，再在排队时撤销资料权限，检查最多一个候选且不会外发。

[Home Assistant Core](https://github.com/home-assistant/core) 采用 Apache-2.0。借鉴规则分层，个人数据可见性、后台任务持久化和跨设备续接由 WeKnora 自己控制。
