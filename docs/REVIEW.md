# roost 规划交叉评审 · 一轮

> 评审对象：`docs/PLAN.md`（194 行，写于 2026-11-14）
> 评审机器：本开发机（Linux/CachyOS，herdr TUI 0.9.5 已装、`hc` 未装、codex/claude/pi 已装、dsh 未装）
> 评审时间：2026-11-14T04:08Z · 本文只做事实核对 + 架构质疑 + 补缺，不重写 PLAN。
> 原始输出按硬约束截断（单段 ≤200 字符）。

---

## 1. 结论摘要

1. **§1.1 herdr 接入面基本成立**：`herdr api schema` 确实导出 protocol 22 的协议 Schema（唯一计数口径是 `schemas.request.$defs` = **118**，方法 **102**），`EventsSubscribeParams` / `AgentPromptParams` / `AgentReadParams` / `PaneSendKeysParams` / `PaneOutputMatchedEvent` 全部存在；socket 权限 `srw-------` 属实。
2. **一处必须删的事实错误**：`OSC 7501 (Program Status Protocol)` 在 herdr 0.9.5 无任何证据（二进制无 `7501` 串，`herdr --skill`、herdr.dev/llms.txt 均无）。herdr 的状态来自**屏幕检测**（`agent read --source detection`）+ `pane.report_agent` 自报，不是「不抓屏猜」。
3. **一处必须改的事实错误**：claude 会话发现路径 `~/.claude/projects/<slug>/<uuid>.jsonl` 本机实测 **0 文件**；真实 transcript 在 `~/.claude/transcripts/ses_*.jsonl`，索引在 `~/.claude/history.jsonl`。
4. **`herdr agent list` 覆盖面被高估**：它只列出**跑在 herdr pane 里的** agent（本机仅 2 个 pi）；不在 herdr 里启动的 codex/claude 不会出现。不能把它当会话发现的全集。
5. **D1「必须有常驻 hub」应改写为「直连优先、hub 可选」**：keinstn/drover（Flutter，5★）已证明手机可直连 SSH 无需服务端；但 **Web/WASM 端没有 TCP**、**推送需要服务端**，所以 hub 不能取消，只能降级为「按端按需」。
6. **D3「WS 可选」应删**：Go `net/http` 的 js/wasm 实现只走 `fetch`，**没有 WebSocket**；SSE + POST 够用（响应体在支持 `Response.body` 的浏览器上是流式读的）。
7. **Asuka 数字过期**：仓库 2026-10-29 建库 ✅、v0.1.0 于 2026-11-13 发布 ✅，但 star 已 **83**（PLAN 写 22）。
8. **Asuka 底座能力属实**：`net/http` / `secure` / `sqlite` / `notify` / `push`(APNs·FCM·WebPush) / `background` / `periodic` 都在；但 **Linux/Windows 上 `push.Register` 直接失败**（开发机是 Linux，M4 推送必须在 Android/Web 上测）。
9. Q4 漏项明确：附件/图片、模型与权限模式切换、usage/cost、subagent、cwd/worktree 归属、新建会话参数、`kill`（≠interrupt）、归档/删除/重命名。
10. M0 任务书见 §6，可直接开跑。

---

## 2. 事实核对表

