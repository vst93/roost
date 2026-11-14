# Hermes 接入：走官方服务接口（API-first），而不是直读 state.db

> 2026-11-14 · 结论：**直读 `state.db` 只作回退**。正路是 `hermes serve` 的 REST + JSON-RPC WebSocket。
> 依据：本机 hermes-agent 0.23.1 源码（`hermes_cli/web_routers/sessions.py`、`tui_gateway/`）+ 官方手机 app 架构文档 + 两个成熟第三方客户端（hermes-desktop、hermes-android）的实现笔记。

## 1. 为什么现在这样是错的

M0-H 直接以 `mode=ro` 打开 `~/.hermes/state.db` 读 `sessions` / `messages` / FTS5。好处是零依赖、快；代价是：

- **耦合内部 schema**：表结构、`active/compacted` 语义、`effective_activity` 索引都是实现细节，Hermes 升级就可能变。
- **拿不到实时性**：只能轮询；没有流式增量。
- **拿不到审批**：`approval` / `clarify` 是 WS 上的**服务端请求**，只存在于运行时，DB 里没有。
- **拿不到运行态**：正在跑的 turn、queued、interrupt、steer 都不在 DB 里。
- **写侧只能起子进程**：`hermes chat -q` 每次都要拉起一个 Python 进程，慢且和用户当前会话隔离。

官方客户端（Hermes Desktop / 手机 app / dashboard）全部走服务接口，说明这套面是稳定契约。

## 2. 两套服务面（别混）

| | 后端 `hermes serve`（dashboard / Desktop / 手机 app 用） | API server `hermes gateway`（`API_SERVER_ENABLED=true`） |
|---|---|---|
| 端口 | 9119（默认，loopback） | 8642 |
| REST | `/api/*` | `/v1/*` + 部分 `/api/*` |
| 实时 | **JSON-RPC 2.0 over WS `/api/ws`**（tui_gateway） | SSE（`POST /v1/runs` → `GET /v1/runs/{id}/events`） |
| 鉴权 | loopback token；非 loopback 走 basic auth + PKCE → Bearer | `Authorization: Bearer <API_SERVER_KEY>` |
| 覆盖 | 会话、聊天流、审批、命令、模型、工具、技能、MCP、profile、cron | 会话列表/transcript、runs、模型/技能/工具集、jobs |

roost 先接**后端 `hermes serve`**（信息最全，官方手机 app 同款），`hermes gateway` 后置。

## 3. 鉴权（本机已确认）

- **Token 模式**（仅 loopback 对端）：固定 token 启动 `HERMES_DASHBOARD_SESSION_TOKEN=<secret> hermes serve`
  - REST：`X-Hermes-Session-Token: <token>`
  - WS：`/api/ws?token=<token>`
  - token 也可能在 `~/.hermes/dashboard-token.txt`；loopback 的 `GET /` 会把它嵌进 `window.__HERMES_SESSION_TOKEN__`（可"自动探测"）
- **密码模式**（非 loopback）：`dashboard.basic_auth` + PKCE（`/auth/native/authorize` → `/auth/password-login` → `/auth/native/token` → Bearer），WS 用 `/api/auth/ws-ticket` 换一次性 ticket。
- `GET /api/health` 公开，返回 `{ok, auth_required}`；`GET /api/status` 免鉴权给版本与 `auth_required`。

## 4. REST 面（本机 0.23.1 源码核对）

| 用途 | 端点 |
|---|---|
| 会话列表 | `GET /api/sessions?limit=&offset=`（支持 `order=recent`，行内含 `unread`/`last_read_at`/`last_active`） |
| 搜索 | `GET /api/sessions/search` |
| 单会话 | `GET /api/sessions/{id}` |
| **transcript** | `GET /api/sessions/{id}/messages`（另有 `/timeline`、`/messages/around`、`/export`） |
| 统计 | `GET /api/sessions/stats` |

## 5. WS 面（`/api/ws`，JSON-RPC 2.0，一帧一个 JSON）

握手：服务端先发 `event gateway.ready {heartbeat:true, replay_epoch}` → 客户端必须回
`client.capabilities {server_requests:true}`（不回，agent 就没法向你提问/要审批）。

| 方向 | 帧 | 说明 |
|---|---|---|
| C→S | `session.list` / `session.create {source,cols}` / `session.resume {session_id}` | 返回 runtime `session_id`（8 hex）+ `stored_session_id` |
| C→S | `prompt.submit {session_id, text}` | 返回 `{status:"streaming"\|"queued"}` |
| C→S | `session.interrupt {session_id}` | 中断当前 turn |
| C→S | `session.events.since {session_id, last_seen}` | 断线补发 + 重新投递未决的服务端请求 |
| S→C | `event message.start / reasoning.delta / thinking.delta / tool.generating / tool.start / tool.complete / message.delta / message.interim / session.usage / message.complete` | 流式渲染所需的全部事件；`seq` 每会话单调递增 |
| S→C 请求 | `approval {session_id, command, choices:[once,session,always,deny]}` | **客户端回 `{choice}`** |
| S→C 请求 | `clarify {…}` | 回 `{answers:{qid:answer}}` |
| S→C 请求 | `sudo` / `secret` / `vault.*` | 回 `{value}` |
| 心跳 | `gateway.ping`（15s） | — |

**这解释了为什么"审批/中断"在 DB 方案里做不了**：它们根本不在 DB 里。

## 6. 迁移方案（M7）

1. **连接配置**（先做设置页）：`hermes.base_url` + 认证方式（token / 密码）+ 可选 profile 路径。
2. **Hermes adapter v2**：
   - `Sessions()` → `GET /api/sessions`
   - `Transcript()` → `GET /api/sessions/{id}/messages`
   - `Send()` → WS `session.resume`（首次）+ `prompt.submit`，把事件映射成现有 `proto.Event`
   - `Watch()` → 同一条 WS 的事件流（含 `approval`/`clarify`）
   - `Interrupt()` → `session.interrupt`
   - `Approve()` → 回 `{choice}`
3. **回退**：`hermes serve` 不可达时才用现有 DB 只读实现，UI 通道标签显示 `local · state.db`（D0 的可解释性）。
4. **删除条件**：API 面覆盖 DB 面的全部能力且稳定一个版本后，DB 只保留"离线查看历史"用途。

## 7. 参考实现（成熟经验）

| 项目 | 栈 | 接入方式 | 值得抄的 |
|---|---|---|---|
| 官方手机 app（`apps/mobile`） | Expo/RN | dashboard/TUI gateway 的 JSON-RPC WS；token 或 OAuth ticket | 事件→卡片映射；`approval.request`/`clarify.request` 变成可点按钮 |
| hermes-desktop（fathah，14.5k★） | Electron | 本地 `127.0.0.1:8642` 或远端 URL + API key；SSE 流式 | 首次引导（本地安装 vs 远端）、SSE 解析、会话/搜索/配置全走 API、设置页分屏 |
| hermes-android（azygoss） | Kotlin | `/api/ws` + `/api/*` 双通道 | 协议文档、token/PKCE 两种登录、连接配置多档 |

**共同点**：没有一个是直读 SQLite 的。这基本可以判定我们该换。
