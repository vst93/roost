# Roost · 无感原则（D0，最高优先级）

> 用户定的产品底线：**Roost 是一个"不打扰"的观察与遥控层**。装上、用上、关掉，都不应该让人感觉到它改动了什么。
> 任何实现与之冲突时，**以本文件为准**；宁可少一个功能，也不许偷偷改变用户的环境。

2026-11-17 按 [产品定位](POSITIONING.md) 同步：默认 Hermes、Herdr TUI / core 双接入，
只观察与遥控已有运行时，不托管 agent。本文撤销早期允许读取 agent 数据库或启动 agent 的表述。

## 一句话判据

> 把 Roost 卸载/关掉之后，用户的 agent、终端、配置、网络应当**与从没装过 Roost 完全一致**。

结构性判据：**生产源码不得启动 agent 二进制，Roost 的进程树里也不得出现 agent 二进制。**
版本探测、会话新建或续接都不能成为例外；Hermes 与 Herdr 服务由用户独立运行。
唯一允许的进程启动是用户显式要求的服务管理与自更新（`roostd service ...`、`roostd update`、远端 `/v1/server/update`、
桌面端打开已下载更新），这些路径只涉及服务管理器（systemctl / launchctl / schtasks）和 Roost 自身二进制。

## 八条硬规则

1. **不改配置**
   不写、不改、不备份式地动：`~/.codex/config.toml`、`~/.claude/*`、`~/.pi/*`、`~/.hermes/*`、`~/.config/herdr/*`、shell rc（`.bashrc`/`.zshrc`）、git config。
   不安装 Herdr integration / 不注册 MCP / 不改 PATH。Roost 自己的数据只写 `~/.config/roost/`（设置、凭据、`roostd.json` 配置，权限 0600）；不把凭据写入仓库或日志。
   例外只是用户显式运行 `roostd service install` 时写入的服务单元文件（systemd unit / launchd plist / Windows 计划任务）与 `roostd update` 替换自身二进制；不涉及任何 agent 的配置。

2. **不代理**
   不启动 agent 子进程，不向任何子进程注入 `http_proxy` / `https_proxy` / `ALL_PROXY`，不改 DNS、不接管流量。
   开发期拉 Go 模块时的代理只加在**单条命令前缀**上，不进代码、不进用户环境。

3. **不替换二进制**
   不写 wrapper、不做 PATH shim、不 alias；不提供通过二进制路径开关启动 agent 的旁路。

4. **不改行为参数**
   不改变已有运行时的安全边界或模型选择，不代加 `--skip-git-repo-check`、`--dangerously-*`、`--yolo`、`-c model=…`、`-c model_provider=…`、`--full-auto` 等参数。
   agent 由用户按自己的配置运行；服务若因自身规则拒绝，就把原文错误呈现给用户，由用户决定。
   Herdr CLI 回退可以使用 `--json` 这类纯输出格式参数，但这不授权启动 agent。
   **例外（2026-12-30 用户明确要求）**：Tasks 在 Roost 自建的任务 worktree 中无人值守地启动 Agent，必须在启动时为
   对应 Agent 加免授权参数（如 Claude Code 的 `--dangerously-skip-permissions` 与跳过首次工作区信任对话框所需的
   `CLAUDE_CODE_SANDBOXED=1`、Codex 的 `--dangerously-bypass-approvals-and-sandbox`、Hermes/Gemini 的 `--yolo`、
   Pi 的 `--approve`），避免被权限对话框卡住。该例外只作用于 `internal/tasks/herdr.go` 的 Tasks 启动路径，
   不改变其他页面的遥控/只读边界。

5. **不读数据库，只读历史**
   不读任何 agent 的私有数据库或内部表，包括 `~/.hermes/state.db`；没有只读数据库回退。
   Codex / Claude / pi 直连只读 transcript，jsonl 不改内容或 mtime、不建索引。ACP 只连接用户显式配置的本地 ACP 适配器套接字，不启动 Agent，实时请求只在当前连接内处理。
   Hermes 的读取与交互走用户已运行服务的官方 REST + JSON-RPC WS；其他 agent 的回复走用户显式选择的已有 Herdr pane。
   服务不可用或能力不足时，明确给出状态与连接引导，不静默改读数据库、不自动切换发送通道。

6. **不接管终端**
   后台读取不抢焦点或改变工作区布局。用户点击历史记录的「继续对话」时，允许请正在运行的本地 Herdr 聚焦同一会话，或在新 workspace 使用 Agent 的原生恢复参数。
   Herdr 回复必须由用户显式选择已有 pane，并硬校验 workspace，再经 Herdr 自己的 `agent.prompt` / `send-keys` 遥控；不自动挑选目标或在能力缺失时转发。

7. **不隐式常驻、不自启**
   客户端可以**只读直接使用**（桌面直读、Web 连 hub），不需要任何后台进程。
   `roostd serve` 只在用户显式启动时运行；`roostd service install` 也是用户显式命令，用于注册后台服务与开机自启，
   `roostd service disable` 关掉自启、`uninstall` 删除；绝不静默安装或自启，也不起轮询。
   `roostd` 不自动检查更新：只有 `roostd update` 或带 token 的远端显式调用 `POST /v1/server/update` 才会升级并重启。

