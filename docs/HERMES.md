# Hermes 接入方案（roost · 短期先做这一家）

> 日期：2026-11-14 · 结论均为**本机实测**（命令 → 结果），未实测的条目明确标注
> 前置：Her­mes Agent 装在本机（`/home/tar/.hermes/hermes-agent`，版本 `0.23.1`），gateway 在跑，平台 Feishu + webhook

## 0. 结论（TL;DR）

Hermes 是四家里**接入成本最低**的一家，因为它自己就带三样东西：客户端面（`hermes serve` 的 JSON-RPC/WebSocket）、磁盘会话库（`state.db` 的 `sessions`/`messages` + FTS5 全文索引）、以及 herdr 的官方状态集成（`herdr integration install hermes`）。

**短期路径（1–2 天，只读）：** 直读 `state.db` → 会话列表 + transcript + 全文搜索 + cost/token。**第二步（可控）：** `hermes chat --format stream-json`（headless，和 pi/codex/claude 同一范式）→ 发消息/续接。**第三步（实时+审批）：** `hermes serve` 的 `/api/sessions/{id}/chat/stream` 与 `/api/events`。

---

## 1. 实测事实

### 1.1 `hermes serve` = 官方的客户端面（关键发现）

`hermes serve --help` 原文：

> Run the Hermes backend server — **the JSON-RPC/WebSocket gateway the desktop app and remote clients connect to.** Headless: it never opens a browser UI.

选项里有 `--ssh-session-token-file PATH` 和 `--ssh-owner-nonce NONCE` —— 说明**官方已经为「SSH 远端客户端」设计过**，这正是 roost 的远端场景。`hermes dashboard` 是同一个 server 加上浏览器 UI。

本机当前状态：

| 事实 | 证据 |
|---|---|
| dashboard/serve 正在跑 | `ss -ltnp \| grep 9119` → `LISTEN 127.0.0.1:9119 users:(("hermes",pid=1141638))` |
| `/api/status` 免鉴权 | `curl -s http://127.0.0.1:9119/api/status` → `{"version":"0.23.1","gateway_running":true,"gateway_platforms":{"feishu":{"state":"connected"},"webhook":{...}}}` |
| `/api/*` 需要会话 token | 无 header 请求 `/api/sessions` → `{"error":...,"login_url":...}`；正确 header 是 `X-Hermes-Session-Token` |
| token 目前拿不到 | token 由 server 进程生成并注入 SPA HTML；本机 dashboard 是 `--skip-build` 启动、**前端 dist 未构建**（`curl /` 返回空）→ 取不到 token。稳法：在 unit 里固定 `Environment=HERMES_DASHBOARD_SESSION_TOKEN=<值>`（或 `file:/path`），重启后即固定 —— **待 M0 验证** |

**路由清单**（从 `hermes-agent/**/*.py` 抓全部路由字符串去重，`http://`/`auth` 前缀共 **627 条**，下面是与客户端最相关的）：

```
/api/status                             免鉴权，可当版本探测锚点
/api/sessions                           会话列表
/api/sessions/{id}                      单会话
/api/sessions/{id}/chat                 POST 发消息
/api/sessions/{id}/chat/stream          ★ 流式 chat（HTTP，不是 WS）
/api/sessions/{id}/timeline
/api/history_v2  /api/search  /api/messages
/api/profiles/sessions  (+ /sidebar)    多 profile 侧栏
/api/events                             ★ 事件流
/api/auth/ws-ticket  →  WS /api/ws      ticket 一次性鉴权
/api/pty  /api/session-attach           终端接入
/api/chat/file-upload  /api/chat/image-upload
/api/pairing/approve  /api/peer/...     已有的「配对/对端」概念
```

对 roost 的意义：**`/api/sessions/{id}/chat/stream` + `/api/events` 是 HTTP 流式**，天然适配我们定的「SSE + POST」传输，hub 端不必为 Hermes 单独引 WebSocket。

### 1.2 磁盘会话库（M0 就靠它）

`~/.hermes/state.db`（SQLite，只读打开 `file:...?mode=ro` 安全）： 331 张表，其中我们只用两张 + 索引：

| 表 | 行数 | 关键字段 |
|---|---|---|
| `sessions` | **3058** | `id` / `source` / `title` / `cwd` / `started_at` / `last_activity_at` / `message_count` / `tool_call_count` / `input·output·cache_read·cache_write·reasoning_tokens` / `estimated_cost_usd` / `cost_source` / `git_branch` / `git_repo_root` / `profile_name` / `archived` / `hidden` / `pinned` / `chat_id` / `chat_type` / `thread_id` / `origin_json` / `last_activity_provenance` / `transcript_revision` |
| `messages` | **103422** | `id`（自增，增量游标）/ `session_id` / `role` / `content` / `tool_name` / `tool_calls` / `reasoning` / `reasoning_details` / `display_kind` / `display_metadata` / `display_order` / `timestamp` / `active` / `compacted` / `token_count` / `platform_message_id` |

