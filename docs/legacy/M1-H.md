# M1-H · Hermes 发消息（headless 通道，实现记录）

> 日期：2026-11-14 · 范围：`hermes chat -q … --format stream-json` 子进程驱动 → `roostd send`（续接 / 新建）
> 依据：`docs/HERMES.md` §1.3、`docs/M0-H.md` §7（下一轮计划）
> 本文件是**实现轮**记录：每条结论后面都跟着真实命令与真实输出；未实测的条目明确标注「源码读得」。
> 未提交任何 commit（工作树故意留脏：`git status --porcelain` 见 §4.0）。

---

## 0. 硬约束逐条对照

| 约束 | 落实情况 |
|---|---|
| 不许 `git commit` / `git push` | 未执行。`HEAD` 仍是 `900a564 feat(m0-h): read-only Hermes adapter…`，改动全部留在工作树（§4.0） |
| 验证不复用/不打断用户会话 | 只用 `--new` 在 `/tmp/roost-probe` 起探针会话（`local-2e6d…9791`、`local-57b4…a0bc`、`local-21f2…7b9`、`local-0c64…a432`），后续 `--id` 也只指向这些探针会话。用户 `source=feishu` 的会话**一次都没被 resume** |
| 提示词极短 | 探针提示词只有 `reply with exactly: OK` / `reply with exactly: AGAIN` / `count slowly from 1 to 300…`（超时用例） |
| 不全盘扫描 / 不启 GUI / 不长连接 | 只读 `~/workspace/roost`、`~/.hermes/state.db`（`mode=ro`）、`~/.hermes/hermes-agent` 的少量源码文件（用于解释协议与并发，grep 限定目录）。无 GUI、无截图、无 WebSocket |
| `CGO_ENABLED=0` 必须编过 | 通过（§4.1）。写侧只多用了 `os/exec` + `syscall`，没有新增依赖，`go.mod` 未变 |
| 拉包逐条加代理前缀 | 本轮**没有拉任何包**（`go.mod`/`go.sum` 未变），因此没有用到代理前缀 |
| 不问问题：最小实现 + 写明怎么判断对错/回退 | 见 §7 |

---

## 1. 先实测：真实可用的命令组合与帧协议

### 1.1 `hermes chat --help` 里真正存在的 flag（原文摘录）

```
-q, --query QUERY     Query to run. … combined with --oneshot or -Q, or on a non-TTY,
                      it answers and exits.
--query-file PATH     Read the single query from a file … ('-' reads stdin).
--oneshot             With -q/--query-file: answer the query and exit … Implied on
                      non-TTY stdio and by -Q/--quiet.
-Q, --quiet           … Only output the final response and session info.
--format {text,stream-json}
                      … 'stream-json' emits newline-delimited JSON events (JSONL),
                      implies --quiet, and cannot be combined with --tui.
--resume, -r SESSION_ID   Resume a previous session by ID (shown on exit), or 'latest'
--in DIR              Change into DIR before starting or resuming …
--source SOURCE       Session source tag for filtering (default: cli). Use
                      'tool' for third-party integrations that should not
                      appear in user session lists.
```

最后一段 help 原文直接给了本轮的结论：**`tool` 就是官方给「第三方集成」准备的标签**（§1.3）。

**没有 `--new`**：新建 = 不传 `--resume`。`--format stream-json` 必须配 `-q/--query-file`（否则退出码 2）。

### 1.2 帧是**逐行 JSON（JSONL）**，不是 SSE

`--format stream-json` 的 stdout 每行一个 JSON 对象，无 `data:` 前缀、无空行分隔。协议在源码里写得很清楚
（`hermes_cli/stream_json.py` 的 docstring，v0.23.1）：

```
system/init → text 增量 / tool_use / tool_result → 一条终结 result（退出码、最终文本、token 统计）
```

实测一次全新会话（`hermes chat -q "reply with exactly: OK" --format stream-json --source tool --in /tmp/roost-probe`，
耗时 14.6 s，退出码 0），stdout 只有 3 行：

| # | 真实帧（脱敏、截断到 300 字符内） |
|---|---|
| 1 | `{"type": "system", "subtype": "init", "model": "", "session_id": "", "timestamp": 1794631530449}` |
| 2 | `{"type": "text", "text": "OK", "timestamp": 1794631534813}` |
| 3 | `{"type": "result", "session_id": "local-2e6d…9791", "exit_code": 0, "text": "OK", "tokens": {"input": 13987, "output": 2, "total": 13989, "cache_read": 1024, "cache_write": 0}, "duration_ms": 12160, "timestamp": …}` |

结论（都是实测，不是推测）：

