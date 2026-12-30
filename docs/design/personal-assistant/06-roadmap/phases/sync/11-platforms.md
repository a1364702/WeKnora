# 06.S11 网页、桌面与移动端联动

v1.0 · 状态：1D 目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [客户端](05-client.md) · [断线恢复](10-recovery.md) · [多设备管理](../../../03-business/04-device.md)

## 先对齐三端看到的内容

电脑网页 A、联网桌面 B 和手机网页 C 在同一服务登录同一账号，打开相同的会话视图。1D 用实际客户端串起 1A 的创建与自动标题、1B 的列表变更和 1C 的消息与 AI 回复。三端都能向服务端发送和观察。选电脑、登记设备和本机执行留到[阶段 8](../08-execution.md)。独立 Lite 继续使用自己的服务、登录凭据和数据目录。

当前 `useRealtime` 只在符合条件的顶层同源网页建连，明确排除 Wails 原生环境。三端共用[客户端同步管理器](05-client.md)是 1D 目标。账号 WebSocket 使用 `/api/v1/realtime/connect`；可先取列表，SDK `connected` 后重新校准。打开 `s7` 才观察会话详情，就绪后取[消息快照](08-messages.md)。草稿、当前路由、侧栏开关和滚动位置留在本端。

```mermaid
sequenceDiagram
    participant A as 电脑网页
    participant S as 同一服务
    participant P as 桌面本地代理
    participant B as 桌面窗口
    participant C as 手机网页
    B->>P: 建立账号公共连接
    P->>S: 代理 WebSocket 升级和双向帧
    S-->>P: Centrifuge 建连结果
    P-->>B: SDK connected，校准列表
    A->>S: 创建 s7
    S-->>P: Invalidation，SessionInfoKey 指向 s7
    P-->>B: 立即转发，按需回查列表
    B->>P: 打开 s7
    P->>S: 详情流就绪后取快照
    C->>S: 打开 s7，观察就绪后取快照
    B->>P: 在 s7 发问
    P->>S: 提交服务端运行
    S-->>P: 首段回答
    P-->>B: 立即显示首段
    S-->>C: 同一助手消息的首段
    C->>C: 锁屏，暂停观察
    C->>S: 解锁，核权并恢复观察
    S-->>C: 返回当前文字和运行状态
```

## 按平台接入

代理要分别验证账号 WebSocket 的升级与双向通信、单轮 SSE 的逐段转发。只关闭 HTTP 响应缓冲不能证明 WebSocket 可用。桌面用上游服务地址区分数据，临时监听端口只负责传输。

1. 电脑网页先接。`frontend/src/utils/api-base.ts` 的 `getApiBaseUrl()` 保留部署子路径。`frontend/src/utils/request.ts` 和 `frontend/src/api/chat/streame.ts` 使用相同的服务前缀、Bearer 和已选空间头。反向代理对 `text/event-stream` 关闭缓冲。先开两个浏览器，确认一端创建后，另一端无需刷新就能看到标题。
2. 再接联网桌面。`cmd/desktop/main.go` 现有 `desktopAPIProxy` 把 Wails `AssetServer` 请求交给内嵌服务。联网模式按[多端技术方案](../../../../multi-device-session-execution-technical-plan.md)单独监听 `127.0.0.1:0`，让 WebView 打开本地打包页面。用 `http.Server` 提供页面和同源 API，`httputil.ReverseProxy` 只转到配置的 HTTPS 上游。SSE 走真实 HTTP，设置 `FlushInterval: -1`，窗口取消请求时取消上游读取。
3. 代理校验实际监听的 Host、浏览器来源和桌面实例凭据。由原生窗口在初始化时交付凭据，代理转发前移除本地凭据，保留服务端认证头。拒绝任意上游和跨站跳转，校验证书。上游内容不能作为带原生绑定的页面执行。凭据不进 URL 和日志。退出时调用 `stop()`，关闭连接并使实例凭据失效。
4. 手机网页在 `frontend/src/App.vue` 绑定 `visibilitychange`、`pagehide` 和 `pageshow`。进入后台时取消观察请求，保留内存状态。回到前台后合并重复唤醒，重新确认身份和空间，再按[恢复流程](10-recovery.md)接流。系统已回收页面就重取首页和快照。切换会话时按 `frontend/src/views/chat/index.vue` 的 `chatLoadVersion` 丢弃晚到回包。

## 完成条件

在 Windows 桌面记录首段和终态到达时间，首段应先显示。手机锁屏期间让 A 改名、置顶并发第二问，解锁后标题、顺序、两轮消息和最终文字与 A 一致。再重载桌面窗口，运行继续且未重复发送。换账号或撤销成员资格后，三端不能通过失效的访问路径取回私有内容。
