# Roost Tasks · P0 审查记录（能力矩阵与 ADR）

> 对应设计草案 v1.0（2026-12-27）。本文件是 P0 交付：在固定基线上核对草案假设、记录取舍。
> 基线提交：`8dd466f1`（2026-12-26，main）。后续阶段的状态写在本文件末尾的进度表里。

## 一句话结论

草案的方向与现有代码相容：**执行只经 herdr TUI**（它能建 workspace、起 agent、收状态事件），
**roostd 不直接起 agent 进程**；需要新增的是 `internal/tasks` 模块、一个纯 Go SQLite 依赖，
以及两处 D0 白名单修订（`git` 子进程与仓库级 git 身份）。任务模块默认关闭。

## 能力矩阵（基线 `8dd466f1` 实测）

| 草案依赖 | 现状（源码位置） | 结论 |
|---|---|---|
| relay 认证 / CORS / gzip / 上传 | `internal/relay/relay.go`：`withAuth`、`withStreamAuth`、`withCORS`、`withGzip` | 复用；任务路由走同一 bearer |
| 路由可扩展且不惊动内置 relay | `Server.Handler()` 逐个 `HandleFunc`，配置来自 `relay.Config` | 加可选 `Tasks http.Handler` / `Capabilities func() any` 钩子；桌面内置 Relay 不设置即完全不生效 |
| roostd 独立入口 / 服务安装 | `cmd/roostd/main.go`、`service.go`（systemd/launchd/schtasks） | 加 `-tasks`（默认 false）与 `-tasks-dir`；配置文件加 `"tasks": true` |
| herdr TUI：建工作区 + 起 agent | `herdrtui/clone_session.go`、`resume.go`：`workspace.create`（带 `cwd`）、`agent.start`（`kind`/`pane_id`/`args`） | ✅ v1 唯一执行器 |
| herdr TUI：发消息 / 收状态 / 关闭 | `agent.prompt`、`pane.agent_status_changed` 事件（`watch.go`）、`workspace.close` | ✅ 状态信号可用；完成仍以 verify 为准 |
| herdr TUI：恢复原生会话 | `resume.go` 的 `agent.start args` + `pane.agent_session` | ✅ 返工可恢复原会话 |
| herdr-core | 只有 `terminal.list/get/send/interrupt`（`herdrcore.go`） | ❌ 不能建工作区/起 agent，v1 不作为执行器 |
| ACP | 有 `Create` 与 `Watch`（`acp.go`），但 idle/done 语义未验证 | ❌ v1 不开放任务执行 |
| SSH 隧道 | `internal/relay/ssh.go` 纯 Go SSH，支持 direct-streamlocal 与 TCP 转发；桌面设置里已有 SSH 来源 | ✅ 远端走「SSH 转发到远端回环 roostd」；移动端是否具备同一能力留给 P4 实测 |
| HTTPS + Token | TLS 配置、bearer、ticket | ✅ |
| 附件 / 历史 / 终端 | `internal/relay/upload.go`、`internal/adapter/history`、终端流 | 复用，不重写 |
| SQLite 纯 Go 驱动 | go.mod 无 SQLite | 新增 `modernc.org/sqlite`（CGO_ENABLED=0 不变，模块缓存已有） |
| Git 操作 | 只有 herdr 适配器读分支（`herdrtui/gitbranch.go`）；无 worktree/merge/push | 新增 `internal/tasks` 的 git 层，调用系统 `git` |
| D0 门禁 | `internal/d0/d0_test.go`：`wantWriters` 白名单、`execAllowed` 只放 service/update | 需按下方 ADR-4 修订白名单 |
| 桌面 / Android UI | mygo，`internal/app`（约 8.6 万行）、`Settings → Sources`、`sidebarSurfaceFor` | P4 接入；本轮不动 UI |

## ADR

**ADR-1 模块边界**：新增 `internal/tasks`（server 侧 store/scheduler/executor/git/API/client），
只被 `cmd/roostd` 引用。`internal/relay` 只增加两个可选钩子（`Tasks http.Handler`、`Capabilities func() any`），
`internal/app` 的内置 relay 不设置它们——任务模块未启用时，协议与行为与现在完全一致。

**ADR-2 存储**：SQLite（`modernc.org/sqlite`，driver 名 `sqlite`），文件
`~/.config/roost/tasks/tasks.db`（`-tasks-dir` 可改），WAL + `busy_timeout`，`PRAGMA user_version` 做迁移。
roostd 进程是唯一写者；状态迁移与事件追加在同一事务。工作树与集成工作树放
`<tasks-dir>/worktrees/<space>/<task>` 与 `<tasks-dir>/integration/<repo-hash>`，都在 roost 自己的目录下。

**ADR-3 执行器**：v1 只实现 herdr TUI 执行器（`workspace.create(cwd)` → `agent.start(kind, pane_id)` →
`agent.prompt` → 订阅 `pane.agent_status_changed`）。roost 不 `exec` 任何 agent 二进制；
herdr-core 与 ACP 在能力矩阵里标为不支持，等它们具备「创建 + 状态」后再开。
`Agent idle/done` 只作验证触发信号，完成以 verify/交付为准。
任务工作区以 `roost task <id>` 命名，并通过 herdr 自带的 `workspace.report_metadata`
报告 `roost_task=<id>` 标记，供 herdr 模块过滤掉任务会话（旧工作区保留名称前缀兜底）。

**ADR-4 D0 修订（有意为之，仅限 `internal/tasks`）**：
- `internal/tasks` 的 git 层可以 `exec.Command("git", …)`（worktree/merge/rev-parse/push 等），
  但**只允许 `git`**，且只作用于用户注册的空间目录与 roost 自己的 worktree 目录；`execAllowed` 按文件白名单放行，
  并拒绝任何其他二进制名。这是对「rule 10 不启动进程」的有意例外，理由：草案要求真实 Git 语义（worktree、
  fast-forward、不绕过 Git 改 ref），纯 Go 库给不了等价语义。
- 仓库级 git 身份（`git config user.name/email`，仅 `--local`）只在用户确认初始化时写入，属于
  「用户显式授权」的例外；不碰全局 git config。
- 任务模块产生的写入都落在 `~/.config/roost/tasks/` 与空间仓库内，`wantWriters` 按文件登记。

**ADR-5 Git 交付**：每任务一个 worktree + 分支 `roost/task-<id>`，启动时记录 base SHA；
集成按 git common dir 串行（锁），在 roost 的集成 worktree 里合并候选并跑 verify；最终合并使用
一次性临时 worktree，基于远端最新目标分支（无远端时用本地目标分支）合并，推送或快进目标分支后立即清理
临时 worktree；本地用户目录只在安全时 `merge --ff-only` 同步，脏文件/其他检出不再阻塞合并；永不 force push。

**ADR-6 API**：`/v1/capabilities`、`/v1/task-spaces`、`/v1/tasks`、`/v1/task-events`，全部走 relay bearer；
`TaskClient`（`internal/tasks/client.go`）同时服务 CLI 与后续 UI。创建带幂等键，更新带 revision 乐观并发，
错误为结构化 JSON，事件带递增序号。服务端校验状态迁移。

**ADR-7 能力发现**：`/v1/capabilities` 返回稳定 `server_id`（存在 tasks 库的 `meta` 表）、
`protocol` 版本、`tasks{supported,enabled,executors}`。旧服务没有该端点 → 客户端按普通连接处理。

## 与草案的偏差 / 待验证

- 草案 P1 里的「统一 TaskClient、SSH/HTTPS 通道」中，客户端 `TaskClient` 随 P1 提供；UI 接线在 P4。
- 移动端 SSH 隧道能力未在本轮实测，P4 再判；P1 只保证服务端与桌面客户端库可用。
- herdr TUI 的 `agent.start` 是否对所有 agent kind 都成立（尤其 `hermes`）需 P2 实机验证；
  失败时按 `Unsupported` 明示，不偷偷换执行路径。

## 进度

| 阶段 | 状态 |
|---|---|
| P0 基线审查 | ✅ 本文件 |
| P1 服务基础 | ✅ 存储 / API / 客户端 / Git 检查（tasks-01..03） |
| P2 执行闭环 | ✅ 队列、herdr 执行、事件、恢复（tasks-04..06） |
| P3 交付闭环 | ✅ 集成合并 / verify / 快进 / 人工验收 / 清理（tasks-07..09） |
| P4 桌面与 Android | ✅ 桌面 Tasks 覆盖层（环境→空间→工单→详情/动作/新建）+ 手机入口（tasks-11..13）；Android 复用同一 `internal/app` 构建 |
| 客户端探测与空间管理 | ✅ 按 `GET /v1/capabilities` 探测每个 relay-http 连接，只有 `tasks.enabled` 才算环境；无可用连接时隐藏桌面/手机入口；面板内建/改/删任务空间（二次确认、服务端错误原样显示）；标题栏「刷新」重新探测；来源诊断显示任务服务状态（tasks2-01..03） |
| 桌面内嵌本地服务 + 开关 + 工单编辑 | ✅ 桌面进程内启动 Tasks 服务（本机环境、内置 relay 挂载给手机）；设置 → 通用 → 任务 总开关；工单标题/正文/验收/优先级可编辑（tasks3-01..03，见 ADR-9） |
| SSH 远端发现 + 空间表单打磨 | ✅ SSH 连接经隧道发现远端 roostd 并成为任务环境；`/v1/git/browse` 目录浏览；空间表单标签/说明、文件夹选择器、Git 初始化、分支与 Agent 芯片（tasks4-01..04，见 ADR-10） |
| 任务独立页面 + 过滤 + 表单分区 | ✅ `ScreenTasks` 整页、空间/工单两栏与状态/搜索过滤、空间表单分区两列 + 可输入下拉 + 自动选分支、修复空目标分支校验（tasks5，见 ADR-11） |
| P5 开放接口及发布 | ✅ `roostd tasks` CLI（tasks-10）、`skills/roost-tasks/SKILL.md`、README 章节；见下「运维与回滚」 |