| 问题 | 实测答案 |
|---|---|
| 逐行 JSON 还是 SSE | **JSONL**，一行一帧，`timestamp` 是 epoch **毫秒** |
| 有没有 session id | 有，但**只在终结 `result` 帧**（`system/init` 的 `session_id` 是空串，因为它写在 gateway 分配 id 之前）。另有一条 stderr 契约：`session_id: <id>` |
| 有没有「最终结果」帧 | 有，`type=result`：`session_id` / `exit_code` / `text` / `tokens{input,output,total,cache_read,cache_write}` / `duration_ms`，失败时多一个 `error` 字段 |
| 有没有错误帧 | 没有独立的 `error` 帧类型；错误走**同一个 `result` 帧**的 `error` 字段 + 非 0 `exit_code`。源码里另有 `type=error` 分支，本轮没触发（适配器两种都处理） |
| 文本是整段还是增量 | **增量**：同一次回复可以是多帧。`reply with exactly: AGAIN` 实测切成 `"AG"` + `"AIN"` 两帧 → 消费方必须拼接 |
| 未知帧怎么办 | 源码只发 5 种；适配器对未建模的 `type` **忽略**（不 panic、不丢整轮），对**非 JSON 行**也忽略（见坑 1） |
| `tool_use`/`tool_result` | 存在（源码 `on_tool_progress`）：`{"type":"tool_use","name":…,"input":{…}}` / `{"type":"tool_result","name":…,"output":…,"is_error":…}`，本轮短提示词没触发工具，靠 fake 脚本覆盖 |

### 1.3 `--source roost` 在这台 gateway 上**被拒绝**（这是本轮最重要的实测）

```
$ hermes chat -q "reply with exactly: OK" --format stream-json --source roost --in /tmp/roost-probe
{"type": "system", "subtype": "init", "model": "", "session_id": "", "timestamp": 1794631497812}
{"type": "result", "session_id": "", "exit_code": 1, "text": "", "tokens": {"input": 0, …}, "duration_ms": 294, "error": "Gateway does not support source 'roost'", …}
stderr: Error: Gateway does not support source 'roost'
EXIT=1            # 294 ms，未发生任何模型调用
```

原因（源码读得）：`hermes_cli/gateway_chat.py` 用 gateway `runtime.describe` 的 `session_create.sources` 校验，
而 `gateway/session_policy.py:86` 的创建面只有
`{'cli','tui','gui','acp','tool','oneshot'}` —— 没有任何自定义标签的位置。

**所以规格里写的 `--source roost` 不能原样用。真实可用组合（实测）**：

```
新建： hermes chat --query=<text> --format stream-json --source tool --in <dir>      # 退出码 0
续接： hermes chat --query=<text> --format stream-json --resume <id>               # 退出码 0，不带 --source
```

`--source tool` 是 gateway 自己的「第三方集成」标签，落库 `sessions.source='tool'`（实测：
`local-57b4…a0bc|tool|2`）。适配器的做法：**先按请求的标签（默认 `roost`）跑，只有被 gateway 以
「does not support source」拒掉（且该次尝试没有任何模型输出）时，才降级到 `tool`、再降级到不带 `--source`**。
拒绝发生在建模之前（294 ms、`input/output` token 全 0），所以重试不会重复消耗一次模型回合；被拒那次
的帧被缓冲丢弃，不会漏进 `--stream` 输出。`--source roost` 实测端到端成功（§4.7）。

### 1.4 `--resume` 与 `--source` 互斥（Herme 侧硬拒）

```
$ hermes chat -q "reply with exactly: AGAIN" --format stream-json --resume local-2e6d…9791 --source roost
{"type": "result", "session_id": "", "exit_code": 2, "text": "", …,
 "error": "Resume retains gateway session policy; creation overrides are unsupported on resume. --source differs from this session's launch: resume without it, or start a new session to use it."}
EXIT=2            # 76 ms，未发生模型调用
```

因此规格里 `--resume <id> … --source roost` 这种组合本身不成立；适配器在 resume 分支**永不**传 `--source`
（`TestSendResumeNeverPassesSource` 断言 argv 里没有 `--source`，单测覆盖）。

### 1.5 退出码与 `--oneshot` 的关系

| 退出码 | 实测/源码 | 含义 |
|---|---|---|
| 0 | 实测（probe2/probe4、全部 roostd 成功用例） | 一轮完成 |
| 1 | 实测（probe1 源标签被拒、`--resume does-not-exist`） | 后端/gateway 错误；`result.error` 有原文 |
| 2 | 实测（probe3 resume+source） | 参数/协议类拒绝（`--format stream-json` 缺 `-q`、resume 策略冲突等） |
| 3 | 源码读得（`gateway_chat_view.py:465 _detach`） | 一次性运行需要人（审批/确认）而无人可问；stream-json 下也会补一条 `result`（`exit_code:3`） |

