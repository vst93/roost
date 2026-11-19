v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；不能直接升级 Go UI API。

## 2026-11-20 SSE 续接边界复核（基线 f8b309a）

本次交付仍是兼容性探针与方案；已有能力矩阵及 R1–R8 记录保留为历史证据，
不把它们重新算作生产移植。补齐一个数据通道缺口：**hub 是 HTTP + SSE，Hermes 直连才是 HTTP + WS**。
连上 SSE 或收到 WS 握手不等于流式回复、审批与 Stop 已迁移。

证据目录 `$S=/tmp/roost-asuka-v2-sse-20261120-review`，全部源码、截图和日志均在仓库外。
`/tmp/asuka-probe-app` 已有历史工程，本次保留它，在独立路径生成干净模板：

```console
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-sse-20261120-review/template-app
asuka: made /tmp/roost-asuka-v2-sse-20261120-review/template-app
$ python3 /tmp/roost-asuka-v2-sse-20261120-review/runner.py
TEMPLATE_WINDOW=PASS
event 41: status / first
event 42: transcript / second
line
stream loop exited
HTTP status: 401
DONE
SSE_TRANSPORT=PASS (Bearer, resume ID, multiline, 401)
```

runner 用 `Xvfb -displayfd` 起独立显示，在隔离的 `XDG_CONFIG_HOME` / `XDG_DATA_HOME` 下执行
`CC=clang dbus-run-session -- /tmp/asuka-v0210/asuka dev "$S/template-app"`，截图后停止模板，
再运行 `$S/sse-app`。未安装依赖；去除运行环境的代理变量；未连接 agent、读取其数据库或发模型请求。
两个 `dev` 日志均有 `linux (desktop) connected` 和 `running`：模板加载 5.1 ms，SSE 探针加载 10 ms。
SSE 的 CLI PID 3292892 → 原生 `asuka-host` PID 3292923，见 `processes.txt`。

- [本次模板真窗口](</tmp/roost-asuka-v2-sse-20261120-review/template.png>)：原生 GTK 窗口、计数 0、Add 按钮；本次不宣称点击验收。
- [本次 SSE 真窗口](</tmp/roost-asuka-v2-sse-20261120-review/sse.png>)：两条事件、多行正文、退出循环和 401 均可见；两张截图已查看。
- `requests.json`：三次实际请求依次为 `/events`（鉴权成功、无续接 ID）、`/events`（鉴权成功、`Last-Event-ID: 41`）、`/denied`（故意错误凭据）。三次均带 `Accept: text/event-stream`。
- `cleanup.json`：Xvfb 和两个 dev 进程组均 `group_present: false`；fixture HTTP 服务已关闭。`sha256.json` 记录截图与探针摘要。

| 能力 | 本次判定 | 证据与边界 |
|---|---|---|
| SSE Bearer + 断线续接 | ✅ Linux 真实原生网络栈 | `http.events(url, headers: […], reconnect: true, timeout: 5s)`；fixture 关闭首连接，第二次请求带 ID 41，屏幕收到 ID 42 |
| 多行 `data:`、事件类型与 ID | ✅ | `results.txt` 逐字断言 `status/41/first` 与 `transcript/42/second\nline` |
| 401 错误传播 | ✅，本次采用默认 `reconnect: false` | 进入 `catch http.HTTPError.status(code)`，屏幕显示 401；未把空流当成功 |
| 真 hub 的增量回复、掉线去重、审批、Stop | 未知：未在本次窗口验证 | fixture 仅证明传输层；需要下表 R4b 的真 hub/模型闭环，不用这个 PASS 替代 |
| Web / Android 上的 SSE 续接 | 未知：本次未跑 | 历史 Web/Android 的同步发送成功不能替代此项；仍需 CORS、休眠恢复与取消验收 |

复核协议依据：`sed -n '1198,1229p' internal/hub/hub.go`（hub SSE 契约），
`/tmp/asuka-v0210/asuka doc std/http`（`events` / `HTTPError`）。首次 `check` 因探针作者写了
`catch …status(let code)` 报语法错；按 guide 改为 `catch …status(code)` 后 `check --json` rc=0，
保留 `check-first.log`，不算上游兼容性故障。日志有 DRI3 / AT-SPI 警告，GPU 与无障碍未因此获得验收。

**本次门禁**（`$S/gates.json`、`go-{build,vet,test}.log`）：`go build ./...` rc=0（1.13s），
`go vet ./...` rc=0（0.19s），`go test -count=1 ./...` rc=0（10.24s）；
`rg -n 'state.db' app internal cmd` 无匹配（退出码 1，0 引用）。

**三种走向的事实依据**：继续移植多了一项 Linux SSE 续接证据，但仍要处理语言重写、玻璃与测试缺口；
暂缓留 v0.1.1 有本次全绿回归与现有产品可用性的依据；MyGo 本次没有新实测，不能据此判它更适合。
完整必需能力映射见 §2，分轮方案见 §3，三种走向详见 §5；本报告不替用户选择。

**已自决（可逆）**：唯一仓库改动仍为已有的本文；按本轮唯一交付物约束不另增 M 报告、不改 PLAN，
不改 `go.mod` / `app/`。用合成 SSE 服务隔离传输问题，明确不作为真实会话证据；
新增 R4b 仅是待主线程复核的计划。本次不继续 SQLite 探针、不启动生产移植；`/tmp` 证据清理后需重跑。

## 2026-11-20 SQLite 访问边界补证（基线 11ce2b3）

指定任务的模板 `new → dev → Xvfb`、点击截图、能力矩阵和迁移方案已在下文交付并推送。
本次查看了既有模板截图与日志，不第三次重复同一模板探针、不推进生产移植；
只补一个影响兼容性判断的缺口：**`std/sqlite` 的 SELECT 能成功，不代表打开数据库没有写副作用**。
仓库唯一修改仍是本文，所有新探针均在 `/tmp`，`go.mod` 和 `app/` 未改。

证据目录 `$Q=/tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l`。
Python 创建三份内容相同、普通 DELETE journal 的合成库，每份只有两条自建会话；
第四个路径故意不存在。没有读取任何 agent 数据库。新工程与旧 `/tmp/asuka-probe-app` 独立：

```console
$ /tmp/asuka-v0210/asuka new "$Q/sqlite-app"
asuka: made /tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l/sqlite-app
$ python3 "$Q/runner.py"
default: rows=2; titles=Synthetic A, Synthetic B
mode=ro: ERROR sqlite: attempt to write a readonly database (8)
immutable=1: rows=2; titles=Synthetic A, Synthetic B
missing mode=ro: ERROR sqlite: unable to open database file (14)
DONE
default.db: hash_changed=True; mtime_changed=True; header=[1, 1]->[2, 2]
readonly.db: hash_changed=False; mtime_changed=False; header=[1, 1]->[1, 1]
immutable.db: hash_changed=False; mtime_changed=False; header=[1, 1]->[1, 1]
```

runner 执行 `asuka check --json`（rc=0），用 `Xvfb -displayfd` 分配独立显示，再以
`CC=clang` 和隔离的 `XDG_CONFIG_HOME` / `XDG_DATA_HOME` 启动
`dbus-run-session -- /tmp/asuka-v0210/asuka dev "$Q/sqlite-app"`；未安装依赖，子进程环境移除了代理。
`dev.log` 原文为 `compiled in 5.2 ms`、`the player built and started in 0.4s`、
`linux (desktop) connected`、`running (loaded in 9.8 ms)`。
CLI PID 3246339 → 原生 `asuka-host` PID 3246364，真窗口显示全部四项结果：
[SQLite 边界截图](</tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l/sqlite-boundary.png>)（已查看）。

| 打开方式（之后只执行 SELECT） | 实测判定 | 证据及适用边界 |
|---|---|---|
| `sqlite.open(absolutePath)` | ✅ 查询；❌ 无写副作用 | 默认库 SHA256、mtime 改变，文件头读写版本字节从 `[1,1]` 变 `[2,2]`（WAL） |
| `sqlite.open("file:…?mode=ro")` | ❌ 本夹具打开失败 | 普通 DELETE journal 库报错误 8；文件未变，不推断已有 WAL 库也必失败 |
| `sqlite.open("file:…?mode=ro&immutable=1")` | ✅ 静态夹具可读且未变 | 两条内容正确，SHA256/mtime 不变；未验活跃库、并发更新或 WAL 数据，不作活跃会话方案 |
| 缺失文件 + `mode=ro` | ✅ 明确拒绝 | 错误 14；检查运行中及结束后目录，均未创建该文件 |

来源解释：v0.2.10 的 `std/sqlite/sqlite.asuka:76` 起，`open()` 调用 `openConn` 后主动执行
`pragma journal_mode = wal` 和 `pragma synchronous = normal`。本次仅验证了上述四条路径；
即使静态 URI 可读，D0 仍禁止读取 agent 库，迁移中的列表/transcript 继续走官方 API 或 hub。
`filesystem.json` 保存打开前、查询完成后进程仍在运行时、退出后的哈希/mtime/文件清单；
连接成功时显式 `close()`，清单均只有三份夹具。`verification.txt` 为 `LIVE_WINDOW_SQLITE_BOUNDARY=PASS`；
`cleanup.json` 与 `processes-after.txt` 确认自身进程组及 dev 会话已退出，`sha256.json` 保存取证文件摘要。
DBus/AT-SPI/DRI3 警告仍保留，不把此窗口视为无障碍或 GPU 验收。

**门禁**：`go build ./...` rc=0（1.29s）、`go vet ./...` rc=0（0.19s）、
`go test -count=1 ./...` rc=0（10.44s）；`rg -n 'state.db' app internal cmd` 无匹配，0 引用。
完整日志为 `$Q/go-{build,vet,test}.log`、`gates.json`、`d0.log`。
首次 check 的 `defer db.close()` 语法错误已改为 `defer { db.close() }`，原诊断保留为 `check-first-attempt.log`。

**已自决（可逆）**：复用已完成的模板和平台证据，只补 SQLite 副作用边界；不连接模型、不新增移植轮。
复跑用 `python3 "$Q/runner.py"`（会重建自身合成夹具）；源码、runner、日志和截图留在 `$Q`，
`/tmp` 清理后这些附件不再保留。三种方向仍只提供 §5 的事实依据，不代替用户选择。

---

## 2026-11-20 收口验收（北京时间；基线 ca07fc7）

这份报告、能力矩阵及 R1–R8 探针在开工时已经存在。本次给模板补齐**真窗口点击 Add 后计数从 0 到 1**
的证据，保留既有能力与迁移评估，不把历史切片重新申报为本次成果，也不进入生产移植。
仓库唯一差异为本文；`go.mod` 仍锁 v0.1.1，`app/` 未修改。

本次证据目录为 `/tmp/roost-asuka-v2-20261120-af99y87n`，下面记为 `$V`；
后文 2026-11-19 复核中的 `$E` 仍指其原证据目录。所有历史数字与 PASS 均只适用于各自记录的版本。

### 本次实跑：模板启动、点击、截图

`/tmp/asuka-probe-app` 已有旧探针，直接 `new` 返回 `is not empty`。将旧目录临时移到 `$V` 保全，
用指定 CLI 在原路径生成全新模板，再把新模板放入 `$V/template-app` 并恢复旧目录。
没有安装依赖、覆盖旧 CLI 或修改 agent 配置。实际命令与输出如下（完整输出见 `$V/new.log`、`dev.log`）：

```console
$ /tmp/asuka-v0210/asuka new /tmp/asuka-probe-app
asuka: made /tmp/asuka-probe-app
$ V=/tmp/roost-asuka-v2-20261120-af99y87n
$ python3 "$V/runner.py"
READY /tmp/roost-asuka-v2-20261120-af99y87n
INTERACTION_CAPTURED /tmp/roost-asuka-v2-20261120-af99y87n/template-after.png
$ cat "$V/dev.log"  # 以下摘录 asuka 状态行，完整警告保留在原文件
asuka: template-app on this computer
asuka: compiled in 6.4 ms
asuka: the player built and started in 0.9s
asuka: watching for changes (Ctrl-C to stop)
asuka: linux (desktop) connected
asuka: running (loaded in 13 ms)
$ /tmp/asuka-v0210/asuka test "$V/template-app"
ok   Add counts
ok   1 test passed in 24.01s
```

`runner.py` 用 `Xvfb -displayfd` 分配独立显示，去除子进程代理环境，设置 `CC=clang` 和隔离的
`XDG_CONFIG_HOME` / `XDG_DATA_HOME`，然后执行
`dbus-run-session -- /tmp/asuka-v0210/asuka dev "$V/template-app"`。
它等待 `asuka: running`，先截图，再执行 `xdotool mousemove 400 367 click 1`，等一秒再截图，
最后清理自身进程组。坐标来自本模板 1280×900 的实拍画面，仅适用于这份探针。

- [点击前：计数 0](</tmp/roost-asuka-v2-20261120-af99y87n/template-before.png>)。
- [点击后：计数 1](</tmp/roost-asuka-v2-20261120-af99y87n/template-after.png>)。
- 原始进程树 `processes.txt`：CLI PID 2872156 → `asuka-host` PID 2872208；点击退出码 0 见 `interaction.log`。
- `cleanup.json` 确认本次两个进程组均已退出；`sha256.json` 保存截图、日志与 runner 的摘要。

两张截图均已查看：原生 GTK 窗口、Add 按钮与计数可见。首次手动取点击后截图时，
runner 的等待时限已结束，`import` 报 `unable to open X server :0`；这一尝试不算交互成功。
上述有效截图来自把点击与截图纳入同一 runner 生命周期后的完整实跑。
日志仍有 DBus/AT-SPI、Xvfb DRI3 警告，不能据此认定无障碍或 GPU 验收通过。

### 能力与决策的证据边界

必需的现状映射与证据见 §2（SQLite、transcript、发送、Markdown、主题/玻璃、设置、zh/en、移动端、Web），
分轮切片及阻断项见 §3，三种走向的事实依据见 §5。SQLite 的 ✅ 仅来自 `/tmp` 自建合成库，
绝不表示允许读取 agent 的 `state.db`。本次未重跑历史网络/模型、Android/Web 或能力探针；
`command.run` 桌面可用也不构成 agent 发送方案，手机/Web 的发送仍需 hub HTTP 或经过验证的官方 HTTP/WS。
Linux/Android 真背景模糊、全量样式与测试迁移仍有缺口，MyGo 仍只有资料依据。

**本次门禁**（原文见 `$V/go-{build,vet,test}.log`、`gates.json`）：
`go build ./...` rc=0（6.03s），`go vet ./...` rc=0（0.45s），
`go test -count=1 ./...` rc=0（12.13s）；`rg -n 'state.db' app internal cmd` 无匹配（0 引用）。

**已自决（可逆）**：按本轮唯一交付物限制只更新已有报告，外部运行源码、日志和截图保留在 `/tmp`，
不另增 M 报告、不改 PLAN、不重做 R1–R8。临时证据被清理后需按 runner 重跑。
本任务以探针及方案交付收口；后续生产移植需主线程复核后另派，不自动选择继续移植、留 v0.1.1 或换 MyGo。

---

## 2026-11-19 历史复核（基线 e052bc1；只交探针与方案）

开工时本文及 R1–R8 探针已经存在，故保留历史，不再重做整组切片。**本轮只修改本文件**，
未改 `go.mod`、`app/` 或既有探针；不新增 M 报告、不推进排队功能。
以下 §0–6 的数字、截图与“本轮”均属于各自注明的历史轮次，不是本次复跑结果；
其中行数/测试数是历史快照，不能作为 e052bc1 的现状计数。R1–R8 跑通的是探针，不等于生产移植完成。

