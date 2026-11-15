# roost — 跨平台 Agent + herdr 管理客户端：调研与实施规划

> 日期：2026-11-14 · 状态：调研完成，名称已定（`roost`），等 M0 开工
> 仓库：`vst93/roost`（私有）· 许可：MIT

**一句话定位**：一个自托管、无账号的跨平台客户端 —— 把散落在多台机器上的 coding agent 会话（codex / claude code / dsh / pi …）与 herdr 的工作区·标签·面板，统一成「一眼看清谁需要你 + 点一下就能回」的聊天式界面；桌面、手机、Web 用同一套 Go 代码。

---

## 1. 调研结论（带来源的事实）

### 1.1 herdr 生态：必须接两套运行时，不是一个

| 组件 | 是什么 | 接口 |
|---|---|---|
| **Herdr TUI** | 终端里的原版，自带后台 server（本机已装 0.9.5） | unix socket `~/.config/herdr/herdr.sock`（`srw-------`）+ `herdr` CLI 的 JSON 子命令；`herdr api schema` 可导出协议 JSON Schema（本机 `protocol 22`；`schemas.request.$defs` **118** 条、其中 78 条以 `Params` 结尾，方法 **102** 个；含 `EventsSubscribeParams` / `AgentPromptParams` / `AgentReadParams` / `PaneSendKeysParams` / `PaneOutputMatchedEvent` …） |
| **herdr-core (`hc`)** | headless 运行时，Herdr app 的底座（本机**未安装**） | OpenRPC（`hc schema` / `rpc.discover`），`hc connect` 把协议走 stdin/stdout（可穿 SSH），terminal 流采用 credit 流控，事件订阅 `event` 通知 |
| **Herdr app** | 官方原生桌面客户端 | 仅作参考实现，不是我们的依赖 |

关键事实（herdr.dev FAQ / eesel.ai / redock.dev）：
- TUI 与 core 是**两套独立运行时，agent 不互通**（同一台机上 `herdr server` 与 `hc serve` 各跑各的）。所以「接入 herdr tui 和 herdr core」= **两个 adapter**，不能二选一。
- 状态的来源有两条（**TUI 0.9.5 实测**）：① **屏幕检测** —— `herdr agent read --source detection` 的底缓冲快照（`agent list` 里有 `screen_detection_skipped` 字段）；② **agent 自报** —— `pane.report_agent` / `pane.report_agent_session`（带 `state` + `source`）。**TUI 二进制里没有 OSC 7501**（`strings herdr | grep 7501` 命中 8 处全是符号哈希）；**OSC 7501 是 herdr-core 的状态协议**（herdr.dev/core 与 herdr-core README）。所以「不抓屏猜」对 TUI 不成立、对 core 成立。
- herdr 内置 agent integration（0.9.5 共 **18 项**）：pi / omp / claude / codex / copilot / devin / droid / kimi / opencode / kilo / hermes / qodercli / qwen / letta / cursor / mastracode / antigravity-cli / grok。**不含 dsh** —— dsh 只能走 generic pane 兜底。
- 跨机：`herdr machine add` + `herdr --machine <label> …`，把远端她的 workspace/pane/agent 拉进同一个列表（API 转发，要求远端 server 已在跑且协议兼容）。
- 好用的接入锚点，但**只覆盖跑在 herdr pane 里的 agent**（本机只有 2 个 pi；不在 herdr 里启动的 codex/claude 不会出现）：`herdr agent list` 给 `agent_session`（`kind` 可能是 `path` 也可能是 `id`，不能假定总是文件路径）、`agent_status`、`cwd`、`terminal_id`、`pane_id`。**会话发现必须另有文件扫描兜底**。另注：`PaneAgentState` 只有 idle/working/blocked/unknown 四态，`done` 是「客户端已看过」的语义（herdr skill 明确各 client 可能不一致）。
- 生态已经很挤：Alma、Moshi、Redock、hergo、herdrup、contr、driga、jun、omaterm、herdr-bar、drover×3…（见 awesome-mygo-apps 清单）。**我们的差异点必须清晰，名字也不要再往「牛/牧」这个语义场里挤。**

### 1.2 竞品基线：Alma（alma.now）

- 定位：herdr 的 GUI client，macOS / Windows / Linux / iPhone / Android。
- 做法：直读 Claude Code / Codex / pi 的 transcript 渲染成 chat（工具调用折叠、subagent 一点即达）；侧栏按 **Needs input / Working / Done** 分组；桌面通知 + 手机推送；随时切回真实终端；多机用**配对链接 + 局域网直连 + E2E 加密中继**。
- 我们的差异：① 开源自托管、无账号、中继可选；② **覆盖 dsh**（DeepSeek Harness）；③ herdr **TUI 与 core 双接入**；④ 六端一套 Go 代码、可自编译。

### 1.3 四类 agent 的接入面（本机实测 + 官方 CLI）