`--oneshot`：**不需要传**。`-q` 在 stdio 非 TTY 时自动等价于一次性；`--format stream-json` 本身还隐含 `--quiet`。
实测显式加 `--oneshot`（probe4）与不加（probe2 的续接等价路径）帧结构、退出码完全一致，所以 roost 不传它，
而是把子进程 stdin 设成 `/dev/null`（`exec.Cmd` 默认），保证 `isatty(stdin)==false` → 一定走一次性分支。

### 1.6 并发：`--resume` 一个已存在会话会不会在 Hermes 侧打架（只读判断，未试探活跃会话）

只读证据（`~/.hermes/state.db` + 源码），没有对用户会话做任何试探：

| 证据 | 内容 |
|---|---|
| `state.db` 有表 `session_turn_leases(conversation_id PRIMARY KEY, holder, acquired_at, expires_at)`，当前 **0 行** | 跨进程「同一会话一次只许一个 turn」的租约 |
| `agent/turn_facade_lease.py:26-27` | `LEASE_TTL_SECONDS = 300.0`、`LEASE_WAIT_SECONDS = 1800.0` |
| 同上 `:323` 与 `:347` | holder 形如 `pid=<pid>…:turn=<id>:platform=…`；取不到租约就**等待**（最多 1800 s），并打印「⏳ Another Hermes process is using this session; waiting…」 |
| `hermes_state_messages.py:258-266` | 写 transcript 时若租约属于别人 → `SessionTurnLeaseLostError`（拒绝写入，不会互相覆盖） |
| `hermes_state.py:143-158` | 持有者**本地 PID 已死** → 立刻回收租约（不必等 TTL） |

结论：两个并发 `--resume` **不会损坏 transcript**，但第二个会**排队等待**（最长 30 分钟），且两条用户消息会
按顺序落进同一个会话——如果那条会话是用户正在用的（feishu/tui），roost 的 turn 会插进用户的对话里，
用户侧也会看到我们的提示词。所以：**roost 只 resume 自己发起的会话**（`--new` 建的，source=tool），
对活跃的用户会话只读不写。另一个实际收益：超时时我们**杀进程组**，Hermes 会因 PID 已死立即回收租约，
不会让会话被锁 5 分钟（§4.5 前后 `session_turn_leases` 仍为 0 行）。

---

## 2. 交付物

```
internal/agent/hermes/frame.go       Frame 类型 + ParseFrame + Event 归一化（帧解析单独一个文件）
internal/agent/hermes/chat.go        Send：子进程驱动 / 进程组击杀 / 超时 / source 阶梯 / session id 三条回查路径
internal/agent/hermes/testdata/fake-hermes   #!/bin/sh 假 hermes：按提示词选场景，printf 出预设 JSONL 帧
internal/agent/hermes/chat_test.go   12 个用例（含 5 个规格指定场景）
internal/agent/hermes/hermes_test.go TestCapabilities 更新为 M1-H 契约（写侧三位必须声明，未实现位必须不声明）
internal/agent/agent.go              Adapter 加 Send；SendRequest/SendResult；Cap 位不变（CapSend/CapResume/CapNew 复用）
internal/proto/proto.go              SendEvent + Tokens + EventTurnResult/EventError（写侧唯一真源）
internal/agent/hermes/discover.go    Capabilities() 声明 send,resume,new（watch/interrupt/approve/kill 仍不声明）
internal/agent/hermes/db.go          Adapter.BinPath（测试注入）+ 包注释更新为「读 + 写，写只走官方 CLI」
cmd/roostd/main.go                   send 子命令 + usage 更新
```

能力位与接口：`CapSend`/`CapResume`/`CapNew` 本来就定义在 `agent.Cap` 里（M0 预留），本轮**只有**
`hermes.Adapter.Capabilities()` 真的声明它们；`CapWatch/CapInterrupt/CapApprove/CapKill/CapRename/CapAttach`
继续不声明（这条被 `TestCapabilities` + `TestCapabilitiesDeclareWriteSurface` 双向钉住）。

---

## 3. 实现要点（为什么这么写）

1. **帧解析独立**：`frame.go` 只有 `ParseFrame([]byte) (Frame, bool)` 与 `Frame.Event(seq)`。
   非 JSON 行 / 空行 / 无 `type` 的对象 → `ok=false`（当噪声，不报错）；`type` 未建模 → `ok=true` 但
   `Event` 返回 `false`（**忽略**，整轮不失败）。`Frame.Raw` 保留原始行，方便以后 `--stream` 原样透传。