**本轮证据目录**：`/tmp/roost-asuka-v2-20261119-orxy2xgp/`（下文简称 `$E`）。
源码、脚本、日志与截图均留在此目录供复核；`/tmp` 清理后需重跑，未把截图加入仓库。

### 真模板：new → dev → Xvfb 截图

CLI 仍为 `/tmp/asuka-v0210/asuka`，`go version -m` 确认 `github.com/egoist/asuka v0.2.10`。
没有安装依赖，也没有覆盖 PATH 上的旧 CLI。原 `/tmp/asuka-probe-app` 已存在，先移到本轮目录保全，
随后执行以下命令；取证后新模板留在 `$E/template-app`，原目录已恢复。

```console
$ E=/tmp/roost-asuka-v2-20261119-orxy2xgp
$ /tmp/asuka-v0210/asuka new /tmp/asuka-probe-app
asuka: made /tmp/asuka-probe-app
$ Xvfb -displayfd <pipe-fd> -screen 0 1280x900x24 -nolisten tcp
# 管道分配到 DISPLAY=:0；仅本轮进程使用
$ DISPLAY=:0 CC=clang XDG_CONFIG_HOME="$E/config" XDG_DATA_HOME="$E/data" \
    dbus-run-session -- /tmp/asuka-v0210/asuka dev /tmp/asuka-probe-app
asuka: compiled in 9.1 ms
asuka: the player built and started in 0.9s
asuka: watching for changes (Ctrl-C to stop)
asuka: linux (desktop) connected
asuka: running (loaded in 21 ms)
$ DISPLAY=:0 import -window root "$E/template.png"
# rc=0；1280×900，已查看图像：GTK 窗口、计数 0、Add 按钮
```

原始输出 `template-dev.log`；真进程 PID：CLI 2759980 → `asuka-host` 2760065。
截图：[模板](</tmp/roost-asuka-v2-20261119-orxy2xgp/template.png>)，
SHA256 `4cf07cb7ba8db9fb955f67e62ba44362cb53bed156f67729d30a9145487c9f59`。
可复跑脚本：`python3 "$E/template-run.py"`（自动分配 X display，结束清理自身进程组）。
首次截图尝试缺 `xwininfo`，改用已安装的 `xdotool` 后成功；日志保留为 `template-first-attempt.log`。
DBus/AT-SPI 与 Xvfb DRI3 警告仍在，未据此宣称无障碍或 GPU 加速通过。

### 小能力探针（不连接 agent）

`$E/capability-app/app.asuka` 是本轮独立探针，`asuka check --json` rc=0；
用同一 CLI 的 `dev` 真进程运行两次。SQLite 数据由 Python 在 `$E/state.db` 创建，
只有两条合成会话，查询使用 `db.query`；**未读任何 agent 数据库**。
`command.run` 只调用 `/bin/echo`，不启动 agent。第二次启动原文：

```text
PASS sqlite synthetic rows=2
PASS command echo code=0
PASS store run=2
PASS i18n en=Settings; zh=设置
DONE
```

`first-results.txt` 为 `store run=1`，重启后的 `results.txt` 为 `run=2`，证明同一隔离数据目录的持久化。
[能力窗口](</tmp/roost-asuka-v2-20261119-orxy2xgp/capability.png>) 显示四条结果、中文“设置”、
输入框及内联说明，Markdown 标题、粗斜体、链接与列表已渲染；`material: .thin` 仅验证能显示，未测模糊。
SHA256 `2498f2ab38156091b64b78a28b668a8d5b06e39698ed1cfe6acef8574d3404a0`。
首次能力截图过早、只有黑底，不计入视觉证据；上述有效截图来自验证持久化的第二次启动。
复跑：`python3 "$E/capability-run.py"`。`std/{sqlite,command,http,websocket,markdown,i18n,fs,store,storage}`
文档命令均 rc=0，原文为 `$E/doc-*.md`；文档可读不等于平台运行通过。

### 证据边界与迁移约束

- 会话列表、transcript、发送及 HTTP/SSE/WS：本轮沿用 §1.5、§3.1、§3.4、§3.5 的历史真服务证据，
  **没有在本轮重发模型请求**。不得把 `/bin/echo`、`hermes --version` 或 HTTP 200 当作发送验收。
- 当前 Hermes 直连用官方 WS 的 `session.create` / `prompt.submit`，见
  `internal/agent/hermes/send.go:18`；不是 `hermes chat` 子进程。手机/Web 无 `command`，
  仍可经 hub HTTP 或另行验证的官方 HTTP/WS 接入；所有平台都遵守 D0，不启动 agent。
- Linux/Android 原生 `material` 没有已证实的背景模糊；三主题可用自有同名 token，
  透明色/渐变/描边可保持容器风格，不能冒充液态折射或真正磨砂。自定义 native/shader 方案仍待验证。
- 设置控件、Markdown、zh/en 有运行证据；全量文案、三主题对比度、切换时延和可访问性仍需逐项验收。
  Android/Web 本轮未复跑，iOS/macOS/Windows 没有本机真跑证据。
- MyGo 仅查了 v0.2.10 随包 `docs/mygo.md`，未安装实跑；其移动端、玻璃、输入法与性能不能标 ✅。

**已自决（可逆）**：按本轮唯一交付物限制，只更新已有报告；外部探针留在 `/tmp`，原探针目录恢复。
保留历史 R1–R8 及三方向比较，修正错误的子进程发送描述与超出证据的结论；不决定移植方向。

**门禁原文摘要**（完整日志 `$E/go-{build,vet,test}.log` / `gates.json`）：
`go build ./...` rc=0（4.1s）；`go vet ./...` rc=0（0.6s）；
`go test -count=1 ./...` rc=0（12.4s）；`rg -n 'state.db' app internal cmd` 无匹配（0 引用）。
没有代码改动，不加平台或并发专项门禁。仓库差异仅本文；`.pi-lock` / `.pi/` 已在 `.gitignore`。

---

> 本文是 M158/M159 的探针报告，M160 起补了 **R1 真跑通**（§3.1），M161 补了 **R2 真跑通**（§3.2，三主题 +
> 玻璃三层，含负对照），M162 补了 **R3 真跑通**（§3.3，设置页 + i18n + 持久化 + 三态连接，含删 store 的负对照）；
> M163 补了 **R4 真跑通**（§3.4，打字 → 发送 → 回复落气泡）；M164 补了 **R7**（§3.5，真 Chromium + 真 Android）；
> M165 补了 **R6**（§3.6，手机 SafeArea / 48dp / 两屏）；M166 补了 **R5 真跑通**（§3.7，Markdown 与
> `app/markdown.go` 逐项对照 + 工具行折叠 + Copy 逐字节 + 搜索）。
> 探针源码现在进库（`probes/asuka-v2-r{1,2,3,4,5,6,7}/`），构建与截图仍在 `/tmp` 做。
> `go.mod` 零改动、`app/` 的生产代码零改动（R5 只加了一个**测试**文件
> `app/markdown_parity_test.go` + `app/testdata/`：它是「v0.2 的 Markdown vs roost 自己的渲染器」
> 这条对照的判据来源，见 §3.7），`app/` 一行没删。

**第一行结论（按任务书要求）**：**能**在本机跑 v0.2.10（Linux 真窗口 + Xvfb 截图 + Android 模拟器 + 真 Chromium/WASM 都拿到了；
Linux 侧 18/18 探针 PASS，含**真 gateway WS** 与**真一轮发送 + 回读 `PROBE_OK`**），
**差的一步是**：v0.2 取消了 `asuka/ui` 的 Go API，roost `app/` 的 18k 行 Go 必须**改写成 Asuka 语言（`.asuka`）**，
而不是「升个版本、改几个 import」。所以「适配」= **重写 UI 层**，不是升级依赖。

---

## 0. 一句话事实表

| 事实 | 值 | 怎么验的 |
|---|---|---|
| 上游最新版 | **v0.2.10**（2026-11-18） | `go version -m /tmp/asuka-v0210/asuka` |
| roost 现锁版本 | `github.com/egoist/asuka v0.1.1` | `go.mod`（本轮未改） |
| v0.2.10 还有 `asuka/ui` 吗 | **没有**（`ui`/`uitest`/`signal`/`fonts`/`host`/`colors`/`app`/`layout`/`mobile`/`native` 目录全不存在） | `ls /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/{ui,...}` → 7 条 `No such file` |
| `import "asuka/ui"` 在 v0.2 里 | 编译错误 `unknown-package`：*the asuka/ prefix is retired* | `asuka check --json` 实测（§1.4） |
| v0.2 应用怎么写 | `app.asuka` + `asuka.toml`，**Asuka 语言**，核心是 C，平台原生控件渲染 | 模板 + `asuka guide`（2045 行） |
| `asuka/ops` 还在吗 | **还在**，且能单独 `go build`（`ops.DecodeActions` 等仍可用） | `/tmp/asuka-uiprobe` 里 `go run` 打出 `View 64 14 25 Press Hover Copy …` |
| roost `app/` 规模 | 61 个 `.go`（32 个测试），非测试 **9,333 行** / 测试 8,513 行，共 17,846 行 | `wc -l app/*.go` |
| 对已删除包的引用 | `ui.*` **1,409** 处 / 37 文件；`uitest.*` 256 / 25；`signal.*` 322 / 9；`fonts.*` 26 / 3；`colors.*` 2 / 1；`app.*` 5 / 1；`host/fake` 2 / 2；`ops.*` 19 / 9（**只有 ops 还活着**） | `git grep -oh` 逐包计数 |

**推论**：这不是「升版本」任务，是「把 9,333 行 Go 的声明式 UI 翻译成 Asuka」的任务；且因为 `uitest` 也没了，
8,513 行测试断言（`uitest.Mount` / `Expect` / `Tap`）也要换成 Asuka 的 `test` 块 + `asuka test`。

---

## 1. 探针怎么跑起来的（每步都是真命令）

### 1.1 CLI 就位（不覆盖 `~/go/bin/asuka` 的 v0.1.x 线）

```console
$ go version -m /tmp/asuka-v0210/asuka | head -3
/tmp/asuka-v0210/asuka: go1.26.3-X:nodwarf5
	path	github.com/egoist/asuka/cmd/asuka
	mod	github.com/egoist/asuka	v0.2.10	h1:JjlubSTG3sIpK9jovRfL4U58s25JM76bE52Ljl82i5I=
```

### 1.2 模板工程 + 第一次真窗口：**gcc 16 会挂，`CC=clang` 才过**

```console
$ /tmp/asuka-v0210/asuka new /tmp/asuka-probe-app
asuka: made /tmp/asuka-probe-app

$ cd /tmp/asuka-probe-app && DISPLAY=:97 /tmp/asuka-v0210/asuka dev --once
asuka: cbuild: std-svg for linux-amd64: cc … -Werror …
/home/tar/.cache/asuka/std-…/svg/desktop/svg_linux.c:163:33: error: ‘to.r’ may be used uninitialized [-Werror=maybe-uninitialized]
cc1: all warnings being treated as errors
```

```console
$ DISPLAY=:97 CC=clang /tmp/asuka-v0210/asuka dev --once
asuka: the player built and started in 31.8s
asuka: linux (desktop) connected
asuka: running (loaded in 7.0 ms)
```

- 本机 `gcc (GCC) 16.1.1`、`clang 22.1.5`；GTK **4.22.4** / libadwaita **1.9.1** 都在。
- **阻断项（可绕过）**：v0.2.10 的 `std/svg` 自带 C 在 gcc 16 下 `-Werror=maybe-uninitialized` 直接失败。
  绕法：`CC=clang`（上游自己的 web/Android 路径也用 zig/clang，不算歪门）。
  这条必须写进移植计划，否则 CI 里用 gcc 的机器一个都起不来。

### 1.3 探针应用（`probe-app.asuka`，两轮共 18 项能力，全部真跑）

`/home/tar/.cache/roost-asuka-v2/probe-app.asuka`（副本，便于复核）。
窗口打开时**真的执行**下面每一项，结果同时画在窗口上、写进 `fs.appDir()/results.txt`：

```console
$ cat ~/.local/share/com.example.asukaprobeapp/results.txt     # Linux 真窗口跑出来的原文
PASS std/sqlite: rows=1 · hello from sqlite
PASS std/command echo: code=0 · probe-ok
PASS std/command hermes --version: Hermes Agent v0.23.2+1033.g31ce88f (2026.9.24) · upstream 31ce88f8
PASS std/http GET: status=200 · {"ok": true, "note": "roost-probe", "n": 3}
PASS std/http SSE: events=3 · tick=0 tick=1 tick=2
PASS std/websocket: ticket query · sent ping · got echo:ping
PASS std/sqlite other file: rows=2 · 第一次会话,second
PASS std/http POST bearer: status=201 · {"ok": true, "echo": "{\"text\":\"ping\"}", "auth": "Bearer probe"}
PASS hermes REST /api/sessions: status=200 · rows=3 · github-release-watch · Nov 19 12:01 · cron · 2 msgs
PASS hermes transcript: status=200 · rows=2 · user: [IMPORTANT: You are running as a scheduled cron
PASS hermes /api/status (no auth): status=200 · {"version":"0.23.2",…}
PASS hub /api/v1/sessions: status=200 · rows=2 · 检查自动迭代任务项目推进情况 · hermes · 42 msgs
PASS hub SSE /api/v1/events: status=200 · first line: : roost hub events
PASS bundled Go helper: {"goos":"","helper":"go","sessions":["s1","s2"]}
PASS std/command stream+kill: lines=2 · exit=143
PASS hermes real WS /api/ws: frames=2 · ready=true · capabilities=true
PASS hub real send POST: status=201 · session=20261119_… · events=13 · status,thinking,thinking,…
PASS hub real transcript: status=200 · rows=2 · assistant: PROBE_OK
```

**18/18 PASS，全部对着真东西**：真 `hermes 0.23.2`（`127.0.0.1:9119`，token 从 `~/.hermes/secrets/…` 运行时读、不落盘）、
真 `roostd serve`（本轮临时起的 `:7798`，token `probe-token`）、真 SSE、真 WebSocket、真子进程、真 SQLite（含**别人的库文件按绝对路径只读**）。

后三条是**第二轮补的**（第一轮的后两条只打到 python fixture，等于没验到「发送」这一行）：它们是
「看 + 回」这个产品的**写路径**，见 §1.5。

### 1.5 写路径补测（第二轮）：真 gateway WS + 真发送 + 真回复

第一轮里 `std/websocket` 和 `std/http POST bearer` 打的是 `fixtures.py`（本地 echo），**没有碰到 roost 真正用的接口**。
第二轮把探针加到 18 项，补齐了三条：

```console
# 17. 真 hermes gateway（不是 fixture）：/api/ws 是 JSON-RPC 2.0 socket，
#     先发 gateway.ready，再答 client.capabilities。roost 的实时事件就跑这条。
PASS hermes real WS /api/ws: frames=2 · ready=true · capabilities=true

# 18-19. 真写路径，不起子进程：POST /api/v1/sessions 开一轮，再读 transcript 确认回复。
#        这是手机 / 浏览器唯一的回话方式（那边没有 std/command）。
PASS hub real send POST: status=201 · session=20261119_… · events=13
PASS hub real transcript: status=200 · rows=2 · assistant: PROBE_OK
```

