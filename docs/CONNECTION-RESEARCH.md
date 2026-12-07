# 连接稳定性调研与审计（本地 / SSH 远端）

> 2026-12-08 · 对应目标「调研 Agent 工具的本地与远端交互逻辑，打磨 roost 的连接与加载策略」
> 本文分两部分：**§1 参考实现**（读了哪些代码、它们怎么保活/超时/重连）、**§2 roost 现状审计**（每一处具体文件与行号）。
> §2 的每一条都会在后续任务里变成一条可断言的测试；没有证据的结论不写。

---

## 1. 参考实现

### 1.1 T3 Code（`pingdotgg/t3code`，本地 clone 到 `/tmp/t3code` 读代码）

读的路径：`packages/client-runtime/src/rpc/session.ts`、`packages/client-runtime/src/connection/supervisor.ts`、
`packages/client-runtime/src/connection/wakeups.ts`、`packages/ssh/src/tunnel.ts`。

| 主题 | 它的做法 | 出处 |
| --- | --- | --- |
| 探活 | 客户端每 5s 发一帧 `{"_tag":"Ping"}`，但**只在空闲时发**（有入站帧就跳过）。超时计时**只在真的发出过 Ping 之后才武装**，避免后台标签页被浏览器节流后误判。 | `session.ts:67-70`, `session.ts:87-130` |
| 静默 socket | 超时判据取 `max(最后入站 + pingTimeout, 首帧发出 + 探活窗口)`；一旦超时，报 "stopped responding for Ns"，而不是笼统的 "disconnected"。 | `session.ts:98-121`, `session.ts:389-391` |
| 打开超时 | socket 建连 15s；一次连接建立整体 15s（冷启动大库可能更慢，所以不轻易掉线）。 | `session.ts:66`, `supervisor.ts:62-63` |
| 静默检测 | 探活仍无回音 500ms 后，用**另一条新请求**去问同一个 host：host 答了而 socket 沉默 ⇒ socket 已死。远端阈值 2500ms（丢一个包不该判死），本地 3s 快速探测。 | `supervisor.ts:68-76`, `supervisor.ts:88-92` |
| 挂起恢复 | 移动端恢复时先探测；socket 150ms 不答就**并行**连一个新连接，谁先答用谁（死 socket 没有 close 事件，等超时要好几秒）。 | `supervisor.ts:74-79` |
| 退避 | `ceiling = min(300s, 1s * 2^(n+1))`，实际延时 `ceiling/2 + ceiling/2 * random` —— **半抖动**。退避在"应用回到前台/网络变化"时重置，30s 内成功过也重置。 | `supervisor.ts:53-55`, `supervisor.ts:233-236`, `supervisor.ts:1654-1661` |
| 唤醒源 | 区分 `application-active` / `-probe` / `-long` / `focused` / `credentials-changed` / `network-changed`，只有部分唤醒触发重新订阅，避免每次切窗口都全量重列。 | `wakeups.ts` |
| SSH 隧道 | 用系统 `ssh`，`ServerAliveInterval=15` + `ServerAliveCountMax=3`；`ControlMaster` 复用已认证连接，转发用 `ExitOnForwardFailure=yes`；就绪用 HTTP 探测 + 超时，不靠"进程还活着"。 | `tunnel.ts:1600-1620`, `tunnel.ts:1450-1490` |
| 慢路由 | 失败过的路由按 60s 起、翻倍到 30 分钟才再试；网络变化才提前解除。好路由连不上则冷却 5 分钟，防止抖动来回切。 | `supervisor.ts:96-101` |

要点：**"连接对象活着"不等于"链路可用"**。它用「应用层 Ping + 独立的 host 探测」两层来判断，并且把
"死 socket" 与 "host 不答" 分成两种不同的用户可读错误。

### 1.2 Amp（ampcode.com，读了 `/manual` 与 `/news` 的公开说明）

- 远端形态是「orb」：把 agent 跑在远端机器上，客户端连的是**远端进程**而不是本地转发端口；
  `Remotely start agents anywhere you can run 'amp'`（news，2026-07-03）说明它的远端入口与本地入口是同一条命令。