## P1 数据契约（后续轮次按此实现，改动需同步本表）

模块 `internal/tasks`，JSON 一律 snake_case（与 relay 一致）。时间用 RFC3339 UTC 字符串。

### 表（`PRAGMA user_version` = 1）

```sql
meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)
task_spaces(id TEXT PK, name, executor DEFAULT 'herdr-tui', target DEFAULT '', base_dir,
            agent DEFAULT '', target_branch, concurrency INTEGER DEFAULT 2, remote DEFAULT '',
            auto_push INTEGER DEFAULT 0, manual_accept INTEGER DEFAULT 0, hooks TEXT DEFAULT '{}',
            revision INTEGER DEFAULT 1, created_at, updated_at)
tasks(id TEXT PK, space_id, title, body DEFAULT '', acceptance DEFAULT '', priority INTEGER DEFAULT 0,
      state DEFAULT 'backlog', deps TEXT DEFAULT '[]', revision INTEGER DEFAULT 1, created_at, updated_at)
runs(id TEXT PK, task_id, seq INTEGER, state DEFAULT 'queued', phase DEFAULT '',
     session TEXT DEFAULT '{}', workspace TEXT DEFAULT '{}', delivery TEXT DEFAULT '{}',
     error DEFAULT '', created_at, updated_at)
events(seq INTEGER PK AUTOINCREMENT, ts, kind, space_id DEFAULT '', task_id DEFAULT '', run_id DEFAULT '',
       payload TEXT DEFAULT '{}')
```

状态：`backlog queued running review integrating done blocked canceled`。`hooks` 为
`{"setup":"","verify":"","cleanup":""}`。

### HTTP（relay bearer 认证）

- `GET /v1/capabilities` → `{"server_id","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`
- `GET /v1/task-spaces` → `{"spaces":[…]}`（每个空间带只读 `running`：该空间正在执行的任务数，无运行任务时省略）；`POST /v1/task-spaces`（`Idempotency-Key` 头可选）→ 201 `{"space":{…}}`
- `GET|PATCH|DELETE /v1/task-spaces/{id}`；PATCH 体带 `revision`，过期 → 409；删除时有未完成任务 → 409
- `GET /v1/tasks?space_id=&state=&limit=&cursor=` → `{"tasks":[…],"next":""}`；`POST /v1/tasks` → 201
- `GET|PATCH|DELETE /v1/tasks/{id}` → `{"task":{…},"runs":[…]}`；DELETE 先停止活跃运行并清理对应 worktree/分支（direct 空间不碰项目目录），再删除任务、运行、事件与 inbox 已读项，并把任务 id 从其它任务的 deps 中移除
- `POST /v1/tasks/{id}/{comment,steer,start,cancel,retry,approve,reopen,followup,resolve_conflict}`
- `GET /v1/task-events?after=<seq>&task_id=` → `{"events":[…],"last":<seq>}`
- 错误统一 `{"error":{"code":"invalid|not_found|conflict|unsupported|internal","message":"…"}}`，状态码 400/404/409/501/500。

### 客户端

`internal/tasks/client.go`：`NewClient(baseURL string, hc *http.Client, token string) *Client`，
方法 `Capabilities(ctx)`、`ListSpaces`、`CreateSpace`、`GetSpace`、`UpdateSpace`、`DeleteSpace`
（`hc` 可替换 Transport 以走 SSH 隧道；`nil` 用默认）。CLI 与后续 UI 共用。

## P2 数据契约（任务 / 运行 / 事件 / 状态机）

`Task`：`id`(tk_+12hex) `space_id` `title` `body` `acceptance` `priority`(int，大者先) `state` `deps`([]id)
`revision` `created_at` `updated_at`。`Run`：`id`(rn_+12hex) `task_id` `seq`(从 1 递增) `state` `phase`
`session{source,pane_id,agent,session}` `workspace{path,branch,base_sha,workspace_id}` `delivery{target_sha,source_sha,candidate_sha,final_sha,verified,pushed,note}` `error` `created_at` `updated_at`。
`Event`：`seq`(全局递增) `ts` `kind` `space_id` `task_id` `run_id` `payload`(任意 JSON)。

- 任务状态迁移（服务端校验，非法 → 409 conflict）：`start`: backlog→queued；调度器: queued→running；
  Agent 停: running→review；`approve`: review→done；`retry`: blocked→queued；`reopen`: review|done|canceled→queued；
  `cancel`: 任何非终态→canceled。每次迁移在同一事务里写一条 `task.state` 事件（payload 含 from/to）。
- Run 状态：`queued → starting → running → review → done|failed`，另有 `canceled`。每次迁移写 `run.state` 事件。
  一次派发一条 Run，`seq` 递增；返工优先复用上一次 Run 的 `session`/`workspace`（仍有效时）。
- 队列：可调度 = `state=queued`、所有 deps 都是 `done`、无未结束 Run、空间并发未满（空间取 `concurrency`，不设全局上限）；
  顺序 priority 降序 → created_at 升序 → id。降低上限不杀运行中任务。
- 事件：`task.created` `task.state` `run.state` `task.comment` `task.steer`（payload `{text,delivered}`）
  `task.steer.delivered` `task.comment.delivered` `delivery.*`。`GET /v1/task-events?after=<seq>&task_id=&space_id=&limit=` → `{"events":[…],"last":N}`。
- `steer` 绑定当时的 `run_id`，仅在该轮首条提示发送完成后投递。HTTP 成功表示已记录；`task.steer.delivered` 的 `steer_seq` 匹配原事件才是送达回执。未投递的指导不会转给下一轮。
- `followup`、`request_changes` 和 `reject` 将任务重新排队时，状态变化、手动重试（仅阻塞时）与补充说明在同一事务提交。
  复用同一 Agent 会话的下一轮只发送尚未送达的新留言（`task.comment.delivered` 记录回执），不再重发任务描述、旧指令与固定的回复语言/工作区/交付说明；
  新会话、或复用 pane 时检测到旧会话已丢失（session 变化或 session 文件不存在），才带完整任务 prompt，并附上原始任务、之前每轮留言/已送达指导与回复作为上下文。
  prompt 组装会按固定模板匹配去重（已粘贴的旧 prompt、冲突追问与历史备注里的重复固定信息只保留一份），注释重复与当前请求重复的备注也会被过滤。
- 追加 API：`POST /v1/tasks`（201 `{"task":…}`，体 `{space_id,title,body?,acceptance?,priority?,deps?}`）、
  `GET /v1/tasks?space_id=&state=&limit=&cursor=`（created_at 降序，`{"tasks":[…],"next":""}`）、
  `GET /v1/tasks/{id}`（`{"task":…,"runs":[…]}`）、`PATCH /v1/tasks/{id}`（带 revision）、`DELETE /v1/tasks/{id}`（清理关联 worktree、分支与记录）、
  `POST /v1/tasks/{id}/{comment,start,cancel,retry,reopen,approve,steer,followup,resolve_conflict}`（comment/steer/followup 体 `{"text":…}`，
  返回 `{"event":…}`；其余返回 `{"task":…}`；steer 无运行中 Run → 409）。`approve`、`accept` 触发合并时及手动 `merge` 时，
  请求体 `{"candidate_sha":…}` 必须匹配最后一次 Run 的 `delivery.candidate_sha`，否则 409。无候选或不合并的验收无需 SHA。
- 校验：title 1..200 字符；deps 必须是同空间已存在的任务、不能含自己、不能成环；非法 → 400 invalid。
- 执行只经 herdr TUI（`pane.list`/`workspace.create`/`agent.start`/`agent.prompt`/`workspace.close`）；
  socket 来自 roostd 的 `-herdr-tui`（或发现的默认路径），不可用时报明确错误，不换执行路径。

## ADR-8 运行环境（服务器）是第一层分组（2026-12-27 用户定）

- 一个「环境」= 一台运行 `roostd -tasks` 的服务器，用 `/v1/capabilities` 的 `server_id` 标识（稳定，存 tasks 库 meta）；
  能力发现同时返回 `hostname` 供默认显示名，客户端可用自己的连接名覆盖。
- 任务空间 / 工单 / 队列 / 交付都只属于一个环境，**不跨环境聚合、不跨环境调度、不融合多端能力**。
- UI 层级固定为：Tasks → 环境（服务器）→ 任务空间（项目）→ 工单；客户端每个环境一个 `TaskClient`。
- 桌面端内置 relay 不挂 Tasks（见 ADR-1）；本机要跑任务需要本机运行 `roostd -tasks`，远端则是那台机器的 roostd
  （HTTPS 或 SSH 隧道到远端回环）。
- **已由 ADR-9 取代**：桌面端现在内嵌本地 Tasks 服务，「本机」自动成为一个环境。

## ADR-9 桌面端内嵌本地 Tasks 服务 + 设置总开关（2026-12-27 用户定）

