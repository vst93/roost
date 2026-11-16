# roost · 产品定位

2026-11-17 用户定稿。本文件优先于 README / PLAN 中的早期架构草案。
R1 已定稿定位；以下 §1–§3 是持续有效的产品边界，实施与验收状态另见文末。

## 1. 一句话

**roost = Alma 那样的桌面客户端，但默认接 Hermes，并且照旧双接 herdr（TUI + core）。**
只做「看 + 回」，**不托管任何 agent**；桌面、Web、移动端沿用同一定位。

对标 [Alma](https://alma.now)（herdr 的 GUI client）：把 agent 的 transcript 渲成 chat，
按 Needs you / Working / Done 分组，随时切回真实终端，多机可用。

## 2. 三条边界

1. **默认 Agent = Hermes**。完整交互面（发消息 / 审批 / clarify / 中断 / 事件订阅 /
   远端 Token 与账号密码双认证）建在 Hermes 官方 REST + JSON-RPC WS 服务接口上。
   服务由用户独立运行，roost 负责连接；CLI 未指定 `--agent` 时默认接 Hermes。
2. **herdr 照旧双接入**。Herdr TUI socket 与 herdr-core（OpenRPC）是两个独立运行时，
   两个都接。pane 里的 agent **可看可回**，经 herdr 自己的 `agent.prompt` / `send-keys`
   遥控已有运行时；必须由用户显式选择目标 pane，并硬校验 workspace。
3. **不自己代理、不接管 agent 进程**。删除 roost 自己拉起 `codex exec` 的整条路径。
   其他 agent（codex / claude / pi）的直接接入只做**只读历史渲染**；要回复这些 agent，
   就经 herdr 写到 pane 里正在运行的那个。保留 Codex 的 `List` / `Read` / `Expand`，
   不再提供直接 `Send` / `Resume` / `New`。pi 目前没有原生适配器，仅经 herdr 接入；
   这里规定接入边界，不承诺新增适配器。

## 3. D0 的结构性判据

D0「观察与遥控层，不是宿主」必须有可验证的形式：

> **roost 的进程树里不应该出现任何 agent 二进制。**

R2 在 `internal/d0/` 落地源码与 Linux 真实进程树两层检查：源码不存在启动 agent
二进制的 exec 调用，roost 的真实进程树中也没有 agent 二进制。只读历史和通过 Hermes /
herdr 官方接口遥控已有运行时符合这一边界。

[D0 无感原则](PRINCIPLES.md) 的硬线继续有效：不改 agent / herdr 配置、不读 agent 数据库、
jsonl 只读且不改 mtime、不注入代理、不替换二进制、不常驻自启；`roostd serve` 由用户显式启动。
早期文档中允许 roost 启动 agent 子进程的描述不再适用。

## 实施与验收状态（2026-11-17）

[R1](M107-R1.md) 已将契约落库；[R2](M108-R2.md) 已删除 Codex 自建进程路径、
收敛只读能力并加入 D0 检查；[R3](M109-R3.md) 已按能力位禁用只读通道的新建入口。
这些交付不等于全部实机验收通过，定位收口前继续暂停新功能。

- **Hermes**：[R4](M110-R4.md) 已隔离验收探针，实机仍停在依赖准备；send / search /
  interrupt 尚未完成本次定位验收。不重做已交付的远端 Token / 账号密码认证。
- **herdr**：[R5](M111-R5.md) 真 TUI socket 的 list / read 已通过；prompt 缺独立测试目标，
  尚未发送；herdr-core 尚未实机验收。双接入是产品边界，不能据此宣称两套运行时均已验过。
- **UI 与 D0**：R3 行为检查已通过，真窗口仍待主线复核；R2 真实进程树检查仅覆盖
  Linux Codex hub，源码检查覆盖全部生产 Go 代码。