8. **可退出、可解释**
   关掉 Roost，一切照旧：不留 lock 或 Roost 启动的子进程，不删除用户会话文件，不停止用户独立运行的服务。
   UI 标清**通道、是否可写、是否离线**；通道可以是 Hermes 官方接口、Herdr pane、只读历史或 hub，不再展示数据库 / agent exec 为可用路径。
   composer 与 New session 等入口由能力位决定。历史记录的「继续对话」明确交给本地 Herdr。

**Tasks 执行器的显式例外（2026-12-30 用户要求）**：Tasks 至少支持 pi、codex、claude、dsh 和通用 ACP 协议 Agent。
pi/codex/claude 仍经 Herdr 启动；dsh 与通用 ACP Agent 由 `internal/tasks/acp_agent.go` 通过 ACP 协议运行
（dsh 启动 `dsh --profile acp`，`acp` 用 `agent_args` 指定命令或 `unix:<socket>`）。这是 Tasks 模块对 rule 10
的显式例外，只作用于用户为任务显式配置的 Agent，不用于观察或聊天页面。

## 落地检查（每个 adapter / 每轮 spec 必带）

| # | 检查 | 反例（不许出现） |
|---|---|---|
| 1 | 写用户目录？ | 往 `~/.codex` 写配置、往 `~/.hermes` 建表 |
| 2 | 注入环境变量？ | 向子进程环境追加 `http_proxy=…` |
| 3 | 默认加行为参数？ | 无条件 `--skip-git-repo-check`、`-c model=…` |
| 4 | 需要用户改配置才能用？ | "先在 config.toml 里加 provider" |
| 5 | 目标明确且 workspace 已校验？ | 未显式选择 pane 或 workspace 不符仍发送 |
| 6 | 常驻/自启？ | 客户端启动即拉一个 daemon；没跑 `roostd service install` 就注册自启 |
| 7 | 能干净退出？ | 留子进程、留锁文件 |
| 8 | 通道可见？ | UI 不告诉用户消息会发到哪 |
| 9 | 读了别人的库？ | 打开 `~/.hermes/state.db`、解析别人的 SQLite 表 |
| 10 | 启动了 agent？ | Roost 执行 agent 二进制，包括版本探测、新建与续接 |

## 验证范围与待验项

[D0 源码检查](../internal/d0/d0_test.go)把上面十行变成跑得起来的判据，扫描 `cmd/`、
`internal/`、`scripts/`、`tools/` 下全部非测试 Go 文件（只解析标识符与字符串字面量，不解析注释）：

- 规则 1：碰磁盘的只有 Roost 自己的 store、入口、配置（`~/.config/roost/roostd.json`）、服务单元与本地脚本（`wantWriters` 白名单逐文件登记），且不得命名别人的配置目录；
- 规则 2：不许 `os.Setenv`/`Unsetenv`，也不许出现任何 `*_proxy` 字样；
- 规则 4：不许硬编码改变 agent 行为的旗标，Hermes 的 `yolo` 字段只允许在透传调用者选择的那个文件里出现；
- 规则 5：不许导入 sqlite，也不许出现那个数据库文件名；唯一例外是 `internal/tasks/`——Tasks 模块把自己的队列存在自有目录下的 `tasks.db` 里（`docs/TASKS.md` ADR-4），不是任何 agent 的数据库；
- 规则 10：除 `internal/service/`（systemctl / launchctl / schtasks / 自身重启）、`internal/app/update_assets.go`（打开已下载更新）与历史探测的 `exec.LookPath` 外，不许 `exec.Command`、`os.StartProcess` 或 `syscall.Exec` 等进程启动调用。`internal/tasks/git.go` 只允许启动 `git`（Tasks 模块显式启用时才运行，见 docs/TASKS.md ADR-4）；hooks 仅运行用户在任务空间里显式配置的 setup/verify/cleanup 命令（`internal/tasks/hooks.go`）。桌面端内置任务服务以 `roost --tasks-daemon` 重启自身后台进程（`internal/service/localdaemon_*.go`，仅本机回环端口，随「任务」开关/关窗策略启停）。

每条规则都用故意违规的样例验过会红（见 `docs/evidence/R23-d0-selfcheck/`）。

源码检查的已知边界：它看不见「同一个 map 键被赋成 `true`」这类值层面的问题，
也覆盖不到 `docs/` 下的脚本；这些仍需评审。旧版另有 `process_linux_test.go`
的 Linux 进程树检查，随 mygo 重写删除，**当前不存在**，不要把它当成已验能力。

文档里写死的数字同样会腐烂：README 曾写「runs 80 tests」而实测已是 364。现在
`TestREADMEStatesTheRealTestCount` 每次 `go test ./...` 都会统计实际测试数与包数，与 README
那句里的两个数字逐项比对，不符即红并给出应当写入的值——数字不再靠人记得更新。
它只看这一句（`runs N tests (M counting subtests) across K packages`），
别的数字仍需评审核对。

文档里点名的测试同样要真的存在：这条门检查 README 与 `docs/**.md` 中所有反引号包裹的
test 名字都能在源码里找到。它刚上线就抓到一句写错的引用——一个边写边编的名字，被引用
的测试从来没有存在过。

验收证据与缺口见 `docs/ACCEPTANCE.md` 与 [legacy 验收清单](legacy/M131-R25.md#实施与验收状态2026-11-17)。
Herdr Core 独立接入尚未对真实 `hc` 验收；本地隔离 Hermes smoke、Herdr TUI prompt 与真窗口仍需复跑。
已撤销的数据库直读、Codex 自建进程与执行参数开关不属于待恢复功能。