- 桌面应用（非手机）启动时在进程内启动同一套 `internal/tasks` 模块：数据 `<设置目录>/tasks/tasks.db`，
  herdr 执行器 socket 取第一个本地 herdr-tui 来源（否则 `~/.config/herdr/herdr.sock`），HTTP 端点只监听
  `127.0.0.1:0` 并带一次性随机 bearer 令牌，作为「本机」环境出现在环境列表最前。
- 桌面内置 relay 开启时同时挂载同一个 Tasks handler（`relay.Config.Tasks`），配对的手机/远端客户端连上来
  即可看到并管理该机的任务；手机端自身不启动本地服务。
- 入口总闸：本机或任一探测到 `tasks.enabled` 的 relay-http 连接存在，且用户没有在 **设置 → 通用 → 任务**
  关掉（`settings.tasks_off`，默认关=开启）时，桌面侧栏与手机顶栏的 Tasks 入口整体显示；关闭开关只隐藏 UI，
  本地服务照常运行。
- 客户端在覆盖层内完成任务空间增删改查与工单新建/编辑（标题、正文、验收、优先级）及状态操作。

## ADR-10 SSH 远端发现与空间表单打磨（2026-12-27 用户定）

- SSH 连接（`Transport=="ssh"`）也算任务候选：客户端经 SSH 读远端 `~/.config/roost/roostd.json`
  的 `listen`/`token`（token 为空或模板占位时回退 `~/.config/roost/token`），`listen` 为通配地址时改拨
  `127.0.0.1:<port>`，再用同一个 SSH 连接转发到该端口探测 `GET /v1/capabilities`；就绪才出现该环境。
  手机端走同一段代码，因此不再只限 relay-http。
- 服务端新增 `GET /v1/git/browse?dir=`（列子目录，标 `is_repo`，跳过隐藏项；空 dir = 用户主目录）；
  客户端 `BrowseDirs` / `InspectRepo` / `InitRepo`。路径仍限定为服务端进程可读的绝对目录，不做任意写。
- 空间表单：每个字段有可见标签与说明；目录有浏览选择器（可「选择此目录」，不是 Git 仓库时可初始化）；
  选好目录后读取并列出分支芯片（手输保留）；Agent 有预设芯片（claude/codex/pi/dsh/hermes）；
  新建默认分支 `main`、并发 `2`。工单新建/编辑表单同样有可见标签。

## ADR-11 Tasks 独立页面与表单打磨（tasks5）

- Tasks 不再是弹窗：新增 `ScreenTasks` 整页（与设置页同级），页头有返回箭头 / 标题 / 刷新，
  返回逐级弹栈（表单 → 详情 → 列表 → 聊天），Esc 走同一套 `backTasks()`。
- 桌面宽屏两栏：左栏空间卡片（管理时出编辑/删除，删除需二次确认），右栏工单卡片列表 +
  状态过滤 chips（带数量）+ 标题搜索框；状态显示本地化名而不是原值。手机单栏，底部让出 dock。
- 空间表单：分区（仓库 / 执行 / 钩子 / 交付）、桌面两列、可见标签与说明；分支与 Agent 用
  可输入下拉（`ui.Combobox`），选目录读到仓库当前分支且用户未手改时自动填入，列出分支数量；
  钩子为多行文本；交付开关各带说明；目录选择器有滚动上限与 `git` 标记。
- 服务端 `InspectRepo` 允许空目标分支（之前客户端传空被校验拒绝，导致「选目录后读不到分支」），
  并把远端 `origin/*` 分支也列出来。
- 工单编辑表单桌面把标题与优先级放同一行。

## ADR-12 Tasks 跑通闭环：进会话、判定、自动化（tasks6）

- **prompt 进不了会话**：herdr 的 `agent.start` 只排队启动、立刻返回，此时 `agent.prompt` 会报
  `agent_not_ready`。`promptWhenReady` 对 `agent_not_ready / agent_launch_pending / agent_pane_busy`
  每 300ms 重试、最多等 120s（`agent_blocked` 不重试），不再一次失败就把 run 判失败。
- **收工判定**：`Run.Session.Busy` 记录是否见过 `working`；没见过的 run 要过了 `busyGrace`（45s）
  且 pane 为 `idle/done` 才收工，避免「刚启动就 idle 被当成做完」。
- **空跑不算完成**：`CommitAll` 无提交且 HEAD == BaseSHA 时 `failRun` 并把任务置 `blocked`
  （「agent finished without making any changes」），用户可重试。
- **标题可选**：服务端 `taskTitleFrom` 从正文第一条非空行生成标题（≤80 字），标题和正文都空才报错；
  客户端二者都空时禁用创建并提示。
- **少填一步**：空间表单先选目录、空间名默认取目录名（用户改过不覆盖）；新建工单默认勾选
  「立即开始」，创建后直接 `start` 进队列；目录与 Agent 都可输入下拉、自动带入仓库当前分支。
- **页面自动刷新**：任务页有 `queued/running/integrating/review` 的工单时每 3s 静默重读列表，
  详情打开时同频重读详情；全部落定即停。页面内容从顶部开始（不再垂直居中）。
- **一个连接一个服务端**：任务环境按设置的「连接」分组（`ConnectionID`，无则按源 ID），同一连接下的
  Hermes/herdr 多个源只出一个入口，已停用的连接不列出；token 按连接取（`secretOwner`）。
  任务页上的服务器 chip 因此与连接数量一致。
- **手机端页面铺满**：任务页是独立屏，不再为列表底栏预留 `PhoneDockRoom`，保存行贴底、表单滚动区撑到
  保存行上方（`TestSpaceFormFillsPhoneScreen` 断言保存行底边落在屏幕底部 12–36px 内）。
- **入口图标**：新增 `tasks` 图标（两行勾选清单），手机顶栏、侧栏入口用 `icon("tasks")`，
  原标题下的递减三横线 `queue` 像排序/过滤。

## ADR-13 悬浮窗口 + 详情/看板/依赖（tasks9）

- **桌面悬浮窗口**：Tasks 不再切换整屏，而是画在当前页面之上的悬浮窗（`ui.Overlay` + `overlayBack`），
  宽高各占应用窗口的 90%、居中（常规桌面尺寸；大屏封顶 1760×1100，避免 4K 下整窗拉伸），带描边与面板底色；右上角是关闭按钮（`tasks.close`），不再有返回箭头
  （手机仍是整屏 + 返回）。`ScreenTasks` 仅手机使用；桌面 `openTasks` 不换屏，Esc 走 `backTasks()`。
- **状态保留**：关闭只置 `open=false`，不重置环境/空间/过滤/搜索/详情/表单/看板视图；重开时只重读数据。
  各滚动区用 `ui.ScrollState` + `TrackScroll`（`cardsScroll`/`detailScroll`/`editScroll`/`formScroll`/`dirsScroll`）记住位置。
- **工单详情**：新增「追加 / 引导」输入（`running` 发 `steer`，其余发 `comment`），发送后重读详情事件；
  新增交付证据块（工作区分支与 base、候选/最终 SHA、验证：已验证/未配置 verify/验证未通过、推送状态、备注、会话 agent 与 pane）。
- **看板**：桌面和手机都可在「列表 / 看板」间切换；看板六列 Backlog / Queued / Running(含 integrating) / Review(含 blocked) / Done / Canceled，
  横向滚动（窄窗口也保留横向滚动条）、列内纵向滚动，点击卡片进入详情。手机隐藏空栏，滑动不移动任务；仅匹配已取消任务时直接显示已取消栏。
- **需要你**：过滤 chip `Needs you`（`blocked` + `review`），有计数。
- **优先级与依赖**：新建/编辑工单表单都能填优先级（排队位置相同时数值大者先）并勾选依赖（同空间、排除自己/已完成/已取消）；
  服务端原有校验（存在、无环）继续生效。

## FAQ / 卡顿与表单（tasks10）

- **为什么会卡**：桌面 Tasks 是接近全屏的窗口，早期它没有用 `ui.DynamicOn` 定住外面那层，
  每帧重绘都会重建整棵树，再叠一层全屏 40px 玻璃模糊；每次点击/输入都触发一次。现在：
  窗口层按「打开/关闭」定 key，整层跨帧保留，只有内容区按自身状态签名重建；窗口几乎盖满，
  背板不做模糊（`overlayBackBlur(modal, false)`），只用 scrim；桌面的新建/编辑/空间表单从
  「整页替换」改成浮在窗口上的卡片（桌面 560–620 宽，滚动组件独立），背后的列表/详情不动。
- **为什么输入框以前会跳**：表单签名里带进了标题/名字等文本框的值，每打一个字整页重建；
  表单卡片只按「哪张卡 + 忙碌/报错」定 key，输入内容不进 key。手机端还有两个额外根因：整页
  `tasksPageContent` 仍按 `tasksSignature()` 重建（3 秒轮询刷新 host 计数、选择交付方式/Agent、
  仓库检查、模型目录变化都会换掉 TextArea 的平台 text client），重建后标题输入框的 `AutoFocus`
  又把焦点抢回标题；窗口 `navKey` 带了 `Height`，键盘弹出/Android surface 缩放同样重建整页。
  现在手机创建/编辑/空间/Agent 表单的页面壳只按「表单种类 + 任务/空间/Agent id」定 key，
  轮询数据、选择器和键盘高度变化只在各自的 `DynamicOn` 小区域里更新；桌面表单卡片同理只按
  卡片种类/任务 id 定 key；标题 `AutoFocus` 在手机端关闭（键盘只由点按弹出）。任务搜索框也从
  `tasksSignature` 中移出，列表结果单独按「签名 + query」更新，输入/组合态不再被重建打断。
  门禁 `TestPhoneTaskCreateFormKeepsBodyInputAcrossRefreshAndKeyboard`、
  `TestTasksSearchKeepsInputAcrossTypingAndRefresh`、
  `TestTaskFormsKeepFocusedInputsAcrossSelectionsAndRefresh`。