对应的 curl（探针窗口在跑时同时手工核对，同一台真 hub `:7798` → 真 hermes `:9119`）：

```console
$ curl -s -X POST -H 'Authorization: Bearer …' -H 'Content-Type: application/json' \
    -d '{"cwd":"/tmp/roost-probe","text":"reply with exactly: PROBE_OK"}' \
    http://127.0.0.1:7798/api/v1/sessions
{"session_id":"20261119_122151_913ef9","events":[{"seq":2,"type":"status","frame":"message.start",…}]}   # 8.6 s，真模型

$ curl -s -H 'Authorization: Bearer …' \
    http://127.0.0.1:7798/api/v1/sessions/20261119_122151_913ef9/transcript?limit=10
{"events":[{"role":"user","text":"reply with exactly: PROBE_OK",…},
           {"role":"assistant","text":"PROBE_OK",…}],"next_cursor":350521}
```

窗口截图：`probe-linux-realsend.png`（最后两张卡片就是上面两条，`assistant: PROBE_OK`）。
**这一条把映射表里「发送」从「协议通」提升为「真一轮通」**：v0.2 的 Asuka 语言 + `std/http` 能完整走完
「开一轮 → 收事件 → 读回回复」，且**不需要 `std/command`** —— 这正是手机、Web 两端赖以回话的路径。

**方法学副产物（写进移植计划）**：`ASUKA_SNAPSHOT=… asuka-probe-app` 会在**出第一张 PNG 后立即退出**，
所以它只能拍到当时已完成的探针（第一轮 15 项刚好来得及）。要跑完带真模型的一轮，得用 release 二进制
常驻窗口（`./dist/<plat>/<app>/bin/<app>`，`DISPLAY=:97`）再 `import -window`，不能用 `ASUKA_SNAPSHOT`。

### 1.4 反面证据：v0.2 里 `asuka/ui` 真的不存在

```console
$ ls -d /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/{ui,uitest,signal,fonts,host,colors,app}
ls: 无法访问 '…/ui': 没有那个文件或目录        (7 条，全部不存在)

$ cd /tmp/asuka-probe-app && asuka check --json    # 加了 import asuka/ui
{"code":"unknown-package","file":"app.asuka","range":{"start":{"line":4,…}},
 "message":"no package asuka/ui",
 "help":"the asuka/ prefix is retired; the standard library is std/<name>, the platform SDK platform/<name>"}
```

```console
$ cd /tmp/asuka-uiprobe && go build ./...      # module 指向 v0.2.10
probe.go:5:2: no required module provides package github.com/egoist/asuka/ui
```

**`asuka/ops` 是唯一活下来的 Go 包**（19 处引用、9 个测试文件用它读事件/属性编码）—— 也就是说「事件与属性的二进制编码」没变，
变的是「谁来画」。

---

## 2. 映射表：roost 现状 → v0.2 等价物

图例：✅ 等价物存在且本机实测通过；🟡 存在但要换写法/有平台差异；❌ 没有等价物；❓ 未验证。

| roost 现状（v0.1.1 Go） | v0.2 等价物 | 判定 | 证据命令 |
|---|---|---|---|
| `ui.Node`/`ui.View`/`ui.Row`/`ui.Column`/`ui.Text` 等 1,409 处 | Asuka 语言的组件：`View`/`Row`/`Column`/`Text`/`Button`/`TextField`/`List`/`Scroll`…（`asuka guide` §样式） | ❌ **不是 API 等价，是换语言** | §1.4；`asuka guide` 1569–1700 行 |
| `ui.Style{Background, CornerRadius, BorderWidth, Opacity}` | `background:`/`radius:`/`border:`/`opacity:` | 🟡 名字与语义都在，写法变 | 探针窗口（截图 3 张） |
| `ui.Gradient` + `colors.*` | `gradient: Gradient(stops: [Stop(color:…, at:…)])` | ✅ | `probe-linux-scrolled.png` 里那条紫→粉渐变 |
| `ui.Shadow` | `shadow: Shadow(color:, radius:, y:)` | ✅（`Shadow(...)` 是结构体，不是 `.init`） | 同上，第四个盒子 |
| **玻璃/磨砂**（roost `app/glass.go` 三层：L1 窗格 / L2 卡片 / L3 液态） | `material: .ultraThin/.thin/.regular/.thick/.bar` + `gradient` + `opacity` | 🟡 **有 material，但 Linux/Android 不模糊** | §2.1 |
| `signal.New`/`Signal`/`Effect`/`NewMemo` 322 处 | 组件 `state`（读即绑定）+ `let`（派生）+ `effect{}`/`task{}` | 🟡 语义等价（细粒度信号仍在核心），写法完全变 | `asuka guide` 1044–1170 |
| `asuka/app` 的 `RunWindow`/`OnQuit`（5 处） | `app { Window { … } }`、`on quit(e)`、`window.main()` | 🟡 | `asuka guide` 1759–1800 |
| `fonts.System/Bold/Medium` 26 处 | `font: .title`/`Font(size:).medium()`；自定义字体放 `assets/fonts/` | ✅ | `docs/layout.md` §Custom fonts |
| `colors.Hex/RGBA` | 颜色字面量 `#7c3aed`、`#7c3aed80`、语义色 `.accent`/`.label` | ✅ | `asuka guide` 297 |
| `uitest.Mount/Expect/Tap` 256 处 | Asuka `test "…" { let app = mount(X()); app.tap("…"); app.expect("…") }` + `asuka test` | 🟡 **断言写法换掉**，且 fake host 里 `std/http`/`std/command` 一律 `unsupported` | 探针里的 `test` 块真跑过：`ok 1 test passed in 3.24s`；`asuka test` 输出里 `std/http GET … unsupported: no native code here` |
| `asuka/host/fake`（2 处测试） | 同上（`asuka test` 自带 fake host） | 🟡 | 同上 |
| `asuka/ops` 19 处（历史计数；事件/属性编码） | 包仍存在，仅动作编码层 | ✅ 包存在；未知：现有调用和操作码的完整兼容性 | 历史 `/tmp/asuka-uiprobe` `go run`；不能由包名存在推出 Go UI 可兼容 |
| **读 `state.db` 列会话**（能力问题；roost 当前走官方 API，D0 禁读 agent 库） | `std/sqlite` 的 `sqlite.open` + `db.query` | ✅ 合成库查询；❌ 默认打开并非无写副作用；❌ agent 库直读不属于 roost 方案 | `$E/results.txt`：两行；本次 `python3 "$Q/runner.py"`：默认打开改 WAL/hash/mtime，`mode=ro` 在普通库失败，immutable 静态夹具可读；见本文顶部边界补证。Android 路径限制见 §4 |
| **读会话列表**：`internal/hermes` REST `GET /api/sessions` | `std/http` `http.get` + `r.json<T>()` | ✅ 实测 200 / 3 行 | `hermes REST /api/sessions` PASS |
| **transcript**：`GET /api/sessions/{id}/messages` | `std/http` + 结构体解码（**注意是对象 `{session_id, messages:[…]}`，不是裸数组**） | ✅ 实测 200 / 2 行 | `hermes transcript` PASS（第一版按数组解，真报 `json: 1:1: expected an array`） |
| **发送**：hub HTTP；Hermes 直连为官方 JSON-RPC WS | `std/http` 请求 hub，或 `std/websocket` 实现官方协议；`std/command` 仅桌面进程能力，不是 agent 发送方案 | ✅ 历史 hub 真轮次回读 `PROBE_OK`；未知：v0.2 直连 WS 完整发送/审批/中断迁移 | §1.5 / §3.4；当前实现 `sed -n "18,25p" internal/agent/hermes/send.go`。`postJSON` 默认超时不适合长轮次，改 `http.request(timeout:)`，见 §3.4-1 |
| **流式回复 / 事件**：hub `SSE /api/v1/events`、Hermes `WS /api/ws` | `http.events(url)`（SSE，`for await e in …`）/ `websocket.connect(url)` | ✅ 历史 SSE 连接、真实 WS 握手；✅ 本次 Linux 合成 SSE 续接；未知：完整流式产品行为 | 历史 `hub SSE /api/v1/events` PASS、WS `gateway.ready` → `client.capabilities`；`python3 "$S/runner.py"` 验 Bearer、ID 续接、多行事件和 401。不代表真模型增量渲染/去重/取消已完成 |
| **Markdown 渲染**（`app/markdown.go` 核心子集） | `std/markdown`：`markdown.View(text) { streaming: … }` | ✅ 已测子集；未知：所有语法、流式边界与交互等价性 | 本轮 `capability.png`；历史 §3.7 的逐项对照。不能仅凭截图宣称整套解析器可直接替换 |
| **主题 黑/白/灰**（roost `app/theme.go` 三套 token） | ① 语义色（`.background`/`.label`/`.secondaryBackground`）自动跟系统；② `appearance.setColorScheme(.light/.dark/.system)`；③ 自家 token 用 `pub store Theme` + `state` | 🟡 **两档能直接做到，"灰"要自己写一套 token** | `theme-linux-dark.png`（真窗口切到暗色，根底 `#101014`） |
| **设置页**（roost `app/views_settings.go` 三组 + 逐项说明） | `TextField{bind text:} / Toggle{bind on:} / Segmented(segments:){bind selected:}` + `std/store` 持久化 | ✅ 全部实测（截图 `settings-linux.png`：输入框、secure 输入、开关、三段控件、Save → `saved: http://127.0.0.1:7799 / 0`） | 同上 |
| **i18n zh/en**（roost 文案表） | `asuka i18n init` / `i18n add zh` + `tr.key()` + `i18n.setLocale("zh")`，**运行时即时生效** | ✅ 实测：点 `zh` 后 `会话` 出现、`i18n.formatNumber(1234567.891)` → `1,234,567.891` | `probe-android-zh.png`、`asuka test` 的 `app.tap("zh"); app.expect("会话")` |
| **移动端**（roost `app/mobile.go` 48dp/系统栏避让） | 同一份 `.asuka` 直接 `-p android`；`SafeArea`/`environment()` 给安全区 | ✅ Android 真模拟器跑起来（截图）；❌ `std/command` 在手机不可用 | `probe-android.png`、§2.2 |
| **Web**（roost wasm 版） | `asuka build -p web` → 静态站（WASM + DOM） | ✅ 真 Chromium 跑起来（截图），但 **`std/http` 受浏览器 CORS 约束** | `probe-web3.png`；不配 CORS 时 `Failed to fetch (TypeError 0)` |
| **hub 二进制随 App 分发**（roost 现在桌面版内嵌 `roostd`） | `asuka.toml` 的 `[bin.<name>]`：`build = ["go","-C","helper","build","-o","{out}","."]`，运行时 `command.bundled(name)` | ✅ **实测可用**（`bundled Go helper` PASS，`{goos}/{goarch}` 占位符按目标替换） | 探针 `helper/`（Go 程序）+ `probe-asuka.toml` |
| **Herdr TUI / core 的 unix socket** | Go `roostd` 保留两种协议，由 v0.2 经 hub 接入；客户端直连需另验 native package | ✅ 历史 hub 通道可复用；未知：v0.2 原生 socket 扩展 | `asuka doc std/http`；未发现标准库 Unix socket API 不意味着必须启动 CLI |

### 2.1 玻璃：能，但「模糊」只在 iOS / macOS / Windows / Web

这是 roost UI 契约的核心视觉（L1/L2/L3 三层）。v0.2 的 `material` 是**平台原生材质**：

| 平台 | `material: .thin` 的实际效果 | 实测 |
|---|---|---|
| Linux（GTK4/libadwaita） | **只画半透明卡片色，不模糊**（`view.c` 注释原文：*GTK can't blur what's behind a view*） | 截图里 `thin`/`thick` 盒子是纯半透明色（1–2 个色阶），`#ffffff40` 是 3 个 |
| Android | 同上，Material 3 的表面色，不模糊 | `probe-android.png`：`thin`/`thick` 是半透明淡紫 |
| Web | `backdrop-filter: blur(8/14/20px) saturate(…)` —— **真模糊** | `probe-web3.png`：`thin`/`thick` 盒子明显透出底下的紫→粉渐变 |
| macOS / iOS / Windows | `NSVisualEffectView` / `UIBlurEffect` / Fluent acrylic —— **真模糊**（本轮没跑 mac/iOS/Windows，标 ❓） | 上游源码 `Props.swift`/`Symbol.swift`/`material.c` |

**结论**：roost 的「液态玻璃 + 磨砂玻璃」在 v0.2 里**桌面 Linux 和 Android 会退化**成半透明色块（和 roost 现在在 Linux 上的处境一样，
`docs/M155-U2.md` §3 已经写过这一点），Web 有模糊截图，macOS/iOS/Windows 只有实现资料。要补足 Linux/Android 真磨砂，可调研：
① 自绘 `Canvas` + `shader`（v0.2 有 GPU shader 语言，能画模糊近似但拿不到背景像素）；② 写 native package 调平台模糊 API。两者都还没有满足该视觉契约的实测结果。

### 2.2 发送路径：HTTP/WS 与进程能力分别验收

| 平台 | hub HTTP 发送 | `std/command` 能力与边界 |
|---|---|---|
| Linux | ✅ 历史 §1.5：201 → 13 个事件 → transcript `PROBE_OK`；§3.4：窗口回复 `42` | ✅ 本轮 `/bin/echo` rc=0；不用于启动 agent |
| Windows/macOS | 未知：未真跑 | 未知：未真跑 |
| Android | ✅ 历史 §3.5 R7 真模拟器一轮 `42`（早期 GET 200 本身不算发送） | ❌ unsupported；网络发送不依赖 command |
| Web | ✅ 历史 §3.5 R7 真 Chromium 一轮 `42`；受 CORS 约束 | ❌ unsupported；网络发送不依赖 command |

roost 现有 Hermes 直连本来就走官方 WS，不启动 `hermes chat`。
v0.2 采用 hub 可以复用 Go 适配器；若要直连官方 HTTP/WS，需要另验认证、事件、审批、中断与断线恢复。
`command --version` 只证明能启动进程，不能证明发送，更不能成为改变 D0 的依据。

### 2.3 顺带撞到的两个真限制（都会影响移植）

1. **`asuka test` 的 fake host 没有 native 代码**：`std/http`/`std/websocket`/`std/command` 在测试里一律
   `unsupported: no native code here (std/http)`。所以 roost 现在 8,513 行 `uitest` 断言里凡是「喂假 hub」的，
   在 v0.2 里**不能**靠 fake 网络来测；得用 `command.fake()`（只有 command 有 fake）+ 把网络结果抽成纯函数。
2. **Hermes dashboard 校验 Host 头**：手机用 `10.0.2.2:9119` 直连本地 hermes → `400 {"detail":"Invalid Host header…"}`。
   roost 的 hub 没有这个问题（它不看 Host）。这只证明该实例拒绝 `10.0.2.2` Host，不能推导所有远端官方 HTTP/WS 都不可行；未验证路径标未知。

---

## 3. 分轮移植计划（每轮一个可演示切片）

以下为待主线程复核后再派发的分轮方案，历史“已跑通”仅指探针，不是生产功能完成。
前提：外部 Asuka 工程与现有 `app/`（Go）并存，`go.mod` 不动，`roostd` 的适配器优先复用。
v0.2 的 CLI 不进仓库（用 `scripts/asuka-cli.sh` 同款外部安装 + `ASUKA_BIN` 指定），避免污染现有构建。

