# SSH 连接验证记录

> 2026-12-08 · 对应目标「调研 Agent 工具的本地与远端交互逻辑，打磨连接与加载策略」
> 环境：本机真实 `sshd`（OpenSSH 10.3，端口 2222，独立 host key 与 authorized_keys），
> 通过 `relay.DialSSHStdio`（纯 Go SSH + `direct-streamlocal@openssh.com`）连到远端 unix socket。
> 不是 mock：除远端的 herdr 形状服务外，走的是产品代码的完整传输路径。

## 复现方式

```bash
# 1. 一台只用于验证的 sshd，独立端口与密钥，不影响系统 sshd
mkdir -p /tmp/roost-ssh-verify && cd /tmp/roost-ssh-verify
ssh-keygen -q -t ed25519 -f hostkey -N ''
cp ~/.ssh/id_rsa.pub authorized_keys && chmod 600 authorized_keys
cat > sshd_config <<'EOF'
Port 2222
ListenAddress 127.0.0.1
HostKey /tmp/roost-ssh-verify/hostkey
AuthorizedKeysFile /tmp/roost-ssh-verify/authorized_keys
PubkeyAuthentication yes
PasswordAuthentication no
UsePAM no
StrictModes no
AllowStreamLocalForwarding yes
LogLevel VERBOSE
EOF
/usr/sbin/sshd -f sshd_config -E sshd.log
# host key 必须先被接受，否则 roost 会正确拒绝（knownhosts: key is unknown）
ssh-keyscan -p 2222 -t ed25519 127.0.0.1 >> ~/.ssh/known_hosts

# 2. 跑验证
cd /home/tar/workspace/roost && go run scripts/sshverify.go
```

## 结果

```
roost · real SSH verification
transport: relay.DialSSHStdio (pure-Go SSH, direct-streamlocal) -> unix socket

ok    1. open a session over SSH                         44ms
ok    2. stream a reply over SSH                        346ms
ok    3. a dropped SSH link reconnects                  1.438s
ok    4. a silent link is detected, not hung          10.037s
ok    5. terminal input typed before the stream is ready     38ms

every step passed
```

逐条对照目标里要求的四项：

| 项 | 观测 |
| --- | --- |
| 打开会话 | `List` 33–56ms、`TranscriptPage` <1ms（1 个 pane，2 条事件）。这是 SSH 往返的真实延迟，不是本地 socket。 |
| 流式输出 | 12 帧流式回复经同一 SSH 连接读回，用时 346ms（帧间隔 25ms）。 |
| 断网重连 | 杀掉对端所有已建立连接后，客户端进入 `reconnecting`，**1.44s** 后回到 `connected` 并能继续读 transcript。退避从最短间隔重来（不是 30s）。 |
| 终端输入 | 控制流尚未建立时连打 `ls\r`，**38µs** 内全部被接受（排队），流打开后按顺序经 SSH 送达。 |
| 静默链路 | 对端接受连接后不再应答：**10.0s** 报 `i/o timeout`，不是永久挂住，也不是等满 30s 请求预算。 |

## 修复前后的对比（同一台 sshd、同一份 harness）

修复前的关键差别都在 `docs/CONNECTION-RESEARCH.md` §2 有行号：

- 静默链路：`sshChannelConn.SetDeadline` 是空实现，`pool.callOn` 的 `SetDeadline` 不起作用，
  请求会一直挂到进程结束（不是 30s，也不是 10s）。现在 10s 报错。
- 断线重连：退避只在 `run` 开始时初始化，成功连上后从不重置，所以断过一次之后每次重连都固定等
  30s。现在从 1s 起、带抖动，实测 1.44s 恢复。
- 终端输入：控制流未就绪时 `SendTerminalBytes` 直接返回 `Unavailable`，第一个按键就丢。现在排队。
- Hermes WS：`readLoop` 用 `context.Background()` 读，静默死亡永不返回；现在有读超时并把原因带出来。

## 未验证的部分（如实记录）

- **relay HTTP/WebSocket 传输**：`/v1/stream` 的 ping 探活有单测（`TestRelayStreamEndsWhenThePeerStopsAnswering`、
  `TestPingStreamClosesOnlyASilentPeer`），但**没有**对着一个真实 `roostd` + 真实远端跑过。
  本次 SSH 验证走的是 `direct-streamlocal`，不经过 relay 进程。
- **Hermes over SSH**：Hermes 的 WS 读超时只有单测（`TestSilentGatewayEndsTheReadLoop`），
  没有对着真实 Hermes 服务端跑过。
- **真实 herdr**：验证里的远端服务是 herdr 形状的 fixture（`pane.list` / `workspace.list` /
  `tab.list` / `pane.read` / terminal-control 协议 v22 的握手与帧），不是真的 herdr 进程。
  这样做的原因是可控（能注入静默与断链），代价是 herdr 自身的行为差异不在本次覆盖内。

## 已知问题（本次未修，与连接无关）

`internal/app` 里 `TestSidebarModesOpenShellAndPreserveAgentChat` 在基线上就失败：
从终端切回 Chat 时 transcript 的滚动位置被重置（`rows=2/0`）。原因是 `chat-pane-body` 用
`Hidden()` 隐藏时子节点仍然执行，列表在不可见的 pane 上被重新布局到顶部。
这与本次的连接目标无关，已在本文记录，未在本次修复。