- **任务详情底部输入框为什么不用单行 `TextInput`**：它是给 Bot 的消息编辑器，和对话 composer 同一套交互：
  有界原生 `TextArea`（1–8 行，随文本增长并在内部滚动），默认 Enter 换行、Ctrl/⌘+Enter 发送，并遵循
  「回车发送消息」偏好；提交取原生编辑器当前文本（`key.Text()`），不等下一次绑定。单行 `TextInput` 的
  `OnSubmit` 把普通 Enter 当发送，macOS 微信语音输入在组合/提交时会带 Return 或换行，容易提前发送、
  丢掉换行或提交上一版草稿。门禁 `TestTaskDetailComposerMatchesChatComposer`。
- **任务详情追问为什么不能被轮询重建**：桌面抽屉和手机详情页之前整块按 `tasksSignature` 定 key，
  任务运行中 runs/events/revision 一变就重造整页，追问的 `TextArea` 连同平台 text client 一起换掉，
  输入法的 marked text / 语音组合态当场丢失，所以即使换成多行输入框在微信语音输入下仍会异常。
  现在抽屉外壳只按打开的 task id 定 key、手机详情页在该分支用稳定的 `phone-detail|<id>` key，
  正文与追问各自用 `DynamicOn`（追问 key 只看 task、动作、忙碌、报错、Enter 偏好，不看轮询数据），
  像对话 composer 一样保活。门禁 `TestTaskDetailComposerSurvivesTaskRefresh`（桌面 + 手机）。
- 手机端表单仍是整页（移动端惯例），桌面端为对话框；两边共用表单构建函数，输入框在轮询、选择器变化和键盘缩放期间保持挂载。

## ADR-14 自动续跑、会话/工作区复用与 Agent 模型配置（tasks12）

**对齐 multica.ai 的要点**：把「任务（持续的工作）」和「运行（Agent 的一次执行）」分开；一次运行不交付
不等于任务失败——自动带原因续跑；重试接着上次的会话与工作目录；Agent 是一个可配置的身份
（运行时/工具 + 模型 + 参数）。roost 的落法：

- **空间 Agent 配置**：`task_spaces` 新增 `model`、`agent_args`（schema v2，`ALTER TABLE`，旧库自动迁移）。
  `model` 以 `--model <id>` 传给 herdr 的 `agent.start`（`args` 参数）；`agent_args` 做简单的引号感知分词
  后一并传入。`model` 不允许空白/以 `-` 开头；`agent_args` 不含换行、≤500 字符。
- **模型目录**：`GET /v1/task-spaces/models?agent=<kind>` 读 roostd 本机的 CLI 配置给出可选模型与默认值：
  pi（`~/.pi/agent/settings.json` + `models.json` → `provider/id`）、codex（`~/.codex/config.toml` 的
  `model` + `magpie-models.json` 的 `slug`）、claude（`~/.claude/settings.json` + sonnet/opus/haiku）；
  其它工具返回空目录，客户端仍可手输。客户端空间表单的模型是可输入下拉，切换 Agent 时重新拉取。
- **自动续跑**：新增事件 `task.retry`（`{auto, attempt, reason, note}`）。每个任务在「最后一次手动重试」之后
  默认最多自动重试 2 次（空间配置 `max_auto_retries`，1..10 可调），用尽后照旧 `blocked`。三种触发：
  1. 运行结束但工作区毫无改动（`agent finished without making any changes`）；
  2. `verify` 钩子失败（把 `verify failed: …` 输出作为 note）；
  3. herdr/会话基础设施错误（建 workspace、启动 agent、投递 prompt 失败、pane 消失）。
  自动重试把任务放回 `queued`（状态机允许 `running`/`integrating` → `queued`），dispatch 新建一条 run。
  手动 `retry` 动作会写一条 `auto:false` 的 `task.retry` 事件，重置预算。
- **带上下文的下一次 prompt**：`buildPromptNotes`在 prompt 末尾附加 `Notes:`，来源是任务最近 5 条
  `task.comment`（`From the person: …`）和最近一条 `task.retry` 的 `note`（无改动提示 / verify 输出）。
  同一会话里的重试/返工只发补充上下文（`buildResumePrompt`），不重发任务说明与固定模板；备注会先去重并跳过已出现在任务正文或当前请求里的内容。
- **工作区与面板复用**：重跑时若上一 run 的 worktree 仍有效，直接复用（保留 agent 未提交/已提交的改动）；
  目录残留但分支还在则 `git worktree add <path> <branch>` 接着用；目录损坏先 `worktree remove --force`
  再重建。面板仍存活（`pane_id` 与 `workspace_id` 匹配且不在 working）时直接向同一 pane 发 prompt，
  不再 `workspace.create`/`agent.start`——重试沿用同一 Agent 会话。这修掉了重试时报
  `path: directory is not empty` 的根因。
- **取消即清理**：`cancel` 动作在取消运行后立刻 `cleanupRun`（关 workspace、删 worktree 与分支，写
  `cleanup.done`/`cleanup.failed`），不再等到下次重启的 reconcile。
- **实测（0.3.27 前本地 roostd + herdr + pi）**：建空间→建工单→`start` 后自动 `running → integrating → done`，
  merge 到 main 并 `cleanup.done`；「只回 OK 不改文件」的工单在同一 pane/workspace 上自动续跑 2 次后 `blocked`，
  事件流含两条 `task.retry`；手动 retry 复位后再次自动续跑。

## ADR-15 交付方式可选、追问续聊与人工挪状态（tasks13）

**原则**：交付（merge）是任务的**配置**，不是状态流转的必要条件。不是每个工单都改代码（调研、问答、运维）。

- **交付方式 `delivery`**（schema v3：`task_spaces.delivery`、`tasks.delivery`；`manual_accept=1` 迁移为 `manual`）：
  - `auto`：合并到目标分支，跑 verify，完成（原有默认行为）；
  - `manual`：合并出 candidate 后停在 `review`，等人 `approve`（无 candidate 的 `none` 不会进 review）；
  - `none`：不 merge、不跑 verify，**Agent 不改文件也不算失败**（跳过无改动续跑判定），运行结束即 `running → done`，`delivery.note = "not delivered (delivery: none)"`。
  - 空间给默认值，工单可覆盖（`Task.Delivery` 空=继承）。解析 `DeliveryFor(task, space)`。
- **追问续聊 `POST /tasks/{id}/followup {text}`**（`reject` 为别名，前缀 `changes requested: `）：写入 `task.comment`（`followup:true`），并把任务重新排队：`backlog/review/blocked → queued`、`done/canceled → ReopenTask`、`queued/running/integrating` 仅留评论。下一次运行复用同一 worktree 与 Agent pane（tasks12），prompt 通过 `promptNotes` 自动带上该评论 → 「连续对话」。blocked 时会补一条 `auto:false` 的 `task.retry` 重置自动续跑预算。
- **人工挪状态 `POST /tasks/{id}/move {state, note}`**：任意状态 → `backlog|queued|review|done|canceled`（不许 `running`），写 `task.state` 事件 `manual:true`；挪到 `queued` 顺带重置自动续跑预算；挪到 `canceled` 走取消清理。终态也可挪回（相当于 reopen）。
- **客户端**：空间表单的「需要人工确认」勾选换成交付方式下拉；工单新建/编辑可覆盖交付方式；详情底部输入框按状态自动选 `steer`/`followup`/`comment`；详情动作行加「挪到」下拉 + 按钮。
- **测试**：服务端 delivery 往返/迁移/none 两种收尾/手动 review，followup 三态与 move；客户端空间保存 delivery、详情 done 走 followup。`docs/TECHNICAL.md` 计数同步。

## ADR-16 v2 任务模型（plan v2 落地，tasks15/16）

- **三类状态分离**：
  - Task：`backlog` / `queued` / `running` / `review` / `done` / `canceled` / `blocked`；
  - Run：`queued` / `starting` / `running` / `review` / `done` / `failed` / `canceled` / `interrupted`；
  - Integration（`run.delivery.integration`）：`not_applicable` / `uncommitted` / `unmerged` / `merged` / `conflict`。
  - HTTP 值沿用旧名（`queued` = Todo、`running` = In Progress），界面按 plan 的叫法显示。
