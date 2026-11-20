v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；玻璃材质、设置存储和认证重定向仍有阻断。

2026-11-20（北京时间），本轮基线 `121f42b`。交付为 **Asuka v0.2.10 兼容性探针 + 迁移方案**。
本轮复跑原样模板 Linux dev 真窗口，确认点击、截图与进程清理，并收敛已有探针结论供复核；未开展新的兼容性分支或正式移植。
`go.mod` 仍为 v0.1.1，`app/` 未修改。仓库只更新本文件；不推进 herdr-core / UI 排队项，不替用户选择框架。

[上一版完整取证报告](https://github.com/vst93/roost/blob/121f42b11c1e115026d3e2a487fd548ac06b5ae2/docs/ASUKA-V2.md)
保留逐项请求、响应、失败、负对照与限制，下文简称「历史详报」。
[早期完整报告](https://github.com/vst93/roost/blob/c8cef6e0f4bf2ea6594cd7393f5cca8321a1e599/docs/ASUKA-V2.md)
保留 R1–R8 等既有探针。**历史探针通过不等于 roost 产品已经迁移，本轮也没有重跑这些能力项。**

## 1. 本轮真窗口与原始输出

直接使用 `/tmp/asuka-v0210/asuka`；`go version -m` 为 `mod github.com/egoist/asuka v0.2.10`。
`/tmp/asuka-probe-app` 已有历史工程，因此用新 `/tmp` 目录运行同一 `asuka new` 命令，避免覆盖。
模板生成后未修改 `app.asuka` / `asuka.toml`，SHA-256 前后相同；未安装依赖。

```sh
D=/tmp/roost-asuka-v2-review-20261120-3m6lxx37
A=/tmp/asuka-v0210/asuka
```

```console
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-review-20261120-3m6lxx37/template
asuka: made /tmp/roost-asuka-v2-review-20261120-3m6lxx37/template
$ python3 /tmp/roost-asuka-v2-review-20261120-3m6lxx37/runner.py
TEMPLATE_CHECK_AND_TEST=PASS
TEMPLATE_DEV_NATIVE_WINDOW_AND_CLICK=PASS
GENERATED_TEMPLATE_UNMODIFIED=PASS
PROBE_PROCESSES_CLEANED=PASS
```

运行器 rc=0；`template-test.log` 原文为 `ok Add counts`、`ok 1 test passed in 5.88s`（只作回归）。
真进程链记录在 `$D/processes.txt`：`dbus-run-session` **3714828** → Asuka CLI **3714830** → `asuka-host` **3715451**。
使用独立 `Xvfb -displayfd … -screen 0 1280x900x24 -nolisten tcp`、openbox，实际执行
`dbus-run-session -- "$A" dev -p linux "$D/template"`，日志末段：

```text
asuka: linux (desktop) connected
asuka: running (loaded in 5.1 ms)
```

运行器为子进程设置独立 XDG config/data/cache，移除代理及继承的 ASUKA_* 变量，使用
`CC=clang GDK_BACKEND=x11 GSK_RENDERER=cairo GTK_A11Y=none`。
Xvfb 中用 xdotool 点击原生 Add 按钮，OCR 和实际查看截图均确认 `template: 0 → template: 1`：

- [启动截图](/tmp/roost-asuka-v2-review-20261120-3m6lxx37/01-template-initial.png)
- [点击后截图](/tmp/roost-asuka-v2-review-20261120-3m6lxx37/02-template-clicked.png)
- [运行器](/tmp/roost-asuka-v2-review-20261120-3m6lxx37/runner.py)、[真跑日志](/tmp/roost-asuka-v2-review-20261120-3m6lxx37/run.log)、[进程清理记录](/tmp/roost-asuka-v2-review-20261120-3m6lxx37/cleanup.json)

`cleanup.json` 中所记录进程的 `remaining_live_processes: []`；这次由运行器回收进程组，未重复上一轮「关窗协议清理」探针。
点击后 PNG 的 SHA-256：`3906acc01f95712d62ba7718d4c2e004402dcc8806d6102f5a15cd139a355d2b`，完整清单见 `$D/sha256.json`。
portal fallback / DRI3 警告仍存在，软件渲染跑通不能证明 GPU 或无障碍通过。
**本轮源码、截图和日志只在 `/tmp`，清理该目录会丢失产物；仓库保留报告与校验值。**

## 2. 能力映射与证据命令

✅ 仅限写明的平台和范围；❌ 是不兼容、不支持或 D0 不允许；未知表示缺少对应验收。
除「本轮模板」外均为历史证据。本轮确认以下目录仍存在（`$D/history-inventory.json`），并复核 SQLite、材质、存储的原始结果；没有把读取日志算成重新执行探针。
复现变量（均不 export）：

```sh
E=/tmp/roost-asuka-v2-20261119-orxy2xgp
Q=/tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l
F=/tmp/roost-asuka-v2-fs-20261120-vvtd64j7
C=/tmp/roost-asuka-v2-command-20261120-e3le2ceh
H=/tmp/roost-asuka-v2-http-20261120-dbuyilrk
W=/tmp/roost-asuka-v2-ws-20261120-3ijp2cz0
S=/tmp/roost-asuka-v2-sse-20261120-review
B=/tmp/roost-asuka-v2-post-20261120-ob0gs9vk
L=/tmp/roost-asuka-v2-tls-20261120-6px67n66
P=/tmp/roost-asuka-v2-markdown-20261120
N=/tmp/roost-asuka-v2-native-20261120-6ant6i11
T=/tmp/roost-asuka-v2-store-20261120-khnjgabr
V=/tmp/roost-asuka-v2-input-20261120-4pti3es6
I=/tmp/roost-asuka-v2-i18n-20261120-4ydw_b9u
U=/tmp/roost-asuka-v2-launch-20261120-qqxrltl5
J=/tmp/roost-asuka-v2-close-20261120-i0_8myon
```

表中的 `cat` 读取既有证据；`runner.py` / `scripts/asuka-v2-probe.sh` 是重现入口，重跑可能覆盖对应目录的历史产物。

| roost 现状 | v0.2 等价物 | 判定与范围 | 证据命令 |
|---|---|---|---|
| Go `asuka/ui` / `signal` / `app` / `fonts` / `colors` | `.asuka` 组件、state/effect、Window、Font、颜色字面量 | ❌ 原 Go API 已移除；✅ 本轮模板原生窗口与交互；需要改写 UI | `go version -m "$A"`；`cat "$D/template-dev.log" "$D/run.log"`；已确认包缺失不再探索 |
| `ops` / `uitest` / `host/fake` | ops 动作编码；`asuka test` 的 mount/tap/expect/frameOf | ✅ ops 包仍在、历史 9 条样例与 8 条负对照；❌ 无 Go UI 兼容保证，fake host 无真实网络/子进程 | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage`；[R8 报告](M167-A11.md) |
| Linux 发布包 | `asuka build -p linux`，ELF + share 资源 | ✅ 历史原样模板脱离 dev/源码独立运行；含网络模块 release 也真跑；未知：完整产品、其他发行版 | `cat "$U/build.log" "$U/release-processes.txt" "$J/build.log"`；历史详报 §1.0a/1.8 |
| **读 state.db 列会话**（能力问题；现产品禁止读 agent 库） | `std/sqlite`：open/query | ✅ 历史 `/tmp` 合成库两行；❌ 默认打开会写 WAL；❌ D0 禁止读 agent 数据库 | `cat "$E/results.txt" "$Q/filesystem.json"`；`python3 "$Q/runner.py"` |
| **会话列表**：官方 REST / hub | `std/http` + JSON 结构体解码 | ✅ 历史真 hub/窗口；可以继续复用 Go adapter | `scripts/asuka-v2-probe.sh up` / `shot`；[R1 截图](probes/asuka-v2-r1/) |
| **transcript**：官方 messages / hub events | HTTP + List/Scroll | ✅ 历史真窗口；官方 `{session_id,messages}` 与 hub `{events}` 不可混用 | `scripts/asuka-v2-probe.sh r5-shot`；[正文截图](probes/asuka-v2-r5/01-transcript.png) |
| 本地 transcript：Go adapter 只读 JSONL | `std/fs` readText + spawn + JSON | ✅ 历史合成文件内容/mtime 不变、残行/I/O 错误可见；❌ 损坏 UTF-8 被替换；未知：真实格式、并发追加、大文件、跨端 | `cat "$F/results.txt"`；`cmp "$F/before.json" "$F/after.json"`；历史详报 §1.1 |
| **发送：桌面进程能力** | `std/command` command.run | ✅ 历史 Linux 参数/stdin/cwd/env、exit/stderr、直接子进程取消；❌ 后代仍运行；❌ 手机/Web unsupported；❌ 不得启动 agent | `python3 "$C/runner.py"`；历史详报 §1.4 |
| **发送：经 hub / 官方服务** | hub HTTP+SSE；Hermes HTTP+WS | ✅ 历史真端一轮与合成 HTTP/WS/SSE；未知：完整认证、审批/Stop/断线恢复；不能将 hub 写成 WS 服务 | `scripts/asuka-v2-probe.sh r7-shot` / `r7-android`；`cat "$W/results.txt" "$S/results.txt"` |
| HTTP 错误/取消与重复发送 | `http.request(timeout:)` / task / `http.events` | ✅ 历史状态/网络错误、GET/POST 取消、SSE Bearer/续接 ID；❌ 本地取消后服务端已收任务仍可完成 | `python3 "$H/runner.py"`；`python3 "$B/runner.py"`；历史详报 §1.2/1.5 |
| TLS 与认证重定向 | http.request / websocket.connect 的平台实现 | ✅ 历史 Linux HTTPS/WSS、错误证书拒绝；❌ GET/302 降级与跨 origin 自定义 token header 转发；未知：跨端/其他重定向 | `cat "$L/redirects.json"`；`python3 "$L/postcheck.py"`；历史详报 §1.6 |
| **Markdown**：现有核心子集 | `std/markdown`：markdown.View、streaming、on link | ✅ 历史 Linux 未闭合粗体/围栏→完成、表格、字面 HTML、链接回调；未知：完整等价与跨端 | `python3 "$P/runner.py"`；`scripts/asuka-v2-probe.sh r5-parity`；`"$A" doc std/markdown` |
| **黑/白/灰主题** | appearance.setColorScheme + token/state | ✅ 历史三套颜色、系统主题切换；❌ material/部分白主题文字对比度未达标；未知：≤100ms、完整四态 | `cat "$N/pixels.json" "$N/events.txt"`；`python3 "$N/pixels.py"` |
| **液态/磨砂玻璃** | material + gradient/opacity/border/shadow | ✅ 可在容器/控件做近似；❌ Linux/Android 无真背景模糊；✅ 历史 Web 模糊；未知：其他平台实机 | 历史详报 §1.3；`sed -n '246,258p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/platform/linux/src/view.c` |
| **设置页**：分组、说明、认证与反馈 | TextField(secure)、Toggle/Segmented、task、std/store/storage | ✅ 历史真粘贴→Bearer/401、模式切换隔离旧响应、保存重启；❌ 默认权限/保存失败反馈；未知：完整认证与跨端 | `python3 "$V/runner.py"` / `python3 "$V/postcheck.py"`；`cat "$T/summary.txt" "$T/unwritable-results.txt"` |
| **i18n zh/en** | catalogs→tr.*、i18n.setLocale | ✅ 历史每语言 149 个文案值/参数对拍、代表控件切换、复数、保存重启；❌ 缺译/丢参数仅 warning；未知：全量布局/时延/跨端 | `python3 "$I/runner.py"`；`"$A" i18n check "$I/missing"`；`"$A" check --json "$I/dropped"`；历史详报 §1.0 |
| **移动端** | Android 原生控件、SafeArea、environment | ✅ 历史 Android 列表→正文→发送→回复、48dp/安全区探针；❌ command；未知：iOS、完整产品、全部机型 | `scripts/asuka-v2-probe.sh r6-shot` / `r7-android`；[Android 回复](probes/asuka-v2-r7/12-android-replied.png) |
| **Web** | WASM + DOM，经 hub 连接 | ✅ 历史 Chromium 真一轮与 CORS 拒绝；❌ command/os.env；未知：完整产品；本轮未构建或安装 Zig | `scripts/asuka-v2-probe.sh r7-shot`；[Web 回复](probes/asuka-v2-r7/05-replied.png)、[CORS 拒绝](probes/asuka-v2-r7/06-cors-off.png) |
| 退出与连接生命周期 | 宿主退出、task defer、WebSocket.close | ✅ 历史 Linux dev/release 关窗释放 HTTP/SSE/WS；❌ 样例 WS 为 1006、无 defer 标记；未知：跨端/真实服务/完整进程树 | `cat "$J/dev-close.json" "$J/release-close.json" "$J/connections.json"`；历史详报 §1.8 |

**SQLite 边界**：历史 `$Q` 是 Python 自建 DELETE journal 夹具。仅 open/SELECT 仍改变 hash/mtime、文件头 `[1,1]→[2,2]`；
`mode=ro` 报错误 8，静态夹具加 `immutable=1` 可读且未改；缺失库 `mode=ro` 报错误 14、未创建文件。
原因是 open 主动执行 WAL/synchronous pragma。这不证明活跃 WAL 库安全，也不授权恢复 agent 数据库读取。

## 3. 阻断项与迁移准入条件

| 阻断/限制 | 事实及下一步判据 |
|---|---|
| **语言/API 断层** | C 核心 + Asuka 语言应用；alpha 无 API 稳定性、无迁移指南。旧 Go UI 与测试必须重写，不能仅修改 go.mod。历史规模计数只作参考，不是工期估算。 |
| **玻璃与自定义样式** | Linux/Android 无真背景模糊；容器用透明底、渐变、描边、阴影只能近似。历史纯 material 主文对比度黑/白/灰为 1.35/2.47/1.31，白主题部分次文也低于 4.5:1；hover/pressed 截图相同，完整四态未通过。须逐主题上屏量对比度，真模糊需 native package/自绘另验。说明必须内联，不能改成浮层。 |
| **手机/Web 发送路径** | command 不可用；D0 也禁止任何端启动 agent。保留用户独立运行的 Go hub/官方服务，以 HTTP+SSE 或 HTTP+WS 发收；不依赖桌面 helper。 |
| **凭据/设置存储** | 历史 store 在 umask 022 下明文 0644；先设 0600 再保存又变 0644；不可写时 write/flush 仍返回、界面误显 Saved。storage 使用同一后端，默认路径不满足 D0。正式连接前须有错误可观察、路径明确、保持 0600 的方案；跨端凭据存储/磁盘满/原子性未知。 |
| **认证与网络错误** | Linux GET/302 自动跟随 HTTPS→HTTP；Bearer 跨 origin 被剥离，但自定义 X-Hermes-Session-Token 仍转发。不能直接照搬双头逻辑，也不能等检查最终 URL 才阻止泄漏。WS 握手错误含完整 ticket URL、缺可判别 HTTP 状态；Web 无 WS 自定义 headers。须定义端点/重定向策略、脱敏、401 反馈并逐端验收。历史只用合成 token，未判定现 Go 客户端有同样行为。 |
| **取消/超时不等于远端停止** | http.postJSON 默认 60s、无 timeout 参数；长轮次需 http.request(timeout:)。POST 本地取消后远端可能已执行，必须区分「未发送」与「结果未知」，核对后才重试。关闭等待不能替代 interrupt。 |
| **退出与 helper 清理** | 历史 command 取消只杀直接子进程，后代继续运行；关窗释放连接但 WS 1006、未见 task defer。不要仅在退出回调里保存或 Stop；若引入 helper，先证明进程树收净。样例失败不等于所有 defer 场景无效。 |
| **文件/事件与布局** | readText 整文件读且替换损坏 UTF-8，未验真实格式/并发追加/轮换/大文件。继续复用 Go adapter；列表刷新需显式触发/事件归并。固定侧栏需 shrink:0，SafeArea 与 48dp 逐屏量，不沿用曾压进手势栏的布局。 |
| **i18n 完整性与持久化** | 缺译/丢参数仍 rc=0，须额外严格校验 key/参数集合。setLocale("") 依赖原生反馈，不能用同一回调读数判断最终画面；宿主 asuka-locale 与 roost 设置需明确优先级和允许路径。历史文案对拍不是全量 UI 排版验收。 |
| **测试与平台证据** | 历史 R8 的 199 条测试分类是当时快照；fake host 无网络、environment 固定 390×844、颜色为文本、文件 state 跨 mount 保留。测试须隔离状态并随切片搬，不能机械翻译后宣布等价。Linux 当前只复验 clang/X11/Cairo；历史 gcc 16 的 std/svg -Werror 失败与默认渲染黑屏未重测。GTK ≥4.14 / libadwaita ≥1.5；GPU、无障碍、性能、其他发行版/macOS/Windows/iOS 仍缺完整实机证据。 |

## 4. 分轮移植方案（复核后才派工）

以下均是**拟议的正式产品切片**，没有在本轮开始；不把历史同名探针当作已经完成。
保留 Go CLI/hub/adapter，每轮只替换一个可演示 UI 切片，旧客户端供行为对照；服务由用户独立运行。

| 轮次 | 一个可演示切片 | 验收与依赖 |
|---|---|---|
| R1 | **只读会话列表窗口** | 连已运行 hub，真 GTK dev 和解包 release 列真实会话；离线显式报错、不读数据库。 |
| R2 | transcript + Markdown | 真会话对拍角色/正文，长工具输出可展开，代码/链接/未知语法行为明确；复用 Go adapter。 |
| R3 | 设置页连接闭环 | 分组/逐项内联说明、401/不可达/503 可复制修法、保存反馈和重启保持；先解存储与认证重定向阻断，验粘贴、逐字输入防抖、认证切换隔离。 |
| R4 | 发一句、收一句 | 真 hub + 真模型，失败保留草稿；结果未知先核对，不自动重发；不依赖 command。 |
| R5 | 增量回复与掉线恢复 | 真长回复 + 断网重连，不重不漏，与最终 transcript 对拍；退出/正常 WS close 及完整进程清理另验。 |
| R6a | 审批 | 真需要审批的 turn，按按钮后同一 turn 继续；通道与会话归属正确。 |
| R6b | clarify | 真两问，逐项作答后同一 turn 继续。 |
| R6c | Stop | 真长 turn 中断，窗口和服务状态一致，不把本地取消冒充成功。 |
| R7 | 黑/白/灰与容器材质 | 三主题主文 ≥7:1、次文 ≥4.5:1，≤100ms 切换并持久化；同控件四态；真玻璃缺口如实标明。 |
| R8 | 全量 zh/en | key/参数严格门禁、上屏硬编码扫描，设置切换/重启保持；等原生反馈，窄屏两语言读得下。 |
| R9 | Android 主流程 | 模拟器连 hub→读→发→回复，48dp、SafeArea、系统栏、恢复连接逐项实测。 |
| R10 | Web 主流程 | 真浏览器同一闭环，origin/CORS、配置持久化、401、续接；不依赖 os.env。 |

双接 herdr 的通道标识、显式选择和 workspace 硬校验必须随对应 adapter 保持。
macOS/Windows/iOS 需各自平台演示轮，不能由 Linux/Android 推断完成。最终替换产品入口前重跑 F1–F6 真证据，并写清未回归范围。

## 5. 三种走向的事实依据（不替用户拍板）

| 走向 | 已有事实 | 成本与未知 |
|---|---|---|
| **继续移植** | 本轮原样模板真窗口可交互；历史 Linux release、数据接口、Markdown、设置/i18n、Android/Web 有分项实测；可保留 Go hub/adapter。 | UI/测试需改写，alpha 无稳定性保证；玻璃、存储、认证/事件、完整产品生命周期及跨端验收仍有缺口。按第 4 节切片才可逐轮评估。 |
| **暂缓留 v0.1.1** | 现有 Go 客户端和测试保留，本轮 build/vet/test 全绿。 | 继续维护旧 CLI Linux 绕过；无法直接使用 v0.2 语言/构建体系。两版维护成本、稳定性和性能未做同条件对拍。 |
| **换 MyGo** | v0.2.10 随包 docs/mygo.md 描述 Go、自绘 UI/嵌入 WebView、软件截图渲染，有复用 Go 数据层的可能。 | **未安装、未实跑**；随包材料将手机列为 coming soon，不能代表 MyGo 最新状态。Web/Android、玻璃、输入法、无障碍和迁移成本均未知，不能据此判定更适合。 |

MyGo 资料入口：`sed -n '1,85p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/docs/mygo.md`。
本交付结束于探针与方案；任何产品移植轮或替换框架都等待主线程复核后的任务，不由本探针自动启动。

## 6. 本轮门禁与已自决

完整输出：`$D/go-{build,vet,test}.log`、`$D/go-dbscan.log`、`$D/gates.json`。

```text
go build ./...                       rc=0
go vet ./...                         rc=0
go test -count=1 ./...               rc=0（15 包 ok，5 包无测试）
rg -n 'state[.]db' app internal cmd   rc=1（无匹配），引用数 0
```

原样模板 `asuka check` / `asuka test` 均 rc=0，主证据是第 1 节的真窗口和点击截图。
`$D/before-hashes.json` 与 `$D/after-hashes.json` 相同：旧 CLI SHA-256
`809e71b3bc42805f4895fa3f339ac846b554c171c55b92d5ef05ff89cd483cf6`；go.mod SHA-256
`2cc90ba29b96a74d1939e6362c08695590b18e17a8b441e572e61d78ab792170`。未新增仓库单测，未修改现有应用。

**已自决（均可逆）**：

- 仓库已有本报告，唯一文件约束优先于旧 M 报告/PLAN 条款，本轮只更新此文件；外部执行了真实探针，不是只读资料的 docs-only 轮。
- 复跑任务书必需的原样模板；上一轮关窗连接探针不回炉。将历史长记录保留在明确提交链接中，本报告保留能力、失败边界与复现入口，不继续无界追加探针。
- 隔离 `/tmp` 工程与 XDG 目录，沿用 clang/X11/Cairo，不覆盖已有工程或 v0.1 CLI；无依赖安装，无代理 export；`.pi-lock` / `.pi/` 已在忽略规则中。
- D0 禁读 agent 私库优先，SQLite 只引用合成库证据；本轮不访问 agent 服务或真实凭据、不启动 agent。Web 构建可选，本轮未做。