| # | PLAN 断言 | 命令 | 实测（截断） | 判定 |
|---|---|---|---|---|
| 1a | protocol 22 | `herdr api schema --output /tmp/hs.json` + python 读 `protocol` | `protocol: 22`；文件 272578 B | ✅ 成立 |
| 1b | 「118 个 Params 定义」 | python 统计 `schemas.request.$defs` 与 `*Params` | request 段 `$defs`=**118**；`*Params` 结尾仅 **78**；其余段 event16/sub_age10/success72；方法 `method.const` = **102** | ⚠️ 数字对、措辞错（不是「Params 定义」；方法数是 102） |
| 1c | 含事件订阅与 agent prompt/read/send-keys | python 查 defs | `EventsSubscribeParams`✅ `AgentPromptParams`✅ `AgentReadParams`✅ `PaneSendKeysParams`✅ `PaneOutputMatchedEvent`✅；另有 `AgentSendKeysParams`/`PaneSendTextParams` | ✅ 成立 |
| 1d | 状态来自 OSC 7501、herdr 不抓屏猜 | `strings ~/.local/bin/herdr \| grep 7501`；`herdr --skill \| grep -i "OSC\|detect"` | 二进制无 `7501`；skill 第196行：`detection: the plain-text bottom-buffer snapshot used for agent detection`；`agent list` 字段有 `screen_detection_skipped` | ❌ 事实错误（见 §5） |
| 2a | `herdr agent list` 给每个 agent 的会话文件路径 | `herdr agent list` | 单 JSON 对象 `{"id":"cli:agent:list","result":{"agents":[...]},"type":"agent_list"}`；本机 **2 个** agent，均 pi，`agent_session.kind="path"`，value=`/home/tar/.pi/agent/sessions/--home-tar-workspace-bili-fm--/2026-11-10T12-32-44-298Z_01a1c572-....jsonl` | ⚠️ 对 pi 成立；但只覆盖 herdr pane 内的 agent |
| 2b | 五态状态 | 同上 + schema enum | 实数据仅见 `idle`/`working`；schema `AgentStatus` enum = idle/working/blocked/done/unknown ✅；注意 `PaneAgentState` **只有 4 态**（无 done） | ✅ 五态定义存在；实数据未观察到 done |
| 2c | 给 cwd / terminal_id / pane_id | 同上 | `cwd`✅ `terminal_id`✅ `pane_id`✅ `workspace_id`/`tab_id` 也有 | ✅ 成立 |
| 3a | `herdr --help` 有 `--machine` | `herdr --help` | `--machine <label-or-id>  Run an API command on a saved SSH machine` | ✅ 成立 |
| 3b | 有 `integration install` | `herdr integration --help` | `install / uninstall / status` | ✅ 成立 |
| 3c | integration 列表含 dsh? | `herdr integration` | 列出 18 项：pi omp claude codex copilot devin droid kimi opencode kilo hermes qodercli qwen letta cursor mastracode antigravity-cli grok。**无 dsh**；PLAN 漏了 `omp` | ❌ dsh 不存在；列表需补 omp |
| 4a | `codex app-server generate-json-schema` | `codex app-server generate-json-schema --out /tmp/cs` | 生成 **322** 个文件（顶层 37 + v1 2 + v2 283），含 `JSONRPCRequest/Response/Error`、`ClientRequest`(oneOf **106**)、`ServerNotification`(oneOf **86**)、`ServerRequest` | ✅ 成立，确是 JSON-RPC 方法定义 |
| 4b | `codex exec --json` | `codex exec --help \| grep -i json` | `--json  Print events to stdout as JSONL` | ✅ 成立 |
| 4c | `codex queue` | `codex queue --help` | `Queue a message for an existing session`，`--thread <UUID\|name> --message <TEXT>` | ✅ 成立 |
| 4d | app-server 有 daemon + remote-control | `codex app-server --help`；`codex remote-control --help` | `app-server daemon/proxy`；`remote-control start/stop/pair`；`~/.codex/app-server-control/app-server-control.sock`（指向 /tmp 的 symlink） | ✅ 成立（路径实际是 `app-server-control/app-server-control.sock`，PLAN 少一级目录） |
| 5a | claude 有 `--output-format/--input-format stream-json` | `claude --help \| grep -i stream-json` | `--output-format <format> ... "stream-json"` / `--input-format <format> ... "stream-json"` / `--include-partial-messages` | ✅ 成立 |
| 5b | claude 有 `--bg` | 同上 | `--bg, --background  Start the session in the background and return immediately. Prints the id that claude attach, logs, stop and rm take` | ✅ 成立 |
| 5c | claude 有 `agents --json` | `claude agents --help`；`claude agents --json --all` | `--json  Print active sessions ... as a JSON array`；实测输出 `[]`（本机无后台会话） | ✅ CLI 成立，数据为空 |
| 5d | claude 有 attach/logs/stop/rm | `claude --help` | `attach <id>` / `logs <id>` / `rm <id>` / `stop\|kill <id>` 均在 | ✅ 成立 |
| 6a | pi 有 `--mode rpc\|json` | `pi --help` | `--mode <mode>  Output mode: text (default), json, or rpc` | ✅ 成立 |
| 6b | pi 有 `--fork/--session/--export` | 同上 | `--fork <path\|id>`✅ `--session <path\|id>`✅ `--export <file> [output]`✅（另有 `--continue`/`--resume`/`--session-id`） | ✅ 成立 |
| 7a | codex 会话 `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` | `head -2 <最新 rollout>` | `{"timestamp":...,"ordinal":0,"type":"session_meta","payload":{"session_id":"01a1c94e-...","cwd":...,"cli_version":...}}`；首两行 type = `session_meta`,`event_msg`；本机 420 个 | ✅ 成立；PLAN 未提 `session_index.jsonl`/`state_5.sqlite`/`thread_history_1.sqlite` |
| 7b | claude `~/.claude/projects/<slug>/<uuid>.jsonl` | `ls ~/.claude/projects/*/*.jsonl`；`find ~/.claude -name '*.jsonl'` | `projects/*/` 下**只有 `memory/` 子目录、0 个 jsonl**；本机仅 2 个 jsonl：`~/.claude/history.jsonl` 与 `~/.claude/transcripts/ses_eaabef5d...jsonl` | ❌ 路径错误（见 §5） |
| 7c | pi `~/.pi/agent/sessions/<slug>/<ts>_<uuid>.jsonl` | `head -2 <最新 pi session>` | 行1 `{"type":"session","version":3,"id":"01a1d839-...","cwd":"/home/tar/workspace/roost"}`；行2 `{"type":"model_change","id":"d91e5613","parentId":null,...}`；本机 3932 个 | ✅ 成立（`parentId` 树形属实） |
| 8 | herdr TUI / core 是两套运行时、agent 不互通 | `which hc`（未装）、herdr.dev 文档 | 本机 `hc` 未安装，无法实测；无本地证据 | ⚠️ 无证据（合理但未验证） |
| — | Go 1.26.3 / gtk4 4.22 / libadwaita 1.9 | `go version`；`pkg-config --modversion gtk4 libadwaita-1` | `go1.26.3`；gtk4 `4.22.4`；libadwaita `1.9.1` | ✅ 成立 |
| — | Asuka v0.1.0 / 建库 2026-10-29 / 22★ | `github.com/egoist/asuka` HTML + releases.atom | 建库 `2026-10-29T17:21:52Z`✅；最新 release `v0.1.0`（2026-11-13）✅；star **83** | ⚠️ 建库与版本对；star 过期（22 → 83） |