| 轮次 | 切片（能在窗口里看见的东西） | 用到的 v0.2 能力 | 判据（真证据） | 阻断项 |
|---|---|---|---|---|
| **R1** | 只读会话列表窗口：连 hub → 列会话 → 点开看 transcript | `std/http` + `List`/`Scroll`/`screen`（无 agent 数据库回退） | Xvfb 截图里出现真 hub 的会话标题；`asuka test` 一个 test 块绿 | 无（**已跑通**，见 §3.1） |
| **R2** | 三主题 + 玻璃三层（黑/白/灰、L1/L2/L3） | 语义色 + `Gradient` + `Shadow` + `material` + `appearance.setColorScheme` | 三张截图 + 每层像素色阶计数；**Linux/Android 明确写「不模糊」** | Linux/Android 无真模糊（§2.1）；**已跑通**，见 §3.2 |
| **R3** | 设置页 + i18n + 持久化 + 三态连接 | `TextField`(secure)/`Toggle`/`Segmented` + `std/store` + `tr.*` + `std/http` + `device.copy` | 三态各一张截图 + Copy 后真剪贴板内容 + `store.json` + 切 zh/white 后重开保持 + **删 store 的负对照** | 无（**已跑通**，见 §3.3） |
| **R4** | 发送一轮（先复用 hub；官方 WS 直连另验） | `http.request(timeout:)` + `json.encode`，等待完整 HTTP 响应 | 真 hermes 回一句（**传输层已由 §1.5 的 201 + `PROBE_OK` 证明可行**，R4 要的是窗口里的输入框 + 消息气泡） | 手机/Web 采用网络通道（§2.2）；**`http.postJSON` 无 timeout 参数**，60s 默认值掐掉真模型一轮（§3.4-1）；**已跑通**，见 §3.4 |
| **R4b（待派）** | 增量回复与断线恢复：回复逐段出现，重连后不重复、不丢消息 | `http.events(headers:, reconnect:)` + hub 的事件 ID；错误与取消显式处理 | 真 hub + 真模型长回复；中断网络再接，截图与事件日志对拍最终 transcript；401 在界面可见；关闭窗口后连接退出 | 本次仅 Linux fixture 传输通过；事件归并、真实取消、Web/Android 续接仍待验。审批/Stop 另需独立切片，不合并冒充完成 |
| **R5** | Markdown 正文 + 工具行折叠 + 搜索 | `std/markdown` + `List` | 截图对比现在的 `app/markdown.go` 输出 | 无（**已跑通**，见 §3.7） |
| **R6** | 移动端布局（48dp、系统栏避让、两屏导航） | `SafeArea`/`environment()`/`Tabs`/`screen`/`Split` | Android 模拟器截图 | 需真机/模拟器（本机可用，见 §4）；**已跑通**，见 §3.6 |
| **R7** | Web 构建（hub + `--allow-origin`） | `asuka build -p web` | 真 Chromium 截图 | 必须配 CORS（§2.2）；**已跑通**，见 §3.5 |
| **R8** | 把 `uitest` 断言搬到 `asuka test`（199 个测试 → Asuka test 块） | `mount/tap/expect/frameOf/ops` | `asuka test` 9/9 绿 + 8 条负对照全红 + 覆盖度表（126 可搬 / 73 被挡） | fake host 无网络、无尺寸（§3.8） |

**跨轮阻断项清单**（每轮报告必须复述；§3.5 新增第 8–10 条）：

1. **`asuka/ui` 的 Go API 不存在** —— 所有 `app/*.go` 的 UI 代码不能机械翻译，只能按 Asuka 的声明式写法重写（1,409 处 `ui.*`）。
2. **Linux/Android 没有真模糊**（`material` 退化为半透明）—— roost 的「液态玻璃」契约在桌面 Linux 上做不到，除非自绘或 native package。
3. **手机端 `std/command` 不可用** —— 依赖进程的桌面辅助能力不能照搬；发送复用 hub 或官方 HTTP/WS，不启动 agent。
4. **`asuka test` 的 fake host 没有网络/子进程** —— 现有「喂假 hub」的测试策略要重做。
5. **gcc 16 编译不过 `std/svg`** —— CI/开发机必须 `CC=clang`（或等上游修）。
6. **`asuka/ops` 还在** —— 包存在不代表操作码或现有调用完全兼容；事件编码层需单独对拍，不能据此承诺无需改写。
7. **`grow: 1` 会把固定宽度的兄弟栏压扁**（R1 实测）—— 侧栏 `width: 340` 在 1400pt 窗口里只剩 145pt，
   必须写 `shrink: 0`。这是「声明式布局默认让内容决定尺寸」的直接后果，移植时每个固定栏都要显式加。
8. **浏览器里没有 `os.env`**（R7 实测）—— `std/os` 是「程序」的（命令行工具的 argv/env/stdin），
   应用在手机上、浏览器里没有环境。所以 Web 端读不了 `ROOST_HUB_URL` 这类环境变量，
   配置只能走 `std/store`（Web 上就是 `localStorage`）。R1–R4 的探针全部靠 `os.env` 传 hub 地址与 token，
   这个写法在 Web 上会静默退回默认值 —— 移植时每一处 `os.env` 都要问一句「这一端有没有环境」。
9. **`load` 只在它读的东西变化时重跑**（R7 实测）—— hub 那边出现新会话并不改变 hub 地址或 token，
   所以列表不会自己刷新。R7 为此加了 `Refresh` 按钮（`page.reload()`）；**没有它，窗口里的列表就是启动那一刻的快照**。
   roost 现在是靠 SSE 增量推进列表的，v0.2 的 `http.events` 能做，但那属于 R5 之后的活。
10. **手势导航条会吃掉底部控件的点击**（R7 实测）—— 模拟器 1080×2340 上 composer 的框是
   y 2185–2309、Send 是 2181–2313，而手势条从约 2250 起。点这两个控件的**中间**（y≈2247）
   会被系统当成「回主屏」：应用直接消失。这不是探针的 bug，是 `SafeArea` 没被用上的结果 ——
   roost 的 U3 契约里「底部主操作区避开系统栏」那一条，在 v0.2 里要靠 `SafeArea` 显式做。
   **R6 已修并量过**：整屏一层 `SafeArea` 之后 composer 下缘 1761、手势条 1788，且点 Send
   正中不再回主屏（§3.6）。这条从阻断项降为「已解决」，但**每条新屏都要自己包 SafeArea** ——
   它不是全局默认，是逐屏的容器。
11. **`asuka test` 的 `mount` 没有尺寸，且文件级 `state` 跨 `mount` 保留**（R8 实测）——
    fake host 固定 390×844；`setWindowState` 改的是窗口记录，`environment()` 不变（改了也
    仍是 390×844）。所以「宽屏/窄屏两分支」在 `asuka test` 里**只测得了一半**：手机那半天然
    成立，桌面那半要真窗口（`ASUKA_SNAPSHOT`）。另一半是 `state` 隔离：Go 的
    `uitest.Mount` 每个测试新起一个 app，v0.2 的文件级 `state` 是模块的 —— 移植时第二个
    测试会**静默**接着第一个的状态跑。修法是把状态放进组件（`component X { state … }`）。

### 3.1 R1 已经跑通（本轮真证据）

第一轮报告只证明了「能力在」；本轮把 R1 这个切片**真的做出来并在真窗口里跑**了，源码进库
（`probes/asuka-v2-r1/`），一条命令可复现（`scripts/asuka-v2-probe.sh`）：

```console
$ ./scripts/asuka-v2-probe.sh up      # 真 roostd hub（→ 真 hermes 0.23.2）+ CC=clang 构建 + 真 GTK 窗口
display: :97 (already running)
hub: http://127.0.0.1:7798 (started, log /tmp/roost-asuka-v2-probe/hub.log)
  agent:   hermes (list,read,watch,send,interrupt,resume,new,usage,search)
  hermes:  http://127.0.0.1:9119 (--hermes-url, auth token)
  service: ok (version 0.23.2, auth_required true)
build: CC=clang asuka build -p linux (gcc 16 fails std/svg's -Werror; docs/ASUKA-V2.md §1.2)
window: 2097157 (log /tmp/roost-asuka-v2-probe/app.log)

$ ./scripts/asuka-v2-probe.sh shot 01-list
shot: docs/probes/asuka-v2-r1/01-list.png (1400x900)
--- OCR ---
roost - sessions
real hub 127.0.0.1:7798 → real hermes
selected: (none)
40 sessions
为 ph4 添加 UI UX 重构 skill          hermes · 27 msgs · unknown
检查自动迭代任务项目推进情况            hermes · 59 msgs · done
...
```

五张截图（`docs/probes/asuka-v2-r1/`）：

| 截图 | 里面是什么 | 它证明了什么 |
|---|---|---|
| `01-list.png` (1400×900) | 40 个真会话、中文标题、`hermes · n msgs · status` | `std/http` + `load` + `Scroll` + `for … key` 能列真 hub 的会话 |
| `02-detail-probe-ok.png` | 右侧 `session 20261119_122151_913ef9` / `user - user_message` / `assistant - assistant_text` / `PROBE_OK` | 点一行 → 读 transcript → 按角色分卡片，全在窗口里 |
| `03-markdown.png` | 一轮真模型回的 `# Probe heading`、`**bold**`、`- one`、表格、`> quoted` | `std/markdown` 把标记吃掉：OCR 读到 `Probe heading` / `bold and italic and code.` / 表格两行 / 引用，**没有任何 `#`、`**`、`|`** |
| `04-hub-down.png` (1000×700) | `failed: http://127.0.0.1:7791/api/v1/sessions?…` | hub 不在时不是白屏、不是假数据，是带 URL 的真错误 |
| `05-narrow.png` (393×873) | 侧栏 145→345pt 后仍与正文两栏共存 | 窄窗不崩；`shrink: 0` 前后的差异就是靠这张图定的 |

`03-markdown.png` 的对照物是一轮真模型（`POST /api/v1/sessions` 要求它原样回一段 Markdown，8.6 s 后
`transcript` 里 `assistant` 就是那段原文），不是手写夹具 —— 也就是说这条链路
「真 hub → 真模型 → 真窗口渲染」是通的。

**`asuka test`（fake host，无网络）两条绿**：

```console
$ ./scripts/asuka-v2-probe.sh test
ok   without native code the list reports why it cannot load
ok   an injected loader renders rows, and picking one selects it
ok   2 tests passed in 0.03s
```

第二条是给 R1 定的测试写法：组件暴露 `prop loader: async fn() throws -> [Session]`，测试注入一个
纯函数就能断言「列表 → 行 → 选中」整条链 —— 这正是阻断项 4（fake host 无网络）的通用解法，
可以照搬到 `app2/` 的每一个数据视图。

**R1 顺带撞到的两个真问题**（已修，写进阻断项 7 与 §3.1）：

1. `width: 340` 的侧栏被 `grow: 1` 的正文栏压到 **145pt**（1400pt 窗口里侧栏只剩 1/10）。
   修法是 `shrink: 0`。这条在 Go/asuka v0.1 的 flex 里不是默认行为，移植时每个固定栏都会踩。
2. `asuka test` 里 `load` 一定进 `.failed`（`unsupported: no native code here (std/http)`），
   所以「用假 hub 喂真视图」的旧测试策略在 v0.2 里**必须**改成注入 loader（如上）。

### 3.2 R2 已经跑通：三主题 + 玻璃三层（本轮真证据）

R1 证明了「数据能读进来」；R2 证明的是**像素能不能做出来** —— 这是决定「继续移植 / 暂缓 / 换 MyGo」
最关键的一条，因为 roost 的视觉契约（三套同名 token + L1/L2/L3 玻璃）是它的产品差异点，
如果 v0.2 画不出来，移植出来的就不是 roost。

探针源码 `probes/asuka-v2-r2/`（`app.asuka` 401 行 + `asuka.toml`），三套色板的**每个 hex 逐字抄自
`app/theme.go` 的 `blackPalette` / `whitePalette` / `grayPalette`**，三层玻璃的 alpha/圆角/高光/暗角
逐字抄自 `glassPane` / `glassCard` / `glassLiquid` —— 对比的是「同一套数字在 v0.2 上画出来是什么样」，
不是我另编一套好看的配色。

```console
$ ./scripts/asuka-v2-probe.sh r2        # CC=clang asuka build -p linux（真 GTK 窗口）
$ ./scripts/asuka-v2-probe.sh r2-shot   # 三主题各一张 + 每层色阶计数 + 负对照
shot: docs/probes/asuka-v2-r2/01-black.png (1400x900)
  L1 band 20..314 y 145..875 rows=575 steps=11 top=#2c2c2c bottom=#0b0b0d
  L2 band 1290..1370 y 244..350 rows=106 steps=13 top=#2d2d2e bottom=#0d0d0d
  L3 band 352..360 y 372..402 rows=30 steps=12 top=#7a7a7a bottom=#adadae
shot: docs/probes/asuka-v2-r2/02-white.png (1400x900)
  L1 band 20..314 y 145..875 rows=575 steps=14 top=#fdfdfd bottom=#dcdcdc
  L2 band 1290..1370 y 244..350 rows=106 steps=10 top=#fbfbfb bottom=#dedede
  L3 band 352..360 y 372..402 rows=30 steps=13 top=#b5b5b5 bottom=#535353
shot: docs/probes/asuka-v2-r2/03-gray.png (1400x900)
  L1 band 20..314 y 145..875 rows=574 steps=12 top=#4a4a4e bottom=#29292c
  L2 band 1290..1370 y 244..350 rows=106 steps=11 top=#4c4c50 bottom=#2b2b2e
  L3 band 352..360 y 372..402 rows=30 steps=12 top=#8d8d90 bottom=#bababd

negative control: ROOST_PROBE_FLAT=1 (flat fills, same bands)
  L1 band 20..314 y 145..875 rows=575 steps=1 top=#0f0f11 bottom=#0f0f11
  L2 band 1290..1370 y 244..350 rows=106 steps=1 top=#111113 bottom=#111113
  L3 band 352..360 y 372..402 rows=30 steps=1 top=#aeaeaf bottom=#aeaeaf
```

**这三行数字的意思是**：`Gradient(stops:)` 在 Linux GTK 上真的逐像素插值（每层 10–14 个色阶，
不是两个色块拼起来），而把同一份布局换成一块平色（`ROOST_PROBE_FLAT=1`）后每层**只剩 1 阶** ——
所以「数出很多阶」不是抗锯齿或投影造成的假象，它量的就是渐变本身。这是本轮判据的可信度来源，
`scripts/test_asuka_v2_glass_steps.py` 把这两条（渐变多阶 / 平色 1 阶）连同「文字不算层」「没有整行
同色就退出 1 而不是报 0」一起钉死，四个变体都做过去牙验证。

**主题切换是真的**（不是靠环境变量摆拍）：

| 动作 | 结果 |
|---|---|
| 真窗口里点 `white` 段 | 根底 `#0b0b0c` → `#ffffff`；`store.json` 变 `{"roost.theme":"\"white\""}` |
| 再点 `gray` 段 | 根底 → `#2e2e32`；`store.json` → `gray` |
| 关掉重开（**不给任何环境变量**） | 根底仍是 `#2e2e32` —— 持久化生效 |
| 三张截图的 token 行（OCR） | black `text #ededef / text2 #a0a0a8 / text3 #6c6c74 / hairline #26262b`；white `#111111 / #5c5c63 / #84848b / #dfdfe2`；gray `#f2f2f5 / #c6c6cd / #9a9aa2 / #4a4a50` |

