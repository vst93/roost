v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；材质、设置存储仍有阻断，桌面 helper 默认取消还会留下后代进程。

本轮交付为 **Asuka v0.2.10 兼容性探针 + 迁移方案**。`go.mod` 仍为 v0.1.1，
未修改或删除 `app/`，未启动生产移植。日期：2026-11-20（北京时间），基线：`759904f`。
仓库已有本报告，本轮只更新此文件；旧 M 报告/PLAN 条款由本轮唯一文件约束覆盖。
[早期完整报告](https://github.com/vst93/roost/blob/c8cef6e0f4bf2ea6594cd7393f5cca8321a1e599/docs/ASUKA-V2.md)
保留历史 R1–R8 探针；[上一轮报告](https://github.com/vst93/roost/blob/759904f12c931464ef1012a22a8a2c01a7f52cd1/docs/ASUKA-V2.md)
保留文件读取原始证据。它们不能算 roost 产品已经迁移。
本轮补验 **桌面 command 的参数、错误与取消边界**；文件、HTTP、主题、存储、WS、SSE、SQLite 沿用历史实测，不重复运行。

## 1. 本轮真跑输出与截图

直接使用 `/tmp/asuka-v0210/asuka`，`go version -m` 显示 `mod github.com/egoist/asuka v0.2.10`。
`/tmp/asuka-probe-app` 已有历史工程，故在新的隔离目录创建原样模板，避免覆盖。
没有安装依赖、覆盖 `~/go/bin/asuka` 或安装 Zig。以下为复现变量，不 export：

```sh
A=/tmp/asuka-v0210/asuka
C=/tmp/roost-asuka-v2-command-20261120-e3le2ceh
F=/tmp/roost-asuka-v2-fs-20261120-vvtd64j7
H=/tmp/roost-asuka-v2-http-20261120-dbuyilrk
N=/tmp/roost-asuka-v2-native-20261120-6ant6i11
T=/tmp/roost-asuka-v2-store-20261120-khnjgabr
W=/tmp/roost-asuka-v2-ws-20261120-3ijp2cz0
P=/tmp/roost-asuka-v2-markdown-20261120
E=/tmp/roost-asuka-v2-20261119-orxy2xgp
Q=/tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l
S=/tmp/roost-asuka-v2-sse-20261120-review
```

```console
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-command-20261120-e3le2ceh/template
asuka: made /tmp/roost-asuka-v2-command-20261120-e3le2ceh/template
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-command-20261120-e3le2ceh/command-app
asuka: made /tmp/roost-asuka-v2-command-20261120-e3le2ceh/command-app
$ python3 /tmp/roost-asuka-v2-command-20261120-e3le2ceh/runner.py
TEMPLATE_DEV_WINDOW_AND_CLICK=PASS
LITERAL_ARGUMENTS_STDIN_CWD_ENV=PASS
EXIT_STDERR_CHECK_AND_MISSING_EXECUTABLE=PASS
COMPONENT_CANCELS_DIRECT_CHILD=PASS
DESCENDANT_CLEANUP=FAIL (child remains alive after component cancellation)
HARNESS_CLEANUP=PASS
```

运行器 rc=0 表示取证执行完毕，**不表示所有能力通过**；后代清理是明确的失败。
两工程 `asuka check --json` 均 rc=0。运行器起真
`Xvfb -displayfd … -screen 0 1400x1000x24 -nolisten tcp`、openbox、
`dbus-run-session -- "$A" dev "$C/template"` / `dev "$C/command-app"`，真点击、截图、OCR。
原样模板 Add 点击后显示 `template: 1`，文件 SHA-256 与新建模板副本一致。
`CC=clang`、`GDK_BACKEND=x11`、`GSK_RENDERER=cairo`、`GTK_A11Y=none`，独立 XDG config/data/cache，移除子进程代理环境变量。
`command-dev.log.processes` 记录 CLI 3444353 / 原生宿主 3444391；日志有 `asuka: linux (desktop) connected` / `asuka: running`。
日志仍有隔离 DBus portal / AT-SPI / DRI3 警告；这里只证明 Linux/Xvfb 软件渲染。

- [原样模板点击 Add 后计数 1](/tmp/roost-asuka-v2-command-20261120-e3le2ceh/01-template-clicked.png)
- [离开组件后：直接子进程已终止，后代仍存活](/tmp/roost-asuka-v2-command-20261120-e3le2ceh/05-process-inspection.png)

首次运行因运行器把系统错误 `No such file or directory` 写成小写精确匹配而中止；原始日志/截图在 `$C/first-attempt/`。
仅将该错误断言改为大小写无关，再跑成功取证；应用没改，后代残留仍记录为 FAIL。
运行器停止自己创建的进程组并核对 PID；`helper-cleanup.json` 的两个 PID 最终均为 `absent`，
`cleanup.json` / `session-cleanup.json` 的 `alive` 全为空。未启动 agent，也未读取 agent 数据。
外部工程、运行器、日志和截图在 `/tmp`，清理临时目录会丢失它们；本报告保留关键代码、命令、原文和哈希。
结果截图 SHA-256：`422b1ff424457217956f68e18994c1488c347c182d071bdd6af5568679d97da0`；模板截图：
`5c73299720452989b3180d82ed1499a1c79349fe561824f4ea577ef6d1e66089`。

### 1.1 历史文件 / transcript：只读可行，损坏编码会被替换（本轮未重跑）

所有输入均由运行器在 `$F/fixtures` 新建，**未读取任何 agent 文件或数据库**。
合成 JSONL 只有 `role/text` 两字段，包含两条完整消息和一条未闭合末行，不冒充真实会话或已迁移的生产解析器。
文件读取放在工作线程，随后逐行 `json.decode<Message>`；关键代码：

```asuka
import std/fs
import std/json
struct Message { role: string; text: string }
async fn readInput(path: string) throws -> string {
  return try await spawn { try fs.readText(path) }
}
// task 内读取；完整行解码，残行 catch，界面分别显示消息和错误状态。
```

原始 `results.txt` 节选：

```text
ROW:{"role":"user","text":"你好，Asuka 👋"}
ROW:{"role":"assistant","text":"Line 1\nLine 2 **bold**"}
TORN_CAUGHT:json: 1:39: a string that doesn't end
TRANSCRIPT:complete=2;rejected=1
EMPTY:true
MISSING_CAUGHT:/tmp/roost-asuka-v2-fs-20261120-vvtd64j7/fixtures/missing.jsonl: no such file or directory
DENIED_CAUGHT:/tmp/roost-asuka-v2-fs-20261120-vvtd64j7/fixtures/denied.jsonl: permission denied
DIRECTORY_CAUGHT:/tmp/roost-asuka-v2-fs-20261120-vvtd64j7/fixtures/directory: is a directory
INVALID_UTF8_DECODED:{"role":"assistant","text":"bad � end"}
FS_FINISHED
```

- **可读性与只读性**：两条消息解码后与 Python 原值逐字段相等，中文/emoji/嵌入换行在窗口可见。
  四个输入文件前后的 SHA-256、mtime_ns、大小、权限、inode 及目录条目相同，缺失文件未被创建。
  可读文件权限 `0444`，拒读样本 `0000`，应用 UID=1000；运行器预先持有只读 fd 核对拒读文件哈希，过程中没有临时 chmod 放行应用。
  这证明此样本读取不改内容/mtime，不承诺 atime 不变；`before.json` / `after.json` 保存原始快照。
- **错误语义**：空文件读到空串；缺失、拒读、目录分别抛错；JSON 残行由解码器报错。
  探针明确展示 `complete=2;rejected=1`，不把残行吞掉后宣称全部成功。真实追加写入下的重试/游标语义仍须由 adapter 保证。
- **编码边界**：`invalid-utf8.jsonl` 中的字节 `0xff` 被 `fs.readText` 变成 U+FFFD，JSON 解码仍成功。
  这是 API 的既定行为，不能用 decode 成功证明输入 UTF-8 完好；如要求拒绝损坏输入，需单独检查原始 bytes。
  没有将它称作 Go adapter 的回归或差异，未做两种解析器对拍。
- **平台与容量边界**：该探针只验 Linux 小文件；`fs.readText` 读整文件，`spawn` 不等于增量读取或内存有界。
  移动/Web 的本机文件访问、文件轮换、并发追加、取消、百万行性能均未验。拟议迁移仍保留 Go adapter，经 hub 供 UI 读取。

复核：`python3 "$F/runner.py"`、`cat "$F/results.txt"`、`cmp "$F/before.json" "$F/after.json"`。
源码依据：`sed -n '107,118p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/std/fs/fs.asuka`
（`readText` 文档明确无效 UTF-8→U+FFFD）；
`sed -n '522,560p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/core/src/std/fs.c`
（`O_RDONLY`、目录拒绝、循环读到 EOF）。该探针 `Text` 原样显示 `**bold**`，不将此截图算 Markdown 验收。

### 1.2 历史 HTTP：状态与取消边界（本轮未重跑）

历史 `$H` 的真实本地 HTTP 服务验证：200/401/503 都返回 `Response`，`status/ok()/body` 可读，
不能只用 `catch` 区分认证失败/服务不可用；拒连、1s 超时与 JSON 解码失败会抛错。
服务端请求记录确认合成 Bearer 收到；点击 Leave 移除组件后 task 执行 defer，等待响应头的 GET 对端断开，
没有后续 `CANCEL_RETURNED` / `CANCEL_CAUGHT`。这不等于停止远端模型，Stop 仍要调用 interrupt 并验证真 turn 停止。
完整原文、第一次 OCR 歧义失败与最终截图见[HTTP 探针报告](https://github.com/vst93/roost/blob/ddd0679a49a07f49ee882d3fe1b37078095f6b90/docs/ASUKA-V2.md)。
复核：`cat "$H/results.txt" "$H/requests.json"`、`python3 "$H/runner.py"`。
网络错误含完整 URL，显示前需脱敏；TLS、POST 在途、正文接收中取消及跨端行为仍未知。

### 1.3 保留历史阻断证据（本轮未重跑）

**原生样式（历史 `$N`）**：真窗口能切三主题，容器 hover/pressed 事件、短点击选中和原生输入焦点可用；
悬停/按住截图 SHA 相同，不能声称独立 pressed 外观或同一控件四态验收完成。截图像素量得纯 material 主文对比度
黑/白/灰为 **1.35/2.47/1.31**，均未达 7:1；白主题外层次文 **4.15**、显式底色容器次文 **3.96**，未达 4.5:1。
这些是该软件渲染样本的失败，根因未唯一定位；显式底色不能自动解决所有文字对比度。
`cat "$N/events.txt" "$N/pixels.json" "$N/contrast-status.json"`；`python3 "$N/pixels.py"`；
[灰主题截图](/tmp/roost-asuka-v2-native-20261120-6ant6i11/04-gray.png)。
源码边界：`sed -n '246,258p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/platform/linux/src/view.c`，
Linux material 用显式 background 或 `H.theme.card` 加透明度绘制，没有真背景模糊。

**设置存储（历史 `$T`）**：[原文](https://github.com/vst93/roost/blob/b241b428d5a3a0c479223f5f749c371552a8eb52/docs/ASUKA-V2.md)
保留 zh/en 三条文案切换、保存后重启证据；合成 token 在 `umask 022` 下为明文 `0644`，先 chmod `0600` 再保存又变 `0644`；
目录不可写时 `write/flush` 仍返回，窗口误显 Saved，重启丢失改动。类型错误/损坏 JSON 读默认且不改文件，不代表全量恢复。
`std/storage` 仍依赖 `std/store`，Linux 默认路径也不是 D0 要求的 `~/.config/roost/`。
必须解决错误可观察、路径明确、保持 `0600` 的持久化；历史把 token 放 store 的探针不得提升为产品方案。
`cat "$T/rewritten-store.json" "$T/unwritable-results.txt" "$T/after-unwritable-results.txt"` 可复核，未用真实凭据。

### 1.4 本轮 command：可执行不等于退出时能收净进程树

只执行 `/usr/bin/python3 "$C/helper.py"`，helper 是本轮生成的合成进程，不调用 agent。
参数中包含空格、中文、字面 `$(touch …)` 和 `; touch …`；与 Python 收到的参数数组逐项相等，
两个 marker 文件均不存在。stdin 两行（含中文）、cwd、显式 env 也逐项对拍；`clearEnv: true` 下代理变量列表为空。
这验证参数列表不经 shell 展开，不授权将代理或行为参数注入真实工具。

```asuka
let out = try await command.run("/usr/bin/python3", ["{base}/helper.py", "echo"], check: true)
// 非零码默认返回 Output；只有 check: true 才抛 CommandError.failed。
component Waiting {
  task {
    defer { record("CANCEL_DEFER") }
    let out = try await command.run("/usr/bin/python3", ["{base}/helper.py", "tree"])
    record("CANCEL_RETURNED:{out.code}")
  }
  Text("Synthetic helper and its child running")
}
// Start 挂载 Waiting；Leave 移除组件。实际探针另有 catch 与结果文件。
```

`$C/results.txt` 原文节选：

```text
EXIT:7
STDERR:synthetic stderr
CHECK_CAUGHT:/usr/bin/python3 exited with 7: synthetic stderr
MISSING_CAUGHT:/tmp/roost-asuka-v2-command-20261120-e3le2ceh/missing-executable: No such file or directory
COMMAND_FINISHED
CANCEL_STARTED
LEFT_COMPONENT
CANCEL_DEFER
INSPECT:parent_alive=false;child_alive=true
```

点击 Leave 后，直接子进程 **3444571** 状态从 `S` 变为 `Z`（已终止、当时未回收），
后代 **3444574** 仍为 `S`、PPID 从 3444571 变为 687；两次读取其心跳文件大小 **26→31 bytes**。
没有 `CANCEL_RETURNED` / `CANCEL_CAUGHT`。独立 Inspect 按钮再查询 `/proc` 并上屏，与运行器观察相同。
这是组件移除时的真实取消，不是手工 kill 伪造；取证后才由运行器清理。

源码解释与观察一致：`std/command/command.asuka:235` 的 `run` 在取消时 `p.kill(.kill)`；
`core/src/std/command.c:675` 的 `kill_proc` 在 Linux 调用 `kill(p->pid, sig)`，没有对进程组发信号。
**桌面 helper 若会派生后代，不能仅靠 command.run 取消来满足 D0 的清理要求。**
此结论不阻断保留 Go hub/adapter 的 HTTP 方案，也不证明关闭整个应用、独立 `start/wait` 或其他平台的行为。
手机/Web 的 command unsupported 仍沿用上游文档及历史探针。

复核：`python3 "$C/runner.py"`；`cat "$C/results.txt" "$C/cancellation.json"`；
`cat "$C/before-processes.json" "$C/after-component-removal.json" "$C/helper-cleanup.json"`；
`"$A" doc std/command`；
`sed -n '235,258p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/std/command/command.asuka`；
`sed -n '675,692p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/core/src/std/command.c`。

## 2. 能力映射：现状 → v0.2 等价物 → 判定 → 证据

✅ 只针对写明的平台和范围；❌ 表示不兼容/不支持/不允许；未知表示没有对应实测。
标注「历史」的项目本轮没有重跑，原始记录与复现入口均保留。`$A/$C/$F/$H/$N/$T/$W/$P/$E/$Q/$S` 定义见 §1。

| roost 现状 | v0.2 等价物 | 判定与范围 | 证据命令 |
|---|---|---|---|
| Go `asuka/ui`、`signal`、`app`、`fonts`、`colors` | `.asuka` 组件、`state`、`effect`、`Window`、`Font`、颜色字面量 | ❌ 原 Go API 已移除；✅ 新模板 Linux 可运行，必须改写 UI | `go version -m "$A"`；`"$A" guide`；`cat "$C/template-dev.log"`；已确认的包缺失不重复探索 |
| `uitest` / `host/fake` | `asuka test` 的 `mount/tap/expect/frameOf/ops` | ✅ 历史 9 条迁移样例、8 条负对照；❌ fake host 无真实网络/子进程；宽屏与状态隔离需另验 | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage`；[R8 报告](M167-A11.md) |
| `asuka/ops` | 包仍在，动作编码层 | ✅ 包存在；未知：操作码/现有调用兼容性，不能由此推导 UI 可复用 | 已确认包事实；历史报告 §2；不是此次 Go UI 升级入口 |
| **读 state.db 列会话**（能力问题；roost 当前不读 agent 库） | `std/sqlite`，`sqlite.open` / `db.query` | ✅ 历史 `/tmp` 合成库两行；❌ 默认打开会写 WAL；❌ D0 禁止读取 agent 数据库 | `cat "$E/results.txt"`；`python3 "$Q/runner.py"`；`cat "$Q/filesystem.json"` |
| **真实会话列表**：官方 REST / hub | `std/http` + JSON 解码 | ✅ 历史真 hub/真窗口；保留 Go adapter，UI 可经 HTTP 读 | `scripts/asuka-v2-probe.sh up` / `shot`；[R1 截图目录](probes/asuka-v2-r1/)；历史报告 §3.1 |
| **transcript**：官方 messages / hub events 信封 | `http.get` + 结构体解码 + `List/Scroll` | ✅ 历史真窗口；官方返回 `{session_id,messages}`，hub 是 `{events}`，不能混用 | `scripts/asuka-v2-probe.sh r5-shot`；[真 transcript](probes/asuka-v2-r5/01-transcript.png) |
| **本地 transcript**：Go adapter 只读 JSONL | `std/fs` 的 `readText` + `spawn` + `std/json` | ✅ 历史 Linux 合成文件中文/换行、残行与 I/O 错误可观察，内容和 mtime 不变；❌ 损坏 UTF-8 不会被 `readText` 拒绝；未知：真实格式/并发追加/大文件/跨端 | `python3 "$F/runner.py"`；`cat "$F/results.txt"`；`cmp "$F/before.json" "$F/after.json"`；§1.1 |
| **桌面进程能力** | `std/command` 的 `command.run` | ✅ 本轮 Linux 参数/stdin/cwd/env、exit/stderr/错误、直接子进程取消；❌ 后代未终止；❌ 手机/Web unsupported；❌ 不得启动 agent | `python3 "$C/runner.py"`；`cat "$C/results.txt" "$C/cancellation.json"`；`"$A" doc std/command`；§1.4 |
| **发送**：hub HTTP；Hermes 直连 JSON-RPC WS | `http.request` / `std/websocket` | ✅ 历史 Linux/Web/Android 经 hub 真一轮；✅ 历史 Linux 合成 WS Bearer/ticket 收发；未知：官方 WS 全套认证、发送、审批、中断 | `scripts/asuka-v2-probe.sh r4-shot` / `r7-shot` / `r7-android`；[Linux 回复 42](probes/asuka-v2-r4/03-replied.png)；`python3 "$W/runner.py"`；`cat "$W/requests.json"` |
| **连接错误与请求退出**：401/不可达/503 提示、离开页面 | `Response.status/ok()`、`catch`、组件 task 生命周期 | ✅ 历史 Linux 200/401/503/损坏 JSON/拒连/1s 超时、Bearer、组件移除取消 GET；未知：TLS/正文中取消/跨端；❌ 取消请求不等于停止模型 | `python3 "$H/runner.py"`；`cat "$H/results.txt" "$H/requests.json"`；§1.2 |
| **事件**：hub HTTP+SSE，Hermes HTTP+WS | `http.events` / `websocket.connect` | ✅ 历史 Linux WS 有序消息、1000/4401/1006、主动关闭；✅ 历史 Linux 合成 SSE Bearer、续接 ID、多行数据、401；未知：真流式闭环及移动续接 | `cat "$W/results.txt" "$W/requests.json"`；`cat "$S/results.txt" "$S/requests.json"`；`python3 "$S/runner.py"` |
| **Markdown**：`app/markdown.go` 核心子集 | `markdown.View(text) { streaming: …; on link(url) { … } }` | ✅ 历史 Linux 未闭合粗体/围栏→完成、表格、字面 HTML、链接回调；✅ 历史静态子集对照；未知：完整等价与跨端行为 | `python3 "$P/runner.py"`；`scripts/asuka-v2-probe.sh r5-parity`；`"$A" doc std/markdown` |
| **主题 黑/白/灰** | `appearance.setColorScheme` + 自定义 token/state | ✅ 历史三套颜色与系统主题切换；❌ 历史本机材质/白主题文字对比度未达标；未知：≤100ms/可访问性 | `python3 "$N/runner.py"`；`python3 "$N/pixels.py"`；历史 `scripts/asuka-v2-probe.sh r2-shot` / `r2-test` |
| **液态/磨砂玻璃** | `material` + gradient/opacity/border/shadow | ✅ 历史容器事件/短点击与显式底色；未知：独立 pressed 外观；❌ 本机纯 material 对比度失败；❌ Linux/Android 无真背景模糊；✅ 历史 Web 模糊；未知：其他平台实机 | `cat "$N/events.txt" "$N/pixels.json"`；§1.3 源码复核命令；历史报告 §2.1 |
| **设置页**：分组、逐项说明、连接反馈 | `TextField(secure)` / `Toggle` / `Segmented` + `std/store` | ✅ 历史控件/提示，历史 Linux 保存重启；❌ 默认文件权限、失败反馈不满足凭据保存；未知：手机/Web 全页交互、粘贴即连 | `python3 "$T/runner.py"`；`cat "$T/rewritten-store.json" "$T/unwritable-results.txt"`；历史 `scripts/asuka-v2-probe.sh r3-shot` / `r3-test` |
| **i18n zh/en** | catalogs 编译成 `tr.*`，`i18n.setLocale` + 显式持久化 | ✅ 历史三条文案即时切换、重启保持；未知：生产全量文案、时延与各端排版 | `"$A" i18n check "$T/store-app"`；`cat "$T/restart-boot-results.txt"`；历史 `scripts/asuka-v2-probe.sh r3-shot` / `r3-test` |
| **移动端**：触控与系统栏避让 | Android 原生控件、`SafeArea` / `environment()` | ✅ 历史 Android 列表→transcript→发送→回复，48dp/安全区探针；未知：iOS、完整产品与全部机型 | `scripts/asuka-v2-probe.sh r6-shot` / `r7-android`；[Android 回复](probes/asuka-v2-r7/12-android-replied.png) |
| **Web**：浏览器经 hub | `asuka build -p web`，WASM + 原生 DOM | ✅ 历史 Chromium 真一轮与 CORS 拒绝；本轮没构建、没安装 Zig；未知：完整浏览器产品与回归 | `scripts/asuka-v2-probe.sh r7-shot`；[Web 回复](probes/asuka-v2-r7/05-replied.png)；[CORS 拒绝](probes/asuka-v2-r7/06-cors-off.png) |

**SQLite 的证据边界**：`$Q` 使用 Python 新建的 DELETE journal 合成库，未读取 agent 数据库。
默认 `sqlite.open(path)` 后只有 SELECT，hash/mtime 仍改变、文件头 `[1,1]→[2,2]`；
`file:…?mode=ro` 报 `attempt to write a readonly database (8)`；加 `immutable=1` 的静态夹具可读且未改；
缺失文件加 `mode=ro` 报错误 14，未创建文件。原因是 `std/sqlite` 的 `open()` 主动执行 WAL/synchronous pragma。
这不证明活跃库或 WAL 并发安全，也不改变 D0：列表与 transcript 继续走官方 API/hub。

**玻璃的可行范围**：容器/控件可用透明底、渐变、描边、阴影保持风格；不能把这些称为真正磨砂或液态折射。
Linux/Android 真模糊需要另验 native package 或自绘方案；macOS/iOS/Windows 仅有上游实现资料。
说明继续内联在设置项下方；不得借材质改成绝对定位说明或浮层提示。

## 3. 分轮移植方案（主线程复核后才派工）

以下是**正式移植的拟议切片**，未在本轮开始；编号用于本方案，不将历史同名 R 探针算作完成。
保留 Go CLI/hub/adapter 数据层，每轮只替换一个能演示的 UI 切片，旧客户端继续作为行为对照。
历史探针只能帮助复用经验，不能替代真产品的验收。每轮带相应测试；fake host 通过只算回归。

| 轮次 | 一个可演示切片 | 真验收与关键依赖 |
|---|---|---|
| R1 | **只读会话列表窗口** | 连用户已运行的 hub，真 GTK 窗口列真实会话；离线显式报错；不读数据库 |
| R2 | 点开 transcript，渲染 Markdown | 真会话逐条对拍正文/角色，长工具输出可展开；链接、代码与未知语法有明确行为；保留 Go adapter 读取，§1.1 不等于生产 JSONL 解析器迁完 |
| R3 | 设置页连接闭环 | 内联说明、401/不可达/503 的可复制修法、保存反馈，重启保持；先解决 §4.8 存储阻断；按 §1.2 显式检查 HTTP 状态、区分传输错误，故障时不得显示保存成功 |
| R4 | composer 发一句、收一句 | 真 hub + 真模型；失败保留草稿；继承明确的轮次超时，不依赖 command |
| R5 | 增量回复与掉线恢复 | 真长回复 + 断网重连，屏幕与最终 transcript 对拍；不重不漏，关闭后连接退出 |
| R6a | 审批 | 真需要审批的 turn，窗口操作后继续；通道/会话归属正确 |
| R6b | clarify | 真两问澄清，答案提交后同一 turn 继续 |
| R6c | Stop | 真长 turn 中断，窗口与服务状态一致；不得只取消本地等待 |
| R7 | 黑/白/灰主题与容器材质 | 先解决 §1.3 历史实测对比度失败，再验三主题、切换≤100ms及持久化、同一控件四态；真玻璃缺口单独列明 |
| R8 | 全量 zh/en 切换 | 设置中切换即时生效、重启保持、上屏硬编码扫描；中英文窄屏均读得下 |
| R9 | Android 主流程 | 真模拟器连 hub→读→发→回复；48dp、SafeArea、系统栏、恢复连接逐项验收 |
| R10 | Web 主流程 | 真浏览器同一闭环，正确 origin / CORS、配置持久化、401 与续接；不依赖 os.env |

双接 herdr 的通道标识和 workspace 硬校验必须随对应 adapter 一起保持；本轮没有推进 herdr-core 或 UI 排队任务。
macOS/Windows/iOS 在本机缺真跑证据，需各自平台的独立演示轮，不能由 Linux/Android 推断完成。
测试迁移随切片进行；最终替换入口前，还须重跑 F1–F6 真证据并写清未回归范围。

## 4. 阻断项与容易误判的边界

1. **语言与 API 断层**：v0.2 是 C 核心 + Asuka 语言应用，旧 Go UI/测试接口消失；不能改 go.mod 就交付。
   上游 alpha、无 API 稳定性与迁移指南；历史文件/调用计数仅是规模参考，不是现状重新审计或工期承诺。
2. **玻璃/自定义样式**：Linux/Android material 不提供真模糊；自绘能画近似不等于能取背景像素。
   历史纯 material 三主题主文、白主题次文还未达对比度契约；显式底色只解决部分表面问题。
   契约允许明确说明的近似效果，但不能把近似称为真玻璃，也不能省略上屏对比度与控件四态验收。
3. **手机/Web 无 command**：不能运行桌面 helper 或 agent；发送必须经现有 hub 或官方 HTTP/WS。
   D0 本来就禁止客户端启动 agent，command 探针不是发送授权。浏览器无 os.env，配置要显式走 store/设置页。
4. **传输协议不能混称**：hub 用 HTTP+SSE，Hermes 直连用 HTTP+WS；历史合成 WS 收发/关闭通过，不等于官方认证、发送/审批/Stop 完成。
   Linux 握手拒绝未给可判别的 HTTP 状态，错误带完整 ticket URL；需脱敏及独立认证反馈，Web 又不支持 WS 自定义 headers。
   `http.postJSON` 默认 60s、无 timeout 参数，历史长轮次超时；应使用 `http.request(timeout:)`。历史错误/GET 取消实测见 §1.2，关闭等待不能代替远端 interrupt。
5. **刷新/布局不是自动成立**：远端列表变化不会让 `load` 自动重跑，需显式刷新或事件归并；固定侧栏需 `shrink: 0`。
   `SafeArea` 要逐屏使用；历史裸布局的 Send 中心落入手势栏，R6 探针已修，不能据此省略新屏的实测。
6. **测试能力不同**：历史 R8 对当时 199 条测试分类为 126 可搬 / 73 受阻，不是当前测试总量。
   fake host 无网络、`environment()` 固定 390×844、颜色为文本；文件级 state 跨 mount 保留。
   每个切片要有组件内状态隔离和真窗口/网络验收，不能把整套 Go 测试机械翻译。
7. **构建与平台缺口**：历史 gcc 16 在 std/svg 的 `-Werror` 失败，`CC=clang` 可绕过，本次沿用、未重测 gcc；历史默认渲染黑屏，本轮沿用 X11/Cairo 且关闭无障碍。
   Web 构建需相应工具链；macOS/Windows/iOS、跨端 Markdown、休眠恢复、GPU、无障碍和性能均未全面验收。
8. **设置存储不等价**：Linux `std/store` 在历史探针 `umask 022` 下写明文 `0644`，替换时不保留 `0600`；
   目录不可写仍正常返回，直接在 `flush` 后显示 Saved 会误报成功。默认路径也不是 D0 允许的配置目录。
   R3 需有错误可观察、路径明确且保持 `0600` 的持久化实现；`std/storage` 仍依赖同一后端。
   其他平台权限/凭据存储与磁盘满、断电原子性未知，不能由该 Linux 探针推断。

9. **文件读取不等于 transcript 迁移完成**：`fs.readText` 读整文件并替换损坏 UTF-8；JSON 解码成功不能证明原始字节有效。
   历史文件探针只验证简化合成消息结构；未验 Codex/Claude/pi 真格式、文件轮换、追加时的读取一致性、增量游标或大文件内存。
   `spawn` 只隔离线程，不提供这些语义；拟议 R1/R2 继续复用 Go adapter，经 hub 取数据，不恢复数据库读取。

10. **桌面 helper 清理不等价**：本轮真窗口取消 `command.run` 后直接子进程终止，后代仍运行，见 §1.4。
    默认 API 不保证进程树清理；若拟引入桌面 helper，必须先补足并实测生命周期。继续经 hub/官方 HTTP+WS 可避开此依赖。

## 5. 三种走向的事实依据（不替用户拍板）

| 走向 | 支持它的已知事实 | 成本与未知 |
|---|---|---|
| **继续移植** | 本机 v0.2.10 真原生窗口可跑；command 参数/错误/直接子进程取消、只读文件/错误、HTTP 错误/取消、数据网络、设置、i18n、Markdown 有实测；历史 Android/Web 有真一轮；可复用现有 Go hub/adapter | UI 与测试需改写；alpha 不保证稳定；原生材质/文字对比度已实测失败；真玻璃、凭据存储/保存失败反馈、完整事件/审批/停止与逐端验收仍缺；桌面 helper 若派生后代须单独保证清理 |
| **暂缓留 v0.1.1** | 当前产品、Go UI 与既有测试继续可用；本次 build/vet/test 全绿，免立即承担语言重写 | 继续维护旧 CLI Linux 绕过；没有获得 v0.2 构建/语言体系；两版维护成本、稳定性和性能未同条件对拍 |
| **换 MyGo** | v0.2.10 随包 `docs/mygo.md` 描述 Go、自绘 UI/嵌入 WebView、软件截图渲染，存在复用 Go 数据层的可能 | **未安装、未实跑**；材料将手机列为 coming soon，不代表当前 MyGo 最新状态；浏览器发布、Android、玻璃、输入法、无障碍与成本均未知，不能判更适合 |

MyGo 资料复核：`sed -n '1,85p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/docs/mygo.md`。
本报告结束于探针与方案；任何走向都不在本轮自动启动。

## 6. 门禁与已自决

本次实跑，完整输出在 `$C/go-{build,vet,test}.log` 与 `$C/gates.json`：

```text
go build ./...                rc=0  6.70s
go vet ./...                  rc=0  0.52s
go test -count=1 ./...         rc=0  12.75s
rg -n 'state[.]db' app internal cmd   rc=1（无匹配），引用数 0
```

**已自决（均可逆）**：

- 仓库只更新已有 `docs/ASUKA-V2.md`，本轮唯一文件约束覆盖旧的 M 报告/PLAN 要求；不改 go.mod 或 app。
  交付含真 dev 窗口、截图、外部探针源码和进程状态证据，不是只读资料的文档轮。
- 保留已完成能力和历史失败，补验 command 边界，不重复上一轮文件探针，不开始正式移植或排队任务。
- 旧 `/tmp/asuka-probe-app` 已有工程，创建新目录避免覆盖。复用隔离 CLI，无依赖安装；
  `.pi-lock` / `.pi/` 忽略规则已满足。Web 构建为可选，本轮未做；旧跨端记录不算本轮重验。
- 取证阶段如实保留后代清理 FAIL，之后才由运行器清理；不修改上游或放宽 D0，也不替用户选择三种走向。
- 沿用 X11/Cairo 条件；首次错误文案大小写断言失败及修正均保留，结论限定为 Linux/组件取消。