- `Agents in Orbs`（2026-06-30）与 `Putting an Agent in an Orb`（2026-07-02）强调远端机器是 headless 的，
  交互全靠客户端把事件流读出来。
- `Read Bigger Threads`（2026-06-30）说明线程可以任意长——**分页读历史、不整段重读**是它的前提，
  这与 roost 目前"刷新=重读整段尾部"的做法形成对比。
- 它没有公开传输细节（闭源），所以这里只取可验证的产品行为：**远端与本地走同一套交互契约**、
  **长历史靠分页**、**会话在远端持续存活，客户端断开不终止会话**。

### 1.3 结论（对本产品的含义）

1. 必须有一层**应用层探活**，否则 SSH channel / WebSocket 静默死亡后读操作会永久阻塞（roost 现状见 §2.1）。
2. 探活失败要能区分"链路死"与"远端忙"，否则 UI 只能显示笼统的断开。
3. 退避要带抖动、成功要重置，否则重连风暴与"断一次就慢 30s"同时存在。
4. 历史必须分页增量读，刷新不能退化成整段重读。
5. 远端与本地共用同一条加载路径，否则两边的体验会分叉。

---

## 2. roost 现状审计

审计范围：`internal/relay`、`internal/client`、`internal/adapter/{hermes,herdrtui,herdrcore}`、`internal/app`。
每条给出**文件:行号**、**现象**、**用户可见后果**。

### 2.1 致命：deadline 是空实现，静默死亡会永久挂住

| 位置 | 代码 | 后果 |
| --- | --- | --- |
| `internal/relay/ssh.go:151-153` | `sshChannelConn.SetDeadline/SetReadDeadline/SetWriteDeadline` 全部 `return nil` | 调用方（`herdrtui` 的 `pool.callOn`、`terminalControl.write`）以为设了超时，实际没有。SSH 半开（NAT 超时、笔记本休眠、服务端重启）时 `readLine` 永久阻塞，UI 一直转圈。 |
| `internal/relay/relay.go:509-511` | `rpcStreamConn` 同上 | 走 relay HTTP 的 herdr 请求同样无法超时。 |
| `internal/adapter/herdrtui/herdrtui.go:326` | `_ = c.SetDeadline(dl)` 依赖上面的实现 | 30s 的 `DefaultTimeout` 在 SSH/relay 路径上**完全不生效**。 |
| `internal/adapter/herdrtui/terminal_control.go:65` / `:81` | 握手设 deadline、成功后 `SetDeadline(time.Time{})` 清掉 | 握手超时有效，**之后的 drain 循环（`terminal_control.go:117` `readTerminalFrame(c.conn)`）没有任何读超时**。终端流静默死亡后 `drain` 永远不返回，`close()` 里 `<-c.done` 会一起挂住。 |
| `internal/adapter/hermes/ws.go:284` | `w.c.Read(context.Background())` | 读循环用 `context.Background()`，没有取消、没有读超时；Hermes WS 静默死亡时 `readLoop` 不返回，`w.closed` 不关闭，`conn()` 一直返回这个死连接，之后每个 `call` 只能等各自的 ctx（30s）才失败。 |

> 这一组就是"本地会话也会一直挂着"的最直接原因：本地 herdr 走 unix socket 有真实 deadline，
> 一旦切到 SSH/relay 传输，同样的代码路径失去超时能力。

### 2.2 探活缺失

| 位置 | 现象 |
| --- | --- |
| `internal/adapter/hermes/ws.go`（全文） | 没有任何 ping/keepalive。`coder/websocket` 的 `Read` 不会自己发 ping，服务端或中间设备 30–60s 空闲断链后 roost 无从感知。 |
| `internal/relay/relay.go:238` `handleBinaryStream` | 两条 `io.Copy` 之后 `select` 等 `r.Context().Done()` 或任一方向结束；没有 ping、没有空闲超时。隧道两端任意一侧半开时，HTTP 层不会回收。 |
| `internal/adapter/herdrtui/herdrtui.go:178` `pool` | 池里最多 4 条连接，**无空闲上限、无存活检查**。放回去的连接可能早就被对端关了，下次取出来直接写失败，再靠 `isTransportBreak` 兜底重试一次。 |
| `internal/adapter/herdrtui/watch.go:41-...` | `Watch` 每次重连都重新 `List` 一遍再订阅，但没有"订阅是否还活着"的独立判断，只能靠读错误。 |