`asuka test` 3/3 绿（`black · bg #0b0b0c` → 点 `white` → `#ffffff` → 点 `gray` → `#2e2e32`；
三套色板与 `app/theme.go` 逐值对照；玻璃三层必须是 4 个 stop 且本体半透明）。

**R2 撞到的三个真问题**（都已修，移植时会再遇到）：

1. **`bind selected:` 不驱动应用状态**。`Segmented(["black","white","gray"]) { bind selected: pick }`
   在真窗口里点了之后段控件动了、`pick` 也变了，但 `themeID` 没变 —— 屏幕上是「选中 white，底色还是黑的」。
   必须写 `on change(i) { … }`。**这条被 `asuka test` 抓到了**（`selected=1` 但屏上仍是 `black · bg #0b0b0c`），
   所以 R2 的 test 块不是装饰。roost 设置页现在有三处 `Segmented`（主题、认证方式、平台），
   移植时每一处都要按这个写法改。
2. **`setsid` 会让 `$!` 不是应用的 pid**，于是「按 pid 找窗口」永远找不到（`setsid` 在 shell 已经
   分好进程组时会 fork 一次就退出）。表现为「窗口明明在，脚本说没出现」。
3. **窗口存在 ≠ 已经画完**。第一版脚本在窗口出现的瞬间截图，三张主题图**字节完全相同**、
   只有一个标题栏 —— 半绘制帧。现在等 2 秒再截，并用 pid 绑定窗口（否则搜标题会拿到上一个已死进程的窗口）。
   这条对 R6/R7 的自动截图同样适用。

**R2 的边界（不夸大）**：

- **Linux/Android 仍然不模糊**（§2.1）。这里 10–14 个色阶是 `gradient` 的功劳，**不是** `material` 的：
  `material: .thick` 在 Linux 上只画半透明卡片色。所以 roost 契约里的「磨砂」在桌面 Linux 上
  与 v0.1 的处境一样（`docs/M155-U2.md` §3 已写），Web/macOS/iOS/Windows 才是升级。
- **`Glass.Blur`（24/12/0）在 v0.2 没有落点**：`material` 只有五个命名材质，不收半径数字。
- **roost 的 `mixColor()`（把 rim/shade 按比例混进本体）没有对应物**：v0.2 的 `Color` 只能
  `opacity()` 和 `hex()`，不能做 RGBA 算术。所以高光/暗角在两个实现里是两组不同的常量，
  意图相同、数值不同 —— 这不是「等价移植」，是「重新定这几个值」。
- **只有 Linux 真跑**。Web/Android 的主题与玻璃没在 R2 验（R7/R6 的活），本轮不声称。

### 3.3 R3 已经跑通：设置页 + i18n + 持久化 + 三态连接（本轮真证据）

R1 证明「数据能读」，R2 证明「像素能画」，R3 要证明的是**设置页那套契约**能不能在 v0.2 上成立
（`docs/M157-U4.md` 的判据：三组、逐项说明内联在字段下方、三态各给可复制修法、保存有反馈；
外加 UI 契约第 5/6 条：三主题 + zh/en 即时切换并持久化）。

源码 `probes/asuka-v2-r3/`（`app.asuka` 385 行 + `locales/{en,zh}.json` 35 条文案），
三个色板逐字抄 `app/theme.go`，一条命令复现：

```console
$ ./scripts/asuka-v2-probe.sh r3        # CC=clang asuka build -p linux
$ ./scripts/asuka-v2-probe.sh r3-shot   # 7 张截图 + 真点击 + 真剪贴板 + 真重启
$ ./scripts/asuka-v2-probe.sh r3-test   # asuka test（fake host）
```

**三态（真 hub `:7798` → 真 `hermes 0.23.2`）**，每一态都是窗口里点 `Test connection` 之后截的：

```console
$ ./scripts/asuka-v2-probe.sh r3-shot | grep -E 'shot|ocr|clipboard|store'
shot: docs/probes/asuka-v2-r3/01-ok.png (1200x847)
ocr: matches /answered 200/            ← 真 hub 200，行文 "hub answered 200"
shot: docs/probes/asuka-v2-r3/02-refused.png
ocr: matches /refused: 401/            ← 同一个 hub、错 token → 真 401
clipboard: cat ~/.config/roost/settings.json
clipboard: matches, and parses (bash -n)   ← Copy 进 X11 剪贴板，xclip 从另一个进程读回
shot: docs/probes/asuka-v2-r3/03-unreachable.png
ocr: matches /cannot reach/
clipboard: roostd serve --listen 127.0.0.1:7799
clipboard: matches, and parses (bash -n)
shot: docs/probes/asuka-v2-r3/04-zh.png
ocr: matches /black [·.-] *zh/
shot: docs/probes/asuka-v2-r3/05-white-zh.png
ocr: matches /white [·.-] *zh/
store.json: {"roost.theme":"\"white\"","roost.locale":"\"zh\"","roost.hub.url":"\"http://127.0.0.1:7798\"",
             "roost.hub.token":"\"probe-token\"","roost.showHelp":"true"}
shot: docs/probes/asuka-v2-r3/06-restart-kept.png
ocr: matches /white [·.-] *zh/         ← 不给任何环境变量重开，仍是 white/zh
shot: docs/probes/asuka-v2-r3/07-fresh-default.png
ocr: matches /black [·.-] *en/         ← 负对照：把 store.json 移走再开，回到默认
```

**这张表里真正重要的三件事**：

1. **三态不是编的**：`401` 是同一个 hub 用错 token 换来的，`cannot reach` 是打到没人监听的 `:7791`。
   三态的修法各是一条**真命令**，Copy 之后由 `xclip -o -selection clipboard` 从另一个进程读回原文，
   再 `bash -n` 确认它真能解析 —— 「可复制」是量出来的，不是写在文案里。
2. **i18n 与主题是同一套状态机**：改 `lang` → `effect` 里 `i18n.setLocale` → 所有 `tr.*` 绑定重读。
   截图上的仪表行 `black · zh` / `white · zh` 是探针自己的读数，OCR 断言的就是它 —— 只断言段控件
   的标签会在主题根本没接上时也通过（写这一条时实测过，见下面第 1 条）。
3. **持久化有负对照**：`06-restart-kept` 证明「不给环境变量也还是 white/zh」，`07-fresh-default`
   证明「把 `store.json` 移走就回到 black/en」。只有前者的话，「它总是从 white/zh 启动」也能通过。

**像素**（根底色，与 R2 同一量法）：`01-ok`/`04-zh` 是 `#0b0b0c`（blackPalette.bg），
`05-white-zh`/`06-restart-kept` 是 `#ffffff`（whitePalette.bg）—— 主题切换在真 GTK 窗口里是真的。

**`asuka test` 4/4 绿**（fake host：无网络、无剪贴板）：

```console
$ ./scripts/asuka-v2-probe.sh r3-test
ok   switching language changes the screen text at once
ok   switching theme repaints the palette and the readout agrees
ok   every field has its explanation under it, and the toggle hides them
ok   the save row says what happened, and it is not the idle line
ok   4 tests passed in 0.02s
```

四条都**去牙验过**（把实现改坏，对应断言必须变红）：

| 去牙改动 | 结果 |
|---|---|
| `Segmented` 的 `on change(i) { }`（不再写 theme） | `switching theme…` **红** |
| `effect` 里去掉 `i18n.setLocale(lang)` | `switching language…` **红** |
| `Save` 的 `on press { }`（不再置 saved） | `the save row…` **红** |
| `locate_row.py` 的 loose 归一化删掉 | `test_loose_matching_finds_a_label_ocr_glued_together` **红** |

**R3 撞到的四个真问题**（都写进脚本注释，移植时会再遇到）：

1. **`expect()` 是整串相等，不是包含**。`app.expect("Saved")` 匹配不到
   `"Saved. Kept in the store, and here after a restart."` —— 这一条让「保存有反馈」这条断言
   假红了一轮。**推论**：roost 的 8,513 行 `uitest` 断言里凡是「包含」语义的，搬过来都要改写成全串。
2. **`expect()` 只认屏幕上可见的节点**。第一版把 Save 行放在 `Scroll` 里，内容 1043 点、视口 761 点，
   Save 在 y=961：点了按钮，断言仍失败。**`app.scrollTo("Save")` 在 fake host 上不移动 `Scroll`**
   （快照里坐标一个没变）。修法不是换断言，是**改布局**：保存行做成 Scroll 外的固定底栏
   —— 手机上它本来也该一直够得着。
3. **10pt 文案的 OCR 不可靠**。`Test connection` 在 100% 截图里被读成 `Testconnection`，
   按标签点击直接失败（窗口明明显示着它）。两条修法都留了：OCR 读 2× 放大图，
   `locate_row.py` 加 `--loose`（去掉所有空白再比）。**这条对 roost 的任何「按标签点击」的探针都成立**。
4. **`store.read` 的默认值不会盖住已存的值**。探针第一版写 `store.read(k, os.env(…))`，
   第二次运行就永远读不到环境变量了。顺序必须是 `os.env(…) ?? store.read(k, default)`。
   产品代码里没有这个问题（roost 不靠环境变量配置），但**任何「用环境变量摆拍」的截图脚本都会踩**。

**R3 的边界**：

- **只有 Linux 真跑**。Web / Android 的设置页没验（R7 / R6 的活）。
- **Test connection 打的是 hub 的 `/api/v1/agents`，不是 hermes 的 `/api/status`**：本轮要验的是
  「三态 + 可复制修法」这条**界面契约**，不是重做 F6 的连接探测。roost 真正的三态语义
  （`error.command` 由 hub 自己在信封里给）在 v0.2 里仍然成立，因为它只是读一个 JSON 字段。
- **`secure: true` 的 TextField 在 Linux 上是 `GtkPasswordEntry`**（上游文档的控件表），
  截图里 token 是掩码 —— 这一条只是「控件在」，没验「粘贴即连」的行为（那是 F6 的活）。

### 3.4 R4 已经跑通：窗口里打字 → 发送 → 回复落在气泡里（本轮真证据）

R1 证明「数据读得进来」、R2「像素画得出」、R3「设置页契约成立」。R4 证的是 roost 的**主干动作**，
而且走的是**手机与浏览器也能走的那条路**（`std/command` 在那边不存在，见 §2.2）：

```console
$ scripts/asuka-v2-probe.sh r4        # CC=clang asuka build -p linux
built: …/r4/dist/linux-amd64/roost-asuka-v2-r4/bin/roost-asuka-v2-r4

$ scripts/asuka-v2-probe.sh r4-shot   # 真 hub :7798 → 真 hermes 0.23.2 + 真 Xvfb + 真 GTK
session: POST /api/v1/sessions (real hermes)
session: 20261119_170311_1e7c6e
transcript before: ['reply with exactly: READY', 'READY']
```

窗口 800×647，五张截图在 `docs/probes/asuka-v2-r4/`，每张都过 OCR 断言：

| 截图 | 断言（OCR 原文） | 它证明什么 |
|---|---|---|
| `01-arrived.png` | `READY` | transcript 经 hub 读进窗口，按角色分卡 |
| `02-typed.png` | `product of 6 and 7` | **真 XTEST 按键**进了 composer（不是预设 state） |
| `03-replied.png` | `assistant · assistant_text` / `42` / `sent · hub 200 · reply in 13536 ms` | Return 真的发出去了，回复真的落了地 |
| `04-refused-read.png` | `cannot read this session: GET transcript → 401: {"error":…"missing or invalid bearer token"}` | 读失败给 hub 原话，不编「连接失败」 |
| `05-refused-send.png` | `send failed: POST send → 401: …` **且** `this one is refused` 仍在输入框 | 写失败保留草稿 = 可重试 |

`42` 这个数字是刻意选的：prompt 是「the product of 6 and 7」，所以屏上那个 `42` 不可能是 prompt 的回显，
只能是 agent 说的。**线也自证**：

```console
transcript after: [('assistant', 'READY'), ('user', 'reply with only the product of 6 and 7'), ('assistant', '42')]
wire: the hub's transcript has the assistant's 42
```

`asuka test` 3/3（fake host，无网络）：

```console
ok   typing and sending puts the reply on screen
ok   Return sends too, and the composer is cleared when it does
ok   a refused send keeps the draft and shows the hub's words
ok   3 tests passed in 0.09s
```

三条都不是「渲染了就算」：第一条的 fake sender 写一个共享 `var sent`、fake loader 读它 ——
**如果 send 没接上，第二条断言必红**；第三条断言的是失败原文 + 草稿回填。

**R4 撞到并修掉的三个真问题**（都会原样出现在移植里）：

1. **`http.postJSON` 没有 timeout 参数**。签名是 `postJSON(url, value, headers:)`，走
   `http.request` 的 **60s 默认值**。真模型这一轮实测 **83s**（curl 对照），于是窗口里出现
   `套接字/超时 (gio 24)` —— 一个看着像网络故障、其实是超时太短的错误。
   修法：`http.request("POST", …, body: json.encode(...).bytes(), timeout: 240s)`。
   **roost 的 `roostd send` 默认超时是 180s**，移植时这个数字不能沿用 std/http 的默认值。
2. **`effect` 不能写它自己读的 state**（checker 直接报 `effect-writes-what-it-follows`）。
   第一版用 `effect { if !seeded { msgs = page.value; seeded = true } }` 把 load 的结果搬进 state，
   编译不过。改成 `let shown = if fresh.isEmpty() { page.value ?? [] } else { fresh }`：
   派生值用 `let`，只有 send 的回调写 `fresh`。
3. **只 throw 不 return 的闭包不给推断返回类型**（`missing-return`）。失败路径的假 sender 写成
   `(id, text) => { throw Error(...) }` 过不了 checker，得提到顶层写成 `async fn refusedSend(...) throws -> int`。
   同理 `fail(...)` 不是内置函数（`undefined-name`）。

**方法学副产物**：R4 的第一条 OCR 断言写的是 `grep -E "[^0-9]42[^0-9]"`，**在它自己那轮跑挂了** ——
tesseract 把气泡正文单独成行，`42` 前后什么都没有。这不是正则写错，是「断言的形状和屏上的形状不一致」。
改成 `scripts/asuka-v2-probe/reply_line.py`（「有没有一行**就是**这个回复」）+ 4 条单测，
去牙验证过：把 `== want` 换成 `find(want) != -1` 立刻 2 条红。

**R4 的边界**：

- **只有 Linux 真跑**。Web（R7）/ Android（R6）的发送没验；手机端「只走 hub」这条路
  **协议上已证**（本轮就是纯 HTTP，没有 `std/command`），但没在真模拟器里点过。
- **没有验流式**：`POST /send` 是同步等一整轮的，窗口在等待期间只显示 `sending…`。
  roost 的 `app/` 是走 SSE 增量渲染的；v0.2 有 `http.events`（§1.5 已证 SSE 可读），
  但「边流边渲染」属于 R5 之后的活。
- **没有验审批 / clarify / Stop**（F3 的活），探针只覆盖「发一句、收一句」。

### 3.5 R7 已经跑通：同一个窗口在真浏览器 + 真 Android 模拟器里（本轮真证据）

R1–R4 全部**只在 Linux GTK 上跑过**。而「继续移植 / 暂缓 / 换 MyGo」这个决定，真正取决于一个还没答的问题：
**同一份 Asuka 源码，出了 Linux 还是不是同一个东西？** 本轮把 R4 那个窗口（列表 + transcript + composer + 发送 + 气泡）
原样搬上去，只改一处 —— 而且是真差别，不是修饰：

