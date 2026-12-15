# 07.07 QwenPaw：晨报按时发，定期检查何时提醒

v1.0 · 2026-12-15 · [总目录](../README.md) · 来源：[Hub](https://github.com/agentscope-ai/QwenPaw/blob/main/website/public/docs/hub.en.md)、[定时任务](https://github.com/agentscope-ai/QwenPaw/blob/main/website/public/docs/cron.en.md)、[心跳检查](https://github.com/agentscope-ai/QwenPaw/blob/main/website/public/docs/heartbeat.en.md)

## 两种定期安排

「工作日早上八点发晨报」规定了送达时间。「帮我盯着展馆，开放夜场就告诉我」只规定了什么变化值得提醒。QwenPaw 提供两种安排，区别在于每次执行读什么、结果送到哪里。

| 机制 | 到点做什么 | 结果去向 |
| --- | --- | --- |
| `cron` | 每项任务单设时间和时区，发送固定文字或让智能体生成答复。 | 可指定渠道、用户和会话，也可单独保存到收件箱。 |
| `heartbeat` | 每个智能体按间隔或时间表读取自己的 `HEARTBEAT.md`，整份清单作为一条消息，可限定活跃时段。 | `main` 只运行，`last` 发到最近会话，`inbox` 投到收件箱。 |

## 多人使用的边界

Hub 统一管理账号，给每人单独的工作区、凭据和对话。本地模式每人一个进程，容器模式每人一个容器。同一后端的用户仍共享系统内核，服务器管理员能接触用户数据。官方将 Hub 2.2.0 限定在彼此信任的内部团队使用。

## 在 WeKnora 验证

阶段 4 用现有定时任务按本人时区生成晨报，保存结果后再投递到本人选定的渠道。先在工作群聊一句，再等私人晨报送达，确认群里看不到摘要。让投递失败一次，重试时应沿用同一份晨报。

阶段 7 给夜场关注项保存上次查到的场次和来源。连续检查同一公告应保持安静；新增夜场时只提醒一次，附购票页。网站失联时标为「未检查」，保留上次成功记录，恢复后从那里继续查。

**授权条件**：[Apache-2.0](https://github.com/agentscope-ai/QwenPaw/blob/main/LICENSE) 允许商用和修改。再分发须附许可证，标明改过的文件，保留适用的版权等声明及上游 `NOTICE` 中的相关署名。