**§1.3 表逐格判定**：codex 行 ✅（`app-server-control.sock` 路径需修正、可补 `codex agents`）；claude 行 ❌（会话发现路径错，交互列 ✅）；dsh 行 ⚠️ 无证据（本机无 dsh）；pi 行 ✅；兜底行 ✅（`herdr agent read/send-keys/prompt` 均在 `herdr agent --help` 中）。

---

## 3. 架构质疑

### Q1 · hub 是否必需 —— 直连优先，hub 可选

证据：`keinstn/drover` README —— “Drover connects to a Herdr host **over SSH** and drives the `herdr` CLI — or, for … **there is no server to run** — your phone talks directly to the machine your agents live”（Flutter，本机实测 5★，2026-07-18 建库）。Go 侧 `golang.org/x/crypto/ssh` 纯 Go、无 cgo（事实标准）。

| 维度 | 移动端直连 SSH（drover 式） | 常驻 hub（D1 原案） |
|---|---|---|
| 安全 | 手机侧持有 SSH 私钥（可放 `asuka/sdk/secure`），暴露的是既有 SSH 面；需 host key 校验，多个远端各存一份凭据 | hub 默认只绑 127.0.0.1/Unix socket，但要额外造一条到 hub 的通道（LAN TLS+token / SSH 隧道 / relay）；密钥只留在机器上 |
| 断线 / 离线 | 无中间态，断线即空白；无缓存、无补发 | hub 持有 transcript/事件缓冲，可重连续传、离线补投 |
| 能力上限 | 只能跑「SSH 能跑的命令」；不能常驻 `codex app-server`/`pi --mode rpc` 子进程，不能订阅 herdr 事件，只能轮询 CLI | 可常驻子进程、订阅事件、做 OSC/pane 兜底、多 adapter 共享一份实现 |
| 实现量 | 小：SSH 客户端 + herdr CLI JSON 解析（已有先例） | 大：hub 进程/IPC/认证/事件广播/生命周期 |
| 多机聚合 | 客户端逐台连、逐台管凭据 | 机器级聚合或客户端聚合 hub |
| 推送 | 无 | 唯一能做「谁需要你」推送的位置 |
| Web(WASM) | **不可行**（浏览器无裸 TCP，`net/http` 只是 fetch） | 必需 |