**浏览器里没有 `os.env`**（阻断项 8）。R1–R4 都靠环境变量传 hub 地址与 token，Web 上这条路不存在，
所以 R7 的配置全部走 `std/store`（Web 上是 `localStorage`）——这也正是 roost 自己的 Web 构建存设置的方式。
用户第一次打开时 store 是空的，屏上就是连接表单；填完点 `Connect`，写进 store，刷新还在。

```console
$ scripts/asuka-v2-probe.sh r7 && scripts/asuka-v2-probe.sh r7-shot
site: http://127.0.0.1:8791 (dist/web)
session: POST /api/v1/sessions (real hermes)
session: 20261119_174653_b7b111
01 first run: connect form, 0 sessions
02 connected: 20 sessions from http://127.0.0.1:7798
03 transcript: opened, roles rendered
04 typed into the composer
05 replied: sent · hub 200 · reply in 2898 ms
PASS: R7 web (real Chromium, real hub, real model)

negative control: a hub without --allow-origin on :7797
PASS: a hub without --allow-origin is refused by the browser (Access to fetch at
  'http://127.0.0.1:7797/api/v1/sessions?limit=20' from origin 'http://127.0.0.1:8791'
  has been blocked…)

narrow: 393x852 in the same browser
393x852: composer 101x40, send 38x22
393x852: no horizontal overflow (scrollWidth 393)
393x852: sent · hub 200 · reply in 7371 ms
PASS: R7 narrow (393x852, real browser, real model)
transcript after: [('user', 'reply with only the product of 6 and 7'), ('assistant', '42')]
wire: the hub's transcript has the assistant's 42
```

七张 Web 截图 + 三张 Android 截图，都在 `docs/probes/asuka-v2-r7/`：

| 截图 | 断言（OCR / 像素） |
|---|---|
| `01-first-run.png` | `no hub` / `0 sessions` —— 全新浏览器不发请求 |
| `02-sessions.png` | `20 sessions` + 真会话标题 —— 经 CORS 从真 hub 读进来 |
| `03-transcript.png` | `user · user_message` 等角色头 —— 点开一行 |
| `04-typed.png` | prompt 在 composer 里（真按键） |
| `05-replied.png` | `42` / `sent · hub 200 · reply in 2898 ms` |
| `06-cors-off.png` | `cannot list: Failed to fetch (TypeError 0)` —— **负对照**：同一窗口、没配 CORS 的 hub |
| `07-narrow-393.png` | 393×852 下 20 行会话，横向不溢出 |
| `08-narrow-typed.png` / `09-narrow-replied.png` | 窄屏也能发完一轮（`reply in 7371 ms`） |
| `10-android-list.png` | 真模拟器 1080×2340：`20 sessions`，走 `10.0.2.2:7798` |
| `11-android-typed.png` | 真 `adb input` 打进去的字 |
| `12-android-replied.png` | `42` / `sent · hub 200 · reply in 26136 ms` |

**`42` 是「6 和 7 的积」**：prompt 里只有「6 and 7」，所以屏上有 `42` 只能是 agent 说的；
并且每次运行都回读 hub 的 transcript 对拍（`wire: …has the assistant's 42`）。

`asuka test`（fake host，无网络）2/2 绿：`picking a session then sending puts the reply on screen`
（假 `list`/`read`/`send`，`send` 写共享 `var sent`、`read` 读它 —— send 没接上必红）、
`a refused send keeps the draft and shows the hub's words`。
`scripts/test_asuka_v2_r7.py` 9/9（`r7-last-turn.py` 4 条 + `r7-field.py` 5 条，去牙验证过：
把 `!= "assistant"` 改成 `if False` → 2 条红；把 `--top` 的 `+12` 改成 `+500` → 1 条红）。

**本轮撞到并修掉的三个真问题**（都会原样出现在移植里）：

1. **`load` 不会因为「hub 那边多了会话」而重跑** —— 窗口里的列表是启动那一刻的快照。
   R7 为此加了 `Refresh`（`page.reload()` + `tr.reload()` + 侧栏滚回顶部）。没有它，用户在手机上
   看到的是一个永远不更新的列表。roost 现在靠 SSE 增量推进，v0.2 能做但属于 R5 之后。
2. **回复落在滚动区之外 = 用户看不见** —— 第一次跑 `42` 在 DOM 里（`innerText` 有）而截图里没有。
   这不是断言的问题，是产品的问题：发完必须滚到底。`Scroll` 的 `Ref` 有 `scrollTo`，加上之后 OCR 才读到 `42`。
3. **手势条吃掉 composer 与 Send 的点击** —— 两个控件的框都跨到 y≈2300，点中间（2247）是「回主屏」，
   应用直接消失（实测两次）。roost 的 U3 契约里「底部主操作区避开系统栏」在 v0.2 里要靠 `SafeArea` 显式做；
   R6 的判据因此多了一条可量化的：**composer 的下缘必须在手势条之上**。

**只有 Linux 与 Android 真跑**：macOS / iOS / Windows 没跑（本轮没有这些机器）。Web 侧的「真模糊」
在 Chromium 里是 `backdrop-filter`（§2.1 已写），但 R7 没测玻璃，只测了功能面。

---

### 3.6 R6 已经跑通：手机上的 SafeArea / 48dp / 两屏（本轮真证据）

R7 在真模拟器上跑完了一整轮，然后在报告里写下三条**它没修**的真缺陷，并给 R6 预定了
一条可量化的判据：

> composer 的下缘必须在手势条之上。

本轮把这条判据**量出来**，不是看一眼截图。数字全部来自手机自己：
`uiautomator dump` 说每个节点的框在哪，`dumpsys window` 说手势条从哪一行开始，
`wm density` 说 1dp 是多少像素（440dpi → 48dp = 132px）。

**修之前**（R7 的源码原样装回去，同一个 checker 量）：

```console
$ ./scripts/asuka-v2-probe.sh r6-control
density: 440dpi → 48dp = 132px; gesture bar top y=1788
composer box 591,1765..778,1889 (bottom 1889) vs gesture bar top 1788
FAIL [composer] its bottom 1889 is below the gesture bar's top 1788 by 101px — the middle of the field is a home gesture
FAIL [hit target] "http://127.0.0.1:7798" (EditText) is 480x124px, under the 132px (48dp) minimum
FAIL [hit target] "hub token" (EditText) is 238x124px, under the 132px (48dp) minimum
R6_CONTROL=PASS (R7's source fails the same criterion, as it must)
```

**修之后**（`probes/asuka-v2-r6/`，同一台模拟器、同一个 checker）：

```console
$ ./scripts/asuka-v2-probe.sh r6-shot
density: 440dpi → 48dp = 132px
shot: docs/probes/asuka-v2-r6/01-android-list.png
gesture bar: top edge at y=1788
opened: a session (tap at 312,1003)
shot: docs/probes/asuka-v2-r6/01-android-transcript.png
composer box 33,1629..778,1761 (bottom 1761) vs gesture bar top 1788
Send box 805,1629..1047,1761 = 242x132px, minimum 132px
one screen: list=False transcript=True
R6_LAYOUT=PASS
tap: Send's centre at 926,1695 (the point that used to be a home gesture)
still in front after the tap: com.example.roostasukaav2r6
shot: docs/probes/asuka-v2-r6/02-android-after-tap.png
R6_ANDROID=PASS
```

四张截图（`docs/probes/asuka-v2-r6/`）：

| 截图 | 里面是什么 | 它证明了什么 |
|---|---|---|
| `01-android-list.png` (1080×1920) | 手机首屏只有会话列表，8 行 | 窄屏是**一屏**，不是 393 点里 264/129 的两栏 |
| `01-android-transcript.png` | 打开后：返回按钮 + 标题 + 气泡 + composer | 点一行换成正文屏，列表不在屏上了 |
| `02-android-after-tap.png` | 点了 Send 正中之后仍在应用里 | R7 说「点中间等于回主屏」的那一点，现在是安全区 |
| `04-android-control-r7.png` | R7 原样源码：composer 压在手势条上 | 负对照，同一判据在旧代码上必须红 |

**桌面是负对照的第二条**：同一份源码在宽窗口里仍然是两栏（`r6-wide` 的 OCR 同时读到
侧栏的 `msgs` 行与右栏的 `pick a session`）。没有这条，「两屏」会被一个永远单栏的布局
满足 —— 那是另一个 bug，不是修复。

```console
$ ./scripts/asuka-v2-probe.sh r6-wide
shot: docs/probes/asuka-v2-r6/03-linux-wide.png (1000x807)
wide: the list and the transcript pane are both on screen (two columns)
R6_WIDE=PASS
```

`asuka test` 2/2 绿，其中第二条**有牙**：它断言 Send 的实测框（`on layout` 写进 state，
屏上一行字说出来）。去掉 `minWidth`/`minHeight` 后它读 `hit 56x44`，测试立刻红。

`scripts/test_asuka_v2_r6.py` 10/10：三条规则各有一个「满足」与一个「违反」的夹具
（违反的那两个就是上面量到的真框），外加「找不到 composer 必须失败」。三条规则逐条
关掉（`if False`）分别让 1 / 2 / 1 条测试变红 —— 判据不是装饰。

**本轮撞到并修掉的三个真问题**（都会原样出现在移植里）：

1. **`wm density` 的第一行是物理密度，不是覆盖值。** 模拟器是物理 160 / 覆盖 440；
   读第一行会把 48dp 算成 48px，于是每个控件都「不合格」。判据要读 `Override density`。
2. **`xdotool search --name` 会找到同一个进程的 1×1 隐藏窗口。** `import -window` 在它
   上面报 `missing an image filename`（看着像 shell 写错，其实是选错了窗口）。要按面积挑。
3. **`Button` 没有 `on layout`**（它只有 `press`）。量一个按钮的框要在外面套一层不带外观的
   `View` —— 这一层不产生额外原生视图，但它是量尺寸的唯一接缝。

**没做的**：R8（把 `uitest` 搬到 `asuka test`）仍未跑；
macOS / iOS / Windows 没跑；`SafeArea` 在 Web 上的 `env(safe-area-inset-*)` 没验。

### 3.7 R5 已经跑通：Markdown 正文 + 工具行折叠 + 搜索（本轮真证据）

R1–R4 证的是「读得进来 / 画得出 / 设置页 / 发送」；R5 证的是 roost **右栏**本身：
正文按 Markdown 渲染、工具行折成一行可展开、搜索走 hub。三面各自有机器判据，没有一条靠看图。

**① Markdown：与 `app/markdown.go` 逐项对照（不是「看起来差不多」）**

对照物是文本，不是像素。`app/testdata/markdown-parity.md` 是同一份文档；
`go test ./app -run TestMarkdownParityDump` 把它喂给 roost **自己的**渲染器，
导出上屏的可见文本（`visibleBlocks(parseMarkdown(...))`，S1 那轮的判据函数），
v0.2 窗口则用 `std/markdown` 渲染同一份文件。`scripts/asuka-v2-probe/md_parity.py`
按「词序」比对两边：

```console
$ ./scripts/asuka-v2-probe.sh r5-parity
oracle: 13 lines from app/markdown.go
  | Summary
  | A bold word, an italic one, inline code, gone and a link.
  | • one thing
  ...
  Summary                                                    ok
  A bold word, an italic one, inline code, gone and a link.  ok (ocr 0.95)
  • one thing                                                ok
  • two things                                               ok
  1. first                                                   ok
  2. second                                                  ok
  ☑ done                                                     ok
  ☐ todo                                                     ok
  quoted line                                                ok
  echo hello-from-markdown                                   ok
  name   value                                               ok
  ─────  ─────                                               drawing, skipped
  alpha  1                                                   ok
  beta   22                                                  ok
  syntax on screen: none
parity: every construct roost renders is on the v0.2 screen too
```

`ok (ocr 0.95)` 那行是容差，不是放水：strikethrough 的 10pt 字被 OCR 读成 `geRe`，
所以未逐词命中的行再按 difflib 相似度 ≥0.8 复核，且**单独标出**——渲染器真吞掉一个词
就掉到 `MISSING (closest 0.29)`（下面那条 `beta 22` 第一次就是这么红的，原因是窗口比文档矮，
表格末行在折线以下，于是加了第二张滚动后的截图）。

**② 工具行折叠：折起来时正文一个字节都不在屏上**

真会话 `20261119_134631_a75c1b26`（49 条事件、37 条可折叠、最大一条 89,581 字符）：

```console
$ ./scripts/asuka-v2-probe.sh r5-shot
events: 49
foldable: 37
biggest: skill_view 89581
shot: docs/probes/asuka-v2-r5/01-transcript.png
ocr: matches /skill_view/
largest tool body on the wire: skill_view (89581 chars)
ocr: does not say /success.:\s*true/     ← 折起来时屏上没有正文
shot: docs/probes/asuka-v2-r5/02-fold-open.png
ocr: matches /output . 89,581 chars/     ← 点开后是 roost 的标题形状（字符数分组）
clipboard: 89708 bytes, starts: {"success": true, "name": "design-taste-frontend", …
clipboard == the wire's body, byte for byte (89581 chars)
```

最后一行是 Copy 的判据：`device.copy` 把正文放进 X11 剪贴板，`xclip` 从**另一个进程**
读回来，与 hub 的 transcript 原文**逐字节**相等（89,581 字符 / 89,708 字节，
不是屏幕上那一屏）。标题里的 `89,581` 与 `internal/ui.CodeHeading` 的分组规则一致。

**③ 搜索：走 hub 的 `/api/v1/search`，失败给 hub 的原话**

```console
$ ./scripts/asuka-v2-probe.sh r5-shot   # 续
shot: docs/probes/asuka-v2-r5/03-search.png
ocr: matches /[0-9]+ hits for ph4/
shot: docs/probes/asuka-v2-r5/04-search-refused.png
search failed: GET search - 401: {"error":{"code":"unauthorized","message":"missing or invalid bearer token"}}
ocr: matches /search failed: GET search . 401/
```

**本轮撞到并修掉的四个真问题**（都会原样出现在移植里）：

1. **`▸` / `▾` 折箭 OCR 读不出来**（100% 下读成 `*`、`«`、`»`、`7`、`v`，随背景变）。
   判据不能写「屏上有 ▸」；要么断言名字、要么给 `locate_row.py` 加 `--word`
   与 `--index`（见 3）。字形是画，名字才是字。
2. **点一行文字的「中心」会点到旁边的控件**：`output · 89,581 chars   Copy` 是**一行**，
   按行框点中心点到了标题，剪贴板一直是空的（第一版就这么红的）。`locate_row.py --word`
   按 OCR 的单词框点，`Copy` 的框是 36×14，点它才对。
3. **同一个标签在屏上出现多次**：37 条折叠里有 4 条都叫 `skill_view`，点第一条打开的是
   848 字符那条。`--index N` 按阅读顺序取第 N 个，紧随其后的字符数断言保证点错会立刻红。
4. **`max()` 按字符串比大小**：`want = max(texts)` 取到的是字典序最大的正文（47,099），
   不是最长的（89,581），于是「剪贴板 == 线上原文」这条断言红在一个假差异上。要 `key=len`。

**没做的**：Web / Android 上的 R5 没跑（`std/markdown` 三端是同一份 md4c，但没实测）；
流式（`streaming: writing`）没接 SSE；R8（`uitest` → `asuka test`）仍欠。