2. **子进程**：`exec.CommandContext` + `SysProcAttr{Setpgid:true}` + `cmd.Cancel = kill(-pid, SIGKILL)` +
   `WaitDelay=5s`。超时/取消/回调出错都杀**整个进程组**（Hermes 会 fork worker，只杀 leader 会留下孤儿占租约）。
3. **stdin = /dev/null**：保证非 TTY → Hermes 走一次性分支（不传 `--oneshot`，见 §1.5）。
4. **`--query=<text>`** 而不是 `-q <text>`：argparse 对 `-q --foo` 这种「值以 `-` 开头」会当成选项报错；
   `--query=` 形式实测安全（`hermes chat --query="--dash-leading" … --resume nosuch` 正常走到「会话不存在」）。
5. **session id 三条路径**（`SendResult.SessionFrom` 明示用了哪条，CLI 打到 stderr）：
   `result` 帧 → stderr `session_id:` 行 → `state.db` 回查（`cwd` 相同且 `started_at >= 本轮开始-2s`，按活动/开始时间倒序）。
   第三条只在 `--new` 且前两条都空时使用，回查用 `context.WithoutCancel`（超时后仍能查）。
6. **错误信息**：`*ChatError{ExitCode, Reason, Stderr, TimedOut}`，`Error()` 形如
   `hermes: chat exited 1: <result.error> (stderr: …)`，超时形如
   `hermes: chat timed out: no answer within 1s; the process group was killed`。
7. **CLI 双保险校验**：`--id`/`--new` 互斥、`--cwd` 仅 `--new`、`--text` 必填，flag 层先报错（不开库），
   adapter 层 `validateSendRequest` 再报一次（库调用方也拦得住，单测直接测 adapter 层）。
8. **输出三种**：默认打印最终文本；`--json` 打印事件数组（一条 JSON 数组，含 `session_meta`/`assistant_text`/
   `tool_call`/`tool_result`/`result`）；`--stream` 边到边打 JSONL，一行一个归一化事件（`frame` 字段保留原生帧名）。
   两者都给时 `--stream` 生效。新会话 id 一律额外打到 stderr：`session_id: <id> (via frame|stderr|state.db)`。
9. **重试与流式共存**：`--stream` 时，建模前的帧（`system/init`）先**持着不吐**，直到第一个非 `system` 帧出现
   且它不是「源标签被拒」的 `result` 帧；一旦确认被拒，持有的帧全丢、不向调用方输出，再换标签重跑。
   这样 `--stream --new` 永远不会出现「两条 result」或「被拒尝试的 init 帧」（§4.9）。

---

## 4. 验收（逐条真跑，原样输出）

### 4.0 工作树留脏（未提交）

```
$ git status --porcelain
 M cmd/roostd/main.go
 M internal/agent/agent.go
 M internal/agent/hermes/db.go
 M internal/agent/hermes/discover.go
 M internal/agent/hermes/hermes_test.go
 M internal/proto/proto.go
?? docs/M1-H.md
?? internal/agent/hermes/chat.go
?? internal/agent/hermes/chat_test.go
?? internal/agent/hermes/frame.go
?? internal/agent/hermes/testdata/
$ git log --oneline -1
900a564 feat(m0-h): read-only Hermes adapter (sessions / transcript / search)
```

### 4.1 门禁

```
$ go build ./...                     → exit=0
$ CGO_ENABLED=0 go build ./...       → exit=0
$ go vet ./...                       → exit=0
$ go test -count=1 ./...             → exit=0
?   	github.com/vst93/roost/cmd/roostd	[no test files]
?   	github.com/vst93/roost/internal/agent	[no test files]
ok  	github.com/vst93/roost/internal/agent/hermes	0.831s
?   	github.com/vst93/roost/internal/proto	[no test files]

$ go test -count=1 -v ./internal/agent/hermes/ | grep -c '^--- PASS'
21                                   ← 顶层用例数（含子用例共 30+）
```

### 4.2 新建会话并拿到 id（真模型，`/tmp/roost-probe` 一次性探针）