### 2.3 重连与状态

| 位置 | 现象 | 后果 |
| --- | --- | --- |
| `internal/client/client.go:135-158` `run` | 退避 `1s → 2s → … → 30s`，**纯倍增、无抖动**；而且 `backoff` 只在 `run` 开始时初始化，**成功连上后从不重置**。 | 一个跑了几小时的来源，只要断过一次，之后每次重连都固定等 30s；同时多来源同时断开会同相位重试（重连风暴）。 |
| `internal/client/client.go:246-260` | 连接活着时每 5s 做一次 `refresh`（全量 `List`）。 | 远端每次 5s 一次全量列表请求，SSH 上叠加延迟；与"分页增量"的方向相反。 |
| `internal/client/client.go:269-306` `fail` | 失败后把状态设为 `StateError` 并清空该来源的 live status/usage；**但不清 `backoff`、不区分"链路断"与"远端忙"**。 | UI 只能显示一个错误串；重连期间用户看到的是"错误"而不是"重连中"。 |
| `internal/client/client.go:38-44` | 状态只有 `connecting/connected/error/…`。 | 没有 `reconnecting` 这一档，用户无法区分"正在重连"与"已经放弃"。 |
| `internal/client/client.go:766` `refresh` | 刷新成功后只重置 `State/Err`。 | 退避不因"其实通了"而复位（同 2.3 第一条）。 |

### 2.4 加载策略（打开/切换会话）

| 位置 | 现象 | 后果 |
| --- | --- | --- |
| `internal/app/app.go:582-645` `load` | 每次 `load` 读 `TranscriptPage(ctx, k, "", 200)`，即**永远从尾部读 200 条**。 | 打开会话总是重新拉一整页；远端 + 长历史时首屏慢。 |
| `internal/app/app.go:592` | `context.WithTimeout(a.ctx, 30*time.Second)` | 一次首屏最坏等 30s，期间 `a.loading` 为真，界面停在加载态。 |
| `internal/app/app.go:622-630` | 已有更早历史时用 `mergeTranscriptSnapshot` 合并 | 合并本身没问题，但**每次刷新都会走一遍全量合并**（O(n) 且分配新切片），长会话里是每 5s 一次。 |
| `internal/app/app.go:594`, `internal/app/view.go:1963` 等后台读 | 后台读 + `a.update` 回 UI 线程 | 方向是对的；但**没有并发上限**，快速连续切换会话会同时起飞多个 30s 请求（旧请求靠 `loadSeq` 丢弃结果，却不取消网络 I/O —— 只有 `loadCancel` 会取消，而它只保存最后一个）。 |
| `internal/app/terminal.go:112-190` `readTerminal` | 终端首屏同样 20s 超时 + 全量读屏幕 | 远端终端切换比本地明显慢。 |

### 2.5 终端输入路径

| 位置 | 现象 |
| --- | --- |
| `internal/adapter/herdrtui/panes.go:89` `SendTerminalBytes` | 控制流没就绪时直接返回 `Unavailable`，**不排队**（对比 `terminal_control.go` 里 `pending` 队列只用于输出）。 |
| `internal/adapter/herdrtui/terminal_control.go:224` `write` | 每次写 2s 写超时是好的；但 `healthy()` 之后若对端已死，写会阻塞到 2s 才失败，这期间的按键全部丢失。 |
| `internal/app/terminal.go:451` `submitTerminalInput` | 输入提交是 `go func` + 20s ctx，用户看到的是"发送中"而不是回显。 |

---

## 3. 修复顺序（与任务列表对应）

1. **传输层 deadline/探活**（§2.1、§2.2）：让"静默死亡"在有限时间内变成错误。
2. **重连与状态**（§2.3）：抖动退避、成功重置、`reconnecting` 状态。
3. **加载策略**（§2.4）：取消旧请求、增量合并、首屏预览。
4. **终端输入**（§2.5）：未就绪时排队而不是丢弃。

每条修复都配一个可注入延迟/静默/半开连接的假传输层测试，断言"有限时间内返回错误"而不是"挂住"。