- **模块开关与默认**：任务模块仍由「设置 → 通用 → 任务」开关控制；`settings.tasks_off` 现在会**真的停掉**内置本地服务与调度器（数据与 worktree 保留），重新打开即恢复。默认仍为开（沿用 ADR-9 用户决定）；没装 herdr 不影响其它功能。
- **执行隔离**：默认 `direct`（同目录串行，不同空间共用目录也互斥）；`worktree` 可选（每任务独立 worktree，同任务多次 run 复用）。
- **保守默认**：`auto_commit` 开、`auto_merge` 关、`auto_push` 关、`auto_retry` 关、`human_review` 开。
- **验收与集成分离**：`accept` 和 `approve` 按空间策略决定是否合并；关闭自动合并时可单独 `merge`。冲突进 `integration=conflict`。
  - 关闭自动合并的验收只把任务标为 `done`，不删除未合并的 worktree/分支，也不写 `cleanup.done`；启动 reconcile 同样保留现场，等待手动 `merge`。
  - 手动 `merge` 成功（无论任务在 `review` 还是已 `done`）会补做 run/task 的完成状态与清理；重复 `merge` 会重试上次失败的清理，不会重复合并。
  - 清理按集成状态处理：`merged` 删除指向目标分支已合并提交的分支（显式校验目标分支，不依赖当前 `HEAD`）；`delivery none`/取消的归属分支强制删除；未合并的 review 现场保留。只有分支已合并回目标分支（或 `not_applicable`/取消丢弃）才清理 worktree 与分支；`unmerged`、`conflict`、`uncommitted` 及分支尚未进入目标分支的运行都保留现场且不记录 cleanup 结果。
  - worktree 已被清理时，Changes/Patch/`has_changes` 回退到已保存的任务分支提交；`merge` 前会从候选/源提交自动重建缺失的分支与 worktree，再合并回目标分支。herdr workspace 已不存在不再阻塞清理。
  - 历史遗留的 `cleanup.failed`（`step=delete_branch`）会在启动 reconcile 或再次 `merge` 时重试；完成的清理记最新状态。
- 目标分支改名后拒绝合并；同一分支提交改变后，配置了验证命令时在独立工作区重新验证，验证失败不更新目标；未配置验证命令时不再因目标前进而阻塞。用户目录只做快进，不做硬重置，未提交文件和其他 worktree 检出不再阻塞合并；推送失败时本地仍尽力快进并记录失败，临时 worktree 无论成败都会清理。
- `push` 仅推送最后一次已合并运行的 `final_sha` 到原目标分支，不包含之后的本地提交，不强推。重复推送成功返回但不重复记录事件。
- **队列**：按 `position` 排序；`run_now` 插队但不绕过并发、依赖与暂停；`explain` 返回阻塞原因；`timeout_seconds` 超时结束运行。
- **Inbox**：由任务状态与集成状态派生（`review` / `failed` / `conflict` / `done`），已读存在服务端 `inbox_read`；客户端有 Inbox 视图与未读计数，手机可切换 List/Queue/Inbox。
- **重启恢复**：启动首次核对把不确定的 run 标 `interrupted` 并停止自动重试，等人工重试；`start` 幂等。
- **成果查看**：`GET /v1/tasks/{id}/changes`、`/patch` 给出文件、增删行、提交、分支与集成状态；详情分 Activity / Changes / Runs。
- **后台运行边界（plan §5）**：桌面内置服务随应用进程生命周期（关闭窗口/退出应用即停，系统休眠/关机同）；需要跨应用退出继续跑，请用独立 `roostd serve -tasks`（systemd 用户服务）。这是当前实现边界，不是「已支持后台常驻」。
- **明确不做（plan §28）**：跨主机调度、中心协调 Agent、多角色编排、可视化工作流编辑器等。

## ADR-17 任务状态稳定性与安全暂停（tasks17）

- **安全暂停不丢现场**：新增 `stop`（`pause` 同义）动作。对 `running`/`integrating` 任务先中断在途的
  prompt/finish 工作，把工作区未提交改动快照提交到任务分支（direct 空间在 `auto_commit` 开启时同样快照），
  保留 worktree、分支和 herdr 会话，然后任务进入 `review` 而不是 `canceled`；不再触发取消清理。
- **收尾中取消的保护**：`cancel` 命中 `integrating` 任务，或最新活跃 run 处于 `integrating`/`finishing` 阶段时，
  同样转为安全暂停到 `review`；只有显式取消仍有活动执行的任务才走原取消清理流程。
- **收尾异步化与可中断**：`finishRun` 从调度循环移到独立 goroutine，每个 run 只允许一个 finish 任务，
  慢 verify/merge 不再阻塞状态轮询、引导与派发；stop/cancel 可取消其上下文。任务状态与 run 阶段迁移
  幂等，finish 重跑不会因 `integrating → integrating` 冲突停在收尾中。
- **更完整的完成检测**：herdr 的 `idle`/`done`/`clear`/`exited` 以及 Agent 退出后的空 shell pane 都视为
  执行结束；运行中 `blocked` 进入 `blocked` 并保留现场，而不是永远显示运行中。
- **周期性兜底**：调度循环默认每 30s 执行一次安全巡检：没有 finish worker 的 `integrating` 任务按
  `stale_grace` 交回 `review`；finish worker 超过 `integration_grace` 仍卡住则取消并交回 `review`；
  无活跃 run 的 `running`/`integrating` 任务按最新 run 结果恢复为 `review` 或 `blocked`；游离的活跃 run
  标记 `interrupted`；并重试中断的清理、避免重复记录同一个 `cleanup.skipped`。

## 任务删除

- 任务卡片菜单（看板、列表，手机详情菜单同样提供）支持删除任意状态的任务，包括已完成；删除前二次确认，并提示会清理 worktree、分支和记录。
- `DELETE /v1/tasks/{id}`（`POST /v1/tasks/{id}/delete` 等价）：有活跃运行先取消并关闭 herdr workspace；worktree 空间删除记录中的 worktree（包括脏工作树）与 `roost/task-<id>` 分支（包括未合并分支）；direct 空间只关闭 session，不删除项目目录或当前项目分支。随后在事务中删除任务、runs、events、inbox 已读项，并从其它任务的 deps 中移除该 id。清理失败则任务保留，便于重试。

## 桌面拖放和队列顺序

- 看板和分组列表支持同栏排序和跨阶段移动。拖动到边缘会滚动，取消手势不会提交。手机保留滚动手势，通过菜单移动。
- 排队栏按调度器的 `position`、优先级、创建时间和 ID 排序。其他栏独立使用 `stage_rank`，同栏拖动不改变状态和调度顺序。阻塞与待验收、执行与集成在看板中分别共用一栏。
- `POST /v1/tasks/{id}/reorder` 支持 `state` 和 `before_id`，空字符串表示末尾。原有 `position` 参数仍用于队列。`POST /v1/tasks/{id}/move` 可携带 `from` 和 `before_id`，状态和落点在同一事务中更新。来源状态或目标卡片失效返回 409。待验收拖到完成走 `/accept`，遵循空间合并策略。
- 队列页使用 `GET /v1/tasks?space_id=…&explain=1`，响应中的 `explain` 按任务 ID 返回当页排队任务的调度原因，每页共用一次调度快照。旧服务端缺少该字段时，客户端只补查前 20 条，其余显示调度状态未知。等待并发、目录或暂停解除时仍可排序；前置任务未完成的工单单列在阻塞区。
- 需要升级远端 `roostd` 才能保存非队列栏顺序和跨栏落点。旧服务仍能处理原有队列排序和状态移动。

## 运维与回滚（P5）

- **开关不丢**：`roostd service install`（含 `-tasks`）把 `tasks`/`tasks_dir` 写进 `roostd.json`，`roostd status` 的 `Config` 段
  显示 `tasks on/off`。客户端来源诊断能区分「roostd 在跑但没开任务模块」（`/v1/capabilities` 404，显示「模块未开启」及开启提示）
  与「这台机器没有任务服务」。
- **开启**：`roostd -tasks`（可配 `-tasks-dir`，默认 `<config>/roost/tasks`）。数据只有这一个目录：
  `tasks.db`（SQLite，WAL）与 `worktrees/`、`integration/` 两个子目录。
- **关闭**：去掉 `-tasks` 即回到旧行为；relay 不再挂载 `/v1/*` 任务路由，`/v1/capabilities` 不再带 `tasks`。
  桌面端内置 relay 本来就不挂，所以关掉不影响任何既有功能。
- **回滚**：任务数据是旁路数据，不在用户仓库里留东西（除交付到目标分支的提交与
  `roost/task-<id>` 分支）。停掉 `-tasks` → 删除 tasks 目录即可；已交付的提交按普通 git 提交回退。
  运行中的 pane 与 worktree 不会被强杀：取消/阻塞的现场保留，需人工 `workspace.close` 与
  `git worktree remove`。
- **迁移**：`PRAGMA user_version` 逐级迁移至 v10，新增 `tasks.stage_rank` 与 `task_spaces.instructions`，保留已有队列位置。升级前建议停服备份任务数据目录。
- **CLI**：`roostd tasks <spaces|list|get|create|start|approve|cancel|retry|reopen|comment|steer|events|prune>`，
  `-server/-token/-json` 可放子命令前后；错误走 stderr 且退出码非 0。
- **桌面端**：Tasks 入口在侧栏左下（桌面）/侧栏头部（手机），仅当本机服务就绪或某连接探测到 `tasks.enabled`、
  且「设置 → 通用 → 任务」开关开着时显示。远端环境 = 现有 Roost 中继连接（`relay-http`），不新增凭据。
  本机服务按以下顺序取得：① `~/.config/roost/roostd.json` 里本机已有 `tasks: true` 的 roostd 且探测通过 →
  复用它（端口与令牌来自该配置）；② 上次留下的后台守护进程（`<config>/roost/tasks/daemon.json`）仍能探测 →
  复用；③ 否则启动 `roost --tasks-daemon` 独立后台进程（仅回环监听、随机端口、令牌每次生成，状态写 0600 文件，
  退出时删除）；④ 都不行（手机、测试）退回进程内服务。关闭「任务」开关会停止本地服务并删除 daemon 状态文件。