| agent | 会话发现 | 读 transcript | 交互（发消息/审批） | 续接/派生 | 备注 |
|---|---|---|---|---|---|
| **codex** | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`（type: `session_meta`/`event_msg`/`response_item`/`world_state`），另有 `goals_1.sqlite`、`logs_2.sqlite`、`queue_1.sqlite`、`state_5.sqlite`、`thread_history_1.sqlite`、`session_index.jsonl`、`app-server-control/app-server-control.sock`（symlink）；root 另有 `codex agents`（会话命令中心） | 直接解析 rollout jsonl | `codex app-server`（JSON-RPC；`generate-json-schema` / `generate-ts` 可生成客户端绑定，官方就是给 GUI 用的）、`codex exec --json`（JSONL 事件流）、`codex queue`（给已有会话排队消息） | `codex resume --last|<id>`、`fork`、`archive/unarchive/delete`、`migrate-rollouts` | app-server 有 daemon + remote-control（为 SSH 场景准备） |
| **claude code** | ⚠️ **必须运行时探测**：本机实测 `~/.claude/projects/*/` 下**只有 `memory/`、0 个 jsonl**；真实 transcript 在 `~/.claude/transcripts/ses_*.jsonl`，索引在 `~/.claude/history.jsonl`（`sessionId`+`project`+`display`+`timestamp`）；`claude agents --json` 列后台会话 | 解析 jsonl | **双向流**：`--output-format stream-json --input-format stream-json`（+`--include-partial-messages`）；后台会话 `claude attach/logs/stop/rm` | `--resume` / `--continue` / `--fork-session` | `--bg` 起后台会话并回 id，最贴近「无终端」交互 |
| **dsh** | `$DSH_HOME/sessions`（按项目分组）；另 `dsh web` 起本地 Web UI `http://127.0.0.1:3080`（= 已有 HTTP 服务面） | 解析会话存储 / 借 `dsh web` | `dsh -p`（headless）、插件（Cordis）体系；社区已有 dsh-code / dsh-cli 等 TUI 包 | `--resume` / `--continue` / `--profile` | **开发者预览期，明确会 breaking**，必须 pin 版本 + 能力探测 |
| **pi** | `~/.pi/agent/sessions/<slug>/<ts>_<uuid>.jsonl` | 事件溯源 jsonl（`session`/`model_change`/`message`… 带 `parentId` 形成树） | `pi --mode rpc`（stdio JSON-RPC 流）/ `--mode json` | `--session` / `--continue` / `--fork` / `--export`(→HTML) | 树形事件 = 天然支持 fork / 回滚 / 分支视图 |
| **未知 agent（兜底）** | 无 | — | `herdr agent read` 抓屏 + `herdr agent send-keys` / `prompt` | — | 任何终端程序都能当 pane 用，这是覆盖面兜底 |

结论：**每家的最优交互通道是"官方 JSON/JSON-RPC 流"，不是抓屏**；而 herdr 的 pane 通道作为统一兜底。

**Hermes 先做（2026-11-14 决定）**：它是接入成本最低的一家 —— ① `hermes serve` 就是给客户端的 JSON-RPC/WebSocket 后端（还带 `--ssh-session-token-file`）；② 磁盘 `~/.hermes/state.db` 的 `sessions`/`messages` + FTS5 可零鉴权只读；③ `herdr integration install hermes` 现成给状态。完整方案与 M0-H 任务书见 [`docs/HERMES.md`](HERMES.md)。

### 1.4 Asuka 可行性（开发机 = Linux / CachyOS）

- Asuka **v0.1.0（2026-11-13 发布，即本规划前一天）**，建库 2026-10-29，**84★**（2026-11-14 `gh api` 实测），MIT（egoist），`go 1.26.0`，依赖 `purego`（无 cgo）。同一份 Go 跑六端：iOS(UIKit) / Android(Material3) / macOS(AppKit) / Windows(Win32) / Linux(GTK4+libadwaita) / Web(DOM)，signal 细粒度更新，`asuka dev` 热重载，`asuka build` 出 `.ipa` / `.aab` / macOS app / Windows exe / Linux tar.gz+Flatpak / 静态站。
- 我们需要的底座它都有：`net/http`（HTTP/SSE 客户端）、`asuka/sdk/secure`（Keychain/Keystore）、`asuka/sdk/sqlite`、`asuka/sdk/notify` + `push`（iOS=APNs / Android=FCM / **Web=Web Push**；**Linux 与 Windows 上 `push.Register` 直接失败** —— 开发机测不了推送）、`asuka/sdk/background` + `periodic`（Web 上 `periodic` 不存在；桌面/iOS 是 best-effort，不会为任务拉起 app）、**native package**（Swift/Kotlin/JS/Go，用于平台独占 API）。
- 本机环境核对：Go **1.26.3** ✅（Asuka 要 1.26+）；**gtk4 4.22 + libadwaita 1.9** ✅（Linux 桌面端可直接跑）；`asuka` CLI 未安装（`go install github.com/egoist/asuka/cmd/asuka@latest`）；Android SDK/NDK、JDK 未安装；**iOS 必须在 Mac + Xcode 构建**（当前是 Linux）。
- 硬约束与风险：
  1. **移动端不能 fork 进程、连不了别人机器的 unix socket** → 移动端只能是网络客户端。Go 的 `x/crypto/ssh` 是纯 Go，所以「手机直连 SSH 跑 `herdr` CLI」技术上可行（keinstn/drover 已这么做：Flutter、无服务端），但它拿不到常驻子进程／事件订阅／推送 —— 见 D1。
  2. iOS 构建/签名离开 Mac 做不了 → 后置，或用 macOS CI runner。
  3. Asuka 极新、API 会变、社区极小、无先例 → 必须做**接口隔离**（UI 层薄）。⚠️ **Web 端不能直读 `state.db`**（`modernc.org/sqlite` 没有 js/wasm 构建，M3-H1 实测报错）→ Web 端必须走 hub 的网络源，不能当「零成本兜底」。

---

## 2. 架构决策

### D7 Hermes 接入 = 官方服务接口优先（2026-11-14 用户追问后修正）

`state.db` 直读**必须删除**（用户 2026-11-14 追加硬规则：不许读别人的库，没有只读回退）。正路：`hermes serve` 的 `GET /api/sessions`、`GET /api/sessions/{id}/messages` + `/api/ws` 的 JSON-RPC（`session.resume` / `prompt.submit` / `session.interrupt` / `approval` / `clarify`）。

理由（详见 `docs/HERMES-API.md`）：
- DB 是内部 schema，升级即碎；官方客户端（Desktop / 手机 app / dashboard）全走服务接口。
- **审批、clarify、中断、流式增量只存在于 WS 运行时**，DB 里没有——这正是我们之前"做不了审批"的根因。
- 写侧不必每次拉起 `hermes chat` 子进程。

落地顺序：Hermes adapter v2（REST+WS）+ 删除 DB 读取 → 设置页/连接引导。服务不可达时 UI 必须显式提示并给出启动命令，禁止静默降级。

### D0 无感原则（最高优先级，2026-11-14 用户追加）

roost 是**观察与遥控层**，不是 agent 的宿主：装上、用上、关掉，都不许让人感觉到它改动了什么。
判据：**卸载 roost 后，用户的 agent / 终端 / 配置 / 网络与从没装过完全一致。**

八条硬规则见 `docs/PRINCIPLES.md`：不改配置、不代理、不替换二进制、不改行为参数、只读优先、不接管终端、不常驻不自启、可退出可解释。

对实现的直接影响：
- 不默认传 `--skip-git-repo-check` / `-c model=…` 这类改变 agent 安全边界或模型选择的参数（只允许 `--json` 这类纯输出格式参数）。
- 不注入 `http_proxy`；不写 wrapper / PATH shim。
- `roostd serve` 必须是用户显式启动的可选进程；客户端要能只读直接用。
- UI 必须标明「外部会话 / 是否可写」与「当前通道」。


```
        ┌──────────────── clients：Asuka 一套 Go 代码，六端 ────────────────┐
        │   iOS · Android · macOS · Windows · Linux · Web(WASM)            │
        └───────────────────────────┬──────────────────────────────────────┘
        JSON-RPC 2.0 + 事件流（SSE `GET /events` + POST；Web 端无 WS）
        本地：unix socket / named pipe / 127.0.0.1     远端：SSH 隧道（直穿或穿到 hub）/ LAN TLS+token /（后置）relay
        ┌───────────────────────────┴──────────────────────────────────────┐
        │  roostd —— 每台开发机一个 Go hub（桌面端由 app 自动拉起/复用）        │
        │  ┌─────────────── herdr 模块 ───────────────┬── agent 模块 ─────────┐│
        │  │ TUI socket(proto 22) + herdr CLI(JSON)   │ codex  adapter        ││
        │  │ hc OpenRPC / hc connect(stdio, 穿 SSH)   │ claude adapter        ││
        │  │ 检测+自报状态、machine 转发              │ dsh    adapter        ││
        │  │ pane read / send-keys（通用兜底）         │ pi     adapter        ││
        │  └──────────────────────────────────────────┴ generic(pane) adapter ┘│
        └─────────────────────────────────────────────────────────────────────┘
```

**D1 · hub 是不可替代的实现，但「够到 hub」的方式降级为直连优先**（评审后修订 2026-11-14）：adapter（常驻 headless 子进程、事件订阅、会话文件解析、推送）只写在 hub 里，六端共享 —— 这一点不变；变的是**可达性**：桌面端直连本地 socket 或由 app 拉起；远端优先 `ssh -L` / Tailscale 直穿，**不自研中继**；移动端「直连 SSH 跑 CLI」只作为**没有 hub 时的降级模式**（能看能发，但没有推送/事件订阅）。即「hub 必须有，但不必自己造一套网络层」；relay 仍是 M5 可选。
**D2 · 状态模型采纳 herdr 的 `AgentStatus` 五态**（idle / working / blocked / done / unknown）—— 但 `done` 只是「客户端已看过」的语义，**不等于任务完成**；拿不准一律 `unknown`，不瞎猜。TUI 侧状态来自屏幕检测 + agent 自报；core 侧将来可吃 OSC 7501。
**D3 · 传输 = JSON-RPC 2.0 + 事件流（SSE `GET /events` + POST），不承诺 WebSocket**：Go 的 `net/http` 在 js/wasm 下只是浏览器的 `fetch`（响应体流式、请求体不流式、`net` 是假网络），做不了 WS；确有需要时用 Asuka 的 JS native 模块包一层。WASM 跨源必须由 hub 发 CORS 头（或同源）。形状与 herdr-core OpenRPC、codex app-server 对齐。
**D4 · adapter 能力分级**（见 §3）：能力缺失即自动降级到 generic pane 通道，保证「任何 agent 至少能看能敲」。
**D5 · hub 同时自带浏览器 UI**：既是移动/陌生平台兜底，也是开发期在 Linux 上验证功能的面，Asuka 出问题也不会归零。
**D6 · 安全 + 推送拓扑**：hub 默认只绑 127.0.0.1 / unix socket；配对 token 存平台 secure storage；远端 TLS + 指纹校验；E2E 中继后置到 M5。推送由 **hub 出站**发 APNs（`.p8`）/ FCM —— hub 需持服务账号，且设备要能反向连到 hub 取正文；**推送只做「提醒 + 跳转」，不做增量同步**。Linux/Windows 测不了推送，M4 必须在 Android/Web 上验。

---

## 3. Agent 适配器接口（Go 草案）

```go
type Status string // idle | working | blocked | done | unknown

type Session struct {
    ID, Agent, Title, Cwd string
    Path      string    // 会话文件（可空）
    UpdatedAt time.Time
    Status    Status
}

type Cap uint32
const (
    CapList Cap = 1 << iota; CapRead; CapWatch; CapSend
    CapInterrupt; CapKill; CapApprove; CapResume; CapNew; CapTerminal
    CapModel; CapPermission; CapAttach; CapUsage; CapRename; CapArchive
)

type Adapter interface {
    Name() string
    Capabilities() Cap
    List(ctx context.Context) ([]Session, error)
    Transcript(ctx context.Context, id string, cur Cursor) ([]Event, Cursor, error) // 增量
    Send(ctx context.Context, id, text string) error
    Interrupt(ctx context.Context, id string) error
    Approve(ctx context.Context, id string, d Decision) error // allow-once / allow-session / deny / plan
    Kill(ctx context.Context, id string) error                // 结束会话进程（≠ Interrupt）
    Rename(ctx context.Context, id, title string) error
    New(ctx context.Context, opt NewOpt) (Session, error)
}
```

- 每个 adapter 内部两通道：**headless**（`codex exec --json` / `claude stream-json` / `pi --mode rpc` / `dsh -p`）与 **pane**（`herdr agent read|send-keys`）。
- 统一事件模型（各家的流都归一到这几种）：`user_message` / `assistant_text` / `thinking` / `tool_call` / `tool_result` / `diff` / `approval_request` / `status_change` / `error` / `usage`。
- `NewOpt{Agent, Cwd, Model, PermissionMode, Prompt, Worktree}`，与 `herdr agent start --kind/--pane/-- <args>` 对齐（原稿只有 `NewOpt` 占位、无字段）。
- 能力矩阵补齐（评审补缺）：附件/图片、模型切换、权限模式、usage/cost、subagent 视图、cwd/worktree 归属、Kill、归档/删除/重命名、队列消息、会话搜索；`CapWatch` = 订阅（事件流），不是轮询。
- 版本与能力探测：启动时读各 agent `--version` 与 herdr `protocol`（本机 22），落在 `internal/agent/<name>/compat.go`，不兼容时报「已知不支持」而不是静默失败。

---

## 4. 里程碑与验收

| 阶段 | 内容 | 验收（必须有真实证据） |
|---|---|---|
| **M0 技术验证**（1–2 天） | hub 只读：`herdr agent list` + 三/四家 session 解析 → 统一 JSON；Asuka 在 Linux 上同时跑 desktop 与 web 显示会话列表 + transcript | 用本机**真实**会话（现有 pi / claude / codex 历史）渲染正确；`asuka dev` 与 `asuka dev --platform web` 都通；截图 + 日志 |
| **M1 只读客户端** | 侧栏按状态分组、会话列表、transcript（工具调用折叠）、终端视图（`pane read` 抓屏） | 真机/桌面状态变化 5s 内反映；断线自动重连 |
| **M2 交互闭环** | pi(rpc) 与 claude(stream-json) 能发消息；审批按钮；中断；codex 走 app-server 或 `exec --json`；generic pane 兜底 | 在客户端发一句话，真 agent 干活并把结果回读显示 |
| **M3 herdr-core + 远端** | `hc` OpenRPC 接入；SSH 隧道 / LAN TLS+token；多机侧栏合并 | 从另一台机器（或容器）连上 hub，看到并操作它上面的 agent |
| **M4 移动端** | Android 优先，iOS 后置；推送通知（谁需要你） | 手机上收到推送 → 点进去回复 → 桌面端看到同一会话 |
| **M5 打磨** | relay（可选 E2E）、skills/MCP 只读面板、用量/配额、dsh 深入 | — |

每阶段硬性要求：能跑、有真实数据/设备证据、失败即如实报告（不编造）。

---

## 5. 仓库布局（Go workspace）

```
roost/
  cmd/roostd/          hub 守护进程（含 --web 内置浏览器 UI）
  cmd/roost/           CLI（roost ls / attach / send，够用即止）
  internal/proto/      JSON-RPC 方法 + 事件类型（单一真源，生成 Go/TS 绑定）
  internal/hub/        连接、认证、事件广播、多机聚合
  internal/herdr/      TUI socket 客户端 + herdr CLI 适配 + hc(OpenRPC) 适配
  internal/agent/      adapter 注册表 + 四家实现 + 统一 Turn/Event 模型
  app/                 Asuka 客户端（UI 薄；业务全部调 internal/*）
  docs/adr/            每条架构决策一份 ADR
```

约定：adapter 只依赖 `proto` 与标准库；hub 不含 UI；app 不含业务逻辑。

---

## 6. 风险与缓解

| 风险 | 等级 | 缓解 |
|---|---|---|
| Asuka v0.1.0 太新、API 会变 | 高 | UI 层薄 + hub 自带 Web UI 兜底 + 锁版本 + M0 先验证构建链路；每周跟 upstream |
| 开发机是 Linux，iOS 无法本地构建 | 中 | 用户有 Mac → iOS 在 Mac 上构建；日常开发仍在 Linux（Android/桌面/Web 都能本地验证） |
| 移动端不能 spawn 进程 | 设计约束 | hub 架构；移动端只做网络客户端（D1） |
| 各 agent CLI 迭代快（dsh 明确 breaking） | 中 | 版本/能力探测 + 降级；只用官方 JSON 协议，不做屏幕解析；把「已知可用版本区间」写进 ADR |
| herdr TUI 协议标 private（proto 22）、core 仍 0.x preview | 中 | 优先用 `herdr` CLI 的 JSON 输出；socket 只用于事件订阅并按 schema 校验；启动做 protocol 兼容检查 |
| 应用商店对「远程控制/终端」类 App 的审核 | 中 | 桌面 + Android 先发；iOS 走 TestFlight/自签；把能力限定为「与会话交互」，不做通用远程 shell |
| 中继（E2E）复杂度 | 中 | 后置 M5；先 SSH / Tailscale（已有外网与代理环境） |
| 生态拥挤（Alma 等已很成熟） | 低 | 差异点：开源自托管 + dsh 支持 + TUI/core 双接入 + 六端同码 |

---

## 7. 命名候选（含撞名排查）

**清醒的事实：这个赛道已经被抢得很厉害，凡是"牧/栏/驱赶/巢"的英文现成词基本都有人用了。**

- 已排除（实测撞名）：
  - `corral`（scoutapp/corral：Claude Code agent 的 mission control；llrowat/agent-corral）
  - `drover`（herdr 生态里已有 3 个：marcelormendes/drover 桌面客户端、keinstn/drover Flutter 手机端、AVGVSTVS96/herdr-drovr 插件）
  - `yado`（"Show HN: Yado – Claude Code and Codex on Your iPhone"，同赛道，含 stream-json over WS + 手机推送）
  - `aviary`（lsegal/aviary「the AI Agent Nest」、FusionSync/aviary 都是 agent 平台）、`rookery`（lance0/rookery、npm rookery-agent）
  - `vane`（3.8 万★ 的 AI 搜索引擎）、`tether`（USDT）、`lark`（飞书国际名）、`kagi`（搜索）、`yui`（YUI 库）、`magpie`（自家项目）

- **A. 器械 / 船具（实测基本空着，冷硬但短）**：`winch`（绞盘——从远处把东西拉过来）、`davit`（吊艇架）、`capstan`、`cleat`、`pulley`、`detent`、`gimbal`
- **B. 非英语的"巢"（英文项目没占这个坑）**：`nido`（意/西语"巢"）、`nidus`、`mews`（鹰房）、`aerie`、`tana`（日语"棚"）
- **C. 日语系（跟 Asuka 一套气质）**：`tsuru`（鹤——既是鸟也是吊机）、`tsubame`（燕）、`sumi`（墨）、`noki`（檐，鸟落脚的那条边）、`koya`（小屋）
- **D. 你那种短造词调**：`havn`（haven 的变形，呼应 floter 的拼法）、`tack`、`spur`、`kori`

- 配套：`roostd` = hub 进程，`roost` = CLI，repo `vst93/roost`，bundle id `dev.vst93.roost`
- ✅ **已定：`roost`** —— 未发现同赛道占用，鸟归巢 = 你的 agent 都回到一个地方待命。上表其余候选保留，供后续子模块/工具命名参考。

## 8. 已定 / 待定

- ✅ **名称**：`roost`（roostd / roost / repo vst93/roost / dev.vst93.roost）。
- ✅ **有 Mac 可用** → iOS 走真机/模拟器本地构建，不必依赖 CI runner（但 Linux 上仍只能开发 Android/桌面/Web）。
- 🔄 **进度**：见 §10（M0-H / M1-H / M3-H1 已落地）。

---

## 9. 评审记录（2026-11-14 · pi @ magpie/group/dsv41）

完整报告见 [`docs/REVIEW.md`](REVIEW.md)（200 行，含逐条「命令 → 实测」）。协调方复核后的结论：

**被推翻的两条事实**（已直接改在本文件里，且我逐条自验过）：
1. **OSC 7501 不属于 herdr TUI。** TUI 0.9.5 的状态来自屏幕检测（`agent read --source detection`）+ agent 自报（`pane.report_agent`）；`strings herdr | grep 7501` 命中 8 处，全是 Rust 符号哈希，无协议串。OSC 7501 是 **herdr-core** 的状态协议 —— 原稿把 core 的能力写到了 TUI 头上。
2. **claude 的会话文件不在 `~/.claude/projects/<slug>/<uuid>.jsonl`。** 本机实测该目录下只有 `memory/`、0 个 jsonl；真实 transcript 在 `~/.claude/transcripts/ses_*.jsonl`，索引在 `~/.claude/history.jsonl`。适配器必须**运行时探测多候选路径**，不能写死。

**被修正的口径**：`herdr api schema` = 118 条 `request.$defs`（78 条 `*Params`）+ 102 个方法；`herdr integration` 18 项且**不含 dsh**；`herdr agent list` **只覆盖 herdr pane 内的 agent**，不能当会话发现全集；cli `codex agents` 已存在；Asuka 现为 **84★ / v0.1.0 发布于 2026-11-13**（规划前一天）。

**被采纳的架构修订**：D3 删掉「WS 可选」（Go 的 wasm `net/http` 只有 fetch，做不了 WebSocket，跨源还要 CORS 头）；D6 补推送拓扑（hub 出站发 APNs/FCM、推送只做提醒+跳转、开发机 Linux 测不了推送）；§3 能力矩阵补 `Kill / Model / Permission / Attach / Usage / Rename / Archive` 并给出 `NewOpt` 字段。

**部分保留意见（D1）**：评审建议「直连优先、hub 可选」。本稿采纳其**可达性**部分（远端优先 SSH 隧道 / Tailscale，不自研中继；移动端可降级为直连 SSH 跑 CLI 看会话），但不接受「hub 可选」—— 常驻 headless 子进程（`codex app-server`、`pi --mode rpc`）、事件订阅、推送、离线续传都只能活在 hub 里。结论：**hub 是唯一实现，但不能为它自造一套网络层。**

**仍未验证、留待 M0 实证的**：herdr-core（本机未装）与 TUI 是否真不互通；dsh 的全部接入面（本机未装）；Alma 现状（本轮未上网复核）；`done` 语义在各 client 间的一致性。

---

## 10. 实施进度（每段都已 push，判据均为协调方自己复跑）

| 阶段 | 内容 | 提交 | 已验证 |
|---|---|---|---|
| **M0-H** | Hermes 只读适配器：`sessions` / `transcript` / `search`（state.db `mode=ro`） | `900a564` | 194 条非后台会话、3058 全量；transcript 183 事件；FTS 命中 50；写入被拒（单测） |
| **M1-H** | 发消息 / 新建会话：`hermes chat --format stream-json` 子进程 + 帧解析 | `15243c6` | 新建会话 → `OK`；同会话追加 → `AGAIN`，state.db 消息 2→4；超时杀进程组；`--id/--new` 互斥 |
| **M3-H1** | Asuka 最小 UI（只读）：会话列表 + transcript 折叠工具行 | 见本节提交 | `go build`/`vet`/`test` 全绿；`asuka build linux|web` 成功；Xvfb 下真实数据 194 会话、点选后 transcript 渲染（截图验证） |
| **M3-H2** | UI 输入框：`Send`/`Cancel`/`New session`，增量帧合并，错误不丢输入 | 见本节提交 | Xvfb+xdotool 真点一次：新建会话 → 输入 → Send（`Sending…`、Send 禁用）→ 助手回 `UI-OK`，composer 复位；13 个 uitest + 真模型 opt-in 用例 |
| **M4-H1** | `roostd serve`：Bearer token + `/api/v1/{sessions,transcript,send,sessions(new),events,healthz}`，默认只绑 loopback、CORS 默认关 | 见本节提交 | healthz 194；无 token 401；sessions/transcript/404 正常；POST 新会话 → `HUB-OK`，再发 → `HUB-OK-2`，state.db 2→4；SSE 有注释心跳；CORS 默认无头 |
| **M4-H2** | app 接 HTTP 源：桌面 `ROOST_HUB` 可选、Web 必需；`Hub/Token/Save` 面板（localStorage） | 见本节提交 | 桌面 `source=http` + 194 会话；**Web 端真实浏览器**：填 hub+token → 195 会话 → 点开 transcript（CORS 生效）；`go test -race ./app/` 过 |
| **M5-C1** | Codex 适配器：`sessions/transcript/send/resume`，`--agent codex` 贯穿 CLI 与 hub | 见本节提交 | 200 会话（425 个 rollout，默认上限）；transcript 映射 status/user/assistant/meta，developer 跳过；`send --new` → `CODEX-VERIFY`，resume 同一 id；`serve --agent codex` → 200 会话 + transcript |
| **M6-H1** | herdr TUI 只读适配器：`agent list` 列表/状态 + 按 `agent_session` 路由读 transcript（pi jsonl / codex rollout），未知才退到 pane 原文 | 见本节提交 | 1 个 pane agent（`w3B:p1` / `herdr:pi` / `done`）；transcript 1455 事件（user 8 / assistant 196 / tool_result 1251），**无 TUI 边框字符**；hub 同源；收尾 `herdr agent list` 状态未变（D0） |
| **M2-D0** | 无感原则落地：codex 不再默认 `--skip-git-repo-check`（改 `--allow-non-git`）、非致命警告降级 `meta`、外部会话 chip + 二次确认、header 通道标签 | 见本节提交 | 默认 argv 无该 flag、`--dry-run` 对比通过；codex 拒绝原文透出；5 个 UI 用例（external chip / 二次确认 / 重置 / 通道）全绿；`local · state.db` 可见 |
| **M6-H2** | herdr 走 socket：JSON-RPC（字符串 id、换行分隔）、socket 发现（含登录 shell 兜底）、CLI 回退、`agent.prompt` 发送（四道闸） | 见本节提交 | socket 通道与 `herdr agent list` 逐字段一致；`HERDR_SOCKET_PATH=/nonexistent` 自动退 CLI；探针 workspace `w3E` 发送 → pane 第 21 行恰好 `HERDR-OK`；对 `w3B:p1` 硬拒；清理后 workspace 3 个、agent 1 个、`completion_seq` 74 未变 |
| **M6-H3** | herdr 事件订阅 → 真 SSE：`pane.agent_status_changed` 映射 `status`、状态缓存进 `List()`、断线重连发 `resubscribed`；hub `/events` 转发真事件 + 心跳 | 见本节提交 | banner `events: subscribed (4 methods)`；18s `curl -N` 收到 **真实 `status` 事件 `unknown→done`（w3B:p1）**；`sessions` 同步为 `done`；只发过 `agent.list` + `events.subscribe`（只读代理证据） |
| **M7-H1** | Hermes adapter v2：新传输包 `internal/hermes`（REST + JSON-RPC WS）、`Sessions/Transcript/Search/Send/Watch/Interrupt` 全部改走 `hermes serve`；**删除** DB 直读（`db.go` 等 8 个文件、`modernc.org/sqlite` 出 go.mod）；`roostd connect` + 503/hint 引导 | 见本节提交 | `connect` → `ok/0.23.1/auth_required true/207 sessions`；`send --new` 走 WS 得到 `API-OK`（`via ws`，无子进程）；停掉服务后 `connect` 退出码 1 且 hint 含 `hermes serve`；`grep state.db` 为空；9119 未受影响。详见 [`docs/M7-H1.md`](M7-H1.md) |
| **M3-H5** | 界面吃 SSE（状态就地更新、`resubscribed` 整表刷新）、侧栏按 `Needs you/Working/Done/Idle` 分组、修 32px 圆钮的 GTK 负宽度 | 见本节提交 | 假 herdr socket 推 `working` → 状态点像素 `#6C6C74→#D9A441` 且无 `loaded`（纯推送）；断线重订阅后整表刷新；Xvfb 三次 15s `Gtk-WARNING` 计数 **0**；`-race ./app/` 过 |
| **M7-H1** | Hermes adapter v2：REST（health/sessions/messages/search）+ WS（resume/prompt.submit/interrupt/approval/clarify）、断线 `events.since` 补发；**删除 `state.db` 直读与 sqlite 依赖**；`connect` 诊断 + 503 hint | 见本节提交 | grep `state.db\|modernc.org/sqlite` 为空；9121 实例 `connect` ok / 0.23.1 / auth true / 207 会话；transcript 386 事件；`send --new` 走 WS 回 `API-VERIFY`（无子进程）；停服后 `connect` 退出 1 并给出启动命令 |

| **M8-D1** | 分发：`scripts/dist.sh`（precheck/windows/mac/linux/web/android）+ `docs/DIST.md`；修可移植性四处（codex 进程组拆 unix/windows/js、hermes WS `dialOptions` 拆 js、app 的 `newHermesSource` 拆 js） | 见本节提交 | precheck 7/7 ok（修前 windows 与 js/wasm 编译不过）；真产出 `roost.exe`(13.3MB PE32+) + zip(5.4MB)、universal `roost.app`(21M, x86_64+arm64, 未签名)、`dist/web`(wasm 14MB)、linux tar.gz(5.1MB)；Android 卡在无 SDK（脚本退出 2） |

| **M9-D2** | 分发·Android：`mobile/android/`（WebView 外壳 + 纯 Java `127.0.0.1:47810` 资产服务器 + 自适应图标）+ `scripts/apk.sh`（javac→d8→aapt2→zipalign→apksigner，零 Gradle/零 NDK）；`dist.sh android` 在无 NDK 时改出 APK | 见本节提交 | 资产服务器 **31/31** JVM 测试（真 socket、真 `dist/web`：`application/wasm`、长度、HEAD、COOP/COEP、6 种 traversal、POST 405）；`dist/android/roost-0.0.1.apk` **3.7 MB**，`apksigner verify` v2+v3 通过，badging 的包名/版本/权限/图标/launcher 全对；Go 门禁 11 包 ok、`state.db` 0；**真机未启动过**（无设备/模拟器）。详见 [`docs/M9-D2.md`](M9-D2.md) |

| **M7-H2** | 审批可回答：`proto.Approval` + 可选接口 `Interrupter`/`Approver`；Hermes `Pending()`（去重、带 choices）；hub `/api/v1/approvals`(GET/POST) 与 `/sessions/{id}/interrupt`（无能力 → 501，未知 id → 404，`choice`/`answers` 互斥 400）；CLI `approvals`/`approve` 走 hub、`interrupt` 直连 | 见本节提交 | 11 包测试全绿、`state.db` 0；hermes 用例断言 Pending 1 条/四 choices/答后清空/再答 `ErrNoRequest`；hub 8 用例（含 501/404/400/405）；本机 9119：hub `/approvals` → `{"approvals":[],"count":0}`，bogus id → 404 原文，无 token → 401；另修既有 flake：app `TestAppSendTurn` 加 `waitTurns`（`-count=30` 全过、`-race ./app/` 过，只改测试）；真机端到端批准未跑（需真 turn，见盲区）。详见 [`docs/M7-H2.md`](M7-H2.md) |

| **M10-C2** | 适配器·Claude Code（只读）：`internal/agent/claude`（`history.jsonl` + `transcripts/*.jsonl` 合并、行号游标、torn 行跳过）、`--agent claude` 贯穿 CLI 与 serve；`Send`/`Search` 明确拒绝、状态恒 `unknown` | 见本节提交 | 10 个新用例（合并/排序/去重/limit、block 展开、增量游标、torn 行、路径穿越、只读前后 size+mtime 全等、无 transcript 的诚实报错）；真机 `~/.claude`：21 行会话、`transcript ses_…` 1 事件、history-only id 退出码 1 且报「history 只记输入」；`serve --agent claude` → healthz 200 / 带 token 200 / 无 token 401；读前后 `stat` diff 为空；`state.db` 0。详见 [`docs/M10-C2.md`](M10-C2.md) |

| **M11-C3** | 适配器完整性·`--expand`：`agent.Cursor.Expand`（读选项骑在游标上，不动游标位置）；codex 与 claude 的工具正文在此前被 4000/2000 rune 截断，现在可选返回全文（`cut`/`truncateRunes` 一处开关）；CLI `roostd transcript --expand`、hub `GET /sessions/{id}/transcript?expand=1`（`=maybe` → 400）；hermes 本来不截断，无变化 | 见本节提交 | Go 门禁 11 包全绿、`state.db` 0；新用例 3 条（codex/claude 断言 bounded 正好 `max+1` rune 且带 `…`、expand 全文不再带 `…`、游标不变；hub 断言 `expand=1` 落到 `Cursor.Expand`、`expand=maybe` → 400）；真数据 `~/.codex` 会话 `01a1c78a…`：9055 → 16651 rune（`01a1c772…`：9055 → 13935）；hub 7817 实测 200/16651、无 token 401、`expand=maybe` 400；claude 真跑只读（读前后 `stat` diff 空）。详见 [`docs/M11-C3.md`](M11-C3.md) |

| **M8-1** | asuka v0.1.0 → v0.1.1（任务书最高优先级）：依赖升级**零源码改动**（`app`/`ui`/`ops`/`signal`/`uitest` 无破坏性变化，改用增量 API）；新 `scripts/asuka-cli.sh` 绕过上游 CLI 的 Linux 断裂（`internal/devtunnel` 用 `syscall.SO_REUSEPORT`，linux 无此常量）；`app/asuka.json` 补 `linux` 段 AppStream 元数据（`name/id/version` 未动）；`dist.sh` 在 `asuka` 不在 PATH 时回落到 GOBIN | 见本节提交 | 门禁 11 包全绿、`state.db` 0、`-race ./app/` ok；四 GOOS（windows/amd64、darwin/arm64、linux/arm64、js/wasm）交叉编译全过；`asuka build -p linux` → tar.gz 5,323,356 B + Flatpak 清单（补元数据后「software centers 要 fields」提示消失、metainfo 合法），`-p web` → wasm 14,376,692 B + `_redirects`/`_headers`；`-p android` **起得了构建**，停在「no Android NDK」（本机 SDK 有 build-tools 35 / platform-35，无 `ndk/`）。详见 [`docs/M8-1.md`](M8-1.md) |

| **M12-H4** | 通道判定一致性（盲区 2/3）：`connStateOfErr` 先用 `*hermesapi.HTTPError` 的 502/503/504 判 `failed`（此前被 `IsUnreachable` 抢先折成 `unreachable`，直连与 hub 同答不同判）；`source_http` 解析并保留 hub 503 的 `hint`（新 `*unavailableError`），错误行从此带着可复制命令 | 见本节提交 | 4 个新用例（网关三码同判 + 反向保护、直连 502 不弹引导、真 hub 503 带 hint、窗口显示 hint 且无 hub 引导）；门禁 11 包全绿、`state.db` 0、`-race ./app/` ok；真 `roostd serve` 指向死端口 → 503 `service_unavailable` + `hint`（实测 body） |

| **M14-H5** | hub 健壮性·`--allow-origin`：`internal/hub/origin.go` 归一化+校验（只收 `http(s)://host[:port]`、小写、去尾斜杠；拒绝无 scheme/带路径查询片段/userinfo/非 http(s)/`null`；`*` 只能单独用），`hub.New` 对非法值报错而不是静默丢弃，`applyCORS` 比对前同样归一化 | 见本节提交 | 新用例 `TestParseOrigins`（5 组，refused 11 个非法值逐个断言错误文本）+ `TestCORSCanonicalMatch`（3 种写法同答、子域不命中、`null` 不入白名单）；真 `serve`：`--allow-origin localhost:5173` → 退出 1 带「no scheme」，`*`+显式 → 退出 1；真 hub `127.0.0.1:7811` 对 `Origin: http://LOCALHOST:8800` 回 `http://localhost:8800`、对 `http://evil.example` 零头；门禁 11 包全绿、`state.db` 0。详见 [`docs/M14-H5.md`](M14-H5.md) |
| **M13-C4** | 适配器完整性·`search --source`：`proto.SearchHit.Source`（`omitempty`，空=后端没说）、`agent.SearchOptions.Source`（大小写不敏感、空=不过滤）、hermes 适配器映射来源并在**适配器内**过滤（服务端无可依赖的 source 参数），过滤时向服务过取 `Limit*4`（上限 500）再截到 `Limit`；CLI `roostd search --source L` | `1aa5fdb` | 12 包测试全绿、`state.db` 0；7 个新子用例（来源映射/大小写不敏感/过滤到空不报错/Limit 在过滤后生效/**服务实际收到的 limit 参数** 5→5、5→20、2000→500）+ CLI 全链路用例（`--source feishu` 只留一行且 JSON 带 `"source":"feishu"`）；三名 GOOS 交叉编译 exit 0；真机 9119 无 token → 401 原文 + hint（过滤未在真数据上跑过）。详见 [`docs/M13-C4.md`](M13-C4.md) |

| **M15-H6** | hub 健壮性·token 轮换：`POST /api/v1/token/rotate`（Bearer，不接受 `?token=`）；`tokenRing` 当前 token + 宽限窗口（默认 5m，`--rotate-grace`，0=立即失效）；宽限 token 可读不可轮换；`Options.PersistToken` 先落盘（`~/.config/roost/token`，0700/0600 + rename）再换，写失败 → 500 且 token 不变；无 token 文件时内存轮换并诚实返回 `persisted=false`；CLI `roostd token rotate` | 见本节提交 | 7 个新 hub 用例（冻结时钟：宽限内旧 token 200 / +61s 后 401、宽限 token 轮换 401 且不写盘、落盘失败旧 token 不变、零宽限、405/401/`?token=` 拒绝）+ 并发轮换 50 次（`-race ./internal/hub/` ok）+ CLI 用例；真 hub：旧/新 token → 503（鉴权通过、服务不在）、乱写 → 401、旧 token 再轮换 → 退出 1、token 文件 600/65B 且内容为新值、`--rotate-grace 0` 后旧 token 立即 401；门禁 12 包全绿、`state.db` 0。app 不会自动跟进新 token（盲区）。详见 [`docs/M15-H6.md`](M15-H6.md) |

| **M25-I1** | interrupt 落到窗口（任务书优先级 2 的最后一块）：hub 的 `POST /api/v1/sessions/{id}/interrupt` 与 `roostd interrupt` 早就有，窗口没有，于是「用户自己终端里跑的 turn」在窗口里停不了（composer 的 Cancel 只能取消本窗口发出的那个请求）。新可选接口 `Interrupter`（同 `Searcher`/`Approver` 的理由）、`source_http.Interrupt`（挂载 agent 同前缀、501 → `errUnsupported`）、`source_hermes.Interrupt`（桌面直连也能停）、`app/interrupt.go`（`Stop` 只在「通道能停 + 选中会话 `working`」时出现，成功后**不猜状态**而是重读列表与 transcript，501 收走按钮并说一次）；按钮叫 `Stop` 不叫 `Cancel`；顺带 `signal.Untrack` 消掉 `asuka vet` 的两条警告 | 见本节提交 | 门禁 10 包全绿（GATE_EXIT=0）、`state.db` 0、`-race ./app/` ok、四 GOOS 交叉编译 4/4、`asuka build -p linux` tar.gz 5,416,103 B 且**零 vet 警告**、`-p web` 14.3 MB wasm；5 个新用例（真 hub 转 id / 空 id 不发 / 501→errUnsupported / 适配器原文透出 / working 才有按钮 / 切 idle 消失 / 按下后状态是源重读出来的）；**变体测试有牙**（`== StatusWorking` 改 `!= StatusDone` → 2 个用例 FAIL；能力位恒 true → `the screen shows "Stop"`，均还原）；真 `roostd serve --agent codex` → 501 `unsupported`、无 token 401。真 Hermes 端到端与真窗口未跑（盲区）。详见 [`docs/M25-I1.md`](M25-I1.md) |
| **M26-H12** | 401 的实话（任务书优先级 2 的收尾）：本机真实实例（0.23.1，`auth_providers:["basic"]`）上`roostd sessions`/`connect` 给的是「start it with HERMES_DASHBOARD_SESSION_TOKEN=…」——服务明明在跑，而且交互登录实例里根本没有 token 可送。新 `internal/hermes/authmode.go`：只用**服务自己的事实**（公开 `GET /api/status` 的 `auth_providers` + 401 body 的 `reason`/`login_url` + `cfg.Token` 是否为空）把 401 分成「交互登录、没有 token」与「token 被拒」两种，各自给能复制的修法（前者给 `HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build` + `--hermes-url`，端口避开正在用的）；事实不足时 `ok=false`，退回原 hint 不编。`Adapter.AuthHint(err)`（3 s 上限、最多一次公开读）接到 `withHint` 与 `connect` | 本节提交 | 门禁 12 包全绿（GATE_EXIT=0）、`state.db` 0、windows/amd64 与 js/wasm 交叉编译 ok；6 个新用例（交互登录/被拒 token 互不串味、status 404 时靠 refusal body、一无所知时不编、非 401 不接管、端口不指回自己）；**变体测试有牙**（`interactive && !sentToken` → `false &&` 后 2 个用例 FAIL，已还原）；真实例 9119（只读两个 GET）输出新 hint：`this service wants an interactive login (auth_providers: basic · login_url: /login) …`。第二实例未实跑、hub/app 侧没有这条 hint（盲区）。详见 [`docs/M26-H12.md`](M26-H12.md) |


| **M34-H14** | CLI 够不到 hub 的挂载 agent（`M19-H10` 盲区 1 的 CLI 那一半）：`cmd/roostd` 里 `approvals`/`approve` 把 `/api/v1/approvals` 写死，多 agent hub 上只能看见主 agent，且 `approve` 会把答案交进**主 agent 的 pending map**；也没有任何命令能问 hub 服务哪几个 agent。新 `hubPrefix(agent, cmd)`（空 → `/api/v1`，否则 `/api/v1/agents/{name}`，名字用 hub 自己的 `AgentNameOK` 校验、本地拒绝不发请求）、`roostd agents --hub URL`（`GET /api/v1/agents`）、`approvals`/`approve` 的 `--agent`；`internal/hub` 的 `agentNameOK` 导出为 `AgentNameOK`（逻辑零改动），用法文本点明两个不同的 `--agent` | `ba10dcc` | 门禁 11 包全绿（GATE_EXIT=0）、`state.db` 0、`-race ./cmd/roostd/ ./internal/hub/` ok、js/wasm·windows/amd64·darwin/arm64 交叉编译 3/3；4 个新用例跑**真 hub handler**（双 agent fixture）：默认只看到主 agent 的请求、`--agent herdr` 只看到挂载的、`approve --agent herdr` 的答案落在挂载 agent（主 agent 的 `answered` 为空）、6 个非法名字本地被拒且 `hit=false`；**变体测试有牙**（`hubPrefix` 恒返回 `/api/v1` → 3 个用例 FAIL，报出 `req-primary` 与 `answered []`，已还原）；真进程 `serve --agent hermes --agent codex --listen 7841`：`agents` 如实列两人（能力位一个全真、codex 的 approvals/interrupt/search 为 false）、`approvals --agent codex` → 501 `unsupported` 而裸路径 200、`--agent nope` → 404 `no such agent`、无 token 401、`--agent agents` 本地拒；收工无残留进程。CLI 的 `sessions`/`transcript`/`send` 仍直连适配器（盲区）。详见 [`docs/M34-H14.md`](M34-H14.md) |

| **M39-C6** | CLI 也能走 hub（`M34-H14` 盲区 1）：`--hub`/`--token` 落到 `sessions`/`transcript`/`send`，读/写发生在那台服务 hub 的机器上而不是本机；信封先解开再打印，**stdout 与本地路径逐字节相同**；`hubAgentName`（只有显式 `--agent` 才是 hub 的 agent 名，否则是主 agent）；`localOnly` 把本地专属旗标（`--hermes-url`/`--hermes-token`，`send` 的 `--stream`/`--dry-run`/`--allow-non-git`/`--source`/`--probe-workspace`/`--codex-bin`）**拒掉而不是忽略**；`hubCallTimeout`（send 等一整个 turn，30 s 客户段超时会砍断它）；`answerText` 与 hermes 适配器同规则 | `b0d6341` | 真 hub（`serve --agent codex`）+ 真 `~/.codex`：`sessions --limit 3` 与 `transcript --id 01a1d912-…` 本地 vs `--hub` 的 `cmp` **IDENTICAL**（861 B / 726 B，`--expand --limit 2` 亦 260 B 相同）；无 token → hub 信封原话、`--agent 'Bad Name'` 本地拒、死端口 → 连接拒绝；`send --hub` 到非 git 目录拿回的是 **codex 自己的拒绝原文**+roost 的一句说明，git 目录下 hub 真的拉起 `codex exec`（`ps` 为证）并在 10 min 后被 hub 自己的 `--send-timeout` 杀组、错误原话经 CLI 转出（**无成功整 turn 证据**：本机 codex 需代理，D0 禁止注入）；8 个新用例跑真 hub + 真 socket（裸数组、游标/limit/expand 到适配器、resume vs new、`session_id: s9 (via hub)`、7 个本地旗标逐个被拒且 **hub 零请求**、`--agent` 默认读主 agent、`answerText` 三态）；**变体测试有牙**（`emit(v)` → `stdout is not a bare array`；`hubAgentName` 恒返回 `cf.agent` → `no such agent`）；门禁 11 包全绿、`state.db` 0、js/wasm 与 windows/amd64 交叉编译过。详见 [`docs/M39-C6.md`](M39-C6.md) |


**M3-H1 的架构修正**：Web(WASM) 端读不了 `state.db`（驱动无 js/wasm 构建），所以 §1.4 的「Web 端零成本兜底」不成立；Web 与移动端一样**必须经 hub**。这反过来加强了 D1：hub 不是可选优化，而是 Web/移动的唯一数据来源。
| **M8-2** | Android 墙：装 NDK 27.2.12479018（sdkmanager，单命令前缀走代理）+ 新 `scripts/android-cgo-probe.sh`（复刻 asuka 的 `cgoEnv`，三 ABI 各编一个空 c-shared 库）；`asuka build -p android` 越过 NDK 门、Go 的 3 个 ABI 库真编出来、进到 Gradle | 见本节提交 | 探针 `3/3 ABIs ok`（arm64/armv7/x86_64 真 ELF .so，2.0/2.5/2.1 MB）；裸跑 `build -p android` 报「要上传密钥」（≈ NDK 门已过）；`/tmp` 一次性 keystore + 纯 env 再跑 → `building with Gradle`（Go 库编完）；卡在 Gradle 首次拉依赖（54/130 MB），**无 .aab**；门禁 11 包 ok、`state.db` 0；仓库只加脚本 + 文档，未碰 `asuka.json`。详见 [`docs/M8-2.md`](M8-2.md) |
| **M16-H7** | 通道标签语义（盲区 2）：`(offline)` 只留给「没人应答」，服务在答但拒了 token 改标 `(token)`（`channel.go` 的 `offlineTag` → `stateTag(tag, connState)`）；hub 的 401 引导从「说症状」改成「说修法」——轮换后的新 token 就在 `~/.config/roost/token`（`roostd serve` 的默认来源、M15-H6 轮换时被重写的那个文件）。判定逻辑（`conn.go`）一字未动 | `db3bd9a` | 门禁 12 包全绿、`state.db` 0、`-race ./app/` ok、`GOOS=js/wasm` 编译过；`asuka build -p linux` EXIT=0（tar.gz 5,323,866 B）；**变体测试**证明断言有牙：删掉 `connUnauthorized` 分支后 `TestAppShowsHermesUnauthorized` / `TestAppShowsHubTokenRejection` 双双 FAIL 且报出 `(token)` 缺失，还原后 PASS。详见 [`docs/M16-H7.md`](M16-H7.md) |
| **M18-H9** | hub 健壮性·轮换后的 token：连接引导的第三条出路。`app/hubtoken.go`（判定：可采用 / 正是被拒的那份）、`hubtoken_desktop.go`（读 `settings.json` 同级 `token`，trim 尾换行）、`hubtoken_js.go`（浏览器恒「没有」）；hub 答 401 且本机能读到时出按钮 `Use the hub's token` + `read from <路径>`，与刚被拒的相同则只说原因不出按钮；**绝不自动采用**（未按按钮前设置不被写）；`state.hubTokenHintNow` 只对「hub 通道 + 401」生效 | 见本节提交 | 6 个新用例（文件读取 5 变体 / 判定 4 变体 / 只对 hub-401 生效 5 种反例 / uitest 按按钮后 `2 sessions` 且保存 `tok` / 同一 token 不出按钮 / 无文件只剩原引导）+ 耦合用例（`hub.DefaultTokenPath` == 引导推导路径）；**变体测试有牙**（恒返回空 → FAIL 原文 `the screen doesn't show "Use the hub's token"`）；门禁 11 包全绿、`state.db` 0、`-race ./app/` ok、`GOOS=js/wasm` 与 windows/amd64、darwin/arm64 交叉编译过、`asuka build -p web`/`-p linux` 均 EXIT=0；真 `roostd serve`（临时 `XDG_CONFIG_HOME`）+ `roostd token rotate` 证明文件原地重写。真实窗口未点过（盲区）。详见 [`docs/M18-H9.md`](M18-H9.md) |

| **M17-H8** | hub 健壮性·SSE 可恢复：`internal/hub/feed.go`（一个上游订阅 + 256 帧环形缓冲 + 懒启动/linger 20s）+ 每帧 `id:` + `retry: 3000` + `Last-Event-ID`／`?last_id=` 续传；证明不了连续时发 `meta`/`resubscribed` 报洞而不是假装补发；app `live.go` 解析 id 并在重连时回带 | `973b7ba` | 门禁 12 包全绿、`state.db` 0、`-race ./internal/hub/` 与 `-race ./app/` ok、`GOOS=js/wasm` 编译过；8 个新用例（补 1 帧 / 环挤出报洞 / id 超前报洞 / producer 已停报洞 / 非法 id 当全新 / 两客户端同 id 且 `Watch` 只调 1 次 / `retry` 毫秒 / app 重连带 `7`）；真 hub（herdr socket）：`Last-Event-ID: 42` → `retry: 3000` + `meta/resubscribed` 洞帧原文。详见 [`docs/M17-H8.md`](M17-H8.md) |

| **M19-H10** | hub 健壮性·多 agent（`M14-H5` 盲区 3）：`Server` 拆出 `surface{name, backend, feed}`——一个 agent 一个 feed；`--agent` 可重复/逗号分隔，第一个是主 agent（裸 `/api/v1/*` 语义不变），其余挂到 `/api/v1/agents/{name}/…`（路径重写走同一 switch）；新增 `GET /api/v1/agents`（名字 / 谁是主 / send·watch·approvals·interrupt 能力位）；挂载 agent 的 `events` 同样接受 `?token=`；启动即校验名字（URL 安全、不可叫 `agents`、主/挂载不重名、backend 缺接口点名报错、`--agent` 重复拒绝） | `91861ca` | 门禁全绿、`state.db` 0、`-race ./internal/hub/` ok；新增 `internal/hub/agents_test.go` 6 顶层 / 11 子用例（裸路径仍主 agent、挂载答自己、主 agent 也可按名字走、未知 404 不回落、send 不串到主 agent、一条 token 管全部、清单能力位、approvals/interrupt 不泄漏、`?token=` 生效、两条流互不串台、7 个非法名逐个拒）+ CLI 2 用例；**变体测试有牙**（路由不生效 → 4 处 FAIL，含 `/agents/herdr/sessions = [a], want [b]`）；真进程 `serve --agent codex --agent herdr`：`/agents` 清单如实、主 200 会话、挂载 502 原文（herdr 未启）、`nope` 404、无 token 401。app 尚未消费 `/agents`（盲区）。详见 [`docs/M19-H10.md`](M19-H10.md) |

| **M8-3** | asuka v0.1.1 的 `android` 段核对（任务书最高优先级第 3 条）：逐个字段对照源码后**结论是不加**（`INTERNET` 由 asuka 库 manifest 给、签名走 env、`dynamicColor` 默认 false 正是我们要的）；核对中发现真正的坑——`build -p android` 走 `:app:bundleRelease`，而 `usesCleartextTraffic` 只在 `src/debug`，roost 的明文 `http://` 通道在 release 包里会被 Android 9+ 拦，schema 无此开关；`~/.gradle` 热了之后构建越过 M8-2 卡住的依赖下载，跑完 dex/R8 后段 | 见本节提交 | 门禁 12 包全绿、`state.db` 0；`asuka build -p android` 走到 Gradle 并出包（manifest merger 报告 + `dex`/`r8_metadata` 中间产物为证），**真出包** `app/dist/roost.aab` 28,929,007 B（1135 files、3 个 ABI 的 `libasuka.so`、`jarsigner -verify` 过，`built in 1681s`）+ `roost-mapping.txt`；merged release manifest 里 `usesCleartextTraffic` **0 次**、`INTERNET` 由库 manifest 给；`app/asuka.json` 零改动；`mobile/android` 外壳的 cleartext 与 asuka release 路径的差异写进表格。详见 [`docs/M8-3.md`](M8-3.md) |

| **M20-H11** | 多 agent 收尾（`M19-H10` 盲区 1）：`httpSource.agent` + `apiRoot()`（`/api/v1` 或 `/api/v1/agents/{name}`），`Sessions/Transcript/Send` 全走前缀，`forAgent` 返回副本；`Agents()` 读 `GET /api/v1/agents`（**不进连接判定**，老 hub 404 只是没得选）；`newLiveFeed` 带 `apiRoot`，挂载 agent 连自己的 `events`；侧栏 `Agent` 段（1 个 agent 时整段不存在）、点子切换走既有 `switchTo`（旧 feed / 选中 / transcript / 草稿 / 在途 turn 一起作废），选择不落盘 | `8333a59` | 门禁 11 包全绿、`state.db` 0、`-race ./app/` ok、`GOOS=windows/amd64·darwin/arm64·js/wasm` 交叉编译 ok、`asuka build -p web`（13.9 MB wasm）与 `-p linux`（tar.gz + Flatpak 清单）EXIT=0；新用例 5 个 + **变体测试有牙**（`apiRoot` 写死 → 挂载读到主 agent 的会话；feed 写死 `/api/v1/events` → 报路径错；`len>1` 改 `len>0` → 单 agent 出现选择器；去掉清草稿 → 报 `"meant for codex"`），`-count=30` 无 flake；真实窗口未点（盲区）。详见 [`docs/M20-H11.md`](M20-H11.md) |

| **M21-A1** | 审批面板·窗口那一半（`M20-H11` 盲区 3 / `M7-H2` 的客户端缺口）：`app/source.go` 新可选接口 `Approver`（不进 `Source`：codex/claude/herdr 没有服务端请求）；`source_http.go` 走 `{apiRoot}/approvals`（挂载 agent 也覆盖），`statusError` 把 **501 映射成哨兵 `errUnsupported`**（能力答复，非失败）；`app/approvals.go` 面板：`Waiting for you` + 服务原词按钮（`once`/`session`/`always`/`deny`）+ `kind · id`，答不了的（sudo/secret/clarify）只给事实不给按钮；触发点只有列表读完／turn 结束／SSE `status+request_id` 三处，**零定时器**；`switchTo` 清空旧端点未决请求 | 本节提交 | 门禁 11 包全绿、`state.db` 0、`-race ./app/` ok、`GOOS=windows/amd64·darwin/arm64·js/wasm` 交叉编译过（wasm 15,074,037 B）；5 个新用例（wire 层 501/404/四 choices、按下前 backend 零答案、拒答两行、501 用 `a.Until` 断言 `pendingOff` 而不只是「没显示」、clarify 无按钮）；**变体测试有牙**（传 `""` → 2 个用例 FAIL；`if false` 掉 501 分支 → 用例 4 FAIL，均还原 PASS）；真进程 `serve --agent codex`：`/approvals` → 501 原文、无 token 401、`/agents` 里 `approvals:false`。真 Hermes 审批端到端未跑（本机 9119 未起服务）。详见 [`docs/M21-A1.md`](M21-A1.md) |

| **M22-S1** | hub 读接口补全（`M13-C4` 的客户端缺口）：`search` 是唯一「CLI 有、hub 没有」的读面，而 Web/移动端只能经 hub，浏览器里此前完全搜不了。新 `GET /api/v1/search?q=&limit=&source=`（挂载 agent 走 `/agents/{name}/search`）；`Backend.Searcher` 可选、按 `CapSearch` 装（方法人人有，能力才是判据 → 501 `unsupported` 而非 502）；`q` 必填且 trim 后为空 400；`source` 只透传（过滤在适配器内）；`hits` 永不为 null；`/agents` 加 `search` 能力位；hub 不做 transcript 子串冒充搜索 | 见本节提交 | 门禁 11 包全绿、`state.db` 0、`-race ./internal/hub/` ok；新 `search_test.go` 5 顶层 / 12 子用例（默认 limit 20 是**发给适配器**的值、trim+source 透传、空结果 `[]`、5 种拒绝且不进适配器、无 token 401、无 searcher 501、上游 502 带服务原话、挂载 agent 用自己的 searcher 且主 agent 不借用、能力位逐 agent）；**变体测试有牙**（`Source:""` → 2 处 FAIL，已还原）；真进程三个 hub：hermes 9119 → 401 无 token / 502 带 hermes 原文 / limit=zz 400，codex → 501 `unsupported`，双 agent → 裸路径 501 而 `/agents/hermes/search` 502（路径重写生效），`pkill` 后无残留。app 尚无搜索框（盲区）。详见 [`docs/M22-S1.md`](M22-S1.md) |

| **M23-S2** | 窗口里的搜索框（`M22-S1` 的客户端缺口）：`app/source.go` 新可选接口 `Searcher`（与 `Approver` 同一理由：codex/claude 无索引）；`httpSource.Search` → `{apiRoot}/search?q=&limit=`（空 q 不发请求、limit<=0 不传、501 → `errUnsupported`），`hermesSource.Search` 让桌面直连也能搜；`app/search.go` 侧栏字段 + 结果列表（结果**替换**会话列表，点一条进那个会话、结果留着；`searchGen` 丢弃过期答案，`switchTo`/Clear 全作废）；501 时字段留着但禁用 + `This channel has no search index.`，空结果 `No matches.` | 本节提交 | 门禁 11 包全绿、`state.db` 0、`-race ./app/` ok、`GOOS=windows/amd64·darwin/arm64·js/wasm·linux/arm64` 交叉编译 4/4、`asuka build -p web`（wasm 14,895,694 B）与 `-p linux`（tar.gz 5,393,766 B）EXIT=0；6 个用例（wire：trim/默认 limit 20 是**发给适配器**的值/空查询不进网络/无索引 501；UI：搜→结果→点命中→选中+transcript+结果仍留→Clear 回列表、501 前可用后禁用且 adapter 零调用、空结果、非 `Searcher` 无字段、meta 只写后端说了的）；**变体测试有牙**（`searchRan` 写 false → 用例 FAIL；limit 写死 20 → 报 `want [build\|20 build\|7]`，均还原）；真窗口/真浏览器未跑（盲区）。详见 [`docs/M23-S2.md`](M23-S2.md) |

| **M24-A2** | clarify 落到窗口（`M21-A1` 盲区 1 的另一半）：`proto.Question` + `Approval.Questions`（问题的 **id** 第一次上线，此前客户端只能看不能答）；hermes `digestRequest` 填 id；`app` 新可选接口 `Answerer{Answer}`；`source_http` POST `{"answers":{qid:text}}`；`source_hermes` 补上 `Approver`（桌面直连此前看不到待办）；面板对 clarify 每题一个字段 + `Answer` 按钮，全填才发、半份不发，`keepClarify` 剪掉已答请求的文字 | 本节提交 | 门禁 10 包全绿、`state.db` 0、`-race ./app/ ./internal/agent/hermes/ ./internal/hub/` ok、`GOOS=js/wasm·windows/amd64·darwin/arm64` 交叉编译 3/3；3 个新用例（假服务断言 `{answers:{q-branch:main,q-remote:origin}}` 且无 `choice`、httptest hub 的 JSON 带 questions、uitest 半份不发→补齐才发）；**变体测试有牙**（去掉填 id → `questions = []` FAIL；`answerable` 恒 false → `doesn't show "which branch?"` FAIL，均还原 PASS）。真 Hermes clarify 与真窗口未跑（盲区）。详见 [`docs/M24-A2.md`](M24-A2.md) |

| **M27-B1** | 真浏览器 smoke（`M8-1`/`M9-D2` 的 Web 分发缺口 + 盲区「Web 设置面板没在浏览器跑过」）：新 `scripts/web-smoke.mjs`（静态服务器 + 真 `roostd serve --agent codex` + headless Chromium，点 Settings→填 Hub/Token→Save→点会话）；**第一次运行即抓到只存在于浏览器的 bug**——hub 的 `Access-Control-Allow-Headers` 只有 `Authorization, Content-Type`，而 `app/live.go` 的 SSE 发 `Cache-Control`/`Last-Event-ID`（都非 CORS 安全头），预检被拒 → **Web/移动端实时事件从未工作**；补两个头，`TestCORS` 改为逐个断言 app 实际发送的四个头 | 见本节提交 | `WEB_SMOKE=PASS`：200 条真 codex 会话走 CORS+bearer、`/api/v1/events` 200、transcript 200、零 pageerror；**变体测试有牙**（撤掉两个头 → `live SSE stream opened` 与 `no console errors` FAIL，报出 `cache-control is not allowed`，已还原）；门禁 11 包全绿、`state.db` 0、`-race ./internal/hub/` ok、windows/amd64 与 js/wasm 交叉编译 ok。详见 [`docs/M27-B1.md`](M27-B1.md) |

| **M28-C5** | 适配器完整性·Claude 的第三个来源（`M10-C2` §4 盲区）：Claude Code 2.x 把正文写在 `~/.claude/projects/<slug>/<sessionId>.jsonl`，文件名里的 uuid 与 `history.jsonl` 的 `sessionId` 是同一个，所以以前「从 history 列出来却打不开」的会话现在能读。新 `internal/agent/claude/projects.go`（有界遍历两种布局、同 id 取 mtime 最新、`resolve` 按 id 精确找、不解析 slug、`joinSources`）；`rawEvent` 加 `message`/`isSidechain`/`cwd`/`summary` + `normalized()` 把嵌套轮次抬平；sidechain 行在列表与 transcript 两处都跳过；`summary` 行成为有文字的 meta；`source` 词表扩到 `history`/`transcript`/`projects`（`+` 拼接） | 见本节提交 | 门禁 11 包全绿（GATE_EXIT=0）、`state.db` 0、`-race ./internal/agent/claude/ ./app/` ok、四 GOOS 交叉编译 4/4；6 个新用例（只有 projects/ 也能开、嵌套 message 展开、`isSidechain` 不出现、history+projects 合一行且**那条 history 行现在读得出**、同 id 两布局一份、5 个穿越 id 被拒 + summary 行文字）；**变体测试有牙**（`normalized()` 立即返回 + 去掉 sidechain 跳过 → 3 个用例 FAIL，还原 PASS）；真 `~/.claude`（projects/ 空）18 行无回归；合成根上 `sessions`/`transcript`/`serve` 三条链路实测通；**无真实 projects 样本**（字段名取自该文件自身的键，盲区）。详见 [`docs/M28-C5.md`](M28-C5.md) |
| **M29-D3** | 分发断链：此前只发窗口（`.app`/`.exe`/`.apk`/wasm），**没发 hub** —— 而 Web 与手机壳的唯一数据来源是 `roostd serve`（浏览器里直连被编译期拒绝），拿到壳的人手里没有 `roostd` 只有一句「先装 Go」。新 `./scripts/dist.sh roostd`：linux/darwin/windows × amd64/arm64 六个目标，`CGO_ENABLED=0 -trimpath -s -w`，`.tar.gz`/`.zip` + `SHA256SUMS`；版本号从 `app/asuka.json` 取并经 `-X main.version` 打进去（`const` → `var`，否则静默无效），新增 `roostd version`/`--version`，`/healthz`、serve 横幅、命令三处同一个值 | `e7431ea` | `./scripts/dist.sh roostd`：precheck 7/7 ok、6 个二进制 + 6 个压缩包 + `SHA256SUMS`；`sha256sum -c` 6/6 成功；`file` 逐个认对架构（ELF x86-64/aarch64 静态 stripped、Mach-O x86_64/arm64、PE32+ console/ARM64）；**从 tar 包**解开跑 `roostd version` → `roostd 0.0.1`、`sessions --agent codex --json --limit 2` 读回真会话；**去空验证**：同一次 `go build` 不加戳打印 `0.9.0-m7h1`（源码开发串），加戳后 `0.0.1`；2 个新用例（两个入口输出一致、变量可被打戳）**变体测试有牙**（改回 `const` → 编译失败/戳无效）；门禁 10 包全绿（GATE_EXIT=0）、`state.db` 0；mac/windows 只验到能编 + 架构对，无真机（盲区）。详见 [`docs/M29-D3.md`](M29-D3.md) |

| **M30-H13** | 401 的实话进 hub 与窗口（`M26-H12` 盲区 2/3）：新可选接口 `hub.AuthHinter`（`Backend.AuthHinter`，nil = 无话可说），`fail(w, sv, err)` 在 502 分支把 backend 自己的解释放进信封的 `hint`；`servedBackend` 按类型断言接线（hermes 接、codex/claude/herdr 留空）；`app/source_http` 非 503 失败也保留 hint；`app/source_hermes` 新 `hinted()` 包装（`Unwrap` 保住连接判定）覆盖 7 条路径；**并修掉 main 上的真 bug**：hub 502 的 body 原样引用 agent 的 401，`connStateOfStatus` 的关键词匹配把它判成「hub 拒了你的 token」→ 标 `(token)` + 出按不好的 `Use the hub's token`，现在网关状态按状态码判 `failed` | 见本节提交 | 门禁 10 包全绿（GATE_EXIT=0）、`state.db` 0、`-race ./app/ ./internal/hub/` ok、js/wasm·windows/amd64·darwin/arm64 交叉编译 3/3；12 个新用例（信封 hint 与 message 分工、上游 401 仍是 502、hinter 收到原件、无话可说时信封逐字节不变、没接就不问、400/404 不惊动 backend、双 agent 各问各的、serve 接线、502 带 hint 且判定仍 `failed`、直连 401 带原因且 `IsUnauthorized` 不丢、502 零 hint、网关 body 判 `failed` 而 403/400 兜底照旧、uitest 窗口无 hub-token 引导）；**变体测试有牙**（4 个变体各自 FAIL 原文，均还原）；真进程 `serve --agent hermes --hermes-url 127.0.0.1:9119` → hub 502 带用户实例的真实 hint（`auth_providers: basic · login_url: /login`）+ 无 token 401 + `pkill` 后无残留。真浏览器/真手机未跑（盲区）。详见 [`docs/M30-H13.md`](M30-H13.md) |
| **M31-B2** | 浏览器 smoke 的第二条腿（`M20-H11`/`M23-S2` 的「真窗口/真浏览器未跑」盲区）：`scripts/web-smoke.mjs` 新增 `--agents a,b`，hub 以多个 `--agent` 起来，第二段真跑换 agent（`pressAgent` 只认带可点祖先的文字）、前缀上的 `/agents/<name>/{sessions,events,transcript}`、搜索 501 → `This channel has no search index.` + 输入框 disabled、切回主 agent 列表复原；顺带修 `pressRow` 在多 agent 时先点到 Agent 行 | `c1108d9` | `WEB_SMOKE=PASS`（`--agents codex,claude`，16 条 ok：`codex=200 → claude=18 → codex=200`、`501 /agents/claude/search`、零 pageerror/console error）；默认单 agent 复跑 `WEB_SMOKE=PASS`（11 条）证明是增量；**变体测试有牙**（`len(s.agents.Get()) > 1` → `> 99` + 重建 web → 6 条 FAIL 含「no request seen」，还原后再 PASS）；门禁 11 包全绿（GATE_EXIT=0）、`state.db` 0；`app/` 与 `internal/` 零改动。真审批面板与 Stop 按钮仍需一个有 pending/working 的实例（盲区）。详见 [`docs/M31-B2.md`](M31-B2.md) |

| **M32-B3** | 真浏览器里的第三段：审批面板、clarify 表单、Stop 按钮（`M31-B2` 之后仅剩的「只有 uitest 证据」的三个行为）。问题在结构：待审批 = 一个站着不动的 turn，没有真 agent 会按需这样。新 `scripts/fakehub/`（**真的 `internal/hub`** + 脚本 backend：working 会话、`once/session/always/deny`、两问的 clarify、无 choices 的 sudo、答过的 id 回 404、没给的 choice 回 400、interrupt 翻 done），`GET /__fake/state` 吐「收到了什么」；`web-smoke.mjs` 新 `--fake-hub`，断言全落在 POST 的 body 上。**fixture 在 `scripts/`，出厂 `roostd` 里没有这个 adapter、也没有 flag 能开**（D0 规则 5）；`app/` 与 `internal/` 零改动 | `a1c2c1a` | `WEB_SMOKE=PASS`（`--fake-hub`，26 条 ok：四种 choice 原文、按下发出的是被按的那个词、答完的面板靠重读消失、clarify 两字段→`{"q-branch":"main","q-remote":"origin"}`、Stop→`200 /sessions/fx-1/interrupt`→状态改 done 后按钮消失）；默认真 codex 复跑 `WEB_SMOKE=PASS`（200 条会话，零回归）；**变体测试两次有牙**（fixture 状态改 `idle` → `nothing shows "Stop"`；收到的 choice 记成 `always` → `FAIL … req-approval ← always`，均还原）；门禁 `GATE_EXIT=0`（10 包 ok）、`state.db` 0。Hermes 侧 digest 映射与 SSE 推来的状态仍无浏览器证据（盲区）。详见 [`docs/M32-B3.md`](M32-B3.md) |

| **M33-B4** | 真浏览器里的推送（`M32-B3` 的盲区「SSE 推来的状态仍无浏览器证据」）：`scripts/fakehub` 之前**没有 `hub.Watcher`**，它的 `/events` 只是心跳，所以「SSE 200」不等于「推来过一帧」。fixture 新 `Watch(ctx)`（每订阅一个缓冲通道，ctx 结束即删并 close，发布与 close 同锁）+ `emitRequest`/`emit()`（`what=status` 校验四值并**同时改 fixture 状态**，重读与推帧一致；`what=blocked` 幂等加一条待批）+ `POST /__fake/emit` 回 `{emitted,subscribers}` + `/__fake/state` 多 `subscribers`，`hub.Backend{Watch: b}` 接上；`web-smoke.mjs` 新 `hasLine()` 与 9 条断言（订上 feed / 推 `idle` 后整行 `Idle` 出现且 `Done` 消失 / **`/sessions` 读次数不变**（推送非轮询）/ 带 `request_id` 的帧让面板出现 `req-late` 与服务原话 / 推送后出现 `200 /approvals` / fixture 里确有该请求）。`app/` 与 `internal/` 零改动 | `bd12a37` | `WEB_SMOKE=PASS`（`--fake-hub` 38 行 ok，含新增 9 条：`1 subscriber(s)`、`2 read(s) total`、`approval · req-late`、`200 /approvals`）；默认真 codex 复跑 `WEB_SMOKE=PASS`（13 行 ok，零回归）；**变体测试两次有牙**（去掉 `Watch: b` → 7 条 FAIL 含 `0 subscriber(s)`；`blocked` 帧不带 `request_id` → 3 条 FAIL 含「the frame carried a request id」，均还原 PASS）；门禁 `GATE_EXIT=0`（10 包 ok）、`state.db` 0。真 Hermes digest 映射、`meta/resubscribed` 浏览器重连、多 agent feed 归属仍无浏览器证据（盲区）。详见 [`docs/M33-B4.md`](M33-B4.md) |


| **M35-D4** | 手机那份东西第一次真的装上并跑起来（`M9-D2` 盲区「真机未启动过」+ `M8-1` 盲区「android 停在 no NDK」）：`scripts/dist.sh` 的 `android` 只出可安装 APK（原来按「有无 NDK」切换产物，装了 NDK 就把同一条命令变成另一件事）、Play `.aab` 独立成 `aab` 动词；`app/asuka.json` 补 `"icon": "icon.png"`（新 1024 PNG，与启动器 icon 同一套笔画），去掉 asuka 每次都喊的 `no icon`；新增 `scripts/icns.py` 并在 mac 段借名当 `iconutil`（图标字段把 Linux 上的 mac 构建弄死过一次）；`docs/DIST.md` 补 §4.2 模拟器步骤与 `aab` 分工 | `ea39d9d` | 模拟器（API 35 x86_64、`/dev/kvm`）里 APK **装并起**：`Success` 121 ms、`I roost: serving the bundled web build at http://127.0.0.1:47810/`、pid 2369、零崩溃；`adb forward` 读回资产 `200 text/html 1241 B` 与 `application/wasm 14,998,389 B`（COOP/COEP 在）；手机→桌面 hub（真 LAN IP `192.168.130.43`，hub 起于 `--listen 0.0.0.0:7799 --allow-non-loopback`）预检 `204` + `Access-Control-Allow-Origin: http://127.0.0.1:47810`、带 token `200 "count":2`、无 token `401`、`/events` `200` + `retry: 3000` + `: ping`；`asuka build -p android` 出 `app/dist/roost.aab` 29,509,468 B（`META-INF/UPLOAD.SF/.RSA`，52 s→226 s 两次），加 icon 后 `no icon` 警告消失；`mac --unsigned` 出 `roost.app` 23M + `AppIcon.icns` 54,543 B/7 条目（`file` 认作 Mac OS X icon）；门禁 `GATE_EXIT=0`（10 包 ok）、`state.db` 0；收工 `adb emu kill` + 无 7799 监听 + 无残留进程。详见 [`docs/M35-D4.md`](M35-D4.md) |
| **M36-B5** | 浏览器里的重连（`M33-B4` 盲区「`meta`/`resubscribed` 浏览器重连仍无浏览器证据」）：`scripts/fakehub` 新 `POST /__fake/drop` —— 关掉每个订阅者的 channel（等价 hermes socket 掉了、herdr pane 关了），真 hub 的 feed 于是 `finish()` 并挂断，浏览器只能自己回来；`Watch` 的收尾改条件 close（谁先关谁负责）。`web-smoke.mjs --fake-hub` 新一段：drop → 轮询到新一条 `/events` 200（零点击）→ 断言 `/sessions` 读次数变多（`resubscribed` 帧的可见后果，连续可证时是补帧而非重读）→ 再推一帧仍改行。`app/`、`internal/` 零改动 | `7e31f29` | `WEB_SMOKE=PASS`（43 行 ok，新增 6 条：`1 subscriber(s) closed`、`1 → 2 /events request(s)`、`2 → 3 read(s)`、`a frame pushed after the reconnect still moves the row`）；默认真 codex 复跑 `WEB_SMOKE=PASS`（零回归）；**变体测试有牙（两次，第一次无效）**：只改 `stopLocked` 的 hole → 仍 PASS（`subscribe()` 重启时自己也会设 hole，curl `Last-Event-ID` 探针证实 meta 照发）；两处都不设 hole → `FAIL … — 2 → 2 read(s)`，已还原 PASS；门禁 `GATE_EXIT=0`（10 包 ok）、`state.db` 0。TCP 级断裂、连续补帧、多 agent feed 归属仍无浏览器证据（盲区）。详见 [`docs/M36-B5.md`](M36-B5.md) |
| **M36-C1** | CLI 拆包（巡检：`cmd/roostd/main.go` 1473 行、12h 改 13 次）：子命令路由、`--agent` 两种语义（本地适配器 vs hub 的某个 agent）、各子命令装配全搬进新包 `internal/cli`（`cli.go` 路由+共享旗标+适配器构造、`local.go` 直连命令、`hub.go` hub 命令+`hubPrefix`、`serve.go` serve 全链），`cmd/roostd/main.go` 只剩 `version` 戳 + `main()` 退出码 + 3 行装配（**37 行**）；测试随包搬到 `internal/cli/cli_test.go`，`main_test.go` 只留链接期版本戳两例；两条错位注释归位；无新增依赖 | `0e122a4` | **逐字节**对拍 11 个子命令 `--help` 的 stdout+stderr + 无参 usage + `version` + 未知子命令，与改动前 `cmp -s` **全同**、退出码全同；**对拍有牙**（usage 加一个空格 → cmp 退出 1，还原 0）；`-X main.version=9.9.9-stamped` → `roostd version`/`--version` 都打印该串；真进程 `serve --agent codex` → `/healthz` 200、`/api/v1/agents` 列出 codex 能力位、banner `roostd serve 0.9.0-m7h1`，`sessions --agent codex --json --limit 1` 读回真会话，`pkill` 后无残留；门禁 `GATE_EXIT=0`（**11 包** ok，含新 `internal/cli`）、`state.db` 0、`-race ./internal/cli/ ./cmd/roostd/` ok、`dist.sh precheck` 7/7。详见 [`docs/M36-C1.md`](M36-C1.md) |
| **M37-B6** | 多 agent 的 feed 归属第一次有浏览器证据（`M33-B4`/`M36-B5` 的最后一条盲区）：`scripts/fakehub` 新 `--second-agent NAME` —— 同一个真 hub 上再挂一个脚本 agent（`fixture.id` 从常量变字段，`emit`/`drop`/`state` 都带 `agent`，默认主 agent，未知名字 400）；`web-smoke.mjs` 新 `--fake-hub-second other`，17 条断言：切过去读 `/agents/other/sessions` 且列表换代、在主 agent feed 上推 `blocked` 时面板无该 id/prompt 且**零 `/agents/other/approvals` 请求**、对照组（当前 feed 推 `status done` → 行移 `Done`、零 `/sessions` 读、fixture 状态同步）、切回来时「没人看着时落地的请求」仍在（状态是账本、feed 只是优化）、再往挂载 agent 推 `working` 主 agent 屏幕不动且切走后无该前缀流量；行选择器的 chrome 名单改 `servedAgents` | 见本节提交 | `WEB_SMOKE=PASS`：`--fake-hub --fake-hub-second other` **61 行 ok**（+17）、单 agent `--fake-hub` **44 行 ok**（零回归）、**真 codex 无 flag 13 行 ok**（200 条真会话）；**变体测试有牙**（挂载 agent 的 `Watch` 换成主 agent 的 → 3 条 FAIL，含 `200 /api/v1/agents/other/approvals` 与 `0 subscriber(s)`，还原 PASS）；门禁 11 包全绿、`state.db` 0；`app/`、`internal/` 零改动。仍缺 TCP 级断裂与连续补帧的浏览器证据。提交 `2c5641b`。详见 [`docs/M37-B6.md`](M37-B6.md) |

| **M38-B7** | 浏览器那侧的 socket 被掐断，帧还在（`M36-B5`/`M37-B6` 最后两条盲区）：`scripts/web-smoke.mjs` 新 `tcpProxy()` —— 浏览器只跟本地代理说话，`reset()` 用 `resetAndDestroy()` 真发 RST（没有 `: watch closed`、没有 EOF）；新段落在黑屏期间推 `blocked(req-socket)`+`status done`，10 次 reset 之后 app 自己回来，断言重连带 `last-event-id`、面板与分组都补上、**会话列表没被重读**；顺带修桌面半开连接：`app/live.go` 新 `liveIdle`(45s) 看门狗 + `cancel()`/`Body.Close()`，`app/live_test.go` 真 TCP 用例（静默 80ms 后重连且 `Last-Event-ID: 7`） | `a17a523` | `WEB_SMOKE=PASS`：`--fake-hub` **59 行 ok**（`M37-B6` 同命令 44 行；末两条是噪声账，只允许在本轮自己掐过 socket 时出现）、真 codex 无 flag **PASS**（零回归）；**变体测试有牙**（不发 `Last-Event-ID` → 6 条 FAIL，含 `no resume header seen` 与 `the replayed frame… 5 → 5 read(s)`，还原 PASS）；门禁 11 个测试包全绿、`state.db` 0、`-race ./app/` ok、`-count=5 TestAppLive` ok、`js/wasm` 编译 ok。半开连接（无 RST）在 wasm 上仍检测不到（`roundtrip_js` 的读不可中断，实测 75s 无重连），记入盲区。详见 [`docs/M38-B7.md`](M38-B7.md) |

| **M40-C1** | CLI·`search --hub`（`M39-C6` 盲区 2）：hub 从 `M22-S1` 起就有 `GET /api/v1/search`，CLI 却仍只在本机搜 —— 同一个索引浏览器搜得到、隔一台机器搜不到。新 `searchViaHub`（信封先解开、stdout 与本地同为裸命中数组、`hits` 为 null 补 `[]`）、`cmdSearch` 在 `--q` 必填之后分叉、`--hermes-url`/`--hermes-token` 被 `localOnly` 拒掉；`--source` **不**拒（过滤在适配器内，`M13-C4`）、`--limit` 恒发（默认 20 与 hub 相同，`--limit 0` 保持“适配器自己的默认”） | `21056a1` | 门禁 11 包全绿、`state.db` 0、`-race ./internal/cli/` ok、windows/amd64 与 js/wasm 交叉编译 ok；5 个新用例跑**真 hub + 真 socket**（裸数组与 q/limit/source 到适配器、默认 20 与 `--limit 0` 的落值、无索引 501 **stdout 为空且适配器零请求**、`--hermes-url` 被拒且 hub 零请求、缺 `--q` 本地拒）；**变体测试有牙两次**（去掉 source → `adapter saw … Source:`, 信封不解 → `stdout is not a bare hit array`，均还原）；真进程 7823(hermes)+9119 → 退出 1 且 401 原文与直连**同一句** auth hint，7824(codex) → `hub unsupported: this adapter does not support search`，无 token → `hub unauthorized`，收工无残留；**无成功命中的真证据**（9119 是交互登录实例，无 token 可送）。详见 [`docs/M40-C1.md`](M40-C1.md) |
| **M41-C7** | CLI·`interrupt --hub`（`M40-C1` 盲区 2，也是「CLI 每条命令都能走 hub」的最后一块）：hub 从 `M25-I1` 起就有 `POST /sessions/{id}/interrupt`（窗口的 `Stop` 走它），CLI 的 `interrupt` 却只能直连本机 —— 在 app 里能用鼠标停掉远程那个 turn 的人，ssh 进去反而停不了。新 `interruptViaHub`（挂载 agent 也覆盖、信封解开后打印**与本地同一份** `{"ok":true,"session_id":…}`、解析不到 `ok:true` 当错误）、`cmdInterrupt` 在 `--id` 校验后分叉、`--hermes-url`/`--hermes-token` 被 `localOnly` 拒掉；usage 与包文档把 `interrupt` 列进 `--hub` 与「两个 `--agent`」两段。`internal/hub`/`internal/hermes`/`app` 零改动 | `2223c99` | 与改前 HEAD 编出的二进制逐个对拍 12 个子命令 `--help` + usage + `version`：**只有 `interrupt` 与 usage 变**，其余逐字节 IDENTICAL 且退出码相同；门禁 11 包全绿（`GATE_EXIT=0`）、`state.db` 0、`-race ./internal/cli/ ./internal/hub/` ok、windows/amd64 与 js/wasm 交叉编译 ok；5 个新用例跑**真 hub + 真 socket**（stdout 逐字节 `{"ok":true,"session_id":"s-live"}` 且 agent 真被要求停 / 无 `Interrupter` 时 501 原话且 **stdout 0 字节** / 本地旗标被拒且 hub 零调用 / 缺 `--id` 本地拒 / `--agent other` 真进路径且主 agent 未被停）；**变体测试有牙两次**（去掉 `localOnly` → `err = <nil>, want a refusal naming the flag`；`hubAgentName` 恒空 → `want the hub's no-such-agent answer`，均还原）；真进程：codex hub → `hub unsupported: this adapter cannot interrupt a turn` + `"interrupt":false`、无 token → `hub unauthorized`、真 9119 实例 → `upstream_error … context deadline exceeded` 且 stdout 0 字节、死端口 → `connection refused`，收工无 783x 监听与残留进程；**无「真停掉一个 turn」的证据**（本机 9119 是交互登录实例）。详见 [`docs/M41-C7.md`](M41-C7.md) |

| **M42-D5** | 分发·产物自检（任务书优先级 1 的「已知坑」那一半）：`docs/DIST.md` 的字节数全是手抄的某一次构建，没人回头核 —— 本机 `windows-amd64/roost.exe` 停在 13:40（其后进了 `M29`–`M41` 十几个提交），文档写 13,347,328 B 而同一命令现在出 14,389,248 B。新 `scripts/verify-dist.py`（仅标准库，只读不构建）：Mac fat Mach-O 真含 `arm64`+`x86_64` + `Info.plist` 三键 + `AppIcon.icns` 魔数/声明长度/条目数；Windows `PE32+` + COFF machine 与目录架构一致 + subsystem=GUI(2) + zip 内有 `roost.exe`；APK 内 `AndroidManifest.xml`/`classes.dex`/`assets/www/index.html` 且 `.wasm`>1 MB；`web/` 同理；`roostd` 六目标 ELF/Mach-O/PE 头对架构、`roostd.exe` console(3)、六压缩包在、`SHA256SUMS` 逐个重算 + 产物清单（大小+sha256）。`dist.sh verify` 动词 + usage 行；`docs/DIST.md` §2/§3 换成当前 HEAD 的真实数字、新 §8 写清每条检查与它读不了什么 | `3a53e74` | 首次运行 **49/53**，两个 FAIL 是真缺口（`windows/arm64` 的 `.exe`/`.zip` 从来没产出过，而文档早写着那条命令）→ 跑 `dist.sh windows --arch arm64`（`roost.exe` 13,035,520 B、`PE32+ GUI ARM64`、zip 5,127,882 B）后 **58/58 passed、退出 0**；另两条 FAIL 是我自己的判据 bug（Mach-O 叫 `x86_64`、PE 的 arm64 是 `0xAA64`），已修并加两张对照表；产物在 HEAD 上重出：`windows` 46.8 s → `PE32+ GUI x86-64, 9 sections`、`mac --unsigned` 31.3 s → `fat file … x86_64 arm64` + `AppIcon.icns` 54,543 B/7 条目；**判据有牙三处**（arm64 exe 冒充进 amd64 目录 → `COFF machine = x86-64 (got arm64)`；icns 魔数改 `XXXX` → `header says 0, 0 entries`；tar 尾追 1 字节 → `MISMATCH: linux-amd64/…`）；解包 `roostd 0.0.1` + `sessions --help` 正常；门禁全绿（`GATE_EXIT=0`，11 包）、`state.db` 0、无新增依赖。真 Windows/mac 未启动、APK 权限位与签名未读（盲区）。详见 [`docs/M42-D5.md`](M42-D5.md) |
| **M43-H15** | 回填「本机没有可送的 token」这堵墙（`M21-A1`→`M41-C7` 的同一句盲区）：`hermes serve` 认 `HERMES_DASHBOARD_SESSION_TOKEN`，所以新 `scripts/hermes-smoke.sh` 自己起一台**带随机一次性 token 的空闲端口实例**（token 只进子进程 env、零配置写入、跑完必杀并断言端口已空），再对着它跑 `connect`/`sessions`/`transcript`/`search`，以及（默认）一个真 turn + 一个 park 在 `sleep 30` 的 turn 被 `interrupt`；`--skip-turn` 只跑读路径，`--keep` 留实例。`app/`/`internal/`/`cmd/` 零改动、无新增依赖 | `7116870` | 全跑 **7 ok / 0 failed / 0 skipped（22.6 s）**：`connect: version 0.23.1 · auth: true (token from --hermes-token) · sessions: 227`（同一实例无 Bearer 401、带 Bearer 200）、`sessions --limit 3` 真 id、`transcript` 4 事件、**`search --q roost` 首次真命中**（2 条，`"source":"feishu"`）、**`send --new` 首次整 turn 成功**（回 `OK`）、**`interrupt` 首次真停掉东西**（`{"ok":true}` + transcript 里 `[Command interrupted] exit_code 130`，且该轮从未回 `DONE`）；判据踩了三次才稳（最新一行不是本轮 / send 的 stdout 可能空 50 s / 标题要带 nonce 才唯一），过程记进报告；顺带记录「命令已死但 `status` 仍报 `working` 约 30–40 s」这一 UI 语义；门禁 `GATE_EXIT=0`（11 包 ok）、`state.db` 0、收工 `ss` 只剩用户的 9119、无残留进程。审批/clarify 与 `session.events.since` 补发仍无真证据（盲区）。详见 [`docs/M43-H15.md`](M43-H15.md) |

| **M44-H16** | 真断线、真补发（`M43-H15` 盲区 2）：适配器的重连分支（`onConnectHandshake` 在 `replay_epoch` 不变时用 `session.events.since {session_id, last_seen}` 补事件）只有单测证据 —— 一次性的 CLI 进程没法在中途把自己的 socket 掐掉。新 `scripts/events-since`（一个进程两口 socket：`session.create` → `prompt.submit` 一个 `sleep 10; echo <marker>` 的 turn → 收到第一个事件就断并记 `last_seen` → 断着等 → 重连后从同一个 `last_seen` 要回错过的区间 → 断言 epoch 不变 / 每条 seq 新于 `last_seen` / marker 在补发的帧里；退出码 0 通过、3 服务诚实地说 journal 补不了、4 前提没造成）；重连后允许**从同一个 `last_seen` 重复问**（答案是区间，问两次幂等），因为第一次问可能早于 turn 产出 marker；接进 `hermes-smoke.sh` 第 7 步 | `d7137a0` | `hermes-smoke.sh` 全跑 **9 ok / 0 failed / 0 skipped**：`session.events.since → 53 event(s), latest_seq 55, count 53, truncated false, snapshot_required false`、`replay_epoch unchanged`、`every replayed seq is newer than last_seen (3 … 55 > 2)`、断线期间产出的 marker 从补发的帧里回来（`{"asks":1,"replayed":53,"last_seen":2,…}`）；前一步 7 条（connect/sessions/transcript/search/send/interrupt）零回归；**判据有牙三次**（gap 25s → 退出 3 `TRUNCATED the journal would not fill the gap (truncated): latest_seq 49, last_seen 2`；marker 针换成不存在的串 → `FAIL the marker … never came back (replayed types map[reasoning.delta:16 …])` 证明「有事件不等于有 gap」；两次均还原）；门禁 `GATE_EXIT=0`（**11 包** + 两个 scripts 包 no test files）、`state.db` 0、`CGO_ENABLED=0 GOOS=windows/amd64` 与 `GOOS=js/wasm` 交叉编译过；收工 `ss` 无 912x/915x 监听、无残留 `hermes serve`。`app/`、`internal/`、`cmd/` 零改动、无新增依赖。审批/clarify 与真窗口/真浏览器未跑（盲区）。详见 [`docs/M44-H16.md`](M44-H16.md) |
| **M45-H17** | `--expand` 在 herdr 的 pi 路线上是哑的（任务书优先级 3「`transcript --expand`」的最后一个漏点）：`agent.Cursor.Expand` 在 hub 与 codex/claude 两条路线上都通，唯独 `internal/agent/herdr/read.go` 的 `mapPiLine` **无条件** `truncateRunes(text, 4000)` —— 同一个 `--expand` 在 herdr pane 跑 codex 时有效、跑 pi 时静默无效。`mapPiLine(ordinal, raw, expand)` 把 `Cursor.Expand` 带进去（`expand` 时不限长、不加截断标记），screen 路线（`[pane]` 快照）不动：那是一屏文本，不是消息体。零新增依赖、无新旗标 | `72f1843` | 门禁 `GATE_EXIT=0`（**11 包** ok）、`state.db` 0、`windows/amd64`·`js/wasm`·`darwin/arm64` 交叉编译 3/3；新用例 `TestTranscriptPiExpand`（5200 字符 toolResult：默认 4001 字符且以 `…` 结尾、`Expand` 时 5200 字符且无截断标记）；**变体测试有牙**（`if !expand` → `if true`：`expand body = 4001 runes, want the whole 5200-rune result`，已还原）；真 CLI 端到端（`HERDR_BIN` 指向仓库内的 scripted pane、socket 不存在 → CLI 通道）：`roostd transcript --agent herdr --id w9:p1 --json` **4113 B** vs `--json --expand` **5638 B**，解析后 `plain runes 4001 cut True | expand runes 5200 cut False`，两者事件 id 相同；真 herdr TUI 与真 pi pane 未跑（本机 herdr server 未启，盲区）、hermes 适配器本就不截断（服务端给多少给多少，`--expand` 对它是无操作，非缺口）。详见 [`docs/M45-H17.md`](M45-H17.md) |

| **M46-H18** | 真审批的门口（任务书优先级 2 的最后一条无真证据项：`approval`/`clarify` 服务端请求——它们只存在于运行时，DB 里没有，而一张卡只在 agent 停在危险命令上时存在，空闲实例产不出来）：新 `scripts/approval-probe.sh` —— 自起一次性 `hermes serve`（随机端口 + 一次性 env token）+ 真 `roostd serve --agent hermes`，经 hub 的 `POST /api/v1/sessions` 让 agent 跑 `cd /tmp && rm -rf <tag>`（**相对路径**：绝对路径命中 Hermes 已永久放行的「delete in root path」，永远问不出来），再像 UI 一样轮 `GET /api/v1/approvals` 60s；有卡就断言四个 choice、答 `deny`、答完清零、目标目录仍在（退出 0），没卡就看目录在不在并打出 `approvals.mode`（退出 2 = SKIP）。`app/`/`internal/`/`cmd/` 零改动、无新增依赖 | `bc46926` | 连跑三次同结果：`SKIP no approval request: the command ran and /tmp/approval-probe-… was deleted · the gateway decided by itself (approvals.mode: smart)`、`PROBE_EXIT=2`，全程 `{"approvals":[],"count":0}`，send 流里确有 `tool.complete` 与 `message.complete: "DONE"`，收工无 918x/789x 残留监听与残留进程；**判据有牙**（把信封 `{"approvals":…,"count":n}` 当裸数组解析 → 假「有卡」被 `405 method not allowed` 顶出，已修为读 `count`）；门禁 `GATE_EXIT=0`（**11 包** ok）、`state.db` 0。**结论**：这堵墙不在 roost —— 本机 `approvals.mode: smart` 让 gateway 自己放行，服务端从未发请求；要变 PASS 需人把 mode 改 manual（D0 规则 1 不许 roost 代改）。`clarify`/`sudo`/`secret` 仍无真证据（盲区）。详见 [`docs/M46-H18.md`](M46-H18.md) |
| **M47-H19** | 真审批卡终于造出来了，也第一次证明它**接不到**（`M46-H18` 的盲区 1）：读 Hermes 判定代码找到一扇与 `approvals.mode` 无关的门 —— `tools/approval.py:1469` 的 `smart=… and not unread`，**扫不完的命令是 human-only**（smart 守卫不参与、只给 once/deny）。`scripts/approval-probe.sh` 新 `--payload scan-budget`：11,267 B 的 420 行 `v=$(grep -o "[^\"]*" f<NNN>)`（行尾编号是关键 —— 完全相同的行会被模型归纳成 240 行/5.8 KB，低于实测需要的 ~9.6 KB），且必须整段进 `bash -c '…'`（写成 `$(cat 文件)` 审批器只看 30 字符）；发 turn 前先按 UI 挂上 hub 的 `/api/v1/events`（hub 是 on-demand 订阅上游 WS）。**结果**：turn 流里出现真 `request_id 0d0a21f6…` 与命令原文、60 s 后 `BLOCKED: Command timed out without user response`（命令没跑，fail closed 正确），而同期 hub 的 `GET /api/v1/approvals` 全程 `{"count":0}`、hub 的 SSE feed 里 `approval` 帧 **0** 条 —— roost 不知道有人被卡住。顺带修两处会撒谎的判据：`touch /tmp/…` 当副作用标记会让模型先反问、根本不发工具调用（改 stdout 随机 marker）；`grep marker send.out` 会把 `tool.start` 回显的命令算成"跑了"（新 `ran_marker()` 只读 `tool.complete` 的 output/error） | `fd8f6d1` | `PROBE_EXIT=1`（`--payload scan-budget`，FAIL 原文见报告）+ 默认 `--payload delete` 复跑 `PROBE_EXIT=2`（与 `M46-H18` 同结果，零回归）；门禁 `GATE_EXIT=0`（**11 包**）、`state.db` 0、`app/`/`internal/`/`cmd/` 零改动、无新增依赖；收工无 918x/789x 监听与残留进程。下一轮的门不在 `/approvals`，在 WS viewer 附加（Hermes `_CONTROL_EVENTS` 只投影给该 session 的 viewer）。详见 [`docs/M47-H19.md`](M47-H19.md) |
| **M48-H20** | 真审批卡走到并走完 hub（`M47-H19` 的「接不到」）：先给 WS 客户端加帧级 trace `internal/hermes/trace.go`（`ROOST_HERMES_TRACE=1`，只打 id/method/type/session/bytes，**不打 params** —— 那里有 sudo 密码与审批命令原文），一句 `in request method=approval id=srq-…` 就把上一轮的推断推翻了。真凶在 `scripts/approval-probe.sh`：① 轮询是 `kill -0 \|\| [ $i -ge 3 ] && { …; break; }`，bash 解析成 `(kill \|\| i>=3) && …`，第 3 次迭代（≈6 s）无条件放弃，而冷实例的卡 40–60 s 才出现 → 永远 `{"count":0}`；② 卡片字段读 `id`/`command`，hub 的 `proto.Approval` 是 `request_id`/`prompt`。两处修好后同一份 `--payload scan-budget` 全通 | `9704876` | `PROBE_EXIT=0`：`card: id=59dcc5… kind=approval choices=once,deny`、命令原文、one-shot 规则确认（无 session/always）、`deny` → `{"ok":true}` HTTP 200、列表清零、被拒命令的 marker 未出现；trace 里 `in request → out answer → in event request.cancel` 顺序正确；3 个新用例（关时零字节、开时一行且含 routing 元数据、event 行带 type/seq）**变体测试有牙**（把 params 拼进 trace → `the trace leaked the request's params: … "command":"rm -rf /tmp/secret-path"`，已还原）；探针新增 **exit 3 环境分支**：用户自己的 `hermes dashboard`（pid 2262624 占 9119）在跑时 Hermes 拒绝第二个实例，如实报「BLOCKED another hermes owns this host」而不是假装 FAIL/SKIP；门禁 `GATE_EXIT=0`（11 包）、`state.db` 0、`-race ./internal/hermes/` ok、`CGO_ENABLED=0 go build ./...` ok、`internal/agent/`·`internal/hub/`·`app/`·`cmd/` 零改动、无新增依赖。真窗口/浏览器与 `clarify` 仍无真证据（盲区）。详见 [`docs/M48-H20.md`](M48-H20.md) |


| **M51-H23** | Hermes 远端连接 B 轮（用户 2026-11-16 指定的 A 之后那一步）：账号密码模式真做出来了，不再是 `Open()` 里的一句「下一版」。① 新 `internal/hermes/pkce.go`：`Session`（一个端点一次登录，REST 与 WS 共享）、`newPKCE`（S256）、`loopbackRedirect`（绑 `127.0.0.1:0` 取空闲端口只为拼 RFC 8252 canonical URI）、`codeFromNext`（**比对 state 才兑换**）、`Token/Invalidate/RefreshToken/LastErr`、`LoginHint`（401 凭据错 / 429 限流 / 404 无 password provider 各有自己的句子）；提前 60s 续期，refresh 被 401/403 拒才重登**一次**，服务不可达不重登。② `Config` 增 `Username/Password/RefreshToken/Session`（env `ROOST_HERMES_USERNAME/PASSWORD/REFRESH`，优先级同 token）、`EffectiveMode()`、`Prepare()`（建 Session 并清 token：一个端点一个凭据机制）、`HasPasswordCreds()`。③ `REST.Authorize` 在 password 模式**恒 Bearer（loopback 也是）**，`get` 401 重试一次，`Ticket` 用 access token；`Dial` **直接走 ticket**（不问 `?token=`），ticket 请求不带 header —— access token 是一个人的登录，不进 URL。④ `UnauthorizedHint` 先看登录自身错误再看 token 被拒，不再是「粘一个 token」。⑤ `Open()` 不再拒绝 password：缺凭据一句话点名设置项，有凭据（或只有 refresh token）→ `Prepare()`。⑥ 设置页 `Authentication` 分段控件（Token / Account + password）+ 按选择显示**一套**字段（两套同场会诱人把密码填进 token 框）、token 字段改名 `Session token`、`saveHermes`/`testHermes` 先校验半份账号且**不落盘**；`settings.go` 的 `endpoint` 增 `auth/username/password`（omitempty）、密码不 trim、`hermesConfig()` 是面板/桌面源/探针唯一转换。⑦ `connect` 先 `Prepare()` 再探（一次登录，四次提问不重复），登录失败给登录自己的句子，`--json` 多 `auth_mode`；**旗标集合未变**（`M41-C7` 的逐字节对拍仍成立） | 见本节提交 | 单元全绿（`internal/hermes` 9.4s / `internal/agent/hermes` 4.0s / `app` 0.4s）；新增 30 个用例全跑**真 HTTP**（httptest 在服务端真校验 S256、cookie、state 回显、一次性 code、refresh 轮换），含 `TestPasswordLoginWalksTheFourRoutes`（登录后 Bearer 能读 gated `/api`，第二次调用不重登）、`TestRESTRetriesOnceOn401InPasswordMode`、`TestDialUsesATicketInPasswordMode`（ticket 恰好 1 张）、`TestCodeFromNextChecksState`（3 种坏 next 全拒）、`TestHermesProbeLogsInWithAccount`（**1 次登录、全程零 session token**）、`TestHermesSectionPickerShowsTheChosenFields`、`TestHermesSectionSavesBothMechanisms`（切回 token 不丢账号）、`TestHermesSectionRefusesHalfAnAccount`（半份不落盘）；真远端 `https://her.meimingzi.top`：settings.json（0600）填 password 模式 → `POST /auth/password-login: HTTP 401: Invalid credentials` + `hint: the service refused that username and password … settings → Hermes → Account`（四步的第 1、2 步在真实例上走通，第 2 步被服务拒绝）；cookie jar 必要性实测（带 jar `authorize=302` 且 jar 里有 `hermes_session_pkce`，不带 jar 的 `password-login` → 401）；门禁 `GATE_EXIT=0`（11 包 ok）、`state.db` 0、`-race ./app/` ok；**判据有牙三处**（`Token` 恒返回缓存 → `token did not rotate`；`codeFromNext` 不比 state → `want "state mismatch"`；设置页 `Get()` 改回 `Peek()` → `the screen doesn't show "Username"`，均还原）。**成功登录无真进程证据**（`hermes serve --isolated` 卡在 `uv sync --all-packages`，25 分钟未完成，按 >15 分钟规则记录并绕过；端到端证据是 httptest 真 HTTP）；真窗口未跑、真实例 refresh 两条路未取证（盲区）。详见 [`docs/M51-H23.md`](M51-H23.md) |
| **M49-H21** | 真 clarify 第一次走完 hub（任务书优先级 2 的最后一条无真证据项，`M46-H18`/`M48-H20` 只跑通 approval）：三件事凑齐才造出来 —— ① `hermes serve --isolated`（`M48-H20` 的 exit 3 环境墙的正解：多路复用后一台 host 只能被服务一次，用户自己的 dashboard 占着时第二个实例被拒，`--isolated` 要的是本实例专属服务且不碰用户进程）；② SSE feed 必须先挂上（hub on-demand 订阅、Hermes 只发给声明 `server_requests` 的客户端）；③ 轮询要在 turn 进行中（等 send 返回才查时卡已超时）。**第一次到 hub 就抓到真 bug**：Hermes 铸的问题 id 字段是 `qid`（`tools/clarify_tool.py` 的 `f"q{index}"`，`tui_gateway/server.py` 原样拷进帧），roost 的 `digestRequest`/`approvalEvent` 都解 `json:"id"` → 每个问题解成 `{ID:"",Question:"…"}` → 被 `if q.ID=="" { continue }` 全丢，卡片有 `prompt` 而 `questions` 为空 = **看得见、答不了**。新 `clarifyQuestion`（`qid` 优先、`id` 兜底）+ `clarifyQuestions()` 统一解码，两处调用点改走它；`scripts/hermes-smoke.sh` 新增第 7 步（自起 hub + SSE + 轮询 + 按 id 作答 + 验离开 pending） | `dd11a07` | 真实例端到端：修前卡片 `prompt:"2 questions: …"` 而**无 `questions`**，修后同一张卡带 `[{"id":"q0",…},{"id":"q1",…}]`；按 id 答 `{"answers":{"q0":"staging","q1":"v9.9.9"}}` → HTTP 200 → 列表清零 → `tool.complete` 回 `{"responses":[…,"user_response":"staging"],"outcome":"submitted"}` → `message.complete` 是 `DONE`；`hermes-smoke.sh` **12 ok / 0 failed / 0 skipped**（新增 3 条：`2 question(s) with ids q0,q1` / `answered by id (q0)` / `left the pending list`），前 7 条与第 8 条 replay 零回归；**探针有牙**（`qid` 标签改 `qid_disabled` → `FAIL … the card carried 0 question(s) but no ids`，与真机现象逐字对应，已还原）；**旧用例的教训**：`TestClarifyCarriesQuestionIDsAndIsAnswered` 原来用 `{"id":…}` 造帧所以一直是绿的 —— 测试自己发明的字段名证明不了服务，改 `qid` 后变体测试立刻有牙（`questions = []`）；新 `TestClarifyWireFieldIsQid` 两子用例（只有 `qid`/只有 `id` 都必须产出可答 id）；门禁 `GATE_EXIT=0`（11 包）、`state.db` 0、`-race ./internal/agent/hermes/` ok、`CGO_ENABLED=0 go build ./...` ok、`app/`·`internal/hub/`·`cmd/` 零改动、无新增依赖。真窗口/浏览器、clarify 的 choices、多选答案仍无真证据（盲区）。详见 [`docs/M49-H21.md`](M49-H21.md) |

| **M50-H22** | Hermes 远端连接（用户 2026-11-16 指定的事故）：`Open()` 的 `if !cfg.IsLoopback()` 硬拒绝把 `https://her.meimingzi.top` 挡在门外，而远端 token 模式本来是通的 —— 三处同时错。① `internal/hermes` 新 `Config.AuthMode`（`auto|token|password`，默认 `auto`，来源 `$ROOST_HERMES_AUTH` → `settings.json` 的 `hermes.auth`；**故意不加旗标**，CLI `--help` 的逐字节对拍已建立）；② `REST.Authorize` 按端点分派凭据（loopback 旧 `X-Hermes-Session-Token`、远端 `Authorization: Bearer`，**各发一个**）；③ 新 `REST.Ticket`（`POST /api/auth/ws-ticket` 恒用 Bearer）+ `Dial` 的 `needsTicket` 兜底（`?token=` 遇 401/403 才换 `?ticket=` 重连**一次**，404/传输错误不走）；④ `UnauthorizedHint` 重写，远端 401 不再说教 loopback，改为「远端收同一个部署 token，以 Bearer 发送」+ 服务自己的 `auth_providers`/`reason`；⑤ 设置页 Token 下加一行两种机制说明、Test connection 多读公开的 `/api/status` 并在成功行报 `providers:` 与 `sent:`；⑥ `connect` 多一行 `sent:` 与 `--json` 的 `credential` 字段 | 见本节提交 | 远端实测（hermes 0.23.1）：`sessions --json --limit 2` 返回真会话、`connect` 打出 `sent: session token (Authorization: Bearer, remote)` / `270 sessions`、**`send --new --cwd /tmp/roost-probe --text 'reply with exactly: OK'` 收到 `OK`（整 turn，无 401）**；`TestRemoteTicketFallbackLive` 用故意错的 `?token=` 逼出 401 再走 ticket 连上（`epoch d98ad08c…`）；坏 token → 401 + 指向设置页的 hint（非 loopback 说教、非「去起 serve」）；本地 `127.0.0.1:9119` 旧 header 路径仍 200；门禁 `GATE_EXIT=0`（11 包 ok）、`state.db` 0；**判据有牙三处**（`Authorize` 恒发旧 header → `Authorization = "", want "Bearer secret"`；`Dial` 兜底短路 → `got 401`；去掉设置页说明 → uitest 报缺失，均还原）。真窗口未跑、远端 `?token=` 正确时的单独取证未做、账号密码模式未实现（B 轮规格见报告 §7）。详见 [`docs/M50-H22.md`](M50-H22.md) |

| **M52-H24** | 账号密码模式第一次对着真 `hermes serve` 走完（`M51-H23` 的最大盲区「成功登录只有 httptest 证据」）：上一轮记的理由「本机做不出密码门实例」是错的 —— 门是**每个进程各自的 env**（`HERMES_DASHBOARD_BASIC_AUTH_USERNAME/_PASSWORD/_SECRET/_TTL_SECONDS`），不写任何配置文件。新 `scripts/hermes-password.sh`：自起一台 `hermes serve --isolated` 带一次性密码（端口 9161-9200 挑空闲，env 只进子进程），8 条断言 —— ① 门真在（`/api/status` 报 `providers: basic · flows: cookie,native_pkce`，无凭据 `/api/sessions` 401）；② 错密码退出 1 且提示点名「settings → Hermes → Account」、**密码原文不出现在输出里**；③ `connect` 报 `mode: password` + `sent: account + password (Authorization: Bearer)`；④ `sessions` 拿到真 id（REST 用第 3 步换来的 access token）；⑤ **服务端自己的账本** `$HERMES_HOME/logs/dashboard-auth.log` 里本次运行新增的行四步齐全（`native_authorize_start` 无 `user_id`，按「本次新增 + provider=basic」取 —— 第一版判据就错在这）；⑥ 真 turn 回 `OK` 且审计里有 `ws_ticket_minted`（= 升级用 ticket，没把 access token 塞进 `?token=`）；⑦ 续期是**轮换不是重登**（`--ttl 90` 的实例上 hub 过期后仍 200，`refresh_success ≥ 1` 而 `login_success` 4 → 4）；⑧ `--skip-turn` 只省模型调用。`docs/HERMES-API.md` 新 §3.3 写清怎么造这台实例、每个审计事件的收发方、以及 `native_authorize_start` 为何没有 `user_id`。`app/`、`internal/`、`cmd/` 零改动、无新增依赖 | `b38d5c3` | `./scripts/hermes-password.sh` **8 ok / 0 failed / 0 skipped**（实例 9161、ttl 90s、272 会话、`send` 回 `OK`、refresh 200→200）；服务端账本原文 `login_success → native_code_issued → native_token_success → ws_ticket_minted` + 18:03:55 `refresh_success` 而期间无第二次 `login_success`；门禁 `GATE_EXIT=0`（13 包 ok）、`state.db` 0；**判据有牙**（`refreshLead` 60s → 0：`FAIL refresh: refresh_success=0 logins 4 → 4`，7 ok/1 failed，还原后 8/8）；收工无 916x/795x 监听、未写 `~/.hermes` 任何文件（只读审计日志）。OAuth native 路、refresh 失败分支、限流 429 与真窗口仍无真证据（盲区）。详见 [`docs/M52-H24.md`](M52-H24.md) |

| **M53-H25** | clarify 的选项变成按钮（`M49-H21` 盲区 2）：Hermes 的 `clarify` 每一问可带 1–4 个选项（`gateway/session_clarify_batch.py` 的 `_QUESTION_KEYS`），roost 只读 `qid`/`question`，于是服务端已收窄的问题在窗口里只是一个空文本框。`proto.Question` 增 `Choices`/`MultiSelect`（`omitempty`）；`clarifyQuestion`/`digestRequest` 解出并透传；`app/approvals.go` 新 `sameQuestion`（加切片后结构体不再可比）与 `clarifyChoice` —— 单选有选项的显示按钮，按下只把选项**填进该问题的答案字段**（选中，不是发送），既有「全填才可 Answer」规则不变；`multi_select` 仍留文本框并在报告里记为盲区；`scripts/fakehub` 的 `q-branch` 带 `["main","release"]`，`web-smoke.mjs` 断言按下 `release` 后答案 map 带 `q-branch=release` | `fa98ae6` | 门禁 `GATE_EXIT=0`（13 包 ok）、`state.db` 0、`-race ./app/` ok、windows/amd64·darwin/arm64·js/wasm 交叉编译 OK；`TestClarifyCarriesQuestionIDsAndIsAnswered` 断言 `choices`/`multi_select` 到位、新 uitest `TestAppClarifyChoicesAreSelectedNotSent`（按选项不发、填完才发、map 带 `q-branch=release`）；**判据有牙两处**（适配器不拷 choices → `q-branch choices = [], want the service's two`；按钮 `OnPress` 空操作 → uitest 等 Answer 超时，均还原）；真浏览器 `asuka build -p web`（wasm 15,261,745 B）后 `--fake-hub` **62 ok / 0 fail**（含 4 条新断言）、真 codex 无 flag **15 ok 零回归**；一次 M38-B7 socket-reset 段 flake 与原样复跑 PASS 如实记入报告。真 Hermes + 真浏览器未跑（盲区）。详见 [`docs/M53-H25.md`](M53-H25.md) |
| **M54-H26** | clarify 的多选第一次能按（`M53-H25` 盲区 2）：Hermes 一问可带 1–4 个选项且可 `multi_select`，而 `tools/clarify_tool.py` 的 `_clean_answer(raw, multi=True)` 明确接受 list / JSON 数组字符串 / 一个「Other」文本 —— 服务端早就等着集合，窗口只给了一个文本框。`app/approvals.go` 新 `clarifyPick`（每问一个 `[]string` 信号）+ `toggleClarifyPick`（按下是切换、再按取回）+ `clarifyAnswer`（按 `q.Choices` 顺序把被选标签 `json.Marshal` 成服务端解析的数组；单选/开放题仍走文本框）；`clarifyFields` 的 `ready` 与 `answerClarify` 统一走它（`Get` 不再 `Peek`，Answer 的可用状态跟着按下更新）；`clarifyChoice` 对多选变切换并用 `theme.Selected`/`theme.Working` 标选中；`keepClarify` 同清 picks；`Question.MultiSelect` 注释改为现在行为；`scripts/fakehub` 的 clarify 加 `q-parts`（`src`/`docs`, 多选），`web-smoke.mjs` 浏览器里切两个 pick → Answer 断言 `q-parts == ["src","docs"]`（且多选按下不写字段） | a445030 | 门禁 `GATE_EXIT=0`（13 包 ok）、`state.db` 0、`-race ./app/` ok、`js/wasm`·`windows/amd64`·`darwin/arm64` 交叉编译 3/3；新 uitest `TestAppClarifyMultiSelectTogglesAndSendsList`（按 `src`/`docs`/再按 `docs` 取回/`app` 全程零发送 → 填开放题 → `q-parts == ["src","app"]`）；**判据有牙三次**（uitest 不 JSON 编码改逗号串 → `q-parts = "\"src,app\""`；同变体重建 wasm 后真浏览器 → `FAIL a multi-select answer is the JSON list of picked labels — "\"src,docs\""`（65 ok → 64/1）；均还原后 65 ok）；**真浏览器** `asuka build -p web`（wasm 15,289,047 B）后 `node scripts/web-smoke.mjs --fake-hub` **65 ok / 0 fail**（`M53-H25` 62 → +3）、含 `a multi-select answer is the JSON list of picked labels — "[\"src\",\"docs\"]"`。真 Hermes + 真浏览器未跑、pick 与「Other」共存、选中态视觉无显示器（盲区）。详见 [`docs/M54-H26.md`](M54-H26.md) |