```
$ go run ./cmd/roostd send --agent hermes --new --cwd /tmp/roost-probe \
      --text "reply with exactly: OK" --json
[{"seq":0,"type":"session_meta","frame":"system","timestamp":"2026-11-14T05:05:26.313Z"},
 {"seq":1,"type":"assistant_text","frame":"text","text":"OK","timestamp":"2026-11-14T05:05:31.187Z"},
 {"seq":2,"type":"result","frame":"result","session_id":"local-0c64e296912581be5799f2ecb5ceb4e79d43458e7a90354f999551279b56a432",
  "text":"OK","exit_code":0,"tokens":{"input":13987,"output":2,"total":13989,"cache_read":13824,"cache_write":0},
  "duration_ms":7034,"timestamp":"2026-11-14T05:05:33.347Z"}]
stderr: session_id: local-0c64…a432 (via frame)
EXIT=0        # 10.9 s（含被拒的 --source roost 那次 ~0.3 s 重试）
```

（下面的 JSON 数组为可读性折行，实际是**一行**输出。）

### 4.3 同一会话再发一次，`state.db` 消息数 +2

```
$ sqlite3 'file:/home/tar/.hermes/state.db?mode=ro' \
  "SELECT message_count, (SELECT count(*) FROM messages WHERE session_id='local-0c64…a432') FROM sessions WHERE id='local-0c64…a432';"
2|2          ← 发送前

$ go run ./cmd/roostd send --agent hermes --id local-0c64…a432 --text "reply with exactly: AGAIN" --json
[{"seq":0,"type":"session_meta","frame":"system","timestamp":"2026-11-14T05:05:46.577Z"},
 {"seq":1,"type":"assistant_text","frame":"text","text":"AG","timestamp":"2026-11-14T05:05:50.81Z"},
 {"seq":2,"type":"assistant_text","frame":"text","text":"AIN","timestamp":"2026-11-14T05:05:50.811Z"},
 {"seq":3,"type":"result","frame":"result","session_id":"local-0c64…a432","text":"AGAIN","exit_code":0,
  "tokens":{"input":27987,"output":5,"total":27992,"cache_read":27648,"cache_write":0},"duration_ms":4506,
  "timestamp":"2026-11-14T05:05:51.083Z"}]
stderr: session_id: local-0c64…a432 (via frame)
EXIT=0

$ … 同一条 SQL 再跑一次
4|4          ← 发送后（+2）

$ … "SELECT id, role, substr(content,1,40) FROM messages WHERE session_id='local-0c64…a432' ORDER BY id;"
345603|user|reply with exactly: OK
345604|assistant|OK
345605|user|reply with exactly: AGAIN
345606|assistant|AGAIN
```

### 4.4 `--id` 与 `--new` 互斥 / `--cwd` 只对 `--new`

```
$ go run ./cmd/roostd send --agent hermes --id local-x --new --text hi
roostd: send: --id and --new are mutually exclusive
exit status 1
EXIT=1

$ go run ./cmd/roostd send --agent hermes --id local-x --cwd /tmp --text hi
roostd: send: --cwd only applies to --new
exit status 1
EXIT=1
```

（adapter 层同样拦：`TestSendValidation` 四条用例全绿。）

### 4.5 超时：返回明确错误 + 无残留子进程

fake 脚本 sleep（`--hermes-bin` 注入，不碰模型）：

```
$ pgrep -x hermes
1139948
1141638
$ go run ./cmd/roostd send --agent hermes --new --text slow \
      --hermes-bin ./internal/agent/hermes/testdata/fake-hermes --timeout 1s --json
roostd: hermes: chat timed out: no answer within 1s; the process group was killed
exit status 1
EXIT=1        # 1.45 s
$ pgrep -x hermes
1139948
1141638        ← 前后一致
```

真 hermes + 慢提示词（同样只动 `/tmp/roost-probe`）：

```
$ pgrep -x hermes before: [1139948 1141638 ]
$ go run ./cmd/roostd send --agent hermes --new --cwd /tmp/roost-probe \
      --text "count slowly from 1 to 300, one number per line" --timeout 1s --json
roostd: hermes: chat timed out: no answer within 1s; the process group was killed
exit status 1
EXIT=1        # 1.99 s
$ pgrep -x hermes after:  [1139948 1141638 ]        ← 前后一致
$ ps -eo pid,args | grep -F hermes | grep -F roost-probe | grep -v grep | wc -l
0                                                   ← 无孤儿 worker
$ sqlite3 'file:…?mode=ro' "SELECT count(*) FROM session_turn_leases;"
0                                                   ← 租约已被回收（PID 已死即回收）
```

副作用核对：这次被杀的新会话**没有**在 `state.db` 留下半截行
（`SELECT … WHERE cwd='/tmp/roost-probe'` 只有两条正常探针会话），`session_turn_leases` 仍 0 行。

### 4.6 `--stream`（真模型，同一探针会话）