- **关窗与后台任务**：设置 → 通用 → 任务 →「关窗后继续跑任务」（默认开）。开启时关闭窗口不停止后台守护进程，
  排队与运行中的任务继续跑，下次开窗复用同一进程；关闭时关窗即停止守护进程（进程内服务始终随窗停止）。
- **Android**：与桌面共用 `internal/app`，无独立实现；手机端入口与新建工单复用同一覆盖层（底部 sheet）。
- **历史事件清理**：事件表会随运行增长，手工/运维执行 `roostd tasks prune --days 30`（可加 `-db <tasks.db>`）删除早于 cutoff 的 `events` 行，
  `--dry-run` 只报将要删除的条数；不自动定时清理，建议 cron 每周跑一次 `roostd tasks prune --days 30`。
  `prune` 只删事件，**task/run 记录永久保留**（历史、交付与审计不被清掉），也不动 `inbox_read`、不碰 worktree。
  worktree 与分支的磁盘回收沿用现有 cleanup（取消/完成时 `cleanupRun`、启动时 `reconcile`）；体积仍大时按「回滚」段停服务删 tasks 目录。

## ADR-13 提问与收工：交给 herdr 的状态机，空改动算结果（tasks20）

- **等 herdr 说就绪再发**：`agent.get` 返回的 `launch_pending` 是「pi 还在启动」的唯一可靠信号
  （`pane.list` 的 `agent_status` 在启动中就会先变 `idle`）。`promptWhenReady` 先每 250ms 读一次
  `agent.get` 直到 `launch_pending` 为假，期间不发 `agent.prompt`；`agent.get` 不可用时退回旧的
  重试路径。以前每 300ms 撞一次 `agent_not_ready`，用户看到的 15 秒「运行中但会话里没有提问」
  就是这个。（herdr 0.9 起由 ADR-15 的通用就绪字段接管。）
- **投递确认用 herdr 的 wait**：`agent.prompt` 带 `wait: {until: [working, blocked]}`，由 herdr
  自己回答「这轮开始了没有」。返回 `agent_blocked`（Agent 停在审批/提问框）按失败处理，交给
  空间的自动重试开关，不再盲目重复投递。wait 自身超时（code `timeout`）说明 prompt 已经写进
  会话、只是还没等到 working，按已投递继续跑，由收工判定决定何时结束。
- **空改动不再算失败**：`CommitAll` 无提交且 HEAD == BaseSHA 时不再 `failRun` / 自动重试 / `blocked`，
  而是 run `done`、交付注记 `no file changes`；任务进 `review`（`human_review` 关闭时直接 `done`，
  后续见 ADR-26：自动验收因没有文件变更失败并退回 `review`），
  回复照旧记在 `task.agent.reply`，由人决定下一步。「你是谁」这类问答、纯分析类任务因此不再被
  连续问三遍后 blocked。自动重试仍保留给 verify 失败与 herdr 基础设施错误。

## ADR-14 详情抽屉、下一步卡片与时间线（tasks21）

- **抽屉半宽与拖动**：桌面详情抽屉默认宽度是任务页的一半（`windowWidth*0.9/2`），最窄 320、最宽任务页的
  80%（`windowWidth*0.9*0.8`，窗口窄到放不下 320 宽列表时铺满）；抽屉从任务窗口顶部盖到底部（含标题栏），
  不再露出看板顶栏；双击把手回到一半。拖动失效的根因是改宽度会让抽屉 DynamicOn 的 key 变化 → 整棵重建
  → 指针捕获丢失；现在抽屉的 `Left`/`Width` 读 `ui.Signal[float32]`（`tasksDrawerWidthNow`），拖动只
  更新布局不重建，指针能一直跟手。宽度照旧在松手时存进 settings 的 `tasks_drawer_width`，下次打开继续沿用。
- **点击空白关闭**：任务窗口外有四条遮罩条（`tasksWindowDismissStrips`），点它关闭整个任务窗口；抽屉
  打开时，抽屉之外的整个窗口（含标题栏区域）被一层透明 scrim 盖住，点它只关闭详情抽屉（窗口保留）。不用 `back.OnClick`：
  click 会冒泡到父节点，那样点面板内部也会关窗。
- **下一步卡片**（`taskDetailActions`）：每个状态一张带色调的卡片，写着「在等什么」一句话 + 下一步按钮。
  Review：「等你验收 / 没问题点通过，要改就在下面说」+ 通过、合并、推送（只有有候选提交时才有）、取消任务；
  Blocked：显示上次失败原因 + 重试、取消任务；Running：停止、打开会话、关闭对话；Backlog/Queued/Done/Canceled
  各有对应按钮。桌面与手机详情共用这张卡片（手机旧的 Accept/Merge/Push 行删除）。
- **空改动也能通过**：客户端原来在 `CandidateSHA == ""` 时拒绝 approve（`noCandidate`），只回答不改文件的
  任务因此卡在 Review 点不动；现在放行，由服务端决定要不要合并。
- **消息框统一成对话框**：删除「让他改 / 只记一条」「引导 / 追加说明」模式 chips 与 `followMode` 字段；
  底部是一个圆角消息编辑器 + 发送按钮，多行有界 `TextArea` 与对话 composer 一致（默认 Enter 换行、
  Ctrl/⌘+Enter 发送并遵循偏好；不再用单行输入框的普通 Enter 提交），动作由状态决定（`followActionFor`）：
  running → steer、review → request_changes、queued/integrating → comment、其余 → followup。占位文案与
  按钮标签跟着动作走（review 的按钮就是「请求修改」）。手机端发送按钮独占一行，避免长标签挤扁输入框。
- **动态时间线**：Activity 不再是 `#seq kind {json}`，而是圆点 + 轨道 + 「标签 · 时间 · 一句人话」；
  `task.state`/`run.state` 显示 `A → B`，留言与 Bot 回复是气泡，重试/通过/合并/推送/超时/中断/清理各有标签
  与颜色；未知事件把 JSON 拆成 `k: v` 一行而不是原文。Run 状态有 `tasks.runstate.*` 中英文案。
- **Delivery 条**：从多行「Candidate: — / Verification failed / Push off」压缩成一行 chip（状态 · 候选 ·
  合并状态 · 已验证/未验证）+ 有值的 workspace/session/note 行；失败早退的 run 不再显示空「—」。
- **新建任务按钮**：从视图切换后面移到筛选行最右端（搜索框之后）；队列/收件箱没有筛选行，切换过去时
  视图切换保持不动、按钮跟着筛选行出现/消失，不再让标题行抖动。

## ADR-15 不同 coding agent 的启动与投递（herdr 0.9）

- **启动以 herdr 的就绪为准**：`agent.start` 带 `timeout_ms` 并使用超过该等待的 socket 超时。
  herdr 0.9 会在 `agent.start` 内等待交互就绪；慢启动的 coding agent 超过旧的 10 秒 RPC 上限时，
  roost 不会再提前断开并把会话留在没有 prompt 的状态。`agent_not_ready` / 启动超时不再直接失败或
  重开第二个会话，而是通过 `agent.get` 的通用字段 `launch_pending`、`interactive_ready`、`agent_status`
  轮询到就绪；Agent 停在审批/提问框（`blocked`）立即返回明确原因。
- **投递按 herdr 的观察窗口处理**：`agent.prompt` 带 `wait: {until: [working, blocked]}`。
  herdr 0.9 在 5 秒内没观察到 working/blocked 会返回 `agent_prompt_stalled`，与 `timeout` 一样
  表示输入已经写入、不再重复投递，交给收工判定。`agent_not_ready` / `agent_launch_pending` /
  `agent_pane_busy` 仍按启动竞态重试。
- **复用同一 pane**：返工复用上一次的 worktree 与 pane；同 kind 或已退回 shell 的 pane 继续启动同一
  Agent，kind 改变时只新建 pane，不再留下没有 prompt 的孤儿会话。

## ADR-16 免授权启动与 macOS 守护进程（herdr 0.9 / macOS）

- **免授权启动**：Tasks 在自建 worktree 中无人值守启动 Agent，`agentLaunchProfile` 按 kind 追加参数：
  Claude Code 使用 `--dangerously-skip-permissions`，并给 workspace 注入 `CLAUDE_CODE_SANDBOXED=1` 跳过新目录的
  「是否信任此文件夹」对话框（Claude Code 2.1 即使加了免授权参数仍会弹出该对话框并卡在 blocked）；
  Codex 使用 `--dangerously-bypass-approvals-and-sandbox`；Hermes/Gemini 使用 `--yolo`；
  Pi 本身没有工具权限限制，但仓库含 `.agents/skills` 或项目 `.pi` 资源时会在新 worktree 弹出「Trust project
  folder?」，且 herdr 会把这个对话框误报为 `idle` + `interactive_ready`，所以 Pi 使用 `--approve` 跳过项目信任
  对话框。用户配置里已有的同参数不会重复追加；未知 kind 保持 herdr 默认。
- **投递后确认**：`agent.prompt` 返回 `agent_prompt_stalled` 时不再直接当作已投递：读取 `agent.get` 与
  `agent.read` 屏幕；若 agent 已在 `working` 或屏幕出现 prompt 首行则确认送达；若仍为 `idle` 且屏幕上没有
  prompt（典型是第一发被启动对话框吞掉），等就绪后重试一次；第二次仍未送达则返回明确错误，不会让任务静默
  卡在 running。`agent.prompt` 成功返回 `blocked` 时直接报 `herdrBlockedError`。