- `source` 分布（本机实测）：`cron 2708`、`feishu 173`、`subagent 155`、`tui 12`、`gui 8`、`cli 2` → **roost 默认只列 feishu/gui/tui/cli，把 cron/subagent 归到「后台」分区**，否则列表会被 cron 淹没。
- 好消息：`messages_fts` + `messages_fts_trigram` 是 **FTS5 索引**，全文搜索免费，`/api/search` 之外我们也能直接查。
- 另有 `~/.hermes/sessions/*.json`（384 MB，含 `sessions.json` 索引）与 3423 个 `request_dump_*.json` —— **不用**，state.db 是权威源。
- 我自己的这个会话就在里面：`20261114_113149_a461d0ce` / source=feishu / title=「规划跨平台 agent 与 herdr 管理工具」/ 150 条消息 / 87 次工具调用 → 现成的验收样本。

### 1.3 headless 通道（第二步用它）

| 命令 | 实测（help 原文） |
|---|---|
| `hermes chat -q "…" --format {text,stream-json} [--resume <id>] [--oneshot] [--image PATH] [--max-turns N] [--source SOURCE]` | 有 `--format stream-json`、`--resume SESSION_ID`、`--source`（可标 `--source roost` 区分来源） |
| `hermes -z PROMPT --resume <id>` | root 级一次性 prompt + 续接 |
| `hermes --continue [SESSION_NAME]` / `--worktree` / `--checkpoints` / `--yolo` | 与 pi/codex 的续接语义一致 |

与 roost 已有 adapter 范式**完全对齐**（`codex exec --json`、`claude --output-format stream-json`、`pi --mode rpc`）→ 这是 M1 的首选通道，不用碰 HTTP 鉴权。

### 1.4 herdr 官方集成（状态来源）

`herdr integration status` 实测输出包含：

```
hermes: not installed (/home/tar/.hermes/plugins/herdr-agent-state/__init__.py)
pi:     current (v9) (/home/tar/.pi/agent/extensions/herdr-agent-state.ts)
```

即 `herdr integration install hermes` 会往 Hermes 装一个插件 `herdr-agent-state`，让 Hermes 把 agent 状态报给 herdr。**roost 不必自己造状态上报**：Hermes 跑在 herdr pane 里时，状态从 herdr 的 `agent list` 拿（五态）；不在 pane 里时用 §1.2 的 `last_activity_at` + 最后一条 message 粗判。

---

## 2. 四个接入面与取舍

| 面 | 能干什么 | 成本 | 风险 | 用在哪 |
|---|---|---|---|---|
| **A. `state.db` 只读** | 发现 / transcript / 历史 / 搜索 / token 与 cost | 极低（SQLite，零鉴权，离线可用） | 属于「绕过官方接口」，schema 可能随版本变（有 `schema_version`/`state_meta` 可探测） | **M0-H** |
| **B. `hermes chat --format stream-json`** | 新建/续接会话、发消息、读事件 | 低（与现有 adapter 同构），但每次起进程、非常驻 | 需要正确处理 `--resume`/`--oneshot`/非 TTY 行为 | **M1-H** |
| **C. `hermes serve` HTTP/WS** | 实时流、timeline、search、附件、pty、pairing | 中：协议 **internal 且无 deprecation 窗口**，必须把帧处理收敛进单一 transport 模块并 pin 版本 | token 每进程轮换、非 loopback fail-closed、一机一 backend | **M2-H**（实时 + 审批） |
| **D. herdr 集成 / pane** | 状态 + 兜底一切（`herdr agent read/send-keys`） | 极低（一条 install 命令） | 必须在 herdr pane 内运行 | 随时 |

---

## 3. 落到 roost 的架构

```
internal/agent/hermes/
  discover.go    // A: state.db 只读 → []Session（source 过滤 + profile 分组）
  transcript.go  // A: messages 增量（游标 = messages.id），按 display_order 排，过滤 compacted
  search.go      // A: messages_fts
  chat.go        // B: hermes chat --format stream-json --resume <id>  （headless 通道）
  stream.go      // C: /api/sessions/{id}/chat/stream + /api/events（独立 transport，pin 版本）
  state.go       // D: herdr agent list 里的 hermes 状态（若与 herdr 同机）
```

要点：