**结论**：PLAN 的 D1「必须有常驻 hub」**保留但改写**为 —— **「直连优先，hub 可选」**：桌面/移动端可直连（SSH 或本地 socket），hub 只在三种场景必需 —— ① Web(WASM) 端（无 TCP）、② 推送（需要服务端发 APNs/FCM）、③ 多机聚合/离线续传。这样 M0 不必先造 hub 才能验证 UI，且与 drover 的既成事实一致。

### Q2 · 传输：SSE + POST 够；WS 在 Web 端不可用

| 事实 | 来源（逐条引原文） |
|---|---|
| Asuka 网络层就是 Go 的 `net/http` | data.md：「Files are Go's `os`, and the network is Go's `net/http`: Asuka adds nothing of its own.」 |
| WASM 端 `net/http` = 浏览器 fetch，跨源要 CORS | data.md：「In a browser, `os` works on the page's file system … `net/http` there is the browser's `fetch`, so **a request to another origin needs that origin's CORS headers**.」 |
| 响应体是**流式**读的（除非浏览器不支持） | `$(go env GOROOT)/src/net/http/roundtrip_js.go`：`body = &streamReader{stream: b.Call("getReader")}`，注释「The body is undefined when the browser does not support streaming response bodies (Firefox)」，否则回退 `arrayReader{arrayPromise: result.Call("arrayBuffer")}` |
| 请求体**不**流式 | 同文件：`body, err := io.ReadAll(req.Body)`，注释「TODO: Stream request body when possible」 |
| **js/wasm 没有 WebSocket** | 同文件只有 fetch 路径；`net` 在 js/wasm 是 `net_fake.go`（假网络）。Go 的 wasm 客户端无法 `Upgrade`/`Hijack` |
| Asuka 平台能用 native 模块补足 | web.md「Native modules」：`ui.Call` 可调宿主原生（Swift/Kotlin/**JS**/Go） |

**判定**：**SSE + POST 够用**。事件流用 `GET /events`（SSE，响应体流式 + 服务端 flush），发消息/审批用 `POST`。风险与最小代价替代：
- 跨源必须由 hub 发 CORS 头（或让 WASM 与 hub 同源）——写进 M0 验收。
- **删掉 D3 的「WS 可选」**：Web 端 Go 侧做不到 WS；真需要 WS 时用 Asuka 的 JS native 模块包一层 `WebSocket`，不要在协议层承诺 WS。
- SSE 需要服务端正确 flush + 心跳（`:` 注释行）防中间设备掐连接；浏览器 HTTP/1.1 同源 6 连接上限对单用户够。
- 读响应体/发请求都要放 goroutine，再 `ui.Post` 回主线程（data.md 明确「Both wait, so do them in a goroutine, and `ui.Post` the result back to the main thread」）。

### Q3 · iOS：前台 SSE、后台靠 APNs，发送方只能是 hub

| 问题 | 事实（device.md / web.md） | PLAN 该怎么写 |
|---|---|---|
| iOS 能否常连/常驻 | 不能。iOS 无后台常驻；`asuka/sdk/periodic` 在 iOS 是 `NSBackgroundActivityScheduler`，**best-effort、不会为任务拉起 app**；Web 上 `periodic` 干脆不存在 | 明确「前台 SSE 实时，后台不保持连接」 |
| 推送谁发 | `asuka/sdk/push`：iOS=APNs、Android=FCM、Web=Web Push；原文：「Send the token to your server, which sends notifications to it; register at each launch」 | **服务端 = hub**（增补一条：hub 需持 APNs `.p8` / FCM 服务账号；hub 离线则无推送） |
| 服务端谁提供 | 自托管本来就意味着「你的 hub 就是服务端」；APNs 发送是 hub→Apple 出站，不需要公网入口；但设备要能反向连到 hub 拿正文（LAN/Tailscale/relay） | 写清拓扑：hub→APNs 出站即可；设备→hub 需要可达路径（M3 的 LAN/SSH/relay） |
| Linux（开发机）能否测推送 | **不能**：device.md 明确 Linux/Windows「`asuka/sdk/push`: None on Linux: not available, not supported」，`Register` 失败 | M4 验收必须在 Android 或 Web 上做；Linux 只测前台 SSE |
| Web 推送前提 | web.md：service worker 只在 **HTTPS 或 localhost** 下运行（`asuka dev` 的 localhost 可以，`--lan` 地址不行） | Web 端推送要 HTTPS；本地 dev 走 localhost |
| 「只在前台刷新」可接受吗 | 可接受作为一期降级：前台 SSE 完成交互；后台/进程被杀时，推送正文（title/body）已足以告知「谁需要你」，点开再拉取 | §2/M4 写明：**前台实时 + 后台推送 + 打开时补拉**；推送只做「提醒 + 跳转」，不做增量同步 |