```
$ go run ./cmd/roostd send --agent hermes --id local-2e6d…9791 --text "reply with exactly: OK" --stream
{"seq":0,"type":"session_meta","frame":"system","timestamp":"2026-11-14T04:56:18.545Z"}
{"seq":1,"type":"assistant_text","frame":"text","text":"OK","timestamp":"2026-11-14T04:56:27.939Z"}
{"seq":2,"type":"result","frame":"result","session_id":"local-2e6d…9791","text":"OK","exit_code":0,"tokens":{"input":42000,"output":7,"total":42007,"cache_read":41472,"cache_write":0},"duration_ms":9634,…}
stderr: session_id: local-2e6d…9791 (via frame)
EXIT=0        # 13.2 s；会话消息数 4 → 6
```

### 4.7 `--source roost` 端到端（被拒 → 自动降级 → 成功）

```
$ go run ./cmd/roostd send --agent hermes --new --cwd /tmp/roost-probe --source roost \
      --text "reply with exactly: OK" --json
[{"seq":0,"type":"session_meta",…},{"seq":1,"type":"assistant_text","frame":"text","text":"OK",…},
 {"seq":2,"type":"result","frame":"result","session_id":"local-57b47202b75a19e1d581e684171375af1cdea68a89704383fe7d7919d276a0bc","text":"OK","exit_code":0,…}]
stderr: session_id: local-57b4…a0bc (via frame)
EXIT=0        # 22.1 s（= 0.3 s 被拒 + 21.8 s 真回合）

$ sqlite3 … "SELECT id, source, message_count, datetime(started_at,'unixepoch') FROM sessions WHERE cwd='/tmp/roost-probe' ORDER BY started_at DESC LIMIT 3;"
local-57b4…a0bc|tool|2|2026-11-14 04:56:44     ← 降级到 tool 后落的库
local-2e6d…9791|tool|6|2026-11-14 04:54:19
local-d9be…ef15|tool|4|2026-11-14 04:45:30
```

### 4.8 不存在的会话 id（错误可读）

```
$ go run ./cmd/roostd send --agent hermes --id does-not-exist --text "reply with exactly: OK" --json
session_id: does-not-exist (via request)
roostd: hermes: chat exited 1: No session found matching 'does-not-exist'. Use 'hermes sessions list' to see available sessions, or pass -c <name> --create-if-missing to start a new session with that title.
exit status 1
EXIT=1
```

### 4.9 `--stream` + `--new`（被拒那次不得漏帧）

这条是回归点：默认 `--source roost` 会先被拒一次，如果被拒那次的 `system/init` 帧被实时打出来，
`--stream` 的消费方就会看到「两条 result」。实测只有被接受那次的 3 帧：

```
$ go run ./cmd/roostd send --agent hermes --new --cwd /tmp/roost-probe --text "reply with exactly: OK" --stream
{"seq":0,"type":"session_meta","frame":"system","timestamp":"2026-11-14T05:01:25.766Z"}
{"seq":1,"type":"assistant_text","frame":"text","text":"OK","timestamp":"2026-11-14T05:01:35.439Z"}
{"seq":2,"type":"result","frame":"result","session_id":"local-21f2…7b9","text":"OK","exit_code":0,…}
stderr: session_id: local-21f2…7b9 (via frame)
EXIT=0        # 22.6 s（含被拒重试）
```

### 4.10 CLI 形态（fake 驱动，验证三种输出与 flag 优先级）

```
$ roostd send --agent hermes --new --text ok --hermes-bin ./internal/agent/hermes/testdata/fake-hermes --stream --json
{"seq":0,"type":"session_meta","frame":"system","text":"fake-model",…}      ← --stream 胜出，一行一帧
{"seq":1,"type":"assistant_text","frame":"text","text":"O",…}
{"seq":2,"type":"assistant_text","frame":"text","text":"K",…}
{"seq":3,"type":"tool_call","frame":"tool_use","text":"{\"cmd\": \"echo hi\"}","tool_name":"shell",…}
{"seq":4,"type":"tool_result","frame":"tool_result","text":"hi","tool_name":"shell",…}
{"seq":5,"type":"result","frame":"result","session_id":"fake-session-1","text":"OK","exit_code":0,…}
stderr: session_id: fake-session-1 (via frame)
EXIT=0

$ roostd send --agent hermes --new --text ok --hermes-bin …/fake-hermes        # 默认文本模式
stderr: session_id: fake-session-1 (via frame)
OK
EXIT=0
```

---

## 5. 单测（不碰真模型）

`internal/agent/hermes/chat_test.go`，驱动方式两种都覆盖：`Adapter.BinPath` 注入（主要）与 `PATH` 前置
（`TestSendFindsHermesOnPath` 把 fake 脚本软链成 `hermes`）。fake 脚本按**提示词**选场景，和真二进制的调用方式一致。