- **阻塞不进自动重试**：Agent 停在审批/信任对话框时返回 `herdrBlockedError`，直接失败并给出可读原因，
  不再由 `autoRetryInfra` 反复重开 workspace；人工在会话里处理后重试。
- **macOS socket 发现**：本机任务服务与后台守护进程统一使用 `herdrtui.Discover()`（`HERDR_SOCKET_PATH`/`HERDR_SOCKET`、
  `HERDR_SESSION`、平台配置目录、`~/.config`），不再写死 `~/.config/herdr/herdr.sock`。
- **守护进程随更新重启**：`daemon.json` 记录二进制指纹（路径、大小、mtime），窗口发现守护进程来自旧二进制时
  先停止并等待状态清理再启动新的，避免更新 App 后仍由旧调度器执行任务；旧进程退出只删除属于自己的状态。


## ADR-17 空间表单重做：工作空间指令、统一交付与折叠高级设置

- **工作空间指令**：`task_spaces.instructions`（schema v10，≤4000 字符，自动 trim）是空间级 prompt，
  派发时由 `withInstructions` 按「Workspace instructions → Agent instructions → 任务 prompt」的顺序以纯文本
  拼在 prompt 最前面。不依赖各工具的专属配置文件（AGENTS.md / CLAUDE.md / skills 等），所以 pi、codex、
  claude 以及后续接入的工具行为一致；Bot 级指令仍可叠加，两者互不覆盖。API `POST/PATCH /v1/task-spaces`、
  `roostd tasks spaces create -instructions` 与桌面/手机空间表单都能设置。
- **交付方式统一**：空间表单重新暴露 `delivery` 下拉（`auto` / `manual` / `none`），取代并移除界面上的
  「人工验收」「自动合并」两个含义重叠的勾选。保存时同时写入 `human_review` / `auto_merge` 以兼容旧服务端；
  服务端 `normalizeSpace` 在 `delivery` 非空时反向同步这两个旧开关，使新旧客户端语义一致。
- **默认界面只留常用项**：表单按「仓库 / Bot / 工作空间指令 / 执行与交付」分区，宽屏两列排布、窄屏单列。
  Bot 选中已保存的 Bot 时只显示其工具、模型与参数摘要（不再重复可编辑字段）；工作空间指令为多行文本。
  执行区保留执行模式、并发数、交付方式，以及并排的 **自动 Commit / 自动 Push**（后续调整见 ADR-20）。
- **高级设置默认折叠**：`setup` / `verify` / `cleanup` 钩子、自动调度、自动重试与超时收进
  「高级设置」折叠区，每项补一句说明；折叠时显示已改动项数。编辑已有空间时若这些设置非默认（配置了钩子、
  关闭了自动调度、开启自动重试或设置了超时），进入表单即自动展开，避免隐藏已生效的命令。
- **测试**：prompt 指令顺序与空值、store 指令往返/校验、v9→v10 迁移、空间表单保存 `instructions` + `delivery` + 高级开关、
  高级区默认折叠与已配置自动展开；`docs/TECHNICAL.md` 计数同步。

## ADR-18 多 Agent 执行：ACP 与 DSH 通用入口（2026-12-30）

- **执行分工**：Tasks 通过 herdr TUI 启动 pi、codex、claude code、hermes、gemini 等 herdr 支持的终端 Agent；
  dsh 和通用 ACP 协议 Agent 通过 ACP 执行器运行。所有 Agent 结果仍走同一套 worktree、git 交付、验收和清理流程。
- **DSH**：`Agent` / 空间的 `agent` 填 `dsh`。执行器启动 `dsh --profile acp`（DSH 自带的 ACP stdio 服务），
  通过 ACP `session/new`、`session/prompt`、`session/update` 交互；返工若上一轮是 ACP 会话且声明了
  `session/resume` 支持则恢复，否则新会话并在 prompt notes 中带入上一轮回复。`model` 匹配会话
  `configOptions` 的模型项后通过 `session/set_config_option` 切换。
- **通用 ACP Agent**：`Agent` / 空间的 `agent` 填 `acp`，`agent_args` 填启动命令（如 `dsh --profile acp`、
  `claude-code-acp`）或 `unix:/absolute/socket`（连接已运行的 ACP peer）。ACP 会话的 `session/request_permission`
  在任务场景中自动选择 allow 选项，避免无人值守时卡住；`elicitation/create` 无法人工回答时返回明确失败。
  收工回复取最后一条 `agent_message_chunk` 提交文本；成功后记录 `task.agent.reply` 并走正常交付。
- **兼容的终端 Agent**：pi 使用 `--approve` 跳过项目资源信任对话框；codex 使用
  `--dangerously-bypass-approvals-and-sandbox`；claude code 使用 `--dangerously-skip-permissions` 并注入
  `CLAUDE_CODE_SANDBOXED=1` 跳过首次文件夹信任；hermes/gemini 使用 `--yolo`。
- **取消与超时**：ACP 运行注册到 Tasks 取消表，用户取消会发送 `session/cancel` 并结束子进程；空间超时同样
  记录 `run.timeout` 并按 auto-retry 规则处理。轮询与启动恢复不会把 ACP 运行误判为丢失的 herdr pane。

## ADR-19 冲突交给当前会话解决、续聊只发新内容

- **冲突提示新增「让 Bot 解决」**：详情页合并冲突块在「打开会话 / 重试合并」旁增加 `resolve_conflict` 动作
  （`POST /v1/tasks/{id}/resolve_conflict`）。服务端确认最后一次 Run 的 `delivery.integration=conflict` 且原会话仍可用
  （herdr pane 仍在且不处于 working/blocked，或 ACP 会话可恢复），把一条要求合并目标分支并解决冲突的 prompt
  作为 follow-up 排入队列；不新建会话，调度器复用同一 pane/worktree 发送该 prompt，Agent 完成后照常提交、
  验证并重新合并。任务正在排队或执行时拒绝重复触发。
- **连续对话只发新输入**：复用同一会话（herdr pane 仍承载同一 Agent，或 ACP 成功 resume）时，`promptForRun`
  只发送尚未送达的 `task.comment` 文本（冲突解决 prompt 也走这条路径），送达后写入 `task.comment.delivered` 回执；
  不再把任务标题、描述、验收标准、工作空间/Agent 指令和历史 notes 重发一遍。新建会话或 ACP 无法恢复时仍发送完整 prompt。
- **已完成任务续聊的现场恢复**：已完成任务的 worktree/分支/pane 可能已被 cleanup 删除。跟进时优先恢复已有 worktree/分支和 pane；
  必须新建 worktree 时从本地目标分支起步（本地已合并的结果不会因 `origin/<target>` 过期而丢失），并新开 Agent 会话。
  新会话的完整 prompt 会按轮次带入此前每一轮的 `task.agent.reply`（每条截断 600 字、按原顺序与最近 5 条评论一起排序）；
  自动重试仍清空旧轮历史，沿用原来「重试不重复历史」的规则。完成且无改动的 run 也会立即 cleanup。
- **重启恢复不打断已送达的跟进**：启动核对发现 run 处于 `prompting` 且 pane 已在 `working` 时，说明 prompt 已被接受，
  直接把 phase 恢复为 `running` 继续观察，而不是标记 interrupted / `delivery uncertain` 把任务卡到 blocked。
- **测试**：`TestFollowupSendsOnlyNewInputInSameSession`、`TestResolveConflictPromptsExistingSessionAndMerges`
  覆盖只发新输入、同会话冲突解决后自动合并以及无冲突时 409；客户端 `TestTaskDetailConflictResolvesWithAI` 覆盖按钮点击。

## ADR-20 空间表单精简与自动 Push（2026-12-30）

- **布局精简**：空间表单宽屏按两列网格排布（目录占整行，名称与目标分支并排；Bot 类型与模型并排；执行模式与并发并排；
  自动 Commit 与自动 Push 并排），窄屏/手机自动叠成单列。字段说明压缩成单行，参数占位符不再重复说明文字。
- **自动 Commit / 自动 Push**（后续由 ADR-22 拆分为四个独立开关）：界面不再使用容易歧义的「自动提交」，中英文都写为 Commit/Push。`auto_commit` 与
  `auto_push` 从高级区移到「执行与交付」区并排显示，默认仍分别为开/关。开启旧的 `auto_push` 后：
  - worktree 模式在 merge 完成、目标分支快进成功后立即 push 同一个 `final_sha`；
  - direct 模式在自动 commit 且 verify 通过后 push 已提交的 `final_sha`；
  - 未配置 `remote` 时默认 `origin`；push 失败不改合并结果，只把原因写到 `delivery.note`，成功写一条
    `task.pushed` 事件（含 `remote` 与 `sha`）。
- **远端自动识别**：空间表单保存时保留已有 `remote`；为空且目录已检测到远端时优先记 `origin`，否则取第一个远端。

## ADR-21 任务卡片标识与侧栏拖动（2026-12-30）

- **卡片底部只显示任务号与短 ID**：`#7 · tk_abcdef123456`，不再拼接完整分支 `roost/task-…` 或 herdr
  workspace id；`tk_` 后的随机码可以直接记下来，与分支/worktree 对照。
