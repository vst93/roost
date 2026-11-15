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
| 鉴权 | 部署 session token（loopback 旧 header / 远端 Bearer）；也支持 basic auth + PKCE（见 §3） | `Authorization: Bearer <API_SERVER_KEY>` |
| 覆盖 | 会话、聊天流、审批、命令、模型、工具、技能、MCP、profile、cron | 会话列表/transcript、runs、模型/技能/工具集、jobs |

roost 先接**后端 `hermes serve`**（信息最全，官方手机 app 同款），`hermes gateway` 后置。

## 3. 鉴权（2026-11-16 实测，含远端）

两个机制，同一个服务面。`GET /api/status` 免鉴权，用 `auth_providers` 公布本实例接受哪些。

### 3.1 token 模式（loopback 与远端都可用）

`HERMES_DASHBOARD_SESSION_TOKEN=<secret> hermes serve` 起的实例。

| 通道 | loopback | 远端（gated / dashboard 之后） |
|---|---|---|
| REST | `X-Hermes-Session-Token: <token>` | `Authorization: Bearer <token>` |
| WS | `ws://…/api/ws?token=<token>` | `wss://…/api/ws?ticket=<ticket>`（先换 ticket） |

远端实测（`https://her.meimingzi.top`，hermes 0.23.1）：

- `GET /api/status` → 200 `{"auth_required":true,"auth_providers":["basic","session-token"],"auth_flows":["cookie","native_pkce"]}`
- `GET /api/sessions` 带 `Authorization: Bearer <token>` → 200；`Bearer wrong` → 401
  `{"error":"session_expired","reason":"invalid_or_expired_session","login_url":"/login"}`
- 旧 header `X-Hermes-Session-Token` 在 gated 中间件**也**认（实测 200），但 Bearer 是正路
- `POST /api/auth/ws-ticket` 带 Bearer → 200 `{"ticket":"…","ttl_seconds":30}`
- `wss://…/api/ws?ticket=<ticket>` → **101**（握手成功，之后照常 `gateway.ready`）

roost 的取法（`internal/hermes/rest.go` 的 `Authorize`、`ws.go` 的 `Dial`）：
loopback 发旧 header、远端发 Bearer（各发一个，不并发）；WS 先 `?token=`，若 401/403
则 `POST /api/auth/ws-ticket` 再 `?ticket=` 重连一次。

### 3.2 账号密码模式（`dashboard.basic_auth`，M51-H23 已实现）

实例配了 `dashboard.basic_auth` 时，`/api/status` 的 `auth_providers` 里会出现 `basic`。
roost 程序化走 RFC 8252 的 native PKCE 四步，**不需要浏览器**（`internal/hermes/pkce.go`）：

1. `GET /auth/native/authorize?provider=basic&code_challenge=<S256>&code_challenge_method=S256&redirect_uri=http://127.0.0.1:<free>/cb&state=<s>`
   → **302 `/login`** + `Set-Cookie: hermes_session_pkce=…`（**必须带 cookie jar**，
   pending 授权就是按这个 cookie 存的）。`redirect_uri` 必须是 RFC 8252 canonical loopback
   （`http://127.0.0.1:<port>/…`，不许 `localhost`、不许 userinfo/片段）；`code_challenge_method`
   非 `S256` → 400。roost 绑 `127.0.0.1:0` 拿一个空闲端口再关掉，只为拼出这个 URI。
2. `POST /auth/password-login`（同一 cookie jar）`{"provider":"basic","username":…,"password":…,"next":""}`
   → `{"ok":true,"next":"http://127.0.0.1:<free>/cb?code=<gw_code>&state=<s>"}`；
   错凭据 401 `{"detail":"Invalid credentials"}`（实测，不区分用户名/提供商）；
   每 IP 10 次/60s，超限 429 `{"detail":"Too many login attempts…"}`；无 `basic` provider → 404。
   native 路径**不种 session cookie**（cookie 只给浏览器那条路）。
3. `POST /auth/native/token` `{"code":<gw_code>,"code_verifier":<verifier>}`
   → `{access_token, refresh_token, token_type:"Bearer", expires_at, provider, user_id}`。
   code 一次性消费（任何失败都是通用 400，不给 verifier oracle）。
4. 续期 `POST /auth/native/refresh {"refresh_token":…,"provider":"basic"}` → 同 body（轮换）；
   401 `{"error":"session_expired","detail":"…start a new sign-in."}` 才重登。

拿到 access_token 后与 §3.1 **完全相同**：REST `Authorization: Bearer`，WS 先
`POST /api/auth/ws-ticket` 再 `?ticket=`。**绝不**把 access_token 塞进 `?token=` —— 那是
一个人的登录凭据，会进访问日志。

roost 的实现细节：

| 事 | 做法 | 理由 |
|---|---|---|
| cookie jar | `net/http/cookiejar`，第 1、2 步共享 | pending 授权只在 cookie 里 |
| state | 16 字节随机，从 `next` 里回读比对 | 不匹配的 redirect 属于别的流程 |
| 提前续期 | 到期前 60s 换 access token | 省一次读，不多一次 401 |
| 401 重试 | 每个 REST 请求**一次**：`Invalidate()` 后重发 | access token 可能恰好在检查后过期 |
| 被拒的登录 | 记 20s 冷却（429 记 60s），冷却期内不再发 `password-login` | 该路由是**每 IP 10 次/60s**，与用户自己的 dashboard 登录同一份预算；没有冷却时一次读要跑 3 次登录（`M56-H28` 实测 3 → 1） |
| 刷新失败 | 只在 401/403 `session_expired` 时重登一次 | 服务不可达时重登没有意义 |
| 落地 | `~/.config/roost/settings.json`（0600）的 `auth`/`username`/`password` | D0 规则 1，只写 roost 自己的目录 |