### Q4 · 能力矩阵漏项

现有 `Cap`：`List/Read/Watch/Send/Interrupt/Approve/Resume/New/Terminal`（注意 §3 里写的是 `Resolve`，与 §1.3 的 `Approve` 命名不一致）。

| 缺项 | 为什么必须有 | 三家证据 |
|---|---|---|
| **附件/图片** | 截图贴给 agent 是核心用法 | claude stream-json 输入有 image content block；codex app-server `InputItem` 支持 image；pi `@files`/图片消息 |
| **模型切换** | 会话里换模型是常态 | claude `--model`；pi `--model`；codex `-c model=` |
| **权限/审批模式切换** | 「批准一次/本会话总是/切换 plan 模式」 | claude `--permission-mode`；codex sandbox/approval policy；pi `--approve`/thinking level |
| **usage / cost / token** | 事件模型已列 `usage`，但 `Cap` 里没有对应能力 | codex app-server 有 token usage 通知；claude stream-json result 带 usage/cost |
| **subagent / 子任务视图** | Alma 的差异点之一；herdr skill 明确 Antigravity/Grok 会「idle 但子任务仍在跑」 | codex `Thread/*` 有 fork/goal；claude 有 Task/subagent |
| **cwd / worktree 归属** | 一个 agent 一个仓；多仓/多 worktree 才能分组 | herdr `cwd`+`worktree.*`；codex `runtime_workspace_roots`；pi session 内 `cwd` |
| **新建会话参数** | `NewOpt` 现在没定义任何字段 | 需要 `{agent, cwd, model, permissionMode, prompt}` 与 `herdr agent start --kind/--pane/-- <args>` 对齐 |
| **Kill / 终止** | `Interrupt`（打断当前 turn）≠ `kill`（结束会话进程） | claude `stop\|kill <id>`；herdr `pane.close`；codex 无直接 kill 但有 `thread/archive`/`delete` |
| **归档 / 删除 / 重命名** | 列表管理必需 | codex `archive/unarchive/delete`；herdr `agent rename`；claude `rm` |
| **队列消息**（可选） | 给 busy 会话排队 | codex `queue --thread --message` |
| **会话搜索 / 全局搜索** | transcript 多了必须有 | 无官方接口，需自建索引 |
| **skills / MCP / slash 命令只读面板** | PLAN 已放在 M5，但 `Cap` 无位 | claude `mcp`/`plugin`；pi `mcp`；codex `mcp`/`plugin`/`features` |
| **`done` 语义校正** | herdr skill：`idle`/`done` 都表示「可输入」，`done` 是客户端 seen 状态，各 client 可能不一致 | 状态模型不要把 `done` 当「任务完成」硬语义 |

命名一致性建议：把 §3 的 `Resolve(choice int)` 与 §1.3 的 `Approve` 统一（例如 `CapApprove` + `Approve(ctx, id, decision)`），并把 `CapWatch` 与事件流的关系写清（Watch 是订阅，不是轮询）。

---

## 4. Q5 · 无证据 / 证据可能过期的断言