- **左侧空间与 Bot 拖动继承共用拖动样式**：任务页侧栏的空间、Bot 行与主页侧栏共用 `styleDragRow`
  （抓取光标、抬起缩放 1.015、Elevated 底色、抬升阴影与 z-index），被拖行跟手移动，经过的行用同一弹簧
  滑开让出落点；松手后按目标槽位提交并写入 `tasks_space_order` / `tasks_agent_order`。


## ADR-22 分支交付四开关（2026-12-30，后续由 ADR-23 调整）

- **配置拆分**：空间表单把原先容易混淆的自动 Commit / 自动 Push 拆成四个独立勾选，宽屏两列、窄屏单列排成两行：
  1. `auto_commit`：运行结束后把改动提交到任务的功能分支（`roost/task-<id>`；direct 模式为当前分支）；
  2. `auto_push`：功能分支提交并通过验证后推送到远端（未配置 `remote` 时用 `origin`），记录 `branch_pushed` 与
     `task.branch_pushed` 事件；失败只写 `delivery.note`，不影响后续交付；
  3. `auto_merge`：功能分支合并进目标分支；关闭时停在 `review` 等人工验收/合并；
  4. `auto_push_target`（新列，schema v12）：目标分支合并完成后推送目标分支；手动合并同样遵守该开关。
- **迁移**：v11 → v12 把旧的 `auto_push=1` 迁移为 `auto_push_target=1`、`auto_push=0`，保留旧的“合并后推送目标分支”行为；
  `auto_merge` 在 API 明确提交时成为权威开关，并同步 `delivery` / `human_review` 兼容旧客户端。
- **功能侧**：worktree 模式遵守 `auto_commit`（关闭时保留未提交改动并停在 `review`，不推送、不合并）；自动 push 只推功能分支，
  目标分支只在合并完成后由 `auto_push_target` 推送；direct 模式无独立功能分支，`auto_push` 或 `auto_push_target` 在提交且验证通过后推送当前分支。
  任务详情显示功能分支推送状态与 `task.branch_pushed` 时间线事件；CLI 增加 `-auto-push-target` 并输出四个开关。

## ADR-23 自动验收取代功能分支自动 Push（2026-12-31）

- **移除功能分支自动 Push**：本地合并只需要任务分支存在，真正需要推到远端的是合并后的目标分支。界面与 CLI 去掉
  `auto_push`（功能分支推送）选项与自动推送逻辑，旧 `auto_push` 数据库列保留用于迁移兼容，不再读写；`auto_push_target`
  只负责合并完成后推送目标分支。
- **自动验收（`auto_accept`，以 `human_review` 反向落库）**：空间表单四个开关改为：
  1. `auto_commit`：运行结束后把改动提交到任务分支（direct 模式为当前分支）；
  2. 自动验收：验证通过后直接通过验收，不再停在 `review`；关闭时停在待验收等人工确认（`human_review=true`）；
  3. 自动合并（`auto_merge`）：验收通过后把功能分支合并进目标分支；关闭时保留分支/worktree 等待手动合并；
  4. 合并后 Push（`auto_push_target`）：目标分支合并完成后推送到远端。
- **组合语义与顺序**：验收先于合并与推送。自动验收 + 自动合并 = 验证后直接合并完成；自动合并开而自动验收关 = 停在
  `review`，人工 `accept` 时自动合并；自动验收开而自动合并关 = 直接标完成并保留未合并分支；两者都关 = 原默认流程。
  direct 模式没有独立功能分支，`auto_push_target` 在提交且验收通过后才推送当前分支（停在 `review` 时推迟到 `accept`）。
- **兼容**：仍接受并回填旧 `delivery`（`auto` / `manual` / `none`）与 `manual_accept`，显式 `auto_merge` / `human_review`
  为权威开关；v11 → v12 迁移已把旧 `auto_push` 转为 `auto_push_target`。
- **测试**：覆盖自动验收不自动合并时将未合并分支留给手动 `merge`、自动验收 + 自动合并后只推目标分支、direct 模式待验收后才推送，
  以及空间开关往返与表单保存。

## ADR-24 任务分支基线取最新目标分支（2026-12-31）

- **新建 worktree 先抓取远端目标分支**：空间配置了 remote（默认 `origin`）时，派发新任务的 worktree 分支前
  先 `git fetch <remote> <target>`（尽力而为，网络失败或超时沿用现有本地引用），再比较本地目标分支与拉取后的
  `remote/<target>`：远端更新则从 `remote/<target>` 建任务分支；本地目标分支已包含远端（例如目标分支未推送的
  本地合并）时保留本地目标分支，避免丢失之前轮次的结果；两边分叉时新任务取远端最新，已有任务续聊/重试保留本地。
- **不重复抓取**：复用已有 worktree 或已存在的任务分支时不拉取网络，直接复用现场并保留其上改动。

## ADR-25 任务 Agent 不再被缺失的可选 Skill 带偏（2026-12-31）

- **现象与原因**：多个任务（如 #47/#49/#52 的失败轮次）里，Agent 在读取仓库的 `.agents/skills/mygo-skills/SKILL.md`
  后，把“加载可选技能”误当成任务前提，最终只回复“找不到 `mygo-skills` 技能/无法读取它”就结束，实际代码没改。
  直接诱因是仓库曾把 `mygo install-skills .` 生成的 `.agents/skills/mygo-skills/` 提交进了 Git：每个任务 worktree
  都自带该 skill，Pi 会把它写进系统提示的 `<available_skills>`，而它描述里写的是“任何 MyGo 应用开发”，与 roost
  任务无关，还要求再执行 `go tool mygo skills get …`；部分轮次在下一次上下文里又丢了这条 skill（或把 `read` 调用成
  `{"name":"mygo-skills"}` 被参数校验拒绝），于是误以为 skill 缺失并停下。
- **改动**：从版本库移除 `.agents/skills/mygo-skills/`（`mygo install-skills .` 只是本地开发辅助，按
  `docs/MYGO-1.0-ADOPTION.md` 的约定不提交），并在 `.gitignore` 忽略 `.agents/skills/mygo-skills/` 与
  `.claude/skills/mygo-skills/`；`taskOrientation`（新建会话与续聊的完整 prompt）补充一句：harness 宣传的可选
  helper skill/CLI 只是便利项，缺失或加载失败时继续用仓库自身文件和工具做事，绝不停下来只报告找不到 skill。
- **不改的**：Pi 启动仍保留 `--approve`（本地装了项目资源时跳过信任对话框）；正常可用的 `mygo-skills` 仍可被
  需要的人本地安装。测试：`TestBuildPromptContinuesWhenOptionalSkillIsUnavailable`。

## ADR-26 自动验收要求存在文件变更（2026-12-31）

- **前提**：开启自动验收（`human_review` 关闭）时，只有本次运行相对基线确实产生文件变更（自动提交产生提交、
  或未提交模式下工作区有改动）才自动通过验收。direct 与 worktree 模式一致。
- **无变更时的处理**：没有文件变更时不自动验收、不合并、不推送，交付注记写
  `auto accept failed: no file changes`，任务退回 `review` 等人工验收；详情页「等你验收」卡片
  的说明同步改为该失败注记；不会触发自动重试或 blocked。
- **测试**：`TestSchedulerNoChangesAutoAcceptFallsBackToReview`、`TestDirectModeNoChangesAutoAcceptFallsBackToReview`
  覆盖自动验收开启但无文件变更时退回待验收并记录失败注记，`TestReviewNextStepCardShowsAutoAcceptFailure`
  覆盖详情提示。

## ADR-27 任务 Token 统计与花费估算（2026-12-31，2026-01-02 修订）

- **按任务统计**：任务详情读取时从各 run 的 Agent 会话文件汇总累计 token 用量（同一会话复用只取最新，
  不同会话相加；Pi/Claude/DSH 按逐条回复汇总，Codex 读取 `token_count` 累计值），并在 run 收尾时把快照
  写入 `runs.usage`（schema v15）；会话文件缺失或已清理时由该快照兜底，作为只读的 `task.usage` 返回。
- **分类展开**：详情页交付条下方新增可折叠的「Token 用量」卡片，展开后按输入、输出、思考、缓存读取、
  缓存写入分桶展示 token 数与占比条（思考从输出中拆出，避免重复计数），折叠时只保留总量与花费；
  没有可统计的价格时显示「无法统计」。
- **价格与花费**：不再由宿主设置统一配置价格（已移除 `token_pricing`）。花费一律从 Agent 自身获取：
  优先使用 Agent/Provider 在会话或协议中反馈的费用（Pi/Claude/Codex/DSH 转录的费用字段、ACP `usage_update`
  的 `cost` / `session/prompt` 返回的 usage、Hermes 的 `estimated_cost_usd`/`actual_cost_usd` 与 `message.complete`
  费用），否则读取各 Agent 自身模型目录中该模型配置的单价（Pi：`models.json`/`models-store.json`；
  Codex：`~/.codex/config.toml` 的 `model_catalog_json` 与本地目录；Claude/DSH：各自配置目录的模型/价格清单）。
  两者都没有时不估算，标记「无法统计」；只有部分回复有价格时显示已有金额并标记「部分」。
- **模型信息展示**：会话信息卡（模型信息区）显示本次会话的花费或「无法统计」，与任务详情使用同一口径。
- **存储兼容**：`runs.usage` 通过 `ALTER TABLE` 增加，旧 run 无 usage 时按空对象读取，重复会话不会被重复计费。
