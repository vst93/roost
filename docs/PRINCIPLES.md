# roost · 无感原则（D0，最高优先级）

> 用户定的产品底线：**roost 是一个"不打扰"的观察与遥控层**。装上、用上、关掉，都不应该让人感觉到它改动了什么。
> 任何实现与之冲突时，**以本文件为准**；宁可少一个功能，也不许偷偷改变用户的环境。

## 一句话判据

> 把 roost 卸载/关掉之后，用户的 agent、终端、配置、网络应当**与从没装过 roost 完全一致**。

## 八条硬规则

1. **不改配置**
   不写、不改、不备份式地动：`~/.codex/config.toml`、`~/.claude/*`、`~/.pi/*`、`~/.hermes/*`、`~/.config/herdr/*`、shell rc（`.bashrc`/`.zshrc`）、git config。
   不安装 herdr integration / 不注册 MCP / 不改 PATH。唯一允许写的目录是 roost 自己的 `~/.config/roost/`（仅 token）。

2. **不代理**
   绝不向 agent 子进程注入 `http_proxy` / `https_proxy` / `ALL_PROXY`，不改 DNS，不接管流量。
   开发期拉 Go 模块时的代理只加在**单条命令前缀**上，不进代码、不进用户环境。

3. **不替换二进制**
   不写 wrapper、不做 PATH shim、不 alias。`--codex-bin` 这类开关**只作为测试钩子存在**，不出现在默认路径、不出现在 UI、不写进文档的常规用法。

4. **不改行为参数**
   不默认追加会改变 agent 安全边界或模型选择的参数：`--skip-git-repo-check`、`--dangerously-*`、`--yolo`、`-c model=…`、`-c model_provider=…`、`--full-auto` 等。
   agent 用**用户自己的配置**跑。它若因自身规则拒绝，就把原文错误呈现给用户，由用户决定，roost 不"帮忙绕过"。
   （`--json` / `--format stream-json` 这类**只影响输出格式**的参数可以加。）

5. **只读优先**
   状态库与会话文件一律只读打开（`mode=ro` / 不写）；不改 mtime、不建索引、不缓存到用户目录。
   写只发生在用户点「发送」时，且写的是**该 agent 自己的会话**。

6. **不接管终端**
   不向用户正在使用的 pane 注入按键、不抢焦点、不改变布局、不开/关 workspace。
   发消息优先走结构化通道（jsonl / `exec --json` / rpc）；herdr pane 只在**用户明确选择该 pane** 时用 `agent prompt`。

7. **不常驻、不自启**
   客户端可以**只读直接使用**（桌面直读、Web 连 hub），不需要任何后台进程。
   `roostd serve` 是用户显式启动的可选进程：不装 systemd/launchd、不开机自启、不偷偷起轮询。

8. **可退出、可解释**
   关掉 roost，一切照旧：不留 lock、不留子进程（进程组必须收干净）、不删文件。
   UI 必须能回答两个问题：**「这条会话是外部会话吗？」**（只读/可写）与**「我现在走的是哪条通道？」**（state.db / exec / pane / hub）。

9. **不碰别人的数据库（2026-11-14 用户追加，硬规则）**
   不读 `~/.hermes/state.db`，也不读任何 agent 的私有库/内部表结构——**没有例外、没有"只读回退"**。
   只能通过该 agent 官方提供的服务接口（Hermes：`hermes serve` 的 REST + `/api/ws`；Codex：`codex app-server`；pi：`--mode rpc`）。
   服务没起或没配置时，**不许静默降级**：直接告诉用户"连不上"，并给出启动/连接引导（一条可复制的命令 + 测试连接按钮）。
   理由：DB 是内部实现，升级即碎；而且审批、clarify、中断、流式增量只存在于运行时接口。

## 落地检查（每个 adapter / 每轮 spec 必带）

| # | 检查 | 反例（不许出现） |
|---|---|---|
| 1 | 写用户目录？ | 往 `~/.codex` 写配置、往 `~/.hermes` 建表 |
| 2 | 注入环境变量？ | `cmd.Env = append(os.Environ(), "http_proxy=…")` |
| 3 | 默认加行为参数？ | 无条件 `--skip-git-repo-check`、`-c model=…` |
| 4 | 需要用户改配置才能用？ | "先在 config.toml 里加 provider" |
| 5 | 向活跃 pane 注入？ | 对 `focused=true` 的 pane `send-keys` |
| 6 | 常驻/自启？ | 客户端启动即拉一个 daemon |
| 7 | 能干净退出？ | 留子进程、留锁文件 |
| 8 | 通道可见？ | UI 不告诉用户消息会发到哪 |
| 9 | 读了别人的库？ | 打开 `~/.hermes/state.db`、解析别人的 SQLite 表 |

## 已知的不合规点（待修）

- `internal/agent/hermes/db.go`：整条直读 `state.db` 的路径**必须删除**（不是不用，是删掉），改为 REST+WS。
- `internal/agent/codex/exec.go`：**无条件**传 `--skip-git-repo-check`（违反规则 4）。改法：默认不传；只有用户显式 `--allow-non-git` 才传，否则把 codex 的原始拒绝错误透出。
- 应用层目前没有「外部会话」标记与二次确认（违反规则 8 的可解释性）。计划：`source=feishu/gui` 的活跃会话标灰 + 发送前确认。
- herdr 发消息尚未实现；实现时必须遵守规则 6（只对用户明确选择的 pane、且优先结构化通道）。