| # | PLAN 位置 | 断言 | 核查结果 |
|---|---|---|---|
| 1 | §1.1、§3 | 「状态来自程序自己：**OSC 7501**（Program Status Protocol），herdr 不抓屏猜」 | ❌ 无证据。herdr 二进制无 `7501`；skill 明确有 `detection`（屏幕快照检测）与 `pane.report_agent`（自报 `state`+`source`）两条路。应删 7501，改述为检测+自报 |
| 2 | §1.1 | 「118 个 **Params** 定义」 | ⚠️ 118 = `schemas.request.$defs` 总数（非全为 Params，仅 78 个）；方法数 **102**。数字要改口径 |
| 3 | §1.1 | integration 列表含 `dsh?` | ❌ 0.9.5 无 dsh（18 项里没有）；且 PLAN 漏列 `omp`。agent kinds 列表里也无 dsh |
| 4 | §1.1 | 「`herdr agent list` 直接给每个 agent 的 `agent_session` …」 | ⚠️ 仅覆盖 herdr pane 内的 agent（本机 2 个 pi）；`agent_session.kind` 可为 `path` 或 `id`，不能假定总是文件路径 |
| 5 | §1.1 | 「TUI 与 core 是两套独立运行时，agent 不互通」 | ⚠️ 本机 `hc` 未装，无法实测；只能算合理推测 |
| 6 | §1.2 | Alma 的「Needs input / Working / Done 分组、配对链接+局域网直连+E2E 中继」 | ⚠️ 本轮未核实 Alma 现状（无本地证据，未逐条上网核对 alma.now） |
| 7 | §1.3 | claude 会话发现 = `~/.claude/projects/<slug>/<uuid>.jsonl` | ❌ 本机 0 文件；实际 `~/.claude/transcripts/ses_*.jsonl` + `history.jsonl` |
| 8 | §1.3 | codex 目录列举 `goals_1.sqlite`/`logs_2.sqlite`/`app-server-control.sock` | ⚠️ 成立但路径少一级（`app-server-control/app-server-control.sock` symlink）；还漏了 `session_index.jsonl`、`state_5.sqlite`、`thread_history_1.sqlite`、`queue_1.sqlite` |
| 9 | §1.3 | dsh 全部条目（`$DSH_HOME/sessions`、`dsh web :3080`、`dsh -p`、Cordis 插件） | ⚠️ 本机无 dsh、无 `$DSH_HOME`，**全部无本地证据** |
| 10 | §1.4 | 「Asuka v0.1.0、建库 2026-10-29、**22★**」 | ⚠️ 版本与建库日 ✅；star 现为 **83**（2026-11-14 实测），22 已过期 |
| 11 | §1.4 | 「`asuka/sdk/push`（APNs/FCM）」 | ⚠️ 缺条件：Linux/Windows 上不可用；Web 是 Web Push（`"webpush"`） |
| 12 | §1.4 | 「`asuka/sdk/background` + `periodic`」 | ✅ 存在；但 Web 上 `periodic` 不存在、桌面/iOS 是 best-effort，PLAN 未注明 |
| 13 | §6 | 「herdr TUI 协议标 private（proto 22）」 | ✅ 成立（`herdr status server` 报 `private_protocol: 22`、`endpoint_compatible: yes`） |
| 14 | §7 | 命名撞名排查（corral/drover/yado/aviary…） | ⚠️ 抽查 drover ✅ 确实已占（marcelormendes/keinstn/AVGVSTVS96），其余本轮未复验 |

**Asuka 现状（重点核对）**：`egoist/asuka` —— 建库 **2026-10-29T17:21:52Z**、最新 release **v0.1.0（2026-11-13）**、**83★**、描述 “Write an app once in Go, it renders native UI widgets on macOS, Windows, Linux, iOS, Android and the Web”、`go 1.26.0`、依赖 `purego v0.11.2` + `x/sys`/`x/text`/`x/tools`（无 cgo，与 PLAN 判断一致）。PLAN 写于 2026-11-14，v0.1.0 是**前一天**发布的，所以 §6 风险「v0.1.0 太新」判断成立，但 star 数据已旧。

---

## 5. 建议的 PLAN 修改（原文 → 改为）

