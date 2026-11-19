v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；材质、设置存储和认证重定向仍有阻断。

本轮交付为 **Asuka v0.2.10 兼容性探针 + 迁移方案**。`go.mod` 仍为 v0.1.1，
未修改或删除 `app/`，未启动生产移植。日期：2026-11-20（北京时间），基线：`6d5e84b`。
仓库已有本报告，本轮只更新此文件；旧 M 报告/PLAN 条款由本轮唯一文件约束覆盖。
[早期完整报告](https://github.com/vst93/roost/blob/c8cef6e0f4bf2ea6594cd7393f5cca8321a1e599/docs/ASUKA-V2.md)
保留历史 R1–R8 探针；[上一轮报告](https://github.com/vst93/roost/blob/6d5e84b/docs/ASUKA-V2.md)
保留原样模板独立发布及此前证据。它们不能算 roost 产品已经迁移。
本轮复验必需的原样模板 dev 真窗口，新增 **原生窗口关闭时 HTTP/SSE/WS 连接与宿主进程的退出证据**，
分别验证 dev 与含网络模块的 Linux release；不重复上一轮空白模板独立发布探针。
实测连接释放，但 WS 是异常关闭 `1006`，未观察到 task 的 `defer` 标记。其他能力标为历史实测，产品仍使用 v0.1.1。

## 1. 本轮真跑输出与截图

直接使用 `/tmp/asuka-v0210/asuka`，`go version -m` 显示 `mod github.com/egoist/asuka v0.2.10`。
`/tmp/asuka-probe-app` 已有历史工程，本轮新建外部目录，避免覆盖。模板源码未修改；没有安装依赖或覆盖旧 CLI。
复现变量如下（不 export；`$J` 是本轮，其余是历史证据目录）：

```sh
J=/tmp/roost-asuka-v2-close-20261120-i0_8myon
U=/tmp/roost-asuka-v2-launch-20261120-qqxrltl5
A=/tmp/asuka-v0210/asuka
V=/tmp/roost-asuka-v2-input-20261120-4pti3es6
L=/tmp/roost-asuka-v2-tls-20261120-6px67n66
B=/tmp/roost-asuka-v2-post-20261120-ob0gs9vk
I=/tmp/roost-asuka-v2-i18n-20261120-4ydw_b9u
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
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-close-20261120-i0_8myon/template
asuka: made /tmp/roost-asuka-v2-close-20261120-i0_8myon/template
$ python3 /tmp/roost-asuka-v2-close-20261120-i0_8myon/runner.py
ASUKA_CHECK_AND_TEMPLATE_TEST=PASS
TEMPLATE_DEV_WINDOW_AND_CLICK=PASS
DEV_WINDOW_CLOSE_RELEASES_CONNECTIONS=PASS
NETWORK_PROBE_LINUX_RELEASE_BUILD=PASS
RELEASE_WINDOW_CLOSE_RELEASES_CONNECTIONS=PASS
PROBE_PROCESSES_CLEANED=PASS
```

运行器 rc=0；`run.log` 还记录每条连接的关闭耗时，整理于 §1.8（原文路径一并列明）。
`asuka check` 分别检查 template/close-app，原样模板 `asuka test` 输出 `ok 1 test passed in 6.54s`，只作回归。
真实窗口通过独立 `Xvfb -displayfd … -screen 0 1400x1000x24 -nolisten tcp`、openbox 与
`dbus-run-session -- "$A" dev -p linux "$J/template"` 启动。
配置为独立 XDG config/data/cache、`CC=clang`、`GDK_BACKEND=x11`、`GSK_RENDERER=cairo`、`GTK_A11Y=none`；
子进程移除代理与继承的 ASUKA_* 变量。`template-processes.txt` 记录 CLI **3622212**、宿主 **3623547**。
`template-dev.log` 原文末段：

```text
asuka: linux (desktop) connected
asuka: running (loaded in 4.9 ms)
```

`xdotool` 根据截图中唯一蓝色 Add 按钮定位点击，前后 OCR 断言 `template: 0 → template: 1`。
本轮已直接查看三张截图：

- [原样模板点击后](/tmp/roost-asuka-v2-close-20261120-i0_8myon/02-template-clicked.png)
- [dev：三条连接同时活动](/tmp/roost-asuka-v2-close-20261120-i0_8myon/dev-active.png)
- [release：三条连接同时活动](/tmp/roost-asuka-v2-close-20261120-i0_8myon/release-active.png)

探针源码、运行器、原始输出、六张截图和 SHA-256 清单都在 `$J`；**清理 /tmp 会丢失这些外部产物**，仓库仅更新本报告。
原样模板未改写；另一个合成应用只访问运行器本地随机端口的 aiohttp 服务，没有 agent、真实 token 或模型。
没有安装依赖、覆盖旧 CLI 或修改 agent 配置。`cleanup.json` 六个自起进程组最终存活列表均为空。
portal fallback / DRI3 警告仍存在；X11/Cairo 跑通不能证明 GPU/无障碍通过。

### 1.0a 历史独立发布（本轮未重跑空白模板）

上一轮 `$U` 已验证 `asuka build -p linux` 的原样计数模板，在 dev 停止且源码移走后，从解包目录独立运行并点击。
[历史 release 截图](/tmp/roost-asuka-v2-launch-20261120-qqxrltl5/04-release-clicked.png)；
证据命令 `python3 "$U/runner.py"`，原始输出在 `$U/build.log` / `$U/release-processes.txt` / `$U/ldd.txt`。
CLI 输出要求 GTK ≥4.14、libadwaita ≥1.5；产物包含 ELF 与 share 资源。
未执行用户目录安装、Flatpak 或跨发行版验收。本轮另构建带 HTTP/SSE/WS 模块的 release（§1.8），不把这两个范围混称。

### 1.0 历史 i18n（本轮未重跑）：全量文案可转换，完整性门禁不能直接替换

`$I/export.go` 用 Go AST 只读解析 `internal/i18n/{en,zh}.go`（包括字符串拼接），
当前源码是 **149 个键/语言、18 个带参数的消息/语言**，不是历史报告的 154。
`build-probe.py` 将 `%d/%s` 转为有类型的 `{p0}/{p1}`、转义 ICU 单引号，保留原文；
另加一条合成复数消息，所以 `asuka i18n check` 输出 **150 messages in en, zh**。
真原生进程分别调用所有 149 个 `tr.*`；参数用整数 `2` 和字符串 `sample中文`，输出 JSON
与原 Go 文案格式化后的期望逐键相等（`expected.json` / `main-results.txt`）。
窗口只展示代表性的标题、计数、按钮、占位符和说明，**不等于完整生产 UI 已迁移或排版通过**。

转换与取证的关键形状：

```json
{"KeySessionMany":"{p0} sessions","@KeySessionMany":{"placeholders":{"p0":{"type":"int"}}}}
```

```asuka
Text(tr.KeySessionMany(p0: count))
Button("Chinese") { on press { i18n.setLocale("zh-Hans-CN"); snapshot() } }
// snapshot 内以 json.encode 收集全部 tr.*；按钮文字是探针控制标签。
```

额外验证 `zh-Hans-CN → zh`、`en-US → en`；非法 tag 抛错且保留原 locale。
合成 ICU 复数分别返回 `No sessions / 1 session / 2 sessions`、`暂无会话 / 1 个会话 / 2 个会话`。
以下负对照每份只改一处译文，命令和原文见 `$I/checks.json` 与对应日志：

| catalogs 变化 | `asuka i18n check` | `asuka check --json` | 实际边界 |
|---|---|---|---|
| 完整两份目录 | rc=0 | rc=0 | 文案可编译，真原生逐键对拍通过 |
| 删除中文 `KeySettings` | rc=0，`warning: 1 of 150 messages missing` | rc=0，`missing-translation` warning | 真窗口回退到英文 Settings，不能当作完整双语 |
| 中文 `KeySessionMany` 去掉 `{p0}` | rc=0，`does not use the argument p0` | rc=0，`unused-catalog-entry` warning | 当前 Go 的参数一致性判据不能由这两个退出码替代 |
| 中文增加源目录不存在的 key | rc=1，`not a key of locales/en.json` | rc=1，`invalid-catalog` | 额外 key 会被拒绝 |
| 中文 `{p0}` 错改 `{wrong}` | rc=1，`uses the argument wrong` | rc=1，`invalid-catalog` | 未知参数会被拒绝 |

复核：`"$A" i18n check "$I/missing"`；`"$A" check --json "$I/dropped"`；
`python3 "$I/runner.py"`。严格门禁需另比 **key 集合及每条消息的参数名/类型集合**，
或将相关 warnings 升格为失败；不能只依赖 `asuka check` 的成功码。

**Reset 的时序边界**：`setLocale("")` 后同一回调内 `locale()` 仍是 `zh`，
`preferredLanguages()` 当时为 `["zh-Hans-CN","en"]`；随后截图显示 `locale: en` 和英文文案。
`post-verification.txt` 对保存截图的 OCR 断言为 `RESET_EVENTUAL_EN_SCREEN=PASS`。
Linux 宿主 `platform/linux/src/lifecycle.c:490` 的 `lx_save_locale` 会更新语言偏好并发送环境变化，
与观察一致。这不是“重置失败”，也未测得 ≤100ms；验收应等原生反馈和上屏状态。
该宿主还将选择保存到应用 data 目录的 `asuka-locale`（该轮 dev 实际路径为
`$I/cache/asuka/i18n-app-aeef786e/linux/data/asuka-locale`，内容 `en-US`），
迁移时须核对它与 roost `settings.json` 的优先级、D0 允许路径及失败反馈；该轮未做此路径的重启验收。

取证修正全部保留：第一次 check 使用了错误的 TextField 语法，改成属性/事件后通过（`first-*-check.log`）；
首次窗口运行 OCR 漏掉蓝色 Add，按截图确认中心后点击（`first-window-attempt/`）；
第二次在 Reset 同步读数断言处停下（`reset-observation/`），后续保留同步结果并验证最终画面，未改上游。
该轮未验全量文案窄屏布局、切换时延、无障碍或其他平台。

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
网络错误含完整 URL，显示前需脱敏；历史 POST 已接收后的取消见 §1.5，历史 TLS 见 §1.6；上传中取消及跨端行为仍未知。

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

### 1.4 历史 command（本轮未重跑）：可执行不等于退出时能收净进程树

只执行 `/usr/bin/python3 "$C/helper.py"`，helper 是历史探针生成的合成进程，不调用 agent。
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

### 1.5 历史 POST（本轮未重跑）：本地取消能释放连接，已接收的任务仍可完成

`$B/scenario.py` 起真实 Python HTTP 服务，只绑定随机 loopback 端口；原生 app 发合成 JSON 与合成 Bearer，
没有 hub/agent/真实凭据。四个请求的正文逐字节为 `{"prompt":"synthetic-only"}`；
服务端 `requests.json` 记录方法、正文、Authorization 和单调时钟时间，`request-counts.json` 中每条路径都只有一次。
`/control` 正常返回 200，作为发送、读回正文和任务正常返回的正对照。

| 取消位置 | 点击 Leave 前的证据 | 点击后的证据 |
|---|---|---|
| `/head`：POST 已接收，未发响应头 | 服务端 `accepted=true`，窗口 `head request pending` | `head_DEFER`；服务端 recv EOF |
| `/body`：`http.request` 正在等完整正文 | 服务端已发送 200 与 20 bytes，声明长度 4096；未发送余下正文 | `body_DEFER`；服务端 recv EOF；未返回部分 Response |
| `/stream`：`http.stream` 读出首行，等待下一行 | app 记录 `stream_HEAD:200`、`stream_LINE:{"piece":"first"}` | `stream_DEFER`；服务端 recv EOF；无后续正文 |

三个等待组件由真按钮移除；**对端断开在 CLI 仍运行时观察到**，不是运行器最后 kill 进程制造的结果。
三个取消均没有走到后续 `*_RETURNED` 或 `*_CAUGHT`，但执行了 `defer`。
普通 request 的“正文中取消”以服务端已写入 20 bytes 为证据；只有 stream 案例还证明了 app 已消费首行。

原生请求的关键形状（完整异常记录与 UI 在 `$B/post-app/app.asuka`）：

```asuka
struct Prompt { prompt: string }
let r = try await http.request("POST", url,
  headers: ["Content-Type": "application/json", "Authorization": "Bearer synthetic-post-probe"],
  body: json.encode(Prompt(prompt: "synthetic-only")).bytes(), timeout: 20s)
// stream 案例改为 http.stream(url, method: "POST", …)，随后 for await line in r.lines()。
```

为检验“连接关闭”和“服务端任务完成”是否独立，服务端接收后登记一个合成任务；运行器**观察到 EOF 后**
才放行它完成。原始单调时钟秒数如下，不是模型运行耗时：

| 请求 | 接收 POST | 对端关闭 | 合成任务完成 |
|---|---:|---:|---:|
| `/head` | 557571.059803256 | 557572.075883069 | 557572.175101192 |
| `/body` | 557573.082029958 | 557574.103529375 | 557574.203026168 |
| `/stream` | 557575.117813874 | 557576.207965420 | 557576.307523387 |

结论仅限 **Linux 原生 HTTP 生命周期**：已发送的 POST 取消本地等待后，远端操作是否完成仍需查询；
不能自动重发，也不能显示“模型已停止”。正式 R4 需保存会话/turn 归属、核对远端状态再决定重试；
R6c 的 Stop 仍须真正调用通道 interrupt 并验证 turn 停止。合成服务不证明 Hermes/hub 的取消策略。
取消后没有自动多发请求的结论仅覆盖该次观察窗口；未验 TLS 下取消、请求体上传中取消、整个应用退出、移动/Web 或断网恢复。

复核：`python3 "$B/runner.py"`、`cat "$B/results.txt" "$B/requests.json" "$B/request-counts.json"`、
`"$A" doc std/http`；`std/http/http.asuka:204` 的流式包装在退出读取循环时 `defer { try? b.close() }`。
初次探针用了错误的字符串/bytes 写法（`first-syntax-check.log`）；改用 `json.encode(...).bytes()` 后 check 通过。
首次窗口 OCR 漏掉蓝色 Add（`first-window-attempt/`）；依据真实截图按钮中心点击后断言计数变化。未改上游。

### 1.6 历史 TLS / 重定向（本轮未重跑）：证书验证成立，自定义认证头不会随 Bearer 一起剥离

`$L/scenario.py` 起真实 Python TLS HTTP 服务与 WSS echo 服务，仅绑定 loopback 随机端口。
证书由本机 OpenSSL 在 `$L/certs/` 生成，有效证书 SAN 仅含 `localhost`；另一份同名证书由不受信根签发。
使用现有 `bwrap` 将合成根证书和 CA bundle **只读挂入探针进程的挂载命名空间**，没有关闭证书校验、
没有改上游源码或系统信任。完整命令在 `namespace-command.json`；系统 bundle 前后 SHA-256 相同，
命名空间外没有探针根证书（`trust-unchanged.json`）。模板在普通环境运行；TLS app 的新增信任只用于合成服务。
未安装依赖、未读取用户 token；公开 Hermes 只请求免认证的 `/api/status`，没有发送认证头。

关键调用（实际服务端口写入外部 app）：

```asuka
let r = try await http.request("GET", url,
  headers: ["Authorization": "Bearer synthetic-tls-probe",
            "X-Hermes-Session-Token": "synthetic-legacy-probe"], timeout: 12s)
let ws = try await websocket.connect(url,
  headers: ["Authorization": "Bearer synthetic-tls-probe"], timeout: 5s)
try await ws.send("synthetic TLS echo")
```

`results.txt` 原文节选：

```text
PUBLIC:HTTP:200:https://her.meimingzi.top/api/status
VALID:HTTP:200:https://localhost:36731/valid
VALID:BODY:TLS_PROBE_OK
UNTRUSTED:ERROR:https://localhost:34113/untrusted: Unacceptable TLS certificate (gio 2)
HOSTNAME:ERROR:https://127.0.0.1:36731/hostname: Unacceptable TLS certificate (gio 2)
WSS_VALID:TEXT:synthetic TLS echo
WSS_VALID:NORMAL_END
WSS_UNTRUSTED:ERROR:wss://localhost:43045/untrusted: Unacceptable TLS certificate (gio 2)
WSS_HOSTNAME:ERROR:wss://127.0.0.1:33185/hostname: Unacceptable TLS certificate (gio 2)
```

有效证书的 HTTPS 与 WSS 均有正对照；换不受信签发者或将同一受信证书的 URL 改成 IP 后均拒绝。
服务端没有收到这些失败案例的 HTTP 请求/WS 握手路径，故不只是 app 自己显示错误。
两类错误都叫 `Unacceptable TLS certificate (gio 2)`，不能依靠它区分证书链与主机名问题。
公开 HTTPS 状态请求只证明传输，不算登录、列会话或真模型回合。

四个 302 的初始请求均带上述两个合成认证头；`redirects.json` 记录重定向目标收到的值：

| 302 目标 | 最终状态 | Authorization | X-Hermes-Session-Token |
|---|---|---|---|
| 同一 HTTPS origin，`/same-final` | 200 | 保留合成 Bearer | 保留 |
| 同主机、另一 HTTPS 端口，`/cross-final` | 200 | 无 | **保留** |
| 同主机、HTTP 端口，`/down-final` | 200 | 无 | **保留，已进入明文 HTTP** |
| 改为 `127.0.0.1` 的 HTTP 端口，`/host-final` | 200 | 无 | **保留，已进入明文 HTTP** |

这是 **Linux libsoup 3.6.6 + Asuka v0.2.10 的 GET/302** 行为，不是当前 roost 已发生凭据泄漏的证据。
`Response.url` 给出最终 URL，但返回时头已经送到目标，事后检查不足以防止转发。
迁移不得直接复制旧的自定义 token header；应优先使用 Bearer，并在发起请求前确定最终可信 endpoint。
若产品需要拒绝跨 origin/HTTPS 降级跳转，须先实现可控制的重定向策略；`http.request` 当前公开参数没有此开关。
不能简单移除旧头就宣称所有路径安全：该历史探针没有验 query ticket、Cookie、POST/307/308、WSS 重定向或跨端实现。

`postcheck.py` 核对初始请求/WSS 的 Bearer 值、四个目标的两种头与每条路径恰好一次；
dev 日志有重复打印，但 `request-counts.json` 没有重复请求。退出后进程组及独立会话均无存活进程。
复核：`python3 "$L/runner.py"` 后运行 `python3 "$L/postcheck.py"`；
`cat "$L/results.txt" "$L/redirects.json" "$L/trust-unchanged.json"`。
API 依据：`"$A" doc std/http`、`"$A" doc std/websocket`；
`std/http/desktop/http.c:37` 调用 `asuka_fetch`，`std/websocket/desktop/websocket.c:762` 创建 libsoup session。
证书撤销/过期、企业代理、TLS 下取消、移动/Web 证书策略仍未知；该历史探针未做这些推断。

### 1.7 历史原生输入（本轮未重跑）：粘贴可驱动请求，模式切换可取消旧任务

`$V/scenario.py` 起 loopback 随机端口 HTTP 服务；`xclip` 在该 Xvfb 的 X11 剪贴板写入合成文本，
`xdotool` 在真实 `TextField { secure: true; bind text: token }` 上执行 Ctrl+A / Ctrl+V。
没有在 Asuka 源码里直接给 token 赋探针值，也没有按 Enter 或 Connect。
探针用 `task(token, mode)` 重启请求、捕获该次值；password 分支只停止 token 通道，**没有实现密码登录**。
这是框架原语的适配证据，不是 roost F6 已完成或正式设置页已移植。

关键形状（完整程序在 `$V/input-app/app.asuka`）：

```asuka
task(token, mode) {
  let captured = token
  let selected = mode
  if selected == "password" {
    status = "Password selected; token request disabled"
  } else if captured.isEmpty() {
    status = "Empty token; no request"
  } else {
    let r = try await http.request("GET", url,
      headers: ["Authorization": "Bearer {captured}"], timeout: 15s)
    status = "HTTP {r.status}: {r.text()}"
  }
}
```

| 真窗口操作 | 服务端/程序证据 | 屏幕结果 |
|---|---|---|
| 空 token 启动 | 0 请求 | Empty token; no request |
| 粘贴 `synthetic-valid` | 恰好一次 `Bearer synthetic-valid`；无 `SUBMIT` 事件 | HTTP 200，15 个掩码字符，Submits: 0 |
| 全选后粘贴 `synthetic-wrong` | 恰好一次新 Bearer，请求返回 401 | HTTP 401，旧成功状态被替换 |
| 粘贴 `synthetic-slow` 后切 PasswordMode | 服务端已收到；释放延迟响应时 `connection closed`；程序无该请求的 FINISH/ERROR | Password selected；迟到响应未覆盖 |
| password 模式下粘贴 valid | 总请求数保持 3 | 仍为 Password selected |
| 点击 TokenMode | 第 4 个请求使用输入框当前 valid 值 | HTTP 200，Submits: 0 |

`results.txt` 原文：

```text
EMPTY
START:synthetic-valid
FINISH:synthetic-valid:200
START:synthetic-wrong
FINISH:synthetic-wrong:401
START:synthetic-slow
MODE_PASSWORD
MODE_PASSWORD
START:synthetic-valid
FINISH:synthetic-valid:200
```

两条 MODE_PASSWORD 是切模式及随后修改字段各触发一次 task；服务端总计四次请求，无重复有效请求。
慢请求已到服务端，取消不能撤销已接收的业务操作；本探针只有只读 GET。
`postcheck.py` 精确核对请求顺序、旧连接关闭及没有旧响应写回；不把本地状态更新当远端取消。

**仍未知**：逐字输入的防抖/请求风暴、空白和换行 token 处理、粘贴后焦点保持、输入法、真实 PKCE/refresh、
Web/Android 输入与任务取消、认证凭据持久化、完整设置页错误修复命令。该探针没有测毫秒级时延；
截图能看到模式切换生效，不代表满足任何 ≤100ms 性能指标。凭据存储阻断仍按 §4.8 保留。

### 1.8 本轮新增：关窗释放网络连接，但没有正常 WS 关闭与 task 清理的证据

两个真实 Linux 窗口分别是 `dev` 宿主与解包后的 release。运行器开启本地 aiohttp 服务，
三个组件的 task 分别执行（完整代码在 `$J/close-app/app.asuka`）：

```asuka
// HTTP：服务端发头与部分 JSON，保持正文未结束。
let r = try await http.request("GET", url, headers: headers, timeout: 120s)
// SSE：收到 SSE_READY 后仍保持连接，reconnect 打开。
for await e in http.events(url, headers: headers, reconnect: true, timeout: 120s) { record(e.data) }
// WS：双向握手后收到 WS_READY；主动关闭写在 task 的 defer 中。
let ws = try await websocket.connect(url, headers: headers)
defer { ws.close(); record("WS_CLOSE_CALLED") }
try await ws.send("CLIENT_READY")
for await m in ws.messages {
  match m {
    .text(t) => { record(t) }
    .binary(b) => { record("WS_BINARY") }
  }
}
```

上面为三个 task 的 API 摘录，非可独立编译程序；每个 task 还分别记录 `HTTP_DEFER/SSE_DEFER/WS_DEFER`。
首轮语法检查曾报 `get has no parameter timeout`，已改为 `http.request("GET", …, timeout: 120s)`；
失败退出栈在 `$J/run-first.log`；参数诊断来自随后终端 `asuka check`，最终检查通过。

**判据**：三条请求均携带合成 Bearer，服务端已经记录连接；窗口收到 `SSE_READY/WS_READY`；
继续等待 1.5s，确认全部仍连接且宿主活着，再激活有实际尺寸的窗口，通过 `xdotool key --clearmodifiers alt+F4`
走窗口管理器关闭，**此时不发送 SIGTERM/SIGKILL**。先观察原生 PID 退出与服务端三条连接断开，
再清理辅助进程。关闭后一秒内没有新增重连请求。等待和屏幕取证使实际活动时间大于 1.5s；
这只是单次本地测量，不是时延门禁或性能承诺。

| 运行方式 | 原生 PID | 宿主退出观察耗时 | HTTP / SSE 服务端关闭耗时 | WS 服务端关闭耗时 / code |
|---|---:|---:|---|---|
| dev | 3623783 | 0.027s | 0.035s / 0.035s | 0.031s / **1006** |
| 解包 release | 3624753 | 0.027s | 0.051s / 0.051s | 0.016s / **1006** |

取证：`cat "$J/dev-close.json" "$J/release-close.json" "$J/connections.json"`；
复现 `python3 "$J/runner.py"`（重跑会覆盖该目录本轮产物）。release 构建与启动为：

```sh
CC=clang "$A" build -p linux --out "$J/release" "$J/close-app"
# 由运行器解包到 /tmp；没有安装到用户目录。
dbus-run-session -- "$J/unpacked/close-app/bin/close-app"
```

`build.log` 输出 Linux amd64 ELF 与 tar.gz，release 进程记录无 dev CLI。
窗口关闭后两种启动方式的控制进程均已结束；**辅助 D-Bus/portal 进程由运行器随后统一清理**，
本轮不声称关窗本身已收净全部辅助进程。六个进程组最终 `alive: []`，记录在 `$J/cleanup.json`。

两个 `$J/{dev,release}-runtime.txt` 都只包含：

```text
HTTP_PENDING
SSE_READY
WS_READY
```

**结论边界**：✅ 关窗时本机宿主退出、HTTP/SSE/WS 连接释放；❌ 不能依赖本样例的 task `defer`
在关窗时完成正常 WS close —— 服务端两次均报告 `1006`（异常断线），没有收到正常关闭帧；未观察到任何 defer 标记。
这不证明 `defer` 在所有组件取消场景都无效，也不证明未来其他版本相同。
需要服务端确认的 Stop/保存操作应在明确的交互流程里完成，不能仅放进退出回调；断开连接不等于模型停止。
未知：TLS、真实 hub/Hermes 流、同时退出多个窗口、移动后台/浏览器关闭、异常崩溃与待保存数据的行为。

## 2. 能力映射：现状 → v0.2 等价物 → 判定 → 证据

✅ 只针对写明的平台和范围；❌ 表示不兼容/不支持/不允许；未知表示没有对应实测。
标注「历史」的项目本轮没有重跑，原始记录与复现入口均保留。`$A/$J/$U/$V/$L/$B/$I/$C/$F/$H/$N/$T/$W/$P/$E/$Q/$S` 定义见 §1。

| roost 现状 | v0.2 等价物 | 判定与范围 | 证据命令 |
|---|---|---|---|
| Go `asuka/ui`、`signal`、`app`、`fonts`、`colors` | `.asuka` 组件、`state`、`effect`、`Window`、`Font`、颜色字面量 | ❌ 原 Go API 已移除；✅ 新模板 Linux 可运行，必须改写 UI | `go version -m "$A"`；`"$A" guide`；`cat "$J/template-dev.log"`；已确认的包缺失不重复探索 |
| **Linux 发布运行** | `asuka build -p linux`，原生 ELF + share 资源 | ✅ 本轮含 HTTP/SSE/WS 的 release 真窗口；✅ 历史原样模板脱离 dev/源码独立运行；未知：其他发行版、真实数据模块 release | `python3 "$J/runner.py"`；`cat "$J/build.log" "$J/release-processes.txt"`；历史 `python3 "$U/runner.py"`；§1.0a/1.8 |
| `uitest` / `host/fake` | `asuka test` 的 `mount/tap/expect/frameOf/ops` | ✅ 历史 9 条迁移样例、8 条负对照；❌ fake host 无真实网络/子进程；宽屏与状态隔离需另验 | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage`；[R8 报告](M167-A11.md) |
| `asuka/ops` | 包仍在，动作编码层 | ✅ 包存在；未知：操作码/现有调用兼容性，不能由此推导 UI 可复用 | 已确认包事实；历史报告 §2；不是此次 Go UI 升级入口 |
| **读 state.db 列会话**（能力问题；roost 当前不读 agent 库） | `std/sqlite`，`sqlite.open` / `db.query` | ✅ 历史 `/tmp` 合成库两行；❌ 默认打开会写 WAL；❌ D0 禁止读取 agent 数据库 | `cat "$E/results.txt"`；`python3 "$Q/runner.py"`；`cat "$Q/filesystem.json"` |
| **真实会话列表**：官方 REST / hub | `std/http` + JSON 解码 | ✅ 历史真 hub/真窗口；保留 Go adapter，UI 可经 HTTP 读 | `scripts/asuka-v2-probe.sh up` / `shot`；[R1 截图目录](probes/asuka-v2-r1/)；历史报告 §3.1 |
| **transcript**：官方 messages / hub events 信封 | `http.get` + 结构体解码 + `List/Scroll` | ✅ 历史真窗口；官方返回 `{session_id,messages}`，hub 是 `{events}`，不能混用 | `scripts/asuka-v2-probe.sh r5-shot`；[真 transcript](probes/asuka-v2-r5/01-transcript.png) |
| **本地 transcript**：Go adapter 只读 JSONL | `std/fs` 的 `readText` + `spawn` + `std/json` | ✅ 历史 Linux 合成文件中文/换行、残行与 I/O 错误可观察，内容和 mtime 不变；❌ 损坏 UTF-8 不会被 `readText` 拒绝；未知：真实格式/并发追加/大文件/跨端 | `python3 "$F/runner.py"`；`cat "$F/results.txt"`；`cmp "$F/before.json" "$F/after.json"`；§1.1 |
| **桌面进程能力** | `std/command` 的 `command.run` | ✅ 历史 Linux 参数/stdin/cwd/env、exit/stderr/错误、直接子进程取消；❌ 后代未终止；❌ 手机/Web unsupported；❌ 不得启动 agent | `python3 "$C/runner.py"`；`cat "$C/results.txt" "$C/cancellation.json"`；`"$A" doc std/command`；§1.4 |
| **发送**：hub HTTP；Hermes 直连 JSON-RPC WS | `http.request` / `std/websocket` | ✅ 历史 Linux/Web/Android 经 hub 真一轮；✅ 历史 Linux 合成 WS Bearer/ticket 收发；未知：官方 WS 全套认证、发送、审批、中断 | `scripts/asuka-v2-probe.sh r4-shot` / `r7-shot` / `r7-android`；[Linux 回复 42](probes/asuka-v2-r4/03-replied.png)；`python3 "$W/runner.py"`；`cat "$W/requests.json"` |
| **连接错误与请求退出**：401/不可达/503 提示、离开页面 | `Response.status/ok()`、`catch`、组件 task 生命周期 | ✅ 历史 Linux 200/401/503/损坏 JSON/拒连/1s 超时、Bearer、组件移除取消 GET/POST/正文流；未知：TLS 下取消/上传中/跨端；❌ 取消请求不等于停止模型 | `python3 "$H/runner.py"`；`cat "$H/results.txt" "$H/requests.json"`；`python3 "$B/runner.py"`；§1.2/1.5 |
| **关窗与连接生命周期**：D0 可退出 | 原生宿主退出、task `defer`、`WebSocket.close` | ✅ 本轮 Linux dev/release 关窗后三条连接释放；❌ 本样例关窗时 WS 为 1006、未观察到 defer 标记；未知：跨端/真实服务/完整进程树的自动清理 | `cat "$J/dev-close.json" "$J/release-close.json" "$J/connections.json"`；§1.8 |
| **远端 TLS 与认证重定向**：HTTPS/WSS、Bearer/旧 token header | `http.request` / `websocket.connect`，平台证书校验 | ✅ 历史 Linux 公开 HTTPS 200、合成受信 HTTPS/WSS、链/主机名错误拒绝；❌ GET/302 的自定义 token 头跨端口/降级仍转发；未知：跨端/其他重定向类型 | `python3 "$L/runner.py"`；`python3 "$L/postcheck.py"`；`cat "$L/redirects.json"`；§1.6 |
| **事件**：hub HTTP+SSE，Hermes HTTP+WS | `http.events` / `websocket.connect` | ✅ 历史 Linux WS 有序消息、1000/4401/1006、主动关闭；✅ 历史 Linux 合成 SSE Bearer、续接 ID、多行数据、401；未知：真流式闭环及移动续接 | `cat "$W/results.txt" "$W/requests.json"`；`cat "$S/results.txt" "$S/requests.json"`；`python3 "$S/runner.py"` |
| **Markdown**：`app/markdown.go` 核心子集 | `markdown.View(text) { streaming: …; on link(url) { … } }` | ✅ 历史 Linux 未闭合粗体/围栏→完成、表格、字面 HTML、链接回调；✅ 历史静态子集对照；未知：完整等价与跨端行为 | `python3 "$P/runner.py"`；`scripts/asuka-v2-probe.sh r5-parity`；`"$A" doc std/markdown` |
| **主题 黑/白/灰** | `appearance.setColorScheme` + 自定义 token/state | ✅ 历史三套颜色与系统主题切换；❌ 历史本机材质/白主题文字对比度未达标；未知：≤100ms/可访问性 | `python3 "$N/runner.py"`；`python3 "$N/pixels.py"`；历史 `scripts/asuka-v2-probe.sh r2-shot` / `r2-test` |
| **液态/磨砂玻璃** | `material` + gradient/opacity/border/shadow | ✅ 历史容器事件/短点击与显式底色；未知：独立 pressed 外观；❌ 本机纯 material 对比度失败；❌ Linux/Android 无真背景模糊；✅ 历史 Web 模糊；未知：其他平台实机 | `cat "$N/events.txt" "$N/pixels.json"`；§1.3 源码复核命令；历史报告 §2.1 |
| **设置页**：分组、逐项说明、连接反馈 | `TextField(secure)` + `task(token, mode)` / `Toggle` / `Segmented` + `std/store` | ✅ 历史 Linux 真粘贴触发 Bearer、401、新模式隔离旧响应；✅ 历史保存重启；❌ 默认权限/保存反馈；未知：正式认证闭环及跨端 | `python3 "$V/runner.py"` / `python3 "$V/postcheck.py"`，§1.7；历史 `python3 "$T/runner.py"` / `scripts/asuka-v2-probe.sh r3-shot` |
| **i18n zh/en** | catalogs 编译成 `tr.*`、`i18n.setLocale`；与 roost 设置同步 | ✅ 历史 Linux 两种语言各 149 个文案值及参数对拍、代表性控件切换、复数、语言匹配；❌ 默认缺译/丢参数校验不严格；✅ 历史显式存储重启；未知：全量布局/时延/跨端 | `python3 "$I/runner.py"`；`"$A" i18n check "$I/missing"`；`"$A" check --json "$I/dropped"`；§1.0；历史 `cat "$T/restart-boot-results.txt"` |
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
| R1 | **只读会话列表窗口** | 连用户已运行的 hub，真 GTK 窗口列真实会话；dev 与解包 release 均验（本轮为计数模板及合成网络样例）；离线显式报错；不读数据库 |
| R2 | 点开 transcript，渲染 Markdown | 真会话逐条对拍正文/角色，长工具输出可展开；链接、代码与未知语法有明确行为；保留 Go adapter 读取，§1.1 不等于生产 JSONL 解析器迁完 |
| R3 | 设置页连接闭环 | 内联说明、401/不可达/503 的可复制修法、保存反馈，重启保持；先解决 §4.8 存储阻断；按 §1.2 区分 HTTP 状态和传输错误，并按 §1.6 验证最终 endpoint、证书失败和认证重定向策略；故障时不得显示保存成功；§1.7 的粘贴和模式切换样例须接正式认证并验逐字输入防抖 |
| R4 | composer 发一句、收一句 | 真 hub + 真模型；失败保留草稿；按 §1.5 区分发送结果未知与未发送，核对远端状态后才重试；继承明确的轮次超时，不依赖 command |
| R5 | 增量回复与掉线恢复 | 真长回复 + 断网重连，屏幕与最终 transcript 对拍；不重不漏，关闭后连接退出；§1.8 只验证合成连接释放，正常 WS close/完整退出清理需另验 |
| R6a | 审批 | 真需要审批的 turn，窗口操作后继续；通道/会话归属正确 |
| R6b | clarify | 真两问澄清，答案提交后同一 turn 继续 |
| R6c | Stop | 真长 turn 中断，窗口与服务状态一致；不得只取消本地等待 |
| R7 | 黑/白/灰主题与容器材质 | 先解决 §1.3 历史实测对比度失败，再验三主题、切换≤100ms及持久化、同一控件四态；真玻璃缺口单独列明 |
| R8 | 全量 zh/en 切换 | 全量 catalogs 对拍沿用 §1.0；另加 key/参数严格一致门禁；设置中切换、重启保持、上屏硬编码扫描；等原生语言反馈，中英文窄屏均读得下 |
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
   `http.postJSON` 默认 60s、无 timeout 参数，历史长轮次超时；应使用 `http.request(timeout:)`。历史错误/GET 取消实测见 §1.2，历史 POST/正文取消实测见 §1.5，远端已接收任务仍可完成；结果未知时不得自动重发，关闭等待不能代替远端 interrupt。
5. **刷新/布局不是自动成立**：远端列表变化不会让 `load` 自动重跑，需显式刷新或事件归并；固定侧栏需 `shrink: 0`。
   `SafeArea` 要逐屏使用；历史裸布局的 Send 中心落入手势栏，R6 探针已修，不能据此省略新屏的实测。
6. **测试能力不同**：历史 R8 对当时 199 条测试分类为 126 可搬 / 73 受阻，不是当前测试总量。
   fake host 无网络、`environment()` 固定 390×844、颜色为文本；文件级 state 跨 mount 保留。
   每个切片要有组件内状态隔离和真窗口/网络验收，不能把整套 Go 测试机械翻译。
7. **构建与平台缺口**：本轮原样模板 Linux dev 与含网络模块的 release 真窗口通过，历史空白模板独立运行通过，所需 GTK ≥4.14、libadwaita ≥1.5 来自 CLI 输出，其他发行版/Flatpak 未验。历史 gcc 16 在 std/svg 的 `-Werror` 失败，`CC=clang` 可绕过，本次沿用、未重测 gcc；历史默认渲染黑屏，本轮沿用 X11/Cairo 且关闭无障碍。
   Web 构建需相应工具链；macOS/Windows/iOS、跨端 Markdown、休眠恢复、GPU、无障碍和性能均未全面验收。
8. **设置存储不等价**：Linux `std/store` 在历史探针 `umask 022` 下写明文 `0644`，替换时不保留 `0600`；
   目录不可写仍正常返回，直接在 `flush` 后显示 Saved 会误报成功。默认路径也不是 D0 允许的配置目录。
   R3 需有错误可观察、路径明确且保持 `0600` 的持久化实现；`std/storage` 仍依赖同一后端。
   其他平台权限/凭据存储与磁盘满、断电原子性未知，不能由该 Linux 探针推断。

9. **文件读取不等于 transcript 迁移完成**：`fs.readText` 读整文件并替换损坏 UTF-8；JSON 解码成功不能证明原始字节有效。
   历史文件探针只验证简化合成消息结构；未验 Codex/Claude/pi 真格式、文件轮换、追加时的读取一致性、增量游标或大文件内存。
   `spawn` 只隔离线程，不提供这些语义；拟议 R1/R2 继续复用 Go adapter，经 hub 取数据，不恢复数据库读取。

10. **桌面 helper 清理不等价**：历史真窗口取消 `command.run` 后直接子进程终止，后代仍运行，见 §1.4。
    默认 API 不保证进程树清理；若拟引入桌面 helper，必须先补足并实测生命周期。继续经 hub/官方 HTTP+WS 可避开此依赖。

11. **i18n 校验与设置语义不同**：缺译、丢参数只 warning，构建成功不满足 roost 文案契约；
    历史全量文字值对拍可复用，但正式 R8 仍需严格 key/参数门禁和布局验收。
    `setLocale("")` 还依赖原生环境反馈；宿主自带 `asuka-locale` 文件，不能与 roost 保存语言出现双重来源冲突，见 §1.0。

12. **重定向与认证头**：历史证书校验的正反例通过，但 Linux GET/302 会自动跟随 HTTPS→HTTP；
    Bearer 跨 origin 被剥离，自定义 `X-Hermes-Session-Token` 仍被转发。默认传输不能直接承接旧双头逻辑，
    也不能靠检查最终 `Response.url` 阻止已经发生的转发。R3 要明确 endpoint 与重定向策略并逐端验收；
    该历史探针只用合成 token，未测试当前 Go 客户端是否存在相同行为，见 §1.6。

13. **关窗不能作为已完成协议清理的凭据**：本轮 dev/release 的三条连接释放，但 WS 为 `1006`，
    未观察到 task defer 标记；不能将需要确认的保存/Stop 仅放进该回调。辅助进程由运行器清理，
    跨端及真实服务生命周期仍缺证据，见 §1.8。

## 5. 三种走向的事实依据（不替用户拍板）

| 走向 | 支持它的已知事实 | 成本与未知 |
|---|---|---|
| **继续移植** | 本机 v0.2.10 原样模板 dev 可交互；本轮含网络模块的 release 可运行且关窗释放连接；历史原样模板 release 独立交互与原生粘贴/模式切换正反例通过；历史 HTTPS/WSS 及证书校验、全量 zh/en、command、只读文件、HTTP/WS/SSE、设置、Markdown 有实测；历史 Android/Web 有真一轮；可复用现有 Go hub/adapter | UI 与测试需改写；alpha 不保证稳定；原生材质/文字对比度已实测失败；真玻璃、凭据存储/保存失败反馈、认证重定向、完整设置认证、事件/审批/停止与逐端验收仍缺；桌面 helper 若派生后代须单独保证清理；i18n 须另加严格完整性门禁；POST 结果未知需核对远端状态；关窗不能依赖 task defer 完成正常 WS close |
| **暂缓留 v0.1.1** | 当前产品、Go UI 与既有测试继续可用；本次 build/vet/test 全绿，免立即承担语言重写 | 继续维护旧 CLI Linux 绕过；没有获得 v0.2 构建/语言体系；两版维护成本、稳定性和性能未同条件对拍 |
| **换 MyGo** | v0.2.10 随包 `docs/mygo.md` 描述 Go、自绘 UI/嵌入 WebView、软件截图渲染，存在复用 Go 数据层的可能 | **未安装、未实跑**；材料将手机列为 coming soon，不代表当前 MyGo 最新状态；浏览器发布、Android、玻璃、输入法、无障碍与成本均未知，不能判更适合 |

MyGo 资料复核：`sed -n '1,85p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/docs/mygo.md`。
本报告结束于探针与方案；任何走向都不在本轮自动启动。

## 6. 门禁与已自决

本次实跑，完整输出在 `$J/go-{build,vet,test}.log`、`$J/go-dbscan.log` 与 `$J/gates.json`：

```text
go build ./...                rc=0
go vet ./...                  rc=0
go test -count=1 ./...         rc=0（15 包 ok，5 包无测试）
rg -n 'state[.]db' app internal cmd   rc=1（无匹配），引用数 0
```

`asuka check` 对模板与网络样例均 rc=0；原样模板 `asuka test` rc=0。
主证据为三个真实窗口及服务端连接记录，没有新增仓库单测。
`go.mod`、`app/` 无修改；旧 CLI SHA-256 `809e71b3bc42805f4895fa3f339ac846b554c171c55b92d5ef05ff89cd483cf6`，
`go.mod` SHA-256 `2cc90ba29b96a74d1939e6362c08695590b18e17a8b441e572e61d78ab792170`，与上一轮记录一致。
本轮清单在 `$J/unchanged-hashes.json`，截图校验值在 `$J/sha256.json`。

**已自决（均可逆）**：

- 仓库只更新已有 `docs/ASUKA-V2.md`，唯一文件约束覆盖旧的 M 报告/PLAN 要求；不改 go.mod 或 app。
  交付包含外部代码、真 dev/release 窗口与截图，不是只读资料的文档轮。
- 保留能力映射、分轮方案、全部历史失败与三种走向依据；本轮补网络连接退出证据，
  不重复上一轮空白模板独立发布探针、不开始产品移植或排队任务、不替用户选择框架。
- 旧 `/tmp/asuka-probe-app` 已有工程，新建隔离目录；复用隔离 CLI，现成 aiohttp，无依赖安装；
  `.pi-lock` / `.pi/` 忽略规则已满足。Web 构建为可选，本轮未做；旧跨端记录不算本轮重验。
- 所有请求只访问本地合成服务；D0 禁读私库继续生效，SQLite 只保留历史合成库结论。
  release 只在 `/tmp` 构建解包，无用户目录安装，无 agent 进程；自起进程组已统一清理。
- 沿用 X11/Cairo 与关闭无障碍的历史配置，不重试 gcc/GPU；未追加真实模型对话。
  关窗的协议清理缺口写入阻断项，现有数据模块、跨端与完整产品的退出流程仍待逐项验证。