| 用例 | 覆盖规格项 | 断言要点 |
|---|---|---|
| `TestParseFrame`（10 子用例） | 帧解析 | `system/text/tool_use/tool_result/result` 归一化；`telemetry` 未知帧 → 不产事件；空行/纯文本诊断/截断 JSON/无 type → `ok=false` |
| `TestSendFrameStreamBecomesEvents` | ① 正常帧流 → 事件序列 | 6 个事件类型顺序；`OnEvent` 与收集数一致；`Text=="OK"`；`SessionID` via frame；tokens.total=12 |
| `TestSendIgnoresUnknownFrames` | ② 未知帧忽略 | 未知帧 + 非 JSON 行被丢弃，仍得 3 个事件、不 panic |
| `TestSendNonZeroExitIsExplicit` | ③ 非零退出 → 明确错误 | `errors.As(*ChatError)`、`ExitCode==1`、`Reason` 含 `boom`、消息含 `exited 1` |
| `TestSendTimeoutKillsProcessGroup` | ④ 超时 → 进程被杀 | `ChatError.TimedOut`、300 ms 内返回、fake 记录的 PID 在 3 s 内消失（`kill(pid,0)` → ESRCH） |
| `TestSendValidation`（4 子用例） | ⑤ `--id`/`--new` 互斥 | 互斥、二者皆无、`--cwd` 配 resume、空 `--text` 四条都报明确错误且返回 nil 结果 |
| `TestSendSourceFallback` | source 阶梯 | 两次调用：第一次 `--source roost`、第二次 `--source tool`；结果取自第二次；被拒那次的事件不外泄 |
| `TestSendResumeNeverPassesSource` | resume 不带 `--source` | argv 含 `--resume local-abc`、不含 `--source`、不含 `--new` |
| `TestSendSessionIDFromStderr` | id 回查第 2 条 | `SessionFrom=="stderr"` |
| `TestSendSessionIDFromStateDB` | id 回查第 3 条 | 帧与 stderr 都无 id → 按 cwd+活动从临时 `state.db` 查到 `local-recovered`，`SessionFrom=="state.db"` |
| `TestSendFindsHermesOnPath` | PATH 前置驱动 | `BinPath` 为空时从 `PATH` 找到 fake `hermes` |
| `TestCapabilitiesDeclareWriteSurface` | 能力位 | 声明 send/resume/new；不声明 watch/interrupt/approve |

`go test -count=1 -run 'TestSend|TestParseFrame|TestCapabilitiesDeclare' -v ./internal/agent/hermes/` 全 PASS（含
`TestSendTimeoutKillsProcessGroup 0.35s`）。

---

## 6. 实测到的坑（每条都有证据）

1. **stdout 不是纯 JSONL**。会话不存在时 `Error: No session found matching 'x'. …` 这行是打到 **stdout** 的，
   夹在帧中间（实测见 §4.8 的原始输出）。解析器必须「非 JSON 行 → 当噪声」，否则整轮解析失败。
2. **`--source roost` 不存在**（§1.3）。gateway 只认 `cli/tui/gui/acp/tool/oneshot`。规格里的命令要改成
   `--source tool`（或走降级阶梯）。这是本轮唯一「规格与实测冲突」的地方，选择：默认仍按 `roost` 发，
   被拒后自动降级并**明确记录走了哪条路**。
3. **`--resume` + `--source` 直接退出码 2**（§1.4）。「续接时顺手标个来源」是做不到的。
4. **`system/init` 的 `session_id` 永远是空串**：id 只在终结 `result` 帧（和 stderr）里。任何「先拿 id 再发」的
   设计都得改成「回合结束再拿 id」，否则拿到的是空串。本轮为此加了 stderr 与 `state.db` 两条回查路径。
5. **文本是增量帧**：`AG` + `AIN`。把 `text` 帧当整段直接覆盖 → 只剩 `AIN`。必须拼接；`result.text` 才是权威全文。
6. **`-q <以 - 开头的文本>` 会被 argparse 当选项**（实测：`hermes chat -q "--dash-leading" …` →
   `error: argument -q/--query: expected one argument`，退出码 2）。所以适配器用 `--query=<text>` 形式
   （实测安全：`--query="--dash-leading"` 正常走到「会话不存在」）。另外 argv 不经 shell，引号/`$(...)`/反引号
   原样传（`--query-file` 是「超长/多行文本」的更稳方案，本轮没用）。