### 3.8 R8 已经跑通：`uitest` 断言 → `asuka test`（本轮真证据）

R1–R7 证的是「v0.2 能不能做出 roost 的那些屏」。R8 是最后一块，问的是另一件事：

> `app/` 那 **199 个 Go 测试**（8,578 行、184 处 `uitest.*`）搬得动多少？

这个问题读文档答不了，因为 v0.2 的 `asuka test` 是**另一套原语**。本轮把它量成一张表，
并把「搬得动」的那一类**真的搬过来跑**。

**① 覆盖度表：数字来自源码，不是估算**

`scripts/asuka-v2-probe/r8-coverage.py` 逐条读 `app/*_test.go` 的函数体（按花括号配对，
不是按行 —— 夹具里有带 `{}` 的 JSON 字符串），按它调用的原语判定「搬得动 / 被什么挡住」：

```console
$ ./scripts/asuka-v2-probe.sh r8-coverage
app/ tests: 199  portable: 126  blocked: 73

blocked, by reason (a reason with N tests is one missing primitive):
   63  asuka test's fake host has no network
    8  mount has no size: the fake host is fixed at 390x844
    2  app.ops() gives colours as text; a colour is not a value to compare
```

三条阻断项各是一件事，不是三件小事：

| 阻断 | 个数 | 为什么挡 | 能不能绕 |
|---|---|---|---|
| fake host 无网络 | 63 | `asuka test` 没有 `httptest`、没有 socket，`newHubServer` 起不来 | **不能绕，只能换判据**：这些测试验的是 wire（信封、401/503、CORS、SSE），在 v0.2 里要挪到 `r5-shot` 那种「真 hub + 真窗口」的壳里，或者挪进 `std/command` 起的程序（桌面有，手机没有） |
| `mount` 无尺寸 | 8 | fake host 固定 390×844；`setWindowState` 改的是**窗口记录**，`environment()` 仍是 390×844（本轮实测） | 手机那 8 条**恰好**是 390 宽，所以在 v0.2 上反而**天然是手机**；被挡的是「宽屏负对照」那一半（1100 点两栏），它需要真窗口 |
| 颜色不是值 | 2 | `app.ops()` 把颜色写成 `#2112233ff` 这样的**文本**，能读、能比字面量，但没有 `RGBA()` 那种「合成后」的值 | 渐变三层那 2 条要改成「读 `SetProp Gradient=` 的编码」，能搬，判据会变弱（比的是发出的值，不是合成的结果） |

126 条可搬的里，**62 条只用 `expect/expectNo/waitFor/tap`**，其余靠 `frameOf`（位置断言）、
`nextTo`（分组）、`pressKey`（Esc 解除确认）、`ops()` 的 `Listen`/`SetFrame`（枚举可点控件）。

**② 真的搬过来跑：9 条，全绿**

`probes/asuka-v2-r8/` 把可搬的那一类里**判据最容易被写虚**的 9 条搬了过来：

```console
$ ./scripts/asuka-v2-probe.sh r8-test
ok   the settings groups are named, and each holds its own sections
ok   every field's explanation is under its field, not over the form
ok   a Save says what it did, and the line is gone when the panel reopens
ok   an empty phone screen has a door to the settings
ok   an external session's first Send only arms, the second sends once
ok   typing again disarms the confirmation
ok   a tool row folds to one line, and opens to its body
ok   every press target on a phone is at least 48 points
ok   no control listens for hover on the phone layout
ok   9 tests passed in 0.10s
R8_TEST=PASS
```

搬过来的四条原语，各自是 v0.2 里的一次**换写法**（不是换判据）：

| Go（v0.1.x `uitest`） | v0.2 `asuka test` | 判据还在不在 |
|---|---|---|
| `a.Get(text).Frame` | `a.frameOf(text)` 返回 `(x,y,w,h)` | 在，且是**绝对**坐标（`uitest` 的 Frame 是相对父的，要自己累加） |
| `a.In(uitest.Under(a.Get(x)))` | `a.nextTo(label)` | 在，但语义变了：`nextTo` 是「同一行/下面最近的那个控件」，不是「这棵子树」。分组断言要按位置写，不能按容器写 |
| `a.All(ops.KindView)` + `v.Listens[ops.EventPress]` | 解析 `a.ops()` 的 `Listen <id> Press` / `SetFrame <id> …` | 在，代价是只能拿到日志里有的东西（没有 kind，props 只有被 `SetProp` 过的） |
| `a.Key("escape")` | `a.pressKey("escape")` 返回 bool | 在 |

**③ 负对照：8 条断言的牙，逐条验过**

一条在坏代码上也绿的测试不叫证据。`r8-control` 把探针复制 8 份、每份只坏一处，
要求**指定的那条**变红：

```console
$ ./scripts/asuka-v2-probe.sh r8-control
CONTROL help-above-field: red on "every field's explanation", as it must be
CONTROL save-silent: red on "a Save says what it did", as it must be
CONTROL empty-no-door: red on "an empty phone screen has a door", as it must be
CONTROL no-confirm: red on "an external session's first Send", as it must be
CONTROL no-fold: red on "a tool row folds to one line", as it must be
CONTROL hit-32: red on "every press target on a phone", as it must be
CONTROL hover-listens: red on "no control listens for hover", as it must be
CONTROL group-unnamed: red on "the settings groups are named", as it must be
R8_CONTROL=PASS (8 breaks, 8 red on the intended test)
```

**这一轮抓到的三个真缺陷，都在探针自己身上**，也都会原样出现在移植里：

1. **文件级 `state` 跨 `mount` 保留** —— 两个 `test` 块不隔离：第一个点了 Settings，第二个
   一开始就在设置面板里。Go 的 `uitest.Mount` 每次新起一个 app，移植时这条会**静默**把第二个
   测试变成第一个的续集。修法：把可变状态放进组件里（`component R8 { state … }`）。
2. **`expect("Open settings")` 是没牙的断言** —— 把 `Button` 换成 `Text` 它也绿。负对照
   `empty-no-door` 第一次跑就是绿的，抓到的是**断言**的问题，不是被测代码的问题。改成
   「真的按下去，门后面那件事发生了」。
3. **`hitMin()` 写成 `match` 之后，`hit-32` 负对照绿了** —— 因为 sed 改的是注释里那个 48。
   断言量的东西必须和负对照改的东西是同一处，否则「有牙」是错觉。

**④ 真窗口**：`r8-shot` 起真 GTK 窗口，截 `docs/probes/asuka-v2-r8/01-list.png`（1000×807），
OCR 读到 `2 sessions` / `Fix the build` / `hermes - done` / `(untitled)` / `external` / `Settings`。
chip 只有 10 点，整窗 OCR 在 100–300% 上读成 `externa`，所以判据用**行区裁切 + 400%** ——
这一条本身也是「小字判据怎么写」的例子。

**没做的**：126 条里只搬了 9 条（判据最容易被写虚的那 9 条）；其余 117 条是机械翻译，
留给移植轮。63 条 wire 测试的替代方案只给了方向（真 hub + 真窗口的壳），没写。

---

## 4. 本机实测覆盖（三端都真跑了）

| 端 | 命令 | 结果 |
|---|---|---|
| **Linux 桌面** | `CC=clang asuka build -p linux` → `./dist/linux-amd64/<app>/bin/<app>`（DISPLAY=:97）+ `import -window` | ✅ 真 GTK 窗口 **18/18 PASS**（含真 hub 发出的一轮）；截图 `probe-linux-scrolled.png`、`probe-linux-realsend.png`、`theme-linux-dark.png`、`settings-linux.png` |
| **Android** | `asuka build -p android`（.aab，需 keystore）+ `asuka dev -p android -d emulator-5580`（AVD `probe35`，`/dev/kvm` 可用） | ✅ 真模拟器装上并跑起来；`std/http`/`std/websocket` 打到 `10.0.2.2` 全通；截图 `probe-android.png` / `probe-android-zh.png` |
| **Web** | `asuka build -p web`（**要 zig**：`PATH=/tmp/zig-x86_64-linux-0.15.1:$PATH`）+ 真 Chromium | ✅ WASM 站跑起来；截图 `probe-web3.png`；hub 配了 `--allow-origin` 后 hub 段 200 |
| **Web（R7，整窗）** | `scripts/asuka-v2-probe.sh r7-shot`：真 Chromium 驱动真 hub | ✅ 列表 → transcript → 打字 → 发送 → `42`，含 CORS 负对照与 393×852 窄屏（§3.5） |
| **Android（R7，整窗）** | `scripts/asuka-v2-probe.sh r7-android`：真模拟器 + `adb input` | ✅ 同一份源码装上并跑完一轮，`42` 上屏、线上对拍一致（§3.5） |
| **Android（R6，布局）** | `scripts/asuka-v2-probe.sh r6-android && … r6-shot && … r6-control`：真模拟器 + `uiautomator` 框 + `dumpsys` inset | ✅ `R6_ANDROID=PASS`（composer 下缘 1761 < 手势条 1788、Send 242×132px）、负对照 `R6_CONTROL=PASS`（R7 源码同一判据红 101px）（§3.6） |
| **Linux（R6，负对照）** | `scripts/asuka-v2-probe.sh r6-wide`：真 GTK 窗口 | ✅ `R6_WIDE=PASS`：同一份源码在宽窗口仍是两栏（§3.6） |
| **Linux（R5，读面）** | `scripts/asuka-v2-probe.sh r5-shot` / `r5-parity`：真 hub + 真 GTK 窗口 | ✅ 折叠/展开/Copy 逐字节/搜索 200 与 401 四张截图；Markdown 14 行对照 13 ok + 1 drawing、语法零上屏（§3.7） |
| **Linux（R8，测试迁移）** | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage` / `r8-shot`：fake host + 真 GTK 窗口 | ✅ 9/9 绿、8 条负对照全红、覆盖度 199 → 126 可搬 / 73 被挡；截图 `docs/probes/asuka-v2-r8/01-list.png`（§3.8） |

Android 侧的具体结论（`run-as … cat files/results.txt`）：

```
PASS std/sqlite / std/http GET / std/http SSE / std/websocket / std/http POST bearer / hub /api/v1/sessions / hub SSE
FAIL std/command echo / hermes --version / bundled Go helper / stream+kill   ← unsupported（预期）
FAIL std/sqlite other file   ← 别人的库文件按绝对路径打不开（沙箱），预期
FAIL hermes REST /api/sessions ← 400 Invalid Host header（§2.3-2）
```

---

## 5. 三种走向的事实依据（不替用户拍板）

### A. 继续移植（重写成 Asuka）

**支持**：
- 历史三端探针（Linux 真窗口 / Android 模拟器 / Web 真 Chromium）跑通，**Linux 侧 18/18** 能力探针 PASS（含真 gateway WS 与真一轮发送）；结论限于被测切片。
- 数据面有对应模块：`std/http`（含 SSE/流式）、`std/websocket`、`std/sqlite`（仅自有数据；默认打开有写副作用，见顶部补证）、`std/command`（桌面）、`std/store`；各模块仍须按协议和平台验收。
- `std/markdown` 已渲染被测子集；`i18n` 有 zh/en 与运行时切换；黑/白/灰需要自有 token，原生 material 不能保证各端真模糊。
- **四个产品切片已在 v0.2 上真跑通**（R1 列表+transcript、R2 三主题+玻璃、R3 设置页+i18n、R4 发送+气泡），
  累计 15 张真窗口截图，每张都过 OCR 断言。也就是说「roost 的四个主界面在 v0.2 上是什么样」现在有答案，不是推测。
- **R7 把「一份源码三端」从推测变成了事实**：同一个窗口（不是能力探针）在真 Chromium 与真 Android 模拟器上
  都跑完了「列表 → 打开 → 打字 → 发送 → 回复」。这证明 v0.2 探针的跨端可行性；v0.1.1 已有 Web/Android 交付，不能据此宣称旧版做不到。
- `asuka/ops` 包仍存在，但不能据此认定操作码兼容或减少 UI 改写量。
- 分发面变大：v0.2 一条命令出 linux/mac/windows/android/web/ios，`[bin]` 还能把 `roostd` 打进桌面 App（本轮实测 Go helper 真跑）。

**代价**：
- **9,333 行 Go UI + 8,513 行测试需评估改写**（不是迁移）。1,409 处 `ui.*` 没有 API 对应物。
- Linux/Android 原生 `material` 的半透明表现无法证明真模糊；macOS/iOS/Windows 仍缺本机验收。
- 手机/Web 不能用 `std/command`；发送仍走网络。D0 原本就禁止 roost 启动 agent，不是丢失一项允许的产品能力。
- 上游 README 自己写着 **alpha / 无 API 稳定性 / 无迁移指南** —— 下一版可能再改一次（v0.1.1 → v0.2 就是整层重写）。
- **三端不是「零成本」**：R7 实测出三处必须各写一遍的地方 —— 配置来源（浏览器没有 `os.env`）、
  刷新（`load` 不会因为远端变化而重跑）、底部安全区（手势条吃掉 composer 与 Send 的点击）。
  这三条都不是「写一次到处跑」，而是「写一次，然后每一端各修一遍」。

### B. 暂缓，留在 v0.1.1

**支持**：
- v0.1.1 现在能跑、能发版（v0.0.1 真 release 已在），`app/` 一行不用改。
- v0.1.1 的 Go API 让「一份代码 + 8,513 行断言 + fake hub 测试」继续有效，而 v0.2 的 fake host 没有网络。
  这条在 R7 之后更重了：R7 的两条 `asuka test` 之所以能写，是因为把 `list`/`read`/`send` 抽成了可注入的 prop；
  8,513 行 `uitest` 里没有这个接缝，搬过去等于重写测试而不是搬测试。
- v0.2 是 alpha，且刚从「Go UI 库」转向「自有语言」—— 现在押注等于把 9k 行押在一个明确说不保证稳定的 API 上。
- 历史证据表明上述能力有可行路径，但没有全面优劣或性能对拍；Linux/Android 真背景模糊仍缺证据。

**代价**：
- 继续被 v0.1.x 线锁住（`scripts/asuka-cli.sh` 的 Linux 断裂绕过要继续维护）。
- 留在 v0.1.1 不会自动获得 v0.2 的语言与构建流程；尚未对两版构建速度、稳定性或维护成本做同条件比较。

### C. 换 MyGo

**资料依据**（Asuka v0.2.10 随包 `docs/mygo.md`，未安装或实测 MyGo；以下不是本机 PASS）：
- 文档称 MyGo 使用 Go；roost 的 Go 数据层有复用机会，实际 API 兼容和改写工作量未知。
- 有**无显示器软件渲染**：snapshot 测试 / 服务器出图（roost 现在靠 Xvfb + xdotool，很脆）。
- 文档列出桌面平台与自绘 UI；自绘允许控制外观，但不能由此证明液态玻璃/背景模糊契约达标。
- 文档列出嵌入 WebView（WebView2/WKWebView/WebKitGTK）；这不等于已验证独立浏览器部署。

**代价**：
- 该版本对比文档将手机端列为 "coming soon"；当前 MyGo 发布状态未另查，Android 验收仍无证据。
- 输入法、无障碍、焦点、菜单与滚动需验证框架实现的质量；不能仅因自绘就判定全部需要 roost 自己实现。
- 本轮没有 MyGo 探针，无法给出可运行性、复用比例或迁移成本结论。

---

## 6. 复现这份报告（全部命令）

```bash
# 1. CLI（不覆盖 ~/go/bin/asuka）
GOBIN=/tmp/asuka-v0210 http_proxy=http://127.0.0.1:7890 go install github.com/egoist/asuka/cmd/asuka@v0.2.10
go version -m /tmp/asuka-v0210/asuka | head -3