- **游标用 `messages.id`**（自增）；`display_order` 只用于渲染顺序。**`compacted=1 / active=0` 的历史消息要过滤掉而不是删掉**（压缩后的痕迹）。
- **会话身份与分组**：`sessions.id`（feishu 形如 `20261114_113149_a461d0ce`，cron 形如 `local-<sha256>`）；按 `source` 分区（主列表 vs 后台），按 `profile_name` 分组（`state.db` 与 dashboard 都是 **machine-level**，多 profile 不是多机器）。
- **状态模型**：Hermes 无 OSC 7501。优先级 ① herdr 集成上报（准，需在 pane 内）→ ② 最后一条 message：`role=assistant` 且无后续 → 大概 `done`；最近 N 秒内有新消息 → `working`；其余 `unknown`。**不硬编 `done`**（与 D2 一致）。
- **远端**：同机走 loopback；跨机优先 `ssh -L 9119:127.0.0.1:9119`（官方文档推荐），或 `hermes serve --ssh-session-token-file`。
- **能力探测**：`/api/status.version`（本机 `0.23.1`）+ `state_meta/schema_version` 双锚点；探测失败即整体降级到 A 面（只读），不静默失败。

### 另一条（便宜且值得顺手做的）路：把 roost 嵌进 Hermes

Hermes 桌面版有 plugin SDK（`host.request` 走 gateway JSON-RPC、`host.onEvent` 收事件、`panes` 区域可挂面板），一个纯 JS 文件、无需构建即可热加载。用它做**「别的机器上的 agent」面板**（连 roost hub）成本极低，能在几小时内让 Hermes 桌面里直接看到 roost 的聚合视图。它不解决手机端，但可以作为反方向的接入先落地 —— 见 `hermes-desktop-plugins` 技能。

---

## 4. M0-H 任务书（短期，1–2 天，只读）

**范围**：`internal/agent/hermes/`（discover + transcript + search）+ `cmd/roostd sessions/transcript/search --agent hermes`。不碰 HTTP API、不发消息、不做推送。

**验收命令与预期**（照抄 pi 在 `docs/REVIEW.md` §6 的写法）：

| 命令 | 预期 |
|---|---|
| `go build ./...` | 退出码 0 |
| `go run ./cmd/roostd sessions --agent hermes --json \| jq 'length'` | ≥ 1（本机 feishu/gui/tui/cli 会话），且**不含** source=cron/subagent |
| `… sessions --agent hermes --json \| jq '.[0]'` | 含键 `id title source cwd message_count updated_at status` |
| `… transcript --agent hermes --id 20261114_113149_a461d0ce --json \| jq -c '.[0]'` | 首事件 `type` 非空；行数 ≤ DB 行数；`compacted` 消息被过滤 |
| `… search --agent hermes --q herdr --json \| jq 'length'` | ≥ 1（FTS 命中） |
| 用 `mode=ro` 打开，全程不写 DB | Hermes 侧无锁错误（gateway 仍在正常跑） |

**硬性**：真实数据、不 mock；每步打印实际用的路径/查询；schema 不认识就报「已知不支持」而不是猜。

---

## 5. M0-H 必须先实测的 6 件事

1. **token 怎么拿**：SPA 未构建时 —— 固定 `HERMES_DASHBOARD_SESSION_TOKEN`（unit 或环境）能否让 `/api/sessions` 通 → 决定 C 面可用性。
2. `hermes chat -q "…" --format stream-json --oneshot` 的真实帧格式（是否逐帧、字段名）。
3. `hermes chat --oneshot` vs `hermes -z` vs `--resume` 三者的语义差异（哪个适合「给已有会话追加一条消息」）。
4. `/api/sessions/{id}/chat/stream` 的鉴权与帧格式（是否复用同一 session token、是否 SSE 风格）。
5. `herdr integration install hermes` 之后 herdr 侧能看到哪些状态、是否只写 `~/.hermes/plugins/herdr-agent-state/`（有无副作用）。
6. `state.db` 在 Hermes 写入时的锁行为（WAL 下只读连接是否会被阻塞/读到快照）。

## 6. 风险

| 风险 | 缓解 |
|---|---|
| C 面协议 internal、`hermes update` 可能改帧 | 帧处理收敛进 `stream.go` 单模块；pin 版本；`/api/status.version` 探测；坏了整体降级到 A/B |
| 直读 `state.db` 属绕过官方接口，schema 可能变 | 启动校验 `schema_version`/`state_meta`；不认识就降级到 C 面；只读打开 |
| token 每进程轮换、非 loopback fail-closed、一机一 backend（exit 78） | 同机用 loopback；跨机 `ssh -L`；token 用固定 env |
| 3058 个会话里 2708 个是 cron | 默认 source 过滤 + 分区，别一股脑塞进列表 |
| 压缩（compaction）后的消息语义 | 用 `active`/`compacted` 过滤渲染，不要删数据 |