来源：`hermes_cli/dashboard_auth/{routes,cookies,native_flow}.py` + 2026-11-16 对
`https://her.meimingzi.top` 实测（错密码 401、authorize 302 + cookie）。

### 3.3 怎么造一台密码门实例（以及服务端的事实在哪）

`M51-H23` 留下的盲区是「成功登录没有真进程证据」，当时记的理由是「本机做不出密码门实例」。
那个判断是错的：门是**每个进程各自的 env**，不需要写任何配置文件：

```bash
HERMES_DASHBOARD_BASIC_AUTH_USERNAME=probe \
HERMES_DASHBOARD_BASIC_AUTH_PASSWORD=<throwaway> \
HERMES_DASHBOARD_BASIC_AUTH_SECRET=<32+ 随机字节> \
HERMES_DASHBOARD_BASIC_AUTH_TTL_SECONDS=90 \
hermes serve --port 9161 --isolated --skip-build      # --isolated 仍然要：一台 host 只服务一次
```

`--isolated` 用默认 `HERMES_HOME` 时用的是机器自己的模型配置（真 turn 才跑得起来），而**门**只属于
这一个进程；换 `HERMES_HOME=/tmp/…` 也成立，但那个数据根首次启动要跑一次完整依赖同步
（`Installing Python dependencies`，M51-H23 卡的就是这一步，十分钟级），跑过一次之后可复用。

服务端自己的账本：`$HERMES_HOME/logs/dashboard-auth.log`（一行一个 JSON，`audit.py` 在写盘前
**剥掉 token 类字段**）。它不是 roost 的日志，而是「服务看见了什么」的独立证据：

| 事件 | 谁写的 | 说明 |
|---|---|---|
| `native_authorize_start` | 第 1 步 | **没有 `user_id`**（此时还没人登录），只有 `provider` |
| `login_success` / `login_failure` | 第 2 步 | 凭据被接受/拒绝 |
| `native_code_issued` | 第 2 步尾 | 铸出 funnel code |
| `native_token_success` / `_failure` | 第 3 步 | code+verifier 换 token |
| `ws_ticket_minted` | WS 前 | 升级用的是 ticket（说明**没**用 `?token=`） |
| `refresh_success` / `refresh_failure` | 第 4 步 | 续期轮换 |

`./scripts/hermes-password.sh` 就是按这些事实断言的（2026-11-16，hermes 0.23.1，`ttl 90s`）：

```
  ok   hermes serve ready on http://127.0.0.1:9161 (pid 2524872, ttl 90s)
  ok   gate: /api/status 200 (providers: basic · flows: cookie,native_pkce), /api/sessions 401
  ok   wrong password: exit 1, hint names the setting, the password is not echoed
  ok   connect: version: 0.23.1 sent: account + password (Authorization: Bearer) (mode: password) sessions: 272
  ok   sessions --limit 3: first id 20261116_020539_cf5f04
  ok   server audit: 10 event(s) for probe2524746, four-step flow complete
  ok   send --new: 20261116_020715_6fcd0f replied OK over a WS ticket (audit: ws_ticket_minted)
  ok   refresh: read at t0 200, after 42s still 200, server rotated the refresh token (1 refresh_success, logins 4 → 4)
hermes-password: 8 ok, 0 failed, 0 skipped
```

两处要点：**错密码的提示里不能出现密码本身**（断言里查了这个）；**续期必须是 refresh 而不是第二次
登录**（`login_success` 计数在等待前后不变，同时 `refresh_success` ≥ 1）。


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
| S→C 请求 | `approval {session_id, request_id, command, choices:[once,session,always,deny]}` | **客户端回 `{choice}`** |
| S→C 请求 | `clarify {session_id, request_id, questions:[{qid, question, choices?, multi_select?}]}` | 回 `{answers:{qid:answer}}` |
| S→C 请求 | `sudo` / `secret` / `vault.*` | 回 `{value}` |
| 心跳 | `gateway.ping`（15s） | — |

**`clarify` 的每一问可以带选项**（`gateway/session_clarify_batch.py` 的 `_QUESTION_KEYS = ("qid",
"question", "choices", "multi_select")`；`choices` 由 `tools/clarify_tool.py` 装饰、第一项可能带一个
「推荐」后缀）。roost 在 M53-H25 之前只读 `qid`/`question`，于是一个服务端已经收窄成 1–4 个按钮的问题
在窗口里只是一个空文本框。现在 `proto.Question` 带 `choices`/`multi_select`：单选且有选项的显示按钮
（按下=选中，写进同一个答案字段，不是发送），`multi_select` 的是**一组开关**，答案按被选标签的
服务端顺序编码成 JSON 数组字符串（M54-H26）。

**真机补上的三条事实**（`tools/clarify_tool.py`，M70-B13 在真实例上取证）：

1. `mark_recommended` 给**每个**问题的**第一个**选项加后缀 ` (Recommended)`（≥2 个选项时），所以真卡
   上写的是 `staging (Recommended)`，不是 `staging`。roost 原样显示、原样回传 —— 答案里就是屏幕上那句话。
2. 回传的显示文案由服务端**按位置**映射回原始选项（`_result` 里的
   `back = dict(zip(seen["choices_offered"], entry["choices_offered"]))`），所以带后缀的标签不会污染
   模型看到的值：真跑里模型收到的是 `src`/`docs`（`PARTS=src+docs` 回到 turn 里为证）。
3. `multi_select` 只在**同时有 `choices`** 时成立（`bool(item.get("multi_select")) and bool(choices)`）：
   没有选项的多选等于开放题。

**这解释了为什么"审批/中断"在 DB 方案里做不了**：它们根本不在 DB 里。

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