# 2. 探针工程
/tmp/asuka-v0210/asuka new /tmp/asuka-probe-app
cp <repo>/…/probe-app.asuka /tmp/asuka-probe-app/app.asuka    # 见 §1.3 的副本
/tmp/asuka-v0210/asuka i18n init && /tmp/asuka-v0210/asuka i18n add zh

# 3. 夹具（HTTP+SSE :8799、WS :8798，带 CORS）
python3 fixtures.py &

# 4. 真窗口（Xvfb :97），不带真模型的 15 项得快
setsid Xvfb :97 -screen 0 1440x1000x24 &
cd /tmp/asuka-probe-app && CC=clang /tmp/asuka-v0210/asuka check   # 先过编译器

# 4b. 跑完 18 项（含真 hub 一轮）：用 release 二进制常驻窗口，不要用 ASUKA_SNAPSHOT
DISPLAY=:97 CC=clang /tmp/asuka-v0210/asuka build -p linux
setsid env DISPLAY=:97 ./dist/linux-amd64/asuka-probe-app/bin/asuka-probe-app &
# 探针边跑边写 results.txt（每条 add 后落盘），等到出现 hub real transcript：
cat ~/.local/share/com.example.asukaprobeapp/results.txt
DISPLAY=:97 import -window "$(DISPLAY=:97 xdotool search --name 'roost 探针' | head -1)" probe-linux-realsend.png

# 4c. 写路径需要真 hub（显式起，用完杀）：
go build -o /tmp/roostd-probe ./cmd/roostd
/tmp/roostd-probe serve --agent hermes --listen 127.0.0.1:7798 --token probe-token \
  --hermes-token "$(cat ~/.hermes/secrets/dashboard-session-token)"

# 5. 自截图（只拍到第一帧，真模型那两项会来不及）
DISPLAY=:97 ASUKA_SNAPSHOT=/tmp/snap.png ASUKA_DUMP=1 ./dist/linux-amd64/asuka-probe-app/bin/asuka-probe-app

# 6. Android（AVD 建在 /home/tar/.cache 下，不碰 ~/.android）
ANDROID_AVD_HOME=/home/tar/.cache/roost-probe-avd \
  /home/tar/opt/android-sdk/emulator/emulator -avd probe35 -no-window -no-audio -gpu swiftshader_indirect -port 5580 &
cd /tmp/asuka-probe-app && PATH=<zig>:$PATH asuka dev -p android -d emulator-5580 --once

# 7. Web（要 zig）
PATH=<zig>:$PATH asuka build -p web && (cd dist/web && python3 -m http.server 8797)
# 真 Chromium 截图见 probe-web3.png
```

探针工程、截图、结果文件都留在 `/home/tar/.cache/roost-asuka-v2/`（不进仓库）。

### 6.1 R1 的复现（本轮起探针源码进库）

`probes/asuka-v2-r1/`（`app.asuka` + `asuka.toml`）与 `scripts/asuka-v2-probe.sh` 是 R1 的可复核形态：
源码在仓库里，构建与截图在 `/tmp` 里做，`app/` 与 `go.mod` 零改动。

```bash
# 一条命令跑完整条链（真 hub → 真 hermes → 真窗口）
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh up
./scripts/asuka-v2-probe.sh shot 01-list
./scripts/asuka-v2-probe.sh pick 'PROBE_OK reply'    # 点一行（按 OCR 定位，不假设行高）
ROOST_PROBE_OPEN=<session id> ./scripts/asuka-v2-probe.sh up   # 直接打开某个会话（中文标题 OCR 不可靠）
./scripts/asuka-v2-probe.sh test                      # asuka test（fake host）
./scripts/asuka-v2-probe.sh down                      # 收干净

# 失败态：hub 不在时窗口要说话（不是白屏）
HUB_PORT=7791 ./scripts/asuka-v2-probe.sh up && ./scripts/asuka-v2-probe.sh shot 04-hub-down

# 行定位器的单测（7 条，含「正文区的同名文字不算行」与 R3 的 --loose）
python3 -m unittest scripts/test_asuka_v2_probe.py -v
```

脚本的每一条路径都在本机真跑过；`pick` 用的是 OCR 框（`scripts/asuka-v2-probe/locate_row.py`），
因为行高随标题换行变化，固定行距会点错会话（这是本轮真实踩到的，不是假想）。

### 6.2 R3 的复现（设置页 + i18n + 持久化）

```bash
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r3        # 构建（CC=clang）
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r3-test   # 4 条 test 块
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r3-shot   # 7 张截图，全程断言
./scripts/asuka-v2-probe.sh down
```

`r3-shot` 自己起真 hub（→ 真 hermes）、点按钮、读回 X11 剪贴板、重开窗口、删 store 做负对照；
任何一条断言不成立就 `die`，不会留下一张「看起来对」的图。R3 的 runner 单独放在
`scripts/asuka-v2-probe/r3.sh`（一条特性面一个文件，同 `scripts/smoke/*.mjs` 的规矩），
`scripts/asuka-v2-probe.sh` 只做分派。

### 6.3 R4 的复现（窗口里打字 → 发送 → 回复）

```bash
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r4        # 构建（CC=clang）
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r4-test   # 3 条 test 块
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r4-shot   # 5 张截图，全程断言
./scripts/asuka-v2-probe.sh down
python3 -m unittest scripts/test_asuka_v2_probe.py                     # locate_row + reply_line，12 条
```

`r4-shot` 先 `POST /api/v1/sessions` 开一轮真会话拿到 id，再起窗口；打字走 `xdotool type`
（真 XTEST 按键，不是预设 state），Return 走 `xdotool key`，回复靠轮询截图 + OCR 等。
`42` 是「6 和 7 的积」——它既不在 prompt 里也不在 composer 里，所以屏上有它只能是 agent 说的；
`reply_line.py` 断言的是「有一行**就是**这个回复」（这条断言的第一版 `grep` 在它自己那轮跑挂了，见 §3.4）。

---

### 6.4 R7 的复现（真浏览器 + 真 Android 模拟器）

```bash
# Web：构建要 Zig（实测：没有它 cbuild 直接说 "building for the web needs Zig"）
ZIG_DIR=/tmp/zig-x86_64-linux-0.15.1 ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r7
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r7-shot   # 5 张 + CORS 负对照 + 窄屏
ASUKA_BIN=/tmp/asuka-v0210/asuka ./scripts/asuka-v2-probe.sh r7-test   # 2 条 test 块

# Android：先起模拟器，再一条命令
ANDROID_HOME=$HOME/opt/android-sdk $HOME/opt/android-sdk/emulator/emulator -avd roost35 \
  -no-window -no-audio -no-snapshot -gpu swiftshader_indirect &
ASUKA_BIN=/tmp/asuka-v0210/asuka ANDROID_SERIAL=emulator-5554 ./scripts/asuka-v2-probe.sh r7-android
./scripts/asuka-v2-probe.sh down
python3 -m unittest scripts/test_asuka_v2_r7.py     # r7-last-turn + r7-field，9 条
```

`r7-shot` 不用 `python3 -m http.server`：它把 `.wasm` 发成 `application/octet-stream`，
浏览器拒绝 `instantiateStreaming`（页面上就是一片白加一条 console 错误）。runner 里那个 20 行的
静态服务器显式给了 `application/wasm`。

`r7-android` 的所有点击都**先量再点**（`r7-field.py` 读 `uiautomator dump`），不是写死坐标：
实测 composer 与 Send 的**中间**落在手势条里（y≈2247），点下去是「回主屏」，应用直接消失；
所以这两个控件一律点 `--top`（上缘 +12）。这条是 R6 的判据，不是探针的变通。

`r7-android` 还会先把会话建好再启动 App：探针自己的 `Refresh` 在浏览器里有效、在模拟器上
**按了不重取**（实测：`load` 不重跑，列表停在启动那一刻）。不依赖它，探针才能稳定跑通；
但这条限制本身是移植要面对的（阻断项 9）。

## 7. 已自决（本轮取舍，全部可逆）

1. **不建 `app2/` 骨架**：本轮交付物是「探针 + 方案」，建骨架等于开始 R1，会挤掉报告和证据。可逆。
2. **探针不放在仓库里**：任务书要求「探针在 /tmp 外部做」，我把副本存到 `/home/tar/.cache/roost-asuka-v2/` 便于复核，仍不进仓库。可逆。
3. **`CC=clang` 绕过 gcc 16 的 `-Werror`**：没有改上游源码、没有 `-Wno-error`，只是换编译器。可逆。
4. **Android 用 `--once` + `monkey` 启动，不用 `adb` 注入按键做视觉验收**：只为了拿到「真跑起来」的截图，不冒充交互验收。可逆。
5. **探针里 `hermes` 段用运行时读 token 文件**（不是硬编码、不是仓库里的值），报告里也只贴了截断的响应头。可逆。
6. **没有改 `go.mod` / 没有删 `app/` / 没有动 `~/.hermes`、`~/.config/herdr`**：任务书硬约束，逐条遵守。
7. **第二轮把 `std/websocket` / `POST` 从 fixture 换成真接口**：fixture 只能证明「语法会用」，不能证明「roost 的写路径能用」；
   发一轮真模型（一个 turn）是可接受的探针成本，换来的是一条能当架构依据的证据。可逆（删掉 17–19 三项即回到 15 项）。
8. **`add()` 里每落一条就写盘**：因为 `ASUKA_SNAPSHOT` 会在第一帧就退，窗口和结果会错位；渐进落盘让「卡在哪一项」可见。
   两轮都因此定位到过真问题（不是给报告凑字）。可逆。

### 7.1 R4 轮的取舍（2026-11-19）

1. **只做「发一句、收一句」，不做流式**：`POST /send` 是同步等整轮的，窗口等待时只显示 `sending…`。
   要「边流边渲染」得接 `http.events` + hub 的 SSE，那是 R5 之后的活；本轮要证的是
   「composer → 写路径 → 气泡」这条链成立。可逆（加一段 `for await e in http.events(...)` 即可）。
2. **打字用 `xdotool type` 而不是预设 `ROOST_PROBE_DRAFT`**：预设 state 只能证明「渲染了一个字符串」，
   不能证明输入框吃键盘。真 XTEST 按键才配得上「窗口里能打字」。可逆。
3. **`42` 而不是 `PROBE_R4_OK`**：短、且 prompt 里没有这个数字，所以 OCR 找到它不可能是回显；
   同时顺手暴露了「断言形状 ≠ 屏上形状」的问题（§3.4 末尾）。可逆。
4. **失败路径用假 sender（401）而不是真换一个坏 token 起第二个 hub**：第 5 张截图那次确实起了坏 token
   的窗口（读也 401），但写路径的失败**不需要第二个 hub** —— 同一台 hub、同一个窗口，token 换掉就够了，
   这是 `r4_window` 的参数，不是新进程。可逆。
5. **没有把 R4 合进 R1 的探针工程**：R1 的判据是「只读」，加一个 composer 会让它的
   「无网络时 load 必失败」那条测试的含义变模糊。一个切片一个工程，与 `scripts/smoke/*.mjs` 同规矩。可逆。

### 7.2 R7 轮的取舍（2026-11-19）

1. **R7 只做「功能面三端」，不重测主题/玻璃/i18n**：R2/R3 已经在 Linux 上验过那三样，
   Web/Android 的像素差异是另一件事（`material` 在两端不模糊已写进 §2.1）。本轮要答的是
   「同一份源码出了 Linux 还成不成立」，功能面答得上就够了。可逆。
2. **配置改走 `std/store` 而不是再加一套 `os.env` 分支**：浏览器没有环境（阻断项 8），
   写两套只会让 Linux 侧掩盖 Web 侧的问题。一份 `store` 在三端都是真值来源。可逆。
3. **探针自己加 `Refresh` 按钮**：不是给 roost 加功能，是承认 `load` 不会因为远端变化而重跑。
   没有它，探针每次都得重启才能看到新会话，那样「列表是活的」这条就验不到。可逆。
4. **Android 先建会话再启 App，而不是靠 Refresh**：探针的 Refresh 在模拟器上按了不重取（实测），
   而我要验的是「手机能不能看到并回一轮」，不是「Refresh 在 Android 上灵不灵」。
   后者是缺陷，写进阻断项 9，留给移植时解决。可逆。
5. **点击一律 `--top`（上缘 +12）而不是控件中心**：中心的 y≈2247 在手势条里，
   点下去是回主屏。用 `--top` 是为了让探针能跑完，不是为了假装没有这个问题 ——
   它是 R6 的判据（composer 下缘必须在手势条之上），已写进 §3.5 与阻断项 10。可逆。
6. **`r7-last-turn.py` 与 `r7-field.py` 单独成文件并写单测**：它们决定 PASS/FAIL，
   内联在 shell 里既难读又难验（本轮就因为在 `python3 -c '…'` 里多了一个撇号而反复坏掉）。
   拆出来之后 9 条单测能钉住「永远返回 0」这种退化。可逆。

### 6.6 R8 的复现（`uitest` → `asuka test`）

```bash
./scripts/asuka-v2-probe.sh r8-coverage  # 表：199 个测试里哪些搬得动、被什么挡住
./scripts/asuka-v2-probe.sh r8-test      # 9 条搬过来的断言（fake host，无网络）
./scripts/asuka-v2-probe.sh r8-control   # 负对照：8 处坏，8 条必须红在预期的那条
./scripts/asuka-v2-probe.sh r8           # 构建真窗口
./scripts/asuka-v2-probe.sh r8-shot      # 真 GTK 窗口 + 行区裁切 OCR

# 表的单测（含去牙：同一份夹具加/去阻断项，判定必须翻转）
python3 -m unittest scripts.test_asuka_v2_r8
```

### 6.5 R6 的复现（移动端布局）

```bash
# 0. 一台真模拟器（AVD 在 /tmp 下建，不碰 ~/.android 之外的任何东西）
ANDROID_AVD_HOME=/tmp/avdhome \
  /home/tar/opt/android-sdk/emulator/emulator -avd probe35 -no-window -no-audio \
  -gpu swiftshader_indirect -port 5580 &
adb wait-for-device
adb shell wm size 1080x1920 && adb shell wm density 440    # 与 R7 同一块屏

# 1. 单元（fake host，无网络）
./scripts/asuka-v2-probe.sh r6-test          # asuka test：2/2
python3 -m unittest scripts/test_asuka_v2_r6.py   # checker：10/10

# 2. 真模拟器：装 → 量 → 点 Send 正中
./scripts/asuka-v2-probe.sh r6-android
./scripts/asuka-v2-probe.sh r6-shot         # R6_ANDROID=PASS

# 3. 负对照：R7 的原样源码必须红
./scripts/asuka-v2-probe.sh r6-control      # R6_CONTROL=PASS

# 4. 桌面负对照：宽窗口仍是两栏
./scripts/asuka-v2-probe.sh r6-wide         # R6_WIDE=PASS
```

判据的出处是手机自己：`uiautomator dump` 给框、`dumpsys window` 给手势条、
`wm density`（**Override** 那一行）给 dp→px。`scripts/asuka-v2-probe/r6-layout.py`
是这三者到 PASS/FAIL 的唯一转换点，所以它自己有 10 条单测，三条规则逐条关掉都会变红。