7. **杀进程组是必需的**：Hermes 会 fork worker；`cmd.Process.Kill()` 只杀 leader。反过来，**杀对了**还有个好处：
   租约 holder 带 `pid=`，PID 一死 Hermes 立即回收 `session_turn_leases`（`hermes_state.py:143`），不会锁会话 5 分钟。
8. **`--oneshot` 不用传也不会错**：`-q` 在 stdio 非 TTY 时自动等价于一次性，`--format stream-json` 还隐含 `--quiet`。
   roost 仍显式把子进程 stdin 设成 `/dev/null`，让 `isatty(stdin)` 一定为 false —— 不依赖 roostd 自己跑在终端
   还是管道里（显式加 `--oneshot` 实测帧结构与退出码完全一致，加了也没坏处，只是多余）。
9. **`sessions.last_activity_at` 不随每次 turn 更新**（探针会话发到第 4 条消息时它还是首轮时间）。所以
   「按 cwd+最新活动回查 session id」不能只靠它排序，必须再加 `started_at >= 本轮开始` 的过滤（否则会命中历史会话）。
10. **`--json` 里的 `session_meta` 事件没有 session id**（init 帧本来就是空），要 id 就看 `result` 事件或 stderr。
11. **「先试错再重试」和「实时流」天然矛盾**：第一版实现里 `--stream --new` 会把被拒那次的 `system/init` 帧
    先打出去（因为流式不等结果）。现在建模前的帧会先持住，只有确认本次不是「源标签被拒」才放行（§3 第 9 条）。
    这条是被 `TestSendSourceFallback` 的事件计数断言钉住的（streamed == accepted run events）。

---

## 7. 怎么判断对错 / 怎么回退

**判断对错（三条硬指标，都可复现）**

1. `go build ./... && CGO_ENABLED=0 go build ./... && go vet ./... && go test -count=1 ./...` 全 0（§4.1）。
2. 真模型侧：`roostd send --new --cwd /tmp/roost-probe --text "reply with exactly: OK" --json` 退出 0、
   输出里有 `assistant_text` 且文本含 `OK`、stderr 有 `session_id: … (via frame)`；随后用该 id 再发一次，
   `state.db` 里 `message_count` +2（§4.2/4.3 的 SQL 可重复跑）。
3. 失败侧：互斥/超时/未知会话三种错误都是**非 0 退出 + 一行明确原因**，且 `pgrep -x hermes` 前后一致（§4.4/4.5/4.8）。

**怎么回退（最小动作）**

- 写侧整体回退：删 `internal/agent/hermes/chat.go`、`frame.go`、`chat_test.go`、`testdata/`，把
  `agent.Adapter` 里的 `Send` 方法与 `SendRequest/SendResult`、`proto.SendEvent/Tokens`、`discover.go` 的
  三个能力位、`cmd/roostd` 的 `send` 分支去掉 → 回到 M0-H 的只读面（`hermes_test.go` 里 `TestCapabilities`
  的旧断言同时还原）。
- 只回退「source 阶梯」：把 `sourceCandidates` 改成 `return []string{req.Source}`，`--source` 默认值改
  `hermes.SourceFallback`（`tool`）。行为变成「gateway 拒绝就直接报错」，不再有 0.3 s 的额外尝试。
- 只回退「id 回查」：`resolveSessionID` 去掉 `state.db` 分支（只留 frame → stderr → 请求值），
  `findSessionAfter` 一并删除。副作用：id 取不到时 `SendResult.SessionID` 为空，CLI 不打印 session 行。
- 怀疑写侧影响只读面：`state.db` 仍以 `mode=ro&_pragma=query_only(1)` 打开（`db.go` 未改 DSN），
  写全部经 Hermes 官方 CLI；`go test -run TestReadOnly` 仍绿即可确认。

---

## 8. 未做 / 下一轮

- `CapWatch`（实时事件流）仍未实现：`hermes chat` 是一轮一进程，没有常驻事件流。实时化走 M2-H 的
  `hermes serve`（`/api/sessions/{id}/chat/stream` + `/api/events`），token 问题见 `docs/HERMES.md` §1.1。
- `CapApprove`：一次性运行需要人时 Hermes 直接 `exit 3`（`_detach`）。要让 roost 承接审批，得等 M2-H 的 HTTP 面。
- `--image` / `--max-turns` / `--reasoning` / `-m` 等 per-turn 参数尚未透出（`chat --help` 都有，加 flag 即可）。
- `--query-file`（stdin/文件传超长多行文本）未接：目前走 `--query=<argv>`，受 argv 长度与 NUL 限制。
- 用 `herdr integration install hermes` 覆盖 `last_activity_at` 启发式（`docs/M0-H.md` §7 的第二条）。
