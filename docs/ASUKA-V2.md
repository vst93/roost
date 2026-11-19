v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；不能直接升级 Go UI API。

本轮交付为 **Asuka v0.2.10 兼容性探针 + 迁移方案**。`go.mod` 仍为 v0.1.1，
未修改或删除 `app/`，未启动生产移植。日期：2026-11-20（北京时间），基线：`c8cef6e`。
本文收口原先分散的记录；[完整历史报告](https://github.com/vst93/roost/blob/c8cef6e0f4bf2ea6594cd7393f5cca8321a1e599/docs/ASUKA-V2.md)
保留每轮原文、失败与取舍。历史 R1–R8 是独立探针，不能算 roost 产品已经迁移。

## 1. 本轮真跑输出与截图

直接使用 `/tmp/asuka-v0210/asuka`；`go version -m` 显示 `mod github.com/egoist/asuka v0.2.10`。
没有重装依赖，没有覆盖 `~/go/bin/asuka`。指定的 `/tmp/asuka-probe-app` 已有历史工程，
原路径 `new → dev → Xvfb` 的记录见历史报告「收口验收」；本次保留它，在独立目录生成模板。

以下变量仅用于复现命令，不 export：

```sh
A=/tmp/asuka-v0210/asuka
P=/tmp/roost-asuka-v2-markdown-20261120
E=/tmp/roost-asuka-v2-20261119-orxy2xgp
Q=/tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l
S=/tmp/roost-asuka-v2-sse-20261120-review
```

```console
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-markdown-20261120/template-app
asuka: made /tmp/roost-asuka-v2-markdown-20261120/template-app
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-markdown-20261120/markdown-app
asuka: made /tmp/roost-asuka-v2-markdown-20261120/markdown-app
$ python3 /tmp/roost-asuka-v2-markdown-20261120/runner.py
TEMPLATE_WINDOW=PASS
MARKDOWN_PARTIAL=PASS
MARKDOWN_OPEN_FENCE=PASS
MARKDOWN_COMPLETE_TABLE_HTML=PASS
MARKDOWN_LINK_CALLBACK=PASS
CLEANUP=PASS
```

runner 用 `Xvfb -displayfd` 分配显示，设置 `CC=clang` 和隔离的 `XDG_CONFIG_HOME` / `XDG_DATA_HOME`，
去除子进程代理变量，再执行 `dbus-run-session -- "$A" dev "$P/template-app"`，
截图后停止模板，以相同方式运行 `markdown-app`。两次 `dev` 都是真 GTK 原生进程：

```text
# template-dev.log
asuka: compiled in 2.1 ms
asuka: the player built and started in 0.3s
asuka: linux (desktop) connected
asuka: running (loaded in 4.9 ms)
# markdown-dev.log
asuka: compiled in 4.8 ms
asuka: the player built and started in 0.3s
asuka: linux (desktop) connected
asuka: running (loaded in 13 ms)
```

Markdown CLI PID `3310983` → 原生 `asuka-host` PID `3311013`，详见 `$P/markdown-dev.log.processes`。
`check.log` 为空、`asuka check --json` rc=0；`cleanup.json` 中 Xvfb 与两个 dev 进程组均
`group_present: false`，结束 dev 的 `-15` 是 runner 主动发 SIGTERM。

| 实拍证据（已查看） | 证明的边界 |
|---|---|
| [模板窗口](</tmp/roost-asuka-v2-markdown-20261120/00-template.png>) | 计数 0、Add 按钮可见；本次不把模板点击算入验收 |
| [未闭合粗体](</tmp/roost-asuka-v2-markdown-20261120/01-partial.png>) | 输入 `A **partial`、`streaming: true`，显示粗体 partial，没有裸星号 |
| [未闭合代码围栏](</tmp/roost-asuka-v2-markdown-20261120/02-fence.png>) | 真点击 Fence 后，同一组件更新为粗体完整句子和代码块 `echo STREAM_OK` |
| [完成与链接回调](</tmp/roost-asuka-v2-markdown-20261120/04-link.png>) | 真点击 Complete，关闭 streaming 后表格 `alpha 22`、字面 `<b>literal HTML</b>` 可见；点 OPENPROBE，出现 `Captured: https://example.invalid/probe` |

链接由 `on link(url)` 捕获，未打开浏览器或访问该地址。这是合成正文的真实渲染/交互探针，
**不是模型流式回复或 hub 增量归并验收**；其他语法、长文本性能、Web/Android Markdown 仍未知。

首次模板 OCR 漏读白字蓝底 Add；截图已人工查看，模板自动断言改为计数文本。
第二次 OCR 将 `Stage` 读成 `stage`，阶段检查改为大小写归一化；正文断言和真点击保留。
失败原文在 `run-first.log` / `run-second.log`，最终 `run.log` 全绿。
日志仍有 DRI3、AT-SPI/DBus 警告，不能因此认定 GPU 或无障碍通过。
源码、OCR、日志、截图均留在 `$P`，`sha256.json` 保存源码和截图摘要；`/tmp` 清理后这些证据需重建。

## 2. 能力映射：现状 → v0.2 等价物 → 判定 → 证据

✅ 只针对写明的平台和范围；❌ 表示不兼容/不支持/不允许；未知表示没有对应实测。
标注「历史」的项目本轮没有重跑，原始记录与复现入口均保留。`$A/$P/$E/$Q/$S` 定义见 §1。

| roost 现状 | v0.2 等价物 | 判定与范围 | 证据命令 |
|---|---|---|---|
| Go `asuka/ui`、`signal`、`app`、`fonts`、`colors` | `.asuka` 组件、`state`、`effect`、`Window`、`Font`、颜色字面量 | ❌ 原 Go API 已移除；✅ 新模板 Linux 可运行，必须改写 UI | `go version -m "$A"`；`"$A" guide`；`cat "$P/template-dev.log"`；已确认的包缺失不重复探索 |
| `uitest` / `host/fake` | `asuka test` 的 `mount/tap/expect/frameOf/ops` | ✅ 历史 9 条迁移样例、8 条负对照；❌ fake host 无真实网络/子进程；宽屏与状态隔离需另验 | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage`；[R8 报告](M167-A11.md) |
| `asuka/ops` | 包仍在，动作编码层 | ✅ 包存在；未知：操作码/现有调用兼容性，不能由此推导 UI 可复用 | 已确认包事实；历史报告 §2；不是此次 Go UI 升级入口 |
| **读 state.db 列会话**（能力问题；roost 当前不读 agent 库） | `std/sqlite`，`sqlite.open` / `db.query` | ✅ 历史 `/tmp` 合成库两行；❌ 默认打开会写 WAL；❌ D0 禁止读取 agent 数据库 | `cat "$E/results.txt"`；`python3 "$Q/runner.py"`；`cat "$Q/filesystem.json"` |
| **真实会话列表**：官方 REST / hub | `std/http` + JSON 解码 | ✅ 历史真 hub/真窗口；保留 Go adapter，UI 可经 HTTP 读 | `scripts/asuka-v2-probe.sh up` / `shot`；[R1 截图目录](probes/asuka-v2-r1/)；历史报告 §3.1 |
| **transcript**：官方 messages / hub events 信封 | `http.get` + 结构体解码 + `List/Scroll` | ✅ 历史真窗口；官方返回 `{session_id,messages}`，hub 是 `{events}`，不能混用 | `scripts/asuka-v2-probe.sh r5-shot`；[真 transcript](probes/asuka-v2-r5/01-transcript.png) |
| **桌面进程能力** | `std/command` 的 `command.run` | ✅ 历史 `/bin/echo` rc=0；❌ 手机/Web unsupported；❌ 不得据此启动 agent | `cat "$E/results.txt"`（echo）；`"$A" doc std/command`；历史报告 §2.2/§4 |
| **发送**：hub HTTP；Hermes 直连 JSON-RPC WS | `http.request` / `std/websocket` | ✅ 历史 Linux/Web/Android 经 hub 真一轮；未知：v0.2 官方 WS 全套认证、发送、审批、中断 | `scripts/asuka-v2-probe.sh r4-shot` / `r7-shot` / `r7-android`；[Linux 回复 42](probes/asuka-v2-r4/03-replied.png)；历史报告 §1.5/§3.4/§3.5 |
| **事件**：hub HTTP+SSE，Hermes HTTP+WS | `http.events` / `websocket.connect` | ✅ 历史真实 WS 握手；✅ 上轮 Linux 合成 SSE Bearer、续接 ID、多行数据、401；未知：真流式产品闭环及移动续接 | `cat "$S/results.txt" "$S/requests.json"`；`python3 "$S/runner.py"`；历史报告顶部 SSE 复核 |
| **Markdown**：`app/markdown.go` 核心子集 | `markdown.View(text) { streaming: …; on link(url) { … } }` | ✅ 本轮 Linux 未闭合粗体/围栏→完成、表格、字面 HTML、链接回调；✅ 历史静态子集对照；未知：完整等价与跨端行为 | `python3 "$P/runner.py"`；`scripts/asuka-v2-probe.sh r5-parity`；`"$A" doc std/markdown` |
| **主题 黑/白/灰** | `appearance.setColorScheme` + 自定义 token/state | ✅ 历史三套颜色切换；黑/白可借系统，灰要自建 token；未知：全量对比度/≤100ms/可访问性 | `scripts/asuka-v2-probe.sh r2-shot` / `r2-test`；[R2 截图目录](probes/asuka-v2-r2/) |
| **液态/磨砂玻璃** | `material` + gradient/opacity/border/shadow | ✅ 容器视觉原语；❌ Linux/Android 原生 material 无真背景模糊；✅ 历史 Web 模糊截图；未知：自定义真玻璃、mac/iOS/Windows 实机 | `scripts/asuka-v2-probe.sh r2-shot`；历史报告 §2.1；上游 Linux `view.c` 明说 GTK 不能模糊 view 后方 |
| **设置页**：分组、逐项说明、连接反馈 | `TextField(secure)` / `Toggle` / `Segmented` + `std/store` | ✅ 历史 Linux 控件、内联说明、Save、三态提示及持久化；未知：手机/Web 全页交互、粘贴即连 | `scripts/asuka-v2-probe.sh r3-shot` / `r3-test`；`cat "$E/first-results.txt" "$E/results.txt"`（store run 1→2） |
| **i18n zh/en** | `asuka i18n`、生成 `tr.*`、`i18n.setLocale` + store | ✅ 历史即时切换与重启持久化；未知：生产全量文案迁移与各端排版 | `scripts/asuka-v2-probe.sh r3-shot` / `r3-test`；`cat "$E/results.txt"`（en=Settings、zh=设置） |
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
| R2 | 点开 transcript，渲染 Markdown | 真会话逐条对拍正文/角色，长工具输出可展开；链接、代码与未知语法有明确行为 |
| R3 | 设置页连接闭环 | 内联说明、401/不可达/503 的可复制修法、保存反馈，重启保持；逐项验证凭据处理 |
| R4 | composer 发一句、收一句 | 真 hub + 真模型；失败保留草稿；继承明确的轮次超时，不依赖 command |
| R5 | 增量回复与掉线恢复 | 真长回复 + 断网重连，屏幕与最终 transcript 对拍；不重不漏，关闭后连接退出 |
| R6a | 审批 | 真需要审批的 turn，窗口操作后继续；通道/会话归属正确 |
| R6b | clarify | 真两问澄清，答案提交后同一 turn 继续 |
| R6c | Stop | 真长 turn 中断，窗口与服务状态一致；不得只取消本地等待 |
| R7 | 黑/白/灰主题与容器材质 | 三主题真截图、对比度、切换≤100ms及持久化；真玻璃缺口单独列明，不能降判据 |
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
   无可验方案前，真玻璃契约仍是阻断项。
3. **手机/Web 无 command**：不能运行桌面 helper 或 agent；发送必须经现有 hub 或官方 HTTP/WS。
   D0 本来就禁止客户端启动 agent，command 探针不是发送授权。浏览器无 os.env，配置要显式走 store/设置页。
4. **传输协议不能混称**：hub 用 HTTP+SSE，Hermes 直连用 HTTP+WS；握手通过不等于发送/审批/Stop 完成。
   `http.postJSON` 默认 60s、无 timeout 参数，历史长轮次超时；应使用 `http.request(timeout:)` 并保留用户可解释的取消行为。
5. **刷新/布局不是自动成立**：远端列表变化不会让 `load` 自动重跑，需显式刷新或事件归并；固定侧栏需 `shrink: 0`。
   `SafeArea` 要逐屏使用；历史裸布局的 Send 中心落入手势栏，R6 探针已修，不能据此省略新屏的实测。
6. **测试能力不同**：历史 R8 对当时 199 条测试分类为 126 可搬 / 73 受阻，不是当前测试总量。
   fake host 无网络、`environment()` 固定 390×844、颜色为文本；文件级 state 跨 mount 保留。
   每个切片要有组件内状态隔离和真窗口/网络验收，不能把整套 Go 测试机械翻译。
7. **构建与平台缺口**：历史 gcc 16 在 std/svg 的 `-Werror` 失败，`CC=clang` 可绕过，本次沿用、未重测 gcc。
   Web 构建需相应工具链；macOS/Windows/iOS、跨端 Markdown、休眠恢复、GPU、无障碍和性能均未全面验收。

## 5. 三种走向的事实依据（不替用户拍板）

| 走向 | 支持它的已知事实 | 成本与未知 |
|---|---|---|
| **继续移植** | 本机 v0.2.10 真原生窗口可跑；数据网络、设置、i18n、Markdown 有实测；历史 Android/Web 有真一轮；可复用现有 Go hub/adapter | UI 与测试需改写；alpha 不保证稳定；Linux/Android 真玻璃、完整事件/审批/停止与逐端验收仍缺 |
| **暂缓留 v0.1.1** | 当前产品、Go UI 与既有测试继续可用；本次 build/vet/test 全绿，免立即承担语言重写 | 继续维护旧 CLI Linux 绕过；没有获得 v0.2 构建/语言体系；两版维护成本、稳定性和性能未同条件对拍 |
| **换 MyGo** | v0.2.10 随包 `docs/mygo.md` 描述 Go、自绘 UI/嵌入 WebView、软件截图渲染，存在复用 Go 数据层的可能 | **未安装、未实跑**；材料将手机列为 coming soon，不代表当前 MyGo 最新状态；浏览器发布、Android、玻璃、输入法、无障碍与成本均未知，不能判更适合 |

MyGo 资料复核：`sed -n '1,85p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/docs/mygo.md`。
本报告结束于探针与方案；任何走向都不在本轮自动启动。

## 6. 门禁与已自决

本次实跑，完整输出在 `$P/go-{build,vet,test}.log` 与 `gates.json`：

```text
go build ./...                rc=0  1.77s
go vet ./...                  rc=0  0.11s
go test -count=1 ./...         rc=0  10.20s
rg -n 'state.db' app internal cmd   rc=1（无匹配），引用数 0
```

**已自决（均可逆）**：

- 只修改已有 `docs/ASUKA-V2.md`；遵守本轮唯一文件约束，不另写 M 报告、不改 PLAN、不改 go.mod/app。
  这是随真 dev 进程、截图和外部探针源码交付的报告，不是只读资料的文档轮。
- 从 1,514 行叠加记录收口为能力矩阵、迁移切片与边界；完整历史保存在固定提交链接，历史仓库探针未改。
- 本次只补 Markdown 流式边界/链接回调，未重做上一轮 SSE 或 SQLite；模板启动仅为本轮必需的真跑基线。
- 使用 `/tmp` 自建工程与合成正文，不连接 agent、不读其数据库、不发新模型请求；所有运行进程已清理。
  现有 `.pi-lock` / `.pi/` 忽略规则满足开工要求，没有额外提交。