| 位置 | 原文 | 改为 |
|---|---|---|
| §1.1 状态来源 | 「状态来自程序自己：**OSC 7501**（Program Status Protocol），herdr 不抓屏猜。一行即可上报：`printf '\e]7501;…'`」 | 「herdr 用两条路拿状态：① 屏幕检测（`herdr agent read --source detection` 的底缓冲快照，`agent list` 有 `screen_detection_skipped` 字段）；② agent 自报（`pane.report_agent` / `pane.report_agent_session`，带 `state`+`source`+`agent_session_path`+`resume_argv`）。**不保证存在 OSC 7501**（0.9.5 未证实），接入以 `agent list`+`agent wait --until` 为准。」 |
| §1.1 计数 | 「protocol 22，**118 个 Params 定义**」 | 「protocol 22；`schemas.request.$defs` **118** 条（其中 78 条以 `Params` 结尾）、方法 **102** 个」 |
| §1.1 integration | 「`herdr integration install pi\|codex\|claude\|dsh?\|kimi\|…`（本机 0.9.5 列表已含 pi / codex / claude / copilot / …）」 | 「0.9.5 的 integration 为 **18 项**：pi omp claude codex copilot devin droid kimi opencode kilo hermes qodercli qwen letta cursor mastracode antigravity-cli grok。**不含 dsh**（dsh 只能走 generic pane 兜底）」 |
| §1.1 agent list | 「`herdr agent list` 直接给每个 agent 的 `agent_session`（本机实测 pi 会话给的是 session jsonl 的绝对路径）、`agent_status`…」 | 补一句：「**只覆盖跑在 herdr pane 里的 agent**（本机仅 2 个 pi）；不在 herdr 里启动的 codex/claude 不会出现，会话发现必须另有文件扫描。`agent_session.kind` 可能是 `path` 也可能是 `id`。另：`PaneAgentState` 只有 idle/working/blocked/unknown 四态，`done` 是客户端 seen 语义（skill 明确各 client 可能不一致）。」 |
| §1.3 claude 行 | `~/.claude/projects/<slug>/<uuid>.jsonl` | 「本机 2.1.270 实测：`~/.claude/projects/*/` 下**只有 `memory/`，无 jsonl**；transcript 实际在 `~/.claude/transcripts/ses_*.jsonl`，会话索引在 `~/.claude/history.jsonl`（`sessionId`+`project`+`display`+`timestamp`）。适配器必须**运行时探测多候选路径**（含 `CLAUDE_CONFIG_DIR`），不能写死 `projects/<slug>/<uuid>.jsonl`。」 |
| §1.3 codex 行 | 「另有 `goals_1.sqlite`、`logs_2.sqlite`、`app-server-control.sock`」 | 「另有 `goals_1.sqlite`、`logs_2.sqlite`、`queue_1.sqlite`、`state_5.sqlite`、`thread_history_1.sqlite`、`session_index.jsonl`、`app-server-control/app-server-control.sock`（symlink 到 /tmp）；root CLI 补 `codex agents`（命令中心，浏览/切换会话）」 |
| §1.4 Asuka | 「Asuka v0.1.0，建库 2026-10-29，**22★**」 | 「Asuka **v0.1.0（2026-11-13 发布）**，建库 2026-10-29，**83★**（2026-11-14 实测），`go 1.26.0`，无 cgo 依赖（purego）」 |
| §1.4 底座 | 「`asuka/sdk/notify` + `push`（APNs/FCM）」 | 「`push` 在三端分别是 APNs / FCM / **Web Push**；**Linux 与 Windows 上 `push.Register` 失败**（开发机 Linux 无法测推送）。`periodic` 在 Web 上不存在、在桌面/iOS 是 best-effort（不会为任务拉起 app）。」 |
| §2 D1 | 「必须有常驻 hub」 | 「**直连优先、hub 可选**：桌面/移动可经 SSH 或本地 socket 直连；hub 仅在 ① Web(WASM) 端（浏览器无 TCP）② 推送（需服务端发 APNs/FCM）③ 多机聚合/离线续传 时必需。参考 drover（Flutter 直连 SSH、无服务端）。」 |
| §2 D3 | 「传输 = JSON-RPC 2.0 + 事件流（SSE 优先，**WS 可选**）」 | 「JSON-RPC 2.0 + 事件流：**SSE（GET /events）优先 + POST**；**Web 端不提供 WS**（Go 的 js/wasm `net/http` 只有 fetch，无 Upgrade），确有需要时用 Asuka JS native 模块包 `WebSocket`。WASM 跨源需 hub 发 CORS 头。」 |
| §2 D6 | 安全条目 | 补一条：「iOS 推送由 hub 发 APNs，需 APNs `.p8`/FCM 服务账号；推送只承载提醒与跳转，正文靠回连拉取。」 |
| §3 Cap | `CapList…CapTerminal` + `Resolve(choice int)` | 补 `CapAttach/A CapKill/CapUsage/CapRename/CapArchive/CapModel/CapPermission/CapAttachFile`；把 `Resolve` 统一为 `Approve(ctx, id, Decision)`（decision 含 allow-once/allow-session/deny/plan），与 §1.3 的 `Approve` 对齐 |
| §3 NewOpt | （未定义） | 定义为 `NewOpt{Agent, Cwd, Model, PermissionMode, Prompt, Worktree}`，并对齐 `herdr agent start --kind/--pane/-- <args>` |
| §5 布局 | 无 claude 多路径说明 | `internal/agent/claude/discover.go` 增加「多候选路径 + `history.jsonl` 索引回退」的显式职责 |

