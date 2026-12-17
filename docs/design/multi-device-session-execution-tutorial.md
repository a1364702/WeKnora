# 多设备会话执行功能：循序渐进教程

> 本文面向不熟悉 WeKnora、Go 和 Vue 的开发者，目标是在实现[多设备会话执行技术方案](multi-device-session-execution-technical-plan.md)的过程中，边学边完成开发。
>
> 文档中的文件链接均使用相对路径。用 VS Code 或 GitHub 打开本文件后可以直接点击；如果在纯文本编辑器中查看，链接可能不可点击。
>
> 开发个人超级助理时，按[产品总纲](personal-super-assistant.md)第 11、12 节安排顺序。准备完成后先看阶段 5，设计公共在线框架，用会话列表和创建同步完成首次接入，再做项目和设备执行。
>
> 当前功能状态：本功能仍是待实现设计稿。仓库历史里存在已回滚的项目/设备改动，那些属于废弃方案，本文不采用，也不作为实现基础。

## 目录

- [1. 项目整体结构与关键目录](#1-项目整体结构与关键目录)
- [2. 本地启动与调试](#2-本地启动与调试)
- [3. 前后端请求流转](#3-前后端请求流转)
- [4. 与该功能相关的核心模块](#4-与该功能相关的核心模块)
- [5. Go 基础知识](#5-go-基础知识)
- [6. Vue 基础知识](#6-vue-基础知识)
- [7. 从需求到实现的分阶段指引](#7-从需求到实现的分阶段指引)
- [8. 常见问题与排错](#8-常见问题与排错)
- [9. 建议的学习与开发顺序](#9-建议的学习与开发顺序)
- [10. 常用命令速查](#10-常用命令速查)

---

## 1. 项目整体结构与关键目录

### 1.1 技术栈

| 层 | 技术 |
|---|---|
| 后端 | Go 1.26、Gin、GORM、Redis、PostgreSQL/SQLite、SSE、WebSocket |
| 前端 | Vue 3、TypeScript、Vite、Pinia、TDesign、Vue Router |
| 桌面端 | Wails + 同一套 Vue 前端 |
| 文档解析 | 独立 docreader 服务 |
| 部署 | Docker Compose、Helm、Lite 单二进制 |

建议先读官方架构文档：

- [总体架构](../../website-docs/02-architecture/01-overview.md)
- [Go 后端设计](../../website-docs/02-architecture/02-backend-design.md)
- [RAG 流程](../../website-docs/02-architecture/04-rag-pipeline.md)
- [开发指南](../../website-docs/06-development/01-dev-guide.md)
- [数据库说明](../../website-docs/06-development/02-database-schema.md)

### 1.2 后端目录

| 目录 | 作用 | 重点关注 |
|---|---|---|
| [`cmd/server/`](../../cmd/server/) | HTTP 服务入口 | [main.go](../../cmd/server/main.go)、[bootstrap.go](../../cmd/server/bootstrap.go) |
| [`cmd/desktop/`](../../cmd/desktop/) | 桌面端入口 | 登录、设备连接、本机执行 |
| [`internal/container/`](../../internal/container/) | 依赖注入容器 | 新增服务/处理器必须在这里注册 |
| [`internal/router/`](../../internal/router/) | 路由注册 | [router.go](../../internal/router/router.go)、[routes_chat.go](../../internal/router/routes_chat.go) |
| [`internal/handler/`](../../internal/handler/) | HTTP 处理层 | [`handler/session/`](../../internal/handler/session/) 是聊天核心 |
| [`internal/application/service/`](../../internal/application/service/) | 业务逻辑层 | [session.go](../../internal/application/service/session.go)、[session_agent_qa.go](../../internal/application/service/session_agent_qa.go) |
| [`internal/application/repository/`](../../internal/application/repository/) | 数据访问层 | [session.go](../../internal/application/repository/session.go)、GORM |
| [`internal/types/`](../../internal/types/) | 领域模型与接口 | [session.go](../../internal/types/session.go)、[message.go](../../internal/types/message.go)、[`interfaces/`](../../internal/types/interfaces/) |
| [`internal/agent/`](../../internal/agent/) | ReAct Agent 引擎 | [engine.go](../../internal/agent/engine.go)、[act.go](../../internal/agent/act.go) |
| [`internal/stream/`](../../internal/stream/) | 流式事件管理 | Redis/内存实现 |
| [`internal/event/`](../../internal/event/) | 进程内事件总线 | Agent 事件 → SSE |
| [`internal/localsandbox/`](../../internal/localsandbox/) | 本机沙箱 | macOS Seatbelt；Windows 目前不支持 |
| [`migrations/versioned/`](../../migrations/versioned/) | PostgreSQL 迁移 | 标准部署 |
| [`migrations/sqlite/`](../../migrations/sqlite/) | SQLite 迁移 | Lite/桌面 |

### 1.3 后端分层关系

```text
HTTP 请求
  → internal/router        路由 + 中间件（认证、RBAC、错误处理）
  → internal/handler       Gin handler，解析参数、校验、调用 service
  → internal/application/service
  → internal/application/repository
  → GORM / PostgreSQL / SQLite
```

关键入口：

- [cmd/server/main.go:72](../../cmd/server/main.go#L72)：`container.BuildContainer(...)`
- [cmd/server/main.go:79](../../cmd/server/main.go#L79)：从容器取出 `*gin.Engine` 并启动 HTTP 服务
- [container.go:178](../../internal/container/container.go#L178)：注册 `SessionRepository`
- [container.go:423](../../internal/container/container.go#L423)：注册 `SessionService`
- [container.go:701](../../internal/container/container.go#L701)：注册 `session.Handler`
- [container.go:827](../../internal/container/container.go#L827)：注册 `Router`

### 1.4 前端目录

| 目录 | 作用 |
|---|---|
| [`frontend/src/api/chat/`](../../frontend/src/api/chat/) | 聊天请求、SSE 流 |
| [`frontend/src/utils/request.ts`](../../frontend/src/utils/request.ts) | Axios 封装、认证头、错误处理 |
| [`frontend/src/views/chat/index.vue`](../../frontend/src/views/chat/index.vue) | 聊天主页面，发送消息的核心入口 |
| [`frontend/src/views/creatChat/creatChat.vue`](../../frontend/src/views/creatChat/creatChat.vue) | 新建对话页 |
| [`frontend/src/composables/useChatStreamHandler.ts`](../../frontend/src/composables/useChatStreamHandler.ts) | 把 SSE 事件映射成消息、工具、确认卡片 |
| [`frontend/src/stores/`](../../frontend/src/stores/) | Pinia 状态 |
| [`frontend/src/router/index.ts`](../../frontend/src/router/index.ts) | 路由，聊天页是 `/platform/chat/:chatid` |

前端请求链路：

```text
Vue 组件
  → frontend/src/api/chat/index.ts 或 streame.ts
  → frontend/src/utils/request.ts 或 fetchEventSource
  → Vite 开发代理 /api → http://localhost:8080
  → Gin
```

---

## 2. 本地启动与调试

### 2.1 当前机器环境

已确认可用：

- Go `1.26.5`
- Node `v24.22.3`
- npm `11.2.0`
- Docker `29.3.1`
- GNU Make、Bash 可用

### 2.2 方式一：Docker 全量启动（先看产品）

在 `D:\code\腾讯知识库\WeKnora` 下执行：

```powershell
Copy-Item .env.example .env
docker compose pull
docker compose up -d
```

访问：

- Web：`http://localhost`
- 后端健康检查：`http://localhost:8080/health`

常用命令：

```powershell
docker compose ps
docker compose logs -f app
docker compose down
```

更多部署说明见：

- [安装部署](../../website-docs/01-getting-started/02-installation.md)
- [快速开始](../../website-docs/01-getting-started/03-quickstart.md)
- [配置说明](../../website-docs/01-getting-started/04-configuration.md)

### 2.3 方式二：本地开发模式（推荐改代码时用）

需要三个终端：

```powershell
# 终端 1：启动基础设施（Postgres、Redis、docreader 等）
make dev-start

# 终端 2：启动后端
make dev-app

# 终端 3：启动前端
make dev-frontend
```

访问：

- 前端：`http://localhost:5173`
- 后端：`http://localhost:8080`
- Swagger：`http://localhost:8080/swagger/index.html`

注意：

1. [.env.example](../../.env.example) 默认 `GIN_MODE=release`，release 模式不注册 Swagger。要调试接口，把 `.env` 改成：
   ```env
   GIN_MODE=debug
   ```
2. `make dev-app` 内部会把 `DB_HOST` 改成 `127.0.0.1`，因为本地进程不在 Docker 网络里。如果你直接 `go run ./cmd/server`，需要自己设置：
   ```powershell
   $env:DB_HOST="127.0.0.1"
   $env:REDIS_ADDR="127.0.0.1:6379"
   go run ./cmd/server
   ```
3. 修改 Go 代码后，如果安装了 Air 会自动重启；否则手动重启 `make dev-app`。
4. 修改前端代码会热更新，不需要重启。

### 2.4 Lite 模式

Lite 是单二进制、SQLite、内存流管理，适合快速验证 UI：

```powershell
make build-lite
make run-lite
```

但多设备功能涉及数据库迁移和 Redis 协调，建议使用标准 Docker/Postgres 模式。

### 2.5 调试方法

后端：

```powershell
Set-Location "D:\code\腾讯知识库\WeKnora"

# 查看启动日志
make dev-logs

# 只跑某个包
go test ./internal/handler/session -run TestXxx -v

# 检查编译
go build ./cmd/server
```

前端：

```powershell
Set-Location "D:\code\腾讯知识库\WeKnora\frontend"
npm install
npm run type-check
npm run test
```

浏览器调试：

1. 打开 DevTools → Network。
2. 过滤 `agent-chat`、`knowledge-chat`、`continue-stream`。
3. 查看 `Response Headers` 是否为 `text/event-stream`。
4. 在 `EventStream` 或 `Response` 面板查看逐条 SSE 事件。
5. 用 Vue DevTools 查看组件状态和 Pinia store。

### 2.6 启动验证清单

```powershell
Invoke-RestMethod http://localhost:8080/health
```

然后：

1. 打开前端，注册/登录。
2. 新建会话。
3. 发送一条普通消息。
4. Network 中确认 `/api/v1/agent-chat` 或 `/api/v1/knowledge-chat` 返回 SSE。
5. 能看到逐字回复。

如果第 5 步成功，说明前端代理、认证、后端路由、流式链路都通了。

---

## 3. 前后端请求流转

### 3.1 新建会话

前端：

- [api/chat/index.ts](../../frontend/src/api/chat/index.ts) 的 `createSessions`
- 请求：`POST /api/v1/sessions`

后端：

- [routes_chat.go:53](../../internal/router/routes_chat.go#L53) 注册 `/sessions`
- [routes_chat.go:55](../../internal/router/routes_chat.go#L55) → `handler.CreateSession`
- [handler.go:185](../../internal/handler/session/handler.go#L185) `CreateSession`
- [session.go:251](../../internal/application/service/session.go#L251) `sessionService.CreateSession`
- [repository/session.go:35](../../internal/application/repository/session.go#L35) `sessionRepository.Create`
- [types/session.go:91](../../internal/types/session.go#L91) `Session` 结构体
- [types/session.go](../../internal/types/session.go) 的 `BeforeCreate` 自动生成 UUID

认证信息：

- [request.ts](../../frontend/src/utils/request.ts) 的请求拦截器会加：
  - `Authorization: Bearer <token>`
  - `X-Tenant-ID`
  - `X-Request-ID`
- 后端在 [router.go:216](../../internal/router/router.go#L216) 挂载 `middleware.Auth`。

### 3.2 发送消息

前端：

- [chat/index.vue:1737](../../frontend/src/views/chat/index.vue#L1737)
  ```ts
  const endpoint = agentEnabled ? '/api/v1/agent-chat' : '/api/v1/knowledge-chat'
  ```
- [chat/index.vue:1745](../../frontend/src/views/chat/index.vue#L1745) 调用 `startStream`
- [streame.ts:74](../../frontend/src/api/chat/streame.ts#L74) `startStream`
- [streame.ts:219](../../frontend/src/api/chat/streame.ts#L219) `runStream`
- [streame.ts:236](../../frontend/src/api/chat/streame.ts#L236) `fetchEventSource`
- [streame.ts:270](../../frontend/src/api/chat/streame.ts#L270) `onmessage` 处理每个 SSE 事件

开发环境代理：

- [vite.config.ts:167](../../frontend/vite.config.ts#L167) 把 `/api` 代理到 `http://localhost:8080`
- [vite.config.ts:155](../../frontend/vite.config.ts#L155) 前端端口 5173

后端：

- [routes_chat.go:156](../../internal/router/routes_chat.go#L156) 注册 `/agent-chat`
- [routes_chat.go:158](../../internal/router/routes_chat.go#L158) → `handler.AgentQA`
- [qa.go:1193](../../internal/handler/session/qa.go#L1193) `AgentQA`
- [qa.go:1403](../../internal/handler/session/qa.go#L1403) `executeQA`
- [qa.go:866](../../internal/handler/session/qa.go#L866) `SetLiveRun`：当前“同一会话只能有一个活跃轮次”的锁
- [qa.go:1250](../../internal/handler/session/qa.go#L1250) `persistTurnMessages`：先落用户消息和助手占位消息
- [qa.go:788](../../internal/handler/session/qa.go#L788) `setupSSEStream`：设置 SSE 响应头、事件总线、停止处理
- [qa.go:1653](../../internal/handler/session/qa.go#L1653) 异步调用 `sessionService.AgentQA`
- [stream.go:369](../../internal/handler/session/stream.go#L369) `handleAgentEventsForSSE`：把事件写回 HTTP SSE

业务层：

- [session_agent_qa.go:46](../../internal/application/service/session_agent_qa.go#L46) `AgentQA`
- [session_agent_qa.go:309](../../internal/application/service/session_agent_qa.go#L309) `CreateAgentEngine`
- [session_agent_qa.go:422](../../internal/application/service/session_agent_qa.go#L422) `engine.Execute(...)`
- [agent/engine.go](../../internal/agent/engine.go)：ReAct 循环、工具调用、流式输出

### 3.3 SSE 与断线重连

- 服务端通过 [event/](../../internal/event/) 的 `EventBus` 把 Agent 事件转成 SSE。
- 前端拿到 `message_id` 后，如果连接断了，可以通过：
  - `GET /api/v1/sessions/continue-stream/:session_id?message_id=...`
- 后端入口：
  - [stream.go:37](../../internal/handler/session/stream.go#L37) `ContinueStream`
- 前端重连逻辑：
  - [streame.ts:348](../../frontend/src/api/chat/streame.ts#L348)

### 3.4 多设备功能应该插在哪里

现有链路：

```text
AgentQA handler
  → executeQA
  → 服务端 AgentQA
  → 服务端 Agent 引擎
```

目标链路：

```text
统一运行入口（sessions/:id/runs 或兼容 agent-chat）
  → 服务端校验 session / project / device
  → 创建 session_run
  → target.kind == server：走现有 executeQA / AgentQA
  → target.kind == device：派发给设备，由设备执行 AgentLoop
  → 两端都通过 run_id 回写消息、事件、状态
```

最合适的插入点：

1. [qa.go:198](../../internal/handler/session/qa.go#L198) `parseQARequest`：解析 `target`、`project_id`、`client_request_id`。
2. [qa.go:1403](../../internal/handler/session/qa.go#L1403) `executeQA`：在现有 Agent 分支前增加 `target.kind == device` 分支。
3. [handler.go](../../internal/handler/session/handler.go) 或新的 run handler：创建/查询运行。
4. [`application/service/`](../../internal/application/service/) 下的 session 服务：统一准备上下文、创建 run、选择执行端。
5. 新增 `internal/router/routes_device.go`：设备领取、事件回报、心跳。
6. [`internal/stream/`](../../internal/stream/)：保留现有单轮流和按消息续流，运行结果以数据库中的消息、工具和运行记录为准。

---

## 4. 与该功能相关的核心模块

### 4.1 当前可复用模块

| 模块 | 位置 | 复用方式 |
|---|---|---|
| Session/Message | [types/session.go](../../internal/types/session.go)、[types/message.go](../../internal/types/message.go) | 增加 `project_id`、目标字段、run 关联 |
| 会话服务 | [service/session.go](../../internal/application/service/session.go) | 增加项目、运行入口 |
| Agent 服务 | [session_agent_qa.go](../../internal/application/service/session_agent_qa.go) | 抽出统一准备/收尾，服务端和设备端共用 |
| Agent 引擎 | [agent/engine.go](../../internal/agent/engine.go) | 桌面端执行时复用同一引擎 |
| 事件总线 | [`internal/event/`](../../internal/event/) | 进程内事件 → SSE |
| 流管理 | [`internal/stream/`](../../internal/stream/) | 实时事件、活跃运行标记 |
| 本地沙箱 | [`internal/localsandbox/`](../../internal/localsandbox/) | 桌面本机工具执行 |
| 确认/恢复 | [resume.go](../../internal/handler/session/resume.go)、[steer.go](../../internal/handler/session/steer.go) | HITL、挂起恢复 |
| 产物 | [`artifact_*`](../../internal/handler/session/) | 产物上传、下载、列表 |
| WebSocket 认证 | [sandbox_terminal_ws.go:150](../../internal/handler/session/sandbox_terminal_ws.go#L150)、[sandbox_desktop_ws.go](../../internal/handler/session/sandbox_desktop_ws.go) | 设备 WebSocket 可复用一次性 ticket 思路 |

### 4.2 新方案建议新增的模块

| 设计对象 | 建议位置 |
|---|---|
| `projects` | `internal/types/project.go`、`internal/application/repository/project.go`、`internal/application/service/project.go`、[`internal/handler/`](../../internal/handler/) |
| `project_workspaces` | 同上，或单独 `project_workspace.go` |
| `devices` | `internal/device/` |
| `session_runs` | `internal/types/session_run.go`、`internal/application/repository/session_run.go`、`internal/application/service/session_run.go` |
| 公共在线框架 | 在 `internal/router/` 和 `internal/handler/` 接入账号 SSE 与关注集更新，复用进程内事件分发 |
| `run_reports` | `internal/application/repository/run_report.go` |
| 设备 WebSocket | `internal/device/`、`internal/router/routes_device.go` |
| 会话 SSE 与快照（1C） | `internal/handler/session/` |
| 前端项目 | `frontend/src/api/projects.ts`、[`frontend/src/views/`](../../frontend/src/views/) |
| 前端设备 | `frontend/src/api/devices.ts`、`frontend/src/composables/useDevices.ts` |
| 前端运行 | `frontend/src/api/runs.ts`、`frontend/src/composables/useSessionEvents.ts` |

---

## 5. Go 基础知识

不需要先学完整本 Go 书，先掌握下面这些就够读和改这个项目。

### 5.1 包、导入、模块

- 每个目录是一个 Go 包。
- 模块名是 `github.com/Tencent/WeKnora`，见 [go.mod](../../go.mod)。
- `internal/` 下的包只能被本模块导入。

例如：

```go
import "github.com/Tencent/WeKnora/internal/types"
```

### 5.2 结构体和标签

看 [types/session.go:91](../../internal/types/session.go#L91)：

```go
type Session struct {
    ID       string `json:"id" gorm:"type:varchar(36);primaryKey"`
    TenantID uint64 `json:"tenant_id" gorm:"index"`
    UserID   string `json:"user_id,omitempty" gorm:"type:varchar(512);index"`
}
```

- `json:"..."` 控制 JSON 字段名。
- `gorm:"..."` 控制数据库列、索引、类型。
- 新增字段时，通常要同时改：
  1. `types` 结构体；
  2. 数据库迁移；
  3. 前端类型定义。

### 5.3 接口和依赖倒置

看 [interfaces/session.go:82](../../internal/types/interfaces/session.go#L82)：

```go
AgentQA(ctx context.Context, req *types.QARequest, eventBus *event.EventBus) error
```

Handler 依赖 `interfaces.SessionService`，而不是具体实现。好处是可以替换实现、方便测试。

### 5.4 构造函数和依赖注入

看 [handler.go:89](../../internal/handler/session/handler.go#L89) 的 `NewHandler(...)`，以及 [container.go:701](../../internal/container/container.go#L701)：

```go
must(container.Provide(session.NewHandler))
```

- 项目使用 `go.uber.org/dig` 做依赖注入。
- `container.Provide` 注册构造函数；dig 按参数类型自动解析。
- 如果你给 `NewHandler` 增加一个新参数，必须确保容器里已经 `Provide` 了对应类型，否则启动时报错。

### 5.5 `context.Context`

项目大量使用 `ctx` 传递：

- 租户 ID
- 用户/权限
- 请求 ID
- 取消信号
- 超时

看 [qa.go:2085](../../internal/handler/session/qa.go#L2085)：

```go
ctx := logger.CloneContext(context.WithoutCancel(parentCtx))
```

`WithoutCancel` 的作用：HTTP 客户端断开后，仍要把最后的助手消息写进数据库。做设备运行回写时也要注意：用户关闭页面不等于停止运行。

### 5.6 错误处理

Handler 里常见：

```go
c.Error(errors.NewBadRequestError("invalid target"))
```

然后由 `middleware.ErrorHandler` 统一输出 JSON。新接口应返回稳定错误码，例如：

- `revision_conflict`
- `run_already_active`
- `target_offline`
- `capability_unavailable`

### 5.7 goroutine 和 channel

看 [qa.go:1540](../../internal/handler/session/qa.go#L1540) 左右：

```go
asyncDone := make(chan struct{})
go func() {
    defer close(asyncDone)
    ...
    serviceErr = h.sessionService.AgentQA(...)
}()
```

含义：

- 主 goroutine 负责把 SSE 事件写给浏览器；
- 后台 goroutine 跑 Agent；
- `asyncDone` 用于等待后台完成。

设备执行也类似：服务端不能阻塞 HTTP 请求等设备跑完，而是“创建运行 → 立即返回/持续推事件”。

### 5.8 数据库事务

看 [repository/session.go:35](../../internal/application/repository/session.go#L35)：

```go
r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
    ...
    return tx.Create(session).Error
})
```

多设备功能里，至少这些操作要放在事务里：

- 创建用户消息 + 助手占位消息 + `session_run`；
- 更新运行终态 + 写最终消息和步骤；
- 设备回报去重 + 更新 run 状态。

### 5.9 迁移

- PostgreSQL 用 [`migrations/versioned/`](../../migrations/versioned/)。
- SQLite 用 [`migrations/sqlite/`](../../migrations/sqlite/)。
- 选择逻辑在 [migration.go:106](../../internal/database/migration.go#L106)：

  ```go
  migrationsPath := "file://migrations/versioned"
  if strings.HasPrefix(dsn, "sqlite3://") {
      migrationsPath = "file://migrations/sqlite"
  }
  ```

- 新增表时两边都要写。
- [migration_sqlite_versioned_schema_test.go](../../internal/database/migration_sqlite_versioned_schema_test.go) 里维护了“SQLite 必须和 PostgreSQL 对齐”的表清单，新增表要加进去。

### 5.10 测试

- Go 测试文件以 `_test.go` 结尾。
- 常用 `github.com/stretchr/testify/require`。
- 先跑单包，不要一上来 `go test ./...`：

  ```powershell
  Set-Location "D:\code\腾讯知识库\WeKnora"
  go test ./internal/handler/session -run TestAgentQA -v
  go test ./internal/database -run TestSQLiteVersionedSchema -v
  ```

- 前端测试：

  ```powershell
  Set-Location "D:\code\腾讯知识库\WeKnora\frontend"
  npx tsx --test src/views/chat/sessionLoad.test.ts
  npm run type-check
  ```

---

## 6. Vue 基础知识

### 6.1 单文件组件

看 [chat/index.vue:233](../../frontend/src/views/chat/index.vue#L233)：

```vue
<script setup>
import { ref, computed, watch } from 'vue'
...
</script>
```

- `<template>`：页面结构。
- `<script setup>`：组合式 API，变量和函数可直接在模板使用。
- `<style>`：样式。

### 6.2 `ref`、`computed`、`watch`

```ts
const isReplying = ref(false)
const currentSession = ref(null)
const canSend = computed(() => !!currentSession.value?.id)
watch(session_id, () => { ... })
```

- `ref` 包装响应式值，读写用 `.value`。
- `computed` 派生状态。
- `watch` 监听变化，常用来在切换会话时清理状态。

### 6.3 模板指令

```vue
<div v-if="showExecution">...</div>
<div v-for="device in devices" :key="device.id">...</div>
<button @click="selectExecution('local', device.id)">...</button>
<input v-model="query" />
```

### 6.4 组件通信

```ts
const props = defineProps<{ sessionId: string }>()
const emit = defineEmits<{ (e: 'target-change', mode: string): void }>()
```

### 6.5 Pinia

```ts
const settings = useSettingsStore()
const { isAgentStreamMode } = storeToRefs(settings)
```

- `useXxxStore()` 获取 store。
- `storeToRefs` 保留响应式。
- 全局状态放 [`frontend/src/stores/`](../../frontend/src/stores/)，页面局部状态优先放组件内。

### 6.6 API 封装

看 [request.ts:287](../../frontend/src/utils/request.ts#L287)：

```ts
export function get<T = any>(url: string, config?: any): Promise<WithStatus<T>> {
  return instance.get<T>(url, config) as unknown as Promise<WithStatus<T>>
}
```

新增接口时通常写：

```ts
// frontend/src/api/projects.ts
export function listProjects(scope: ProjectRequestScope) {
  return get<{ data: Project[] }>('/api/v1/projects', scope)
}
```

`scope` 里的 `expectedUserId`、`expectedTenantId` 用来防止切换账号或租户后旧请求写错地方。切换共享空间时另行丢弃旧视图的响应。

### 6.7 SSE

看 [streame.ts:236](../../frontend/src/api/chat/streame.ts#L236)：

```ts
await Promise.race([idle, fetchEventSource(url, {
  method: streamMethod,
  headers: { ... },
  body: JSON.stringify(postBody),
  onmessage: (ev) => { ... },
  onerror: (err) => { ... },
})])
```

- `fetchEventSource` 来自 `@microsoft/fetch-event-source`，支持 POST、Header。
- 现有单轮流的事件通常是 JSON，包含 `response_type`、`content`、`data`。公共在线通知的格式见阶段 5。
- 聊天页把事件交给 [useChatStreamHandler.ts](../../frontend/src/composables/useChatStreamHandler.ts) 渲染成消息、工具卡、确认卡。

### 6.8 路由和 i18n

- 聊天页路由：[router/index.ts:206](../../frontend/src/router/index.ts#L206) `/platform/chat/:chatid`
- 国际化：`const { t } = useI18n()`，文案 key 放在 [`frontend/src/i18n/locales/`](../../frontend/src/i18n/locales/)。
- 新增文案后运行：

  ```powershell
  Set-Location "D:\code\腾讯知识库\WeKnora\frontend"
  npm run check-i18n
  ```

---

## 7. 从需求到实现的分阶段指引

各阶段按主题编号。阶段 0 之后先做阶段 5 的公共连接和会话同步，按需补齐阶段 1 的会话字段。项目、设备和指定执行随后按阶段 1 至 4 推进，最后接入阶段 6。

### 阶段 0：准备与基线

**做什么**

1. 建分支：

   ```powershell
   Set-Location "D:\code\腾讯知识库\WeKnora"
   git switch -c feat/multi-device
   ```

2. 跑通现有聊天：
   - 启动 `make dev-start`、`make dev-app`、`make dev-frontend`。
   - 登录、新建会话、发送 Agent 消息。

3. 阅读设计稿：
   - [多设备会话执行技术方案](multi-device-session-execution-technical-plan.md)
   - [多设备 Agent 工作台设计](multi-device-session-execution.md)

4. 把设计稿第 8 节验收场景抄成清单，后面每阶段打勾。

**验证**

- `http://localhost:5173` 能登录。
- 发送消息能看到逐字回复。
- Network 中 `agent-chat` 返回 `text/event-stream`。

---

### 阶段 1：数据模型与迁移

**目标**：按接入顺序补齐业务字段和表。会话同步先用现有会话和消息记录，增加业务版本及必要的幂等记录。

**改哪里**

1. 新增类型：
   - `internal/types/project.go`
   - `internal/types/device.go`
   - `internal/types/session_run.go`
   - `internal/types/run_report.go`

   对应目录：[`internal/types/`](../../internal/types/)

2. 新增迁移：
   - [`migrations/versioned/`](../../migrations/versioned/) 从 `000150_*` 开始
   - [`migrations/sqlite/`](../../migrations/sqlite/) 从 `000065_*` 开始

3. 更新 [migration_sqlite_versioned_schema_test.go](../../internal/database/migration_sqlite_versioned_schema_test.go) 的 `versionedSQLiteTables`。

4. 在 [types/session.go:91](../../internal/types/session.go#L91) 增加 `ProjectID *string` 等字段；在 [SessionLastRequestState](../../internal/types/session.go#L367) 增加目标类型/设备 ID 的记忆字段。

**为什么**

- `projects` 是业务对象，不是现有 Lite 的 `HostWorkspaceDir`。
- `session_runs` 才能表达“这一轮到底在哪个设备执行、第几次尝试、是否终态”。
- 业务历史、后台任务和幂等结果独立保存。在线通知不入库，断线后查询当前业务记录。

**关键约束**

- 不要改已应用的迁移文件，只新增。
- PostgreSQL 和 SQLite 都要有。
- 资料只归账号，包含公司账号。分别记录所有者账号、创建人和每次实际操作者。共享空间只组织成员、原件引用和权限，不作为登录身份。所有读写保留租户隔离。
- `(session_id, client_request_id)` 加唯一索引。
- `run_reports` 用 `(run_id, attempt, source_seq)` 做唯一键，保证重复回报幂等。
- `session_runs.runtime_spec` 只存服务端生成的可持久化配置，不存模型密钥、Cookie、令牌。

**建议表结构**

```sql
-- projects
id, tenant_id, owner_account_id, created_by, name, instructions, revision,
archived_at, created_at, updated_at

-- project_workspaces
project_id, device_id, directory, created_at, updated_at
UNIQUE(project_id, device_id)

-- devices
id, tenant_id, user_id, display_name, platform, agent_version,
capabilities JSON, last_seen_at, credential_digest, created_at

-- session_runs
id, session_id, assistant_message_id, client_request_id,
target_kind, device_id, project_id, project_revision,
runtime_spec JSON, status, attempt, lease_until, created_at, updated_at
UNIQUE(session_id, client_request_id)

-- run_reports
run_id, attempt, source_seq, payload JSON, created_at
UNIQUE(run_id, attempt, source_seq)
```

**验证**

```powershell
Set-Location "D:\code\腾讯知识库\WeKnora"

# PostgreSQL
make migrate-up
make migrate-version

# SQLite 迁移测试
go test ./internal/database -run TestSQLiteVersionedSchema -v
```

进入数据库确认表：

```powershell
docker compose exec postgres psql -U postgres -d WeKnora -c "\dt"
```

---

### 阶段 2：项目 CRUD（第一个垂直切片）

**目标**：完成一个不涉及设备的完整业务闭环，熟悉五层链路。

**改哪里**

1. 接口：`internal/types/interfaces/project.go`（参考 [`interfaces/`](../../internal/types/interfaces/)）
2. 仓库：`internal/application/repository/project.go`（放在 [`repository/`](../../internal/application/repository/) 下）
3. 服务：`internal/application/service/project.go`（放在 [`service/`](../../internal/application/service/) 下）
4. Handler：[`internal/handler/`](../../internal/handler/) 下的项目 handler
5. 路由：`internal/router/routes_projects.go`
6. 容器：[container.go](../../internal/container/container.go) 增加 `Provide`
7. 前端：
   - `frontend/src/api/projects.ts`
   - [`frontend/src/views/`](../../frontend/src/views/) 下的项目页面
   - [router/index.ts](../../frontend/src/router/index.ts) 增加项目页路由
   - 侧边栏/菜单入口

**为什么**

项目功能覆盖“handler → service → repository → DB → 前端页面”的完整链路，难度低，适合先熟悉项目。

**接口建议**

```text
GET    /api/v1/projects
POST   /api/v1/projects
GET    /api/v1/projects/:id
PATCH  /api/v1/projects/:id
DELETE /api/v1/projects/:id
```

**权限与版本**

- 先核对租户和登录账号，再按项目归属或共享授权检查本次操作。移除共享引用不删除原件。
- `PATCH` 带 `revision` 条件；旧版本返回 `revision_conflict`。
- 删除或归档项目只影响后续发送，不删除历史消息和运行记录。

**验证**

```powershell
$headers = @{ Authorization = "Bearer $token"; "Content-Type" = "application/json" }

Invoke-RestMethod -Method Post -Uri http://localhost:8080/api/v1/projects `
  -Headers $headers -Body '{"name":"季度汇报"}'

Invoke-RestMethod -Uri http://localhost:8080/api/v1/projects `
  -Headers $headers
```

前端验证：

- 项目列表出现新项目。
- 刷新后仍存在。
- 未获授权的其他账号看不到；获授权的成员只能执行允许的操作。

---

### 阶段 3：设备注册、心跳、列表

**目标**：让网页能看到“同账号下有哪些电脑、是否在线”。

**建议实现顺序**

1. 先做 HTTP 注册/心跳/列表，验证闭环。
2. 再替换为 WebSocket，支持 `run.start`、`run.ack`、`run.events`、`run.cancel`。

这是新实现的分步策略，不依赖任何废弃改动。

**改哪里**

1. 新增 `internal/device/`：
   - `store.go`：设备注册、心跳、撤销、在线租约。
   - `http.go`：网页用户接口。
   - `ws.go`：设备 WebSocket。
2. 路由：`internal/router/routes_device.go`
3. 容器：[container.go](../../internal/container/container.go) 注册设备服务和 handler。
4. 前端：
   - `frontend/src/api/devices.ts`
   - 输入区设备选择器
5. 桌面端：
   - [`cmd/desktop/`](../../cmd/desktop/) 登录后注册设备、发送心跳、建立 WebSocket。

**为什么**

- 设备凭据不是用户令牌，不能直接塞进 `Authorization` 当用户身份用。
- 服务端必须根据凭据推导 `tenant_id`、`user_id`，不能相信请求体里的账号。
- 在线状态应由租约/心跳时间计算，不能只靠一个布尔值。

**WebSocket 认证注意**

浏览器 WebSocket 握手不能带 `Authorization` Header。现有 sandbox terminal/desktop 已经提供了 ticket 方案：

- [routes_chat.go:181](../../internal/router/routes_chat.go#L181) 注册在全局认证之前。
- [sandbox_terminal_ws.go:150](../../internal/handler/session/sandbox_terminal_ws.go#L150) 通过 `ticket` 查询参数完成认证。
- [router.go:216](../../internal/router/router.go#L216) 是全局认证中间件的位置。

设备 WebSocket 建议：

1. 已登录用户 `POST /api/v1/devices/connect-ticket` 获取一次性 ticket。
2. 桌面端用 ticket 建立 `GET /api/v1/devices/connect?ticket=...`。
3. 服务端校验 ticket、租户、账号、设备归属。
4. 连接建立后发送 `hello`、`heartbeat`，服务端维护连接租约。
5. 断开或租约过期后标记离线。
6. 多副本通过 Redis 通知持有连接的实例。

**验证**

1. 桌面端登录后，网页 `GET /api/v1/devices` 返回设备。
2. 设备心跳正常时 `online=true`。
3. 停掉桌面端，等待租约过期，变为离线。
4. 撤销设备后，旧凭据不能再心跳。
5. 同一账号两台设备同时在线，按设备 ID 区分。

---

### 阶段 4：指定设备发送一轮（最小闭环）

**目标**：网页选择设备发送一条消息，设备执行，网页看到回复。

**请求结构建议**

```json
{
  "query": "列出当前目录并总结",
  "agent_enabled": true,
  "agent_id": "xxx",
  "project_id": "xxx",
  "target": {
    "kind": "device",
    "device_id": "xxx"
  },
  "client_request_id": "uuid"
}
```

**改哪里**

1. 前端：
   - [chat/index.vue:1737](../../frontend/src/views/chat/index.vue#L1737) 附近选择 endpoint。
   - [chat/index.vue:1745](../../frontend/src/views/chat/index.vue#L1745) 的 `startStream` 增加 `target`、`project_id`、`client_request_id`。
   - [streame.ts:74](../../frontend/src/api/chat/streame.ts#L74) 的 `startStream` 参数和 `postBody` 增加这些字段。
2. 请求类型：
   - [types.go:49](../../internal/handler/session/types.go#L49) `CreateKnowledgeQARequest` 增加：
     ```go
     ProjectID       *string `json:"project_id,omitempty"`
     Target          *Target `json:"target,omitempty"`
     ClientRequestID string  `json:"client_request_id,omitempty"`
     ```
3. 解析和校验：
   - [qa.go:198](../../internal/handler/session/qa.go#L198) `parseQARequest`
   - 校验 session 归属、项目归属、设备归属、设备能力、项目目录是否存在。
4. 执行分支：
   - [qa.go:1403](../../internal/handler/session/qa.go#L1403) `executeQA`
   - 新增 `executeDeviceQA`：创建 run、落消息、派发、回写。
5. 运行记录：
   - 新增 `session_run` 创建逻辑。
   - 事务内：创建用户消息、助手占位消息、run。
   - 用 `(session_id, client_request_id)` 唯一约束实现重复发送幂等。
   - 用数据库决定能否开新轮，替代/补充当前 `StreamManager.SetLiveRun`。
6. 设备派发：
   - WebSocket：`run.start`、`run.ack`、`run.events`、`run.cancel`。
   - HTTP 轮询版：设备 `claim`、`report`、`finish`。
7. 设备执行：
   - [`cmd/desktop/`](../../cmd/desktop/)：收到 `run.start` 后构建本地 Agent 上下文。
   - 复用 [agent/engine.go](../../internal/agent/engine.go) 或实现轻量执行循环。
   - 执行文件工具、Shell 工具，按策略确认。
   - 通过 `run.events` 回报。
8. 服务端回写：
   - 用 `run_id` 定位助手消息。
   - 最终消息、步骤和运行终态一起提交，成功后发布轻量通知。
   - 同一终态只处理一次。

**为什么**

- 执行位置必须固定在“本轮”，不能中途换机。
- 设备离线不能静默回退到服务端；要明确报错。
- `client_request_id` 保证用户重试不会产生两条助手消息。
- 服务端仍然负责权限、项目快照、运行记录和最终事实。

**验证**

最少写四个测试：

1. `target=server` 走原链路，行为不变。
2. `target=device` 且设备在线：run 创建、设备领取、助手消息完成。
3. 同一 `client_request_id` 重发：返回同一个 run，不新增助手消息。
4. 设备离线：返回 `target_offline`，不创建可用回复。

手工验证：

```powershell
# 1. 网页选择设备发送
# 2. 查看数据库
docker compose exec postgres psql -U postgres -d WeKnora `
  -c "select id, session_id, assistant_message_id, target_kind, device_id, status from session_runs order by created_at desc limit 5;"

# 3. 查看设备日志，确认收到 run
# 4. 查看网页 SSE 事件
```

**Windows 限制**

- [winhost/backend.go:17](../../internal/localsandbox/winhost/backend.go#L17) 明确返回 `ErrUnsupportedPlatform`。
- 当前设计稿只承诺 macOS 本机工具执行。
- Windows 端可以先支持登录、服务端对话、观察运行；本机文件/Shell 执行应明确提示平台不支持，不能假装成功。

---

### 阶段 5：事件、订阅、断线恢复

**目标**：先让两个客户端自动同步会话列表，再让打开同一会话的两端实时看到消息和运行进度。

**改哪里**

1. **公共连接。** 每个客户端为每个登录账号自动建立一条 `GET /api/v1/sync/events` SSE。服务端核对租户和账号，建立个人订阅后发 `ready`。客户端取出 `data.connection_id`。业务模块只用本地 `on` 监听。
2. **自动关注。** 打开或关闭共享空间、增减高频资源时，客户端自动 `PUT /api/v1/sync/connections/:id/subscriptions`。`:id` 使用本次连接 ID。每次提交完整关注集，例如 `{"revision":3,"workspaces":["w-1"],"resources":[]}`。服务端核对连接归属和权限，按递增的 `revision` 替换集合，旧请求不能覆盖新集合。个人变化无需声明。
3. **会话列表。** 账号流 `ready` 后查 `GET /api/v1/sessions?source=web`，新增关注范围等声明生效后再查。查询期间缓存变化。列表返回后按会话 ID 和版本合并查询结果、创建回执及通知。缺详情时按 ID 查询，保留删除版本，避免旧响应恢复已删除的会话。
4. **提交后发布。** 会话服务提交业务数据和版本成功后才发布轻量通知。发送前复核租户、权限和订阅，同一连接命中多个范围按 `event_id` 去重。`subject.version` 用十进制字符串传输，按数值比较。示例：

   ```json
   {
     "event_id": "e-17",
     "type": "session.updated",
     "schema_version": 1,
     "occurred_at": "2026-12-17T09:00:00Z",
     "subject": { "type": "session", "id": "s-3", "version": "12" },
     "data": {}
   }
   ```

5. **会话详情（1C）。** 打开会话时独立连接 `GET /api/v1/sessions/:id/events`。收到该流的 `ready` 后再查 `GET /api/v1/sessions/:id/snapshot`。暂存查询期间的片段，按消息 ID、段 ID 和快照中的段序号跳过重复内容，只追加连续的新片段，发现缺口就重取快照。
6. **恢复。** 重连先核权，等新连接 `ready` 后重报完整关注集，重新初始化当前模块，后台模块按需加载。回到前台和周期校准时重查现状，修正漏收。

**为什么**

原有单轮 SSE 跟随一次 POST 请求，按消息续流继续可用。公共连接跨轮接收变化，先连再查可以缓存查询期间的更新。恢复直接读业务现状，无需持久同步日志、历史回放、事件游标或 `changes` 接口。

**验证**

1. A、B 登录同一账号。B 的列表查询尚未返回时，A 创建并改名，B 最终只显示一条最新记录。
2. 两端打开同一会话。A 发送消息，B 无需刷新就能看到消息和回复。重复片段不重显，跳号时重取快照。
3. B 断网 10 秒再恢复，重新核权、声明关注集并查到当前结果。
4. 打开和关闭共享空间，确认账号连接仍只有一条，旧修订不覆盖新集合，撤权后收不到相关内容。
5. 删除会话并模拟通知丢失，另一端回到前台或周期校准后清理本地数据。

---

### 阶段 6：确认、停止、恢复、产物

**目标**：补齐设计稿第 6、7、8 节。

**改哪里**

- 确认：复用 [resume.go](../../internal/handler/session/resume.go)、HITL 相关包。
- 停止：[stream.go:250](../../internal/handler/session/stream.go#L250) `StopSession`，增加按 run 转发到设备。
- 恢复：`agent_run_suspensions` 相关逻辑，绑定 run 和设备。
- 产物：[`artifact_*`](../../internal/handler/session/) 处理器，按 run 权限校验上传/下载。

**验证**

按设计稿第 8 节逐条验收：

- 同时确认只生效一次。
- 停止后不再产生新工具调用。
- 设备掉线后结果未知的文件写入不自动重跑。
- 产物在网页和桌面都能下载，并能定位来源消息。

---

## 8. 常见问题与排错

| 现象 | 可能原因 | 排查 |
|---|---|---|
| `make dev-start` 失败 | Docker 未启动、端口占用 | `docker compose ps`、`make dev-logs` |
| 后端连不上数据库 | 本地进程用了 `DB_HOST=postgres` | 用 `make dev-app`，或设 `DB_HOST=127.0.0.1` |
| Swagger 404 | `GIN_MODE=release` | 改成 `debug` |
| 前端请求 404 | 代理目标不对 | 看 [vite.config.ts:51](../../frontend/vite.config.ts#L51)、`VITE_DEV_PROXY_TARGET` |
| 401/403 | token 过期、租户头不对、API Key 权限不足 | 看 `Authorization`、`X-Tenant-ID`、RBAC |
| 单轮 SSE 一直不结束 | 服务端没发终态、客户端没处理 `done` | 看 [handleAgentEventsForSSE](../../internal/handler/session/stream.go#L369)、Network EventStream |
| 单轮续流 404 | message_id 不属于该 session | 看 [ContinueStream](../../internal/handler/session/stream.go#L37)、`continue-stream` |
| `another turn is already running` | 当前 live run 未清理 | 看 `SetLiveRun`/`ClearLiveRun`、run 终态 |
| Gin 启动 panic：wildcard conflict | 同一 HTTP 方法下路径参数名不一致 | 参考 [routes_chat.go](../../internal/router/routes_chat.go) 注释，统一 `:id`/`:session_id` |
| 迁移 dirty | 迁移中途失败 | `make migrate-version`、`make migrate-force version=...`，先备份 |
| SQLite 缺表 | 只写了 versioned 迁移 | 同步写 [`migrations/sqlite/`](../../migrations/sqlite/)，更新 parity 测试 |
| 设备一直离线 | 心跳没发、租约时间太短、凭据错误 | 看设备日志、`last_seen_at`、服务端时间 |
| 设备重复执行 | 回报没去重 | 用 `(run_id, attempt, source_seq)` 唯一键 |
| 本机工具在 Windows 不执行 | Windows 沙箱后端未实现 | [winhost/backend.go:17](../../internal/localsandbox/winhost/backend.go#L17) 返回 `ErrUnsupportedPlatform` |
| 前端类型报错 | API 类型没同步 | `npm run type-check`，改 [`frontend/src/api/`](../../frontend/src/api/) |
| i18n 缺 key | 只加了一个语言 | `npm run check-i18n`，补所有 locale |

几个容易踩的坑：

1. **不要把 Lite 的 `project_dir` 当成新项目。**  
   [handler/session/types.go:16](../../internal/handler/session/types.go#L16) 的 `ProjectDir` 和 [types/session.go:152](../../internal/types/session.go#L152) 的 `HostWorkspaceDir` 是 Lite 本机沙箱目录绑定，不是设计稿里的 `projects` 业务对象。
2. **不要让客户端上传可生效的权限配置。**  
   `runtime_spec` 必须服务端生成，客户端只能提交 `project_id`、`target` 等引用。
3. **设备凭据和用户 JWT 要分开。**  
   设备接口如果放在全局 `middleware.Auth` 后面，浏览器 WebSocket 握手又带不了 Header，会很难处理。参考现有 sandbox terminal/desktop 的 ticket 方案。
4. **写数据库时不要用请求的 `ctx` 直接写终态。**  
   用户关页面会取消请求；参考 [qa.go:2085](../../internal/handler/session/qa.go#L2085) 的 `context.WithoutCancel` 用法。
5. **不要静默换执行端。**  
   设备离线就报错，不能自动改用服务端，否则用户以为文件写在本机，实际写到云端。

更多通用问题见：

- [常见问题排查](../../website-docs/01-getting-started/05-troubleshooting.md)
- [开发指南](../../website-docs/06-development/01-dev-guide.md)

---

## 9. 建议的学习与开发顺序

### 第 1 天：跑起来 + 看懂一条消息

- 启动 Docker 或本地开发模式。
- 登录、新建会话、发送消息。
- 用 Network 看 SSE。
- 读：
  - [chat/index.vue:1737](../../frontend/src/views/chat/index.vue#L1737)
  - [streame.ts:74](../../frontend/src/api/chat/streame.ts#L74)
  - [qa.go:1193](../../internal/handler/session/qa.go#L1193)
  - [qa.go:1403](../../internal/handler/session/qa.go#L1403)
  - [session_agent_qa.go:46](../../internal/application/service/session_agent_qa.go#L46)

### 第 2 天：Go 基础 + 分层

- 读 [types/session.go](../../internal/types/session.go)、[interfaces/session.go](../../internal/types/interfaces/session.go)。
- 读 [handler.go:185](../../internal/handler/session/handler.go#L185) 到 `sessionService.CreateSession`。
- 读 [repository/session.go:35](../../internal/application/repository/session.go#L35)。
- 追踪会话列表的 handler → service → repository，接入公共账号 SSE，确认 `ready` 后再查列表。
- 验证：`go test`、Swagger、前端调用。

### 第 3 天：Vue 基础 + 项目页

- 读 [chat/index.vue](../../frontend/src/views/chat/index.vue) 的 `<script setup>`。
- 读 [request.ts](../../frontend/src/utils/request.ts)。
- 先验证会话侧栏按 ID 和版本合并，再新建 `frontend/src/views/projects/Projects.vue`，调用项目列表接口。
- 验证：页面显示、刷新、类型检查。

### 第 4 天：设备注册与在线状态

- 先做 HTTP 版，不要一上来 WebSocket。
- 设备注册、心跳、列表、撤销。
- 验证：桌面端启动/停止，网页在线状态变化。

### 第 5 天：指定设备执行一轮

- 先支持文本 + 目录/读/写文件。
- 验证：网页选设备发送，设备落盘，网页看到回复。
- 接入设备 WebSocket，验证设备断线后按租约恢复。

---

## 10. 常用命令速查

```powershell
Set-Location "D:\code\腾讯知识库\WeKnora"

# 启动基础设施
make dev-start

# 启动后端（支持 Air 热重载）
make dev-app

# 启动前端
make dev-frontend

# 健康检查
Invoke-RestMethod http://localhost:8080/health

# 后端测试（先跑单包）
go test ./internal/handler/session -run TestXxx -v
go test ./internal/database -run TestSQLiteVersionedSchema -v

# 编译检查
go build ./cmd/server

# 前端类型检查
Set-Location frontend
npm run type-check

# 前端单测
npx tsx --test src/views/chat/sessionLoad.test.ts

# 查看迁移版本
Set-Location ..
make migrate-version

# 查看数据库
docker compose exec postgres psql -U postgres -d WeKnora
```

---

**范围建议**：先用公共在线框架跑通双端会话列表和会话详情同步，再用阶段 1 至 4 的 HTTP 轮询版跑通“网页选设备 → 设备执行 → 网页看到结果”，随后补齐设备 WebSocket、确认和产物。