---

## 6. M0 任务书草案（≤40 行）

**目标**：只读 hub + Asuka 双端显示，一天到两天可验证；不写任何 agent 交互。

1. **范围**：`cmd/roostd`（`roostd sessions --json`）、`internal/proto`（统一 `Session`/`Event`）、`internal/herdr`（`agent list` 解析）、`internal/agent/{codex,claude,pi}`（只读解析）、`app/`（Asuka：列表 + transcript）。不做 Send/Approve/New/hub 网络层。
2. **统一 JSON**（`internal/proto`）：`Session{ID, Agent, Title, Cwd, Path, UpdatedAt, Status}`；`Status ∈ {idle, working, blocked, done, unknown}`；未知一律 `unknown`，不瞎猜。
3. **发现策略（关键，按 §2/§5 修正）**：
   - herdr：`herdr agent list` → 取 `agents[].agent / agent_session.{kind,value} / agent_status / cwd`；**只当补充**，不当全集。
   - codex：扫 `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`，读第 1 行 `session_meta.payload`（`session_id/cwd/timestamp`）。
   - claude：**多候选** —— `~/.claude/projects/**/*.jsonl` → `~/.claude/transcripts/*.jsonl` → `~/.claude/history.jsonl` 索引；找到第一个非空即用，并打印用了哪条路径。
   - pi：`~/.pi/agent/sessions/<slug>/<ts>_<uuid>.jsonl`，读第 1 行 `session`。
   - `dsh`：未装 → 输出 `capability_probe: {dsh: {installed:false}}`，不报错。
4. **transcript 只读**：每家一个 `Transcript(path, sinceLine) ([]Event, nextLine)`，输出统一事件（至少 `user_message/assistant_text/tool_call/status_change`）。
5. **验收命令（逐条给预期）**：
   - `go build ./...` → 退出码 0，无输出。
   - `go run ./cmd/roostd sessions --json | jq -S '.[0]'` → 至少 1 条，含键 `id agent title cwd path status`；`status` ∈ 五态。
   - `go run ./cmd/roostd sessions --json | jq 'group_by(.agent)|map({agent:.[0].agent,n:length})'` → 至少覆盖 `pi`；`codex/claude` 视本机历史非空。
   - `go run ./cmd/roostd transcript --agent pi --id <id> --json | jq -c '.[0]'` → 首事件 `type` 非空，行数 ≤ 原文件行数。
   - `go test ./internal/agent/... ./internal/herdr/...` → `ok`，含「claude 多路径探测」与「空目录不 panic」两个用例。
   - `asuka dev` → 桌面窗口列出会话；点一条显示 transcript（截图）。
   - `asuka dev --platform web` → `http://localhost:8790/` 同列表同 transcript（截图）；若走跨源则 hub 必须带 CORS 头（M0 先同源规避）。
6. **硬性**：真实数据、不 mock；每家发现失败要打印「用了哪条路径/为什么失败」；`dsh` 无证据就写无证据；不碰 Send/推送/网络（M0 不出 hub 端口）。
7. **交付**：`docs/M0.md`（命令 → 实测输出）+ 两张 `asuka dev` / `dev --platform web` 截图 + 一份「claude 路径探测结论」。

---

*报告完 · 未 commit，工作树保持脏态（`docs/REVIEW.md` 为新增未跟踪文件）。*
