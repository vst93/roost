v0.2 探针结论：能在本机跑 + 差正式 UI 移植与逐端验收；不能直接升级 Go UI API。

本轮交付为 **Asuka v0.2.10 兼容性探针 + 迁移方案**。`go.mod` 仍为 v0.1.1，
未修改或删除 `app/`，未启动生产移植。日期：2026-11-20（北京时间），基线：`67e5130`。
本文收口原先分散的记录；[完整历史报告](https://github.com/vst93/roost/blob/c8cef6e0f4bf2ea6594cd7393f5cca8321a1e599/docs/ASUKA-V2.md)
保留每轮原文、失败与取舍。历史 R1–R8 是独立探针，不能算 roost 产品已经迁移。

## 1. 本轮真跑输出与截图

直接使用 `/tmp/asuka-v0210/asuka`；`go version -m` 显示 `mod github.com/egoist/asuka v0.2.10`。
没有重装依赖、覆盖 `~/go/bin/asuka` 或安装 Zig。`/tmp/asuka-probe-app` 已有历史工程，
保留该目录，另建模板与 **设置存储边界探针**。上轮 WS 不重跑；
[上轮报告](https://github.com/vst93/roost/blob/67e513001d6a61dd864956423a789049f4eecd68/docs/ASUKA-V2.md)
保留 WS Bearer/ticket 收发、关闭及失败证据。以下路径仅是复现变量，不 export：

```sh
A=/tmp/asuka-v0210/asuka
T=/tmp/roost-asuka-v2-store-20261120-khnjgabr
W=/tmp/roost-asuka-v2-ws-20261120-3ijp2cz0
P=/tmp/roost-asuka-v2-markdown-20261120
E=/tmp/roost-asuka-v2-20261119-orxy2xgp
Q=/tmp/roost-asuka-v2-sqlite-20261120-mwl6nw9l
S=/tmp/roost-asuka-v2-sse-20261120-review
```

```console
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-store-20261120-khnjgabr/template-app
asuka: made /tmp/roost-asuka-v2-store-20261120-khnjgabr/template-app
$ /tmp/asuka-v0210/asuka new /tmp/roost-asuka-v2-store-20261120-khnjgabr/store-app
asuka: made /tmp/roost-asuka-v2-store-20261120-khnjgabr/store-app
$ python3 /tmp/roost-asuka-v2-store-20261120-khnjgabr/runner.py
TEMPLATE_WINDOW=PASS
STORE_SAVE_AND_LIVE_ZH=PASS
RESTART_PERSISTENCE=PASS
SAVE_EN_AND_PERMISSION_OBSERVED=PASS
WRONG_TYPE_FALLS_BACK_WITHOUT_WRITE=PASS
CORRUPT_FILE_DEFAULTS_WITHOUT_WRITE=PASS
UNWRITABLE_SAVE_RETURNS_WITHOUT_PERSISTING=PASS
FAILED_SAVE_LOST_ON_RESTART=PASS
CLEANUP=PASS
```

以上摘自最终 `run.log`，运行器 rc=0；后两条 PASS 表示**成功复现存储失败边界**，不表示保存成功。
运行器启动 `Xvfb -displayfd … -screen 0 1280x1000x24 -nolisten tcp`，运行
`dbus-run-session -- "$A" dev "$T/template-app"` 与 `dev "$T/store-app"`。
使用 `CC=clang`、独立 XDG config/data/cache 和 `umask 022`，子进程移除代理环境变量。
`asuka check --json` rc=0；`asuka i18n check` rc=0，输出 `3 messages in en, zh`。
`first-dev.log.processes` 记录 CLI PID 3349687 及原生 `asuka-host` PID 3349706；
日志有 `asuka: linux (desktop) connected` 和 `asuka: running`。
按钮由 `xdotool` 真点击，`import -window root` 截图，OCR/应用记录/落盘内容交叉检查，关键截图经目视核对。

- [原始模板窗口](/tmp/roost-asuka-v2-store-20261120-khnjgabr/00-template.png)
- [切中文并保存](/tmp/roost-asuka-v2-store-20261120-khnjgabr/02-saved-zh.png)
- [重启后仍中文](/tmp/roost-asuka-v2-store-20261120-khnjgabr/03-restart-zh.png)
- [目录不可写仍显示 Saved](/tmp/roost-asuka-v2-store-20261120-khnjgabr/08-unwritable-saved.png)
- [重启读回英文旧值](/tmp/roost-asuka-v2-store-20261120-khnjgabr/09-after-unwritable-restart.png)

**新发现：`std/store` 不能直接替代 roost 的凭据保存与成功反馈。**

| 真窗口操作 / 故障注入 | 独立检查结果 | 迁移含义 |
|---|---|---|
| 首次点击 SaveZH，`write` + `flush` | 三条文案切成中文，重启 `locale=zh; count=1; token=present` | ✅ Linux zh/en 绑定和显式保存可用；未测切换耗时 |
| 合成 token 放入 `secure: true` 输入框，再保存 | 窗口遮蔽字符；文件含明文合成 token，mode `0644`、父目录 `0755` | 输入遮蔽不提供存储保护；未使用任何真实凭据 |
| 将已保存文件 chmod `0600`，重启后 SaveEN | 新文件又是 `0644`，count=2 | 仅给现有文件 chmod 不能保持后续写入权限 |
| count 存成字符串，或文件改为 `{broken-fixture` 后重启 | 类型不符读默认 0；损坏文件全部回默认；读取期间文件逐字节未变 | ✅ 本次夹具回退；未覆盖所有损坏格式，界面未得到错误原因 |
| 父目录 chmod `0500`，点击 SaveZH | 回调执行到 Saved、内存 `zh/count=3`；磁盘仍 `en/count=2`，逐字节未变 | ❌ `flush()` 返回不等于持久化成功，不能据此显示成功 |
| 恢复目录权限再重启 | `boot: locale=en; title=Settings; count=2; token=present` | 写入失败真实丢失，不能只拿进程内读回作保存判据 |

原文节选（`restart-boot-results.txt`、`unwritable-results.txt`、`after-unwritable-results.txt`）：

```text
boot: locale=zh; title=设置; count=1; token=present
saved: locale=zh; title=设置; count=3; token=present
boot: locale=en; title=Settings; count=2; token=present
```

源码解释与复核命令：

```sh
cat "$T/first-store.json" "$T/rewritten-store.json" "$T/unwritable-store.json"
sed -n '210,245p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/std/store/desktop/store.c
sed -n '30,78p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/std/store/store.asuka
```

Linux 后端以 `fopen(tmp, "wb")` + `rename` 替换文件，没有设置 `0600`；公开 `write/flush` 用 `try?` 吞掉错误。
本次外层探针目录为 `0700`，只使用合成值；文件模式结果不代表发生了真实凭据泄漏。
上游 `std/storage` 也调用 `std/store`，不是另一条已验证安全的落盘路径。
本次 `dev` 数据落在 `$T/cache/asuka/store-app-7540cdfd/linux/data/store.json`；
上游 Linux 正式宿主默认用 `$XDG_DATA_HOME/<id>`，源码见 `platform/linux/src/dirs.c:25`。
正式接入还须满足 D0 的 `~/.config/roost/` 路径与现有 `0600` 原子写入约束（`app/settings.go`），
并提供可观察的写入失败；本轮只证明上述缺口，未实施修复，未验正式打包宿主或其他平台存储。
历史 R3 把 token 放入 store 的做法仅是探针，不得直接提升为产品方案。

运行器首次结束时过早检查最后一组退出状态（稍后复查已全退），第二次 OCR 将 `Saved` 识别成小写，
分别保留在 `run-first.log`、`cleanup-first-recheck.json`、`run-second.log`；
加有界进程组等待、OCR 忽略大小写后最终通过，未改变探针判据或框架。
`cleanup.json` 确认最终八个进程组均消失；没有遗留 dev、宿主或 Xvfb。
仍有 DRI3、portal、AT-SPI/DBus 警告，不宣称 GPU、桌面集成或无障碍通过。
运行器、两个完整工程、原始日志、十张截图及 `sha256.json` 均在 `$T`；重启中文截图 SHA-256：
`7b9b13145104f8588b281d69ba5297e68a5c86c7a6f9563b741a4d5500d7bed6`。
这些外部证据在 `/tmp` 清理后需重建；仓库内只更新本文。

## 2. 能力映射：现状 → v0.2 等价物 → 判定 → 证据

✅ 只针对写明的平台和范围；❌ 表示不兼容/不支持/不允许；未知表示没有对应实测。
标注「历史」的项目本轮没有重跑，原始记录与复现入口均保留。`$A/$T/$W/$P/$E/$Q/$S` 定义见 §1。

| roost 现状 | v0.2 等价物 | 判定与范围 | 证据命令 |
|---|---|---|---|
| Go `asuka/ui`、`signal`、`app`、`fonts`、`colors` | `.asuka` 组件、`state`、`effect`、`Window`、`Font`、颜色字面量 | ❌ 原 Go API 已移除；✅ 新模板 Linux 可运行，必须改写 UI | `go version -m "$A"`；`"$A" guide`；`cat "$T/template-dev.log"`；已确认的包缺失不重复探索 |
| `uitest` / `host/fake` | `asuka test` 的 `mount/tap/expect/frameOf/ops` | ✅ 历史 9 条迁移样例、8 条负对照；❌ fake host 无真实网络/子进程；宽屏与状态隔离需另验 | `scripts/asuka-v2-probe.sh r8-test` / `r8-control` / `r8-coverage`；[R8 报告](M167-A11.md) |
| `asuka/ops` | 包仍在，动作编码层 | ✅ 包存在；未知：操作码/现有调用兼容性，不能由此推导 UI 可复用 | 已确认包事实；历史报告 §2；不是此次 Go UI 升级入口 |
| **读 state.db 列会话**（能力问题；roost 当前不读 agent 库） | `std/sqlite`，`sqlite.open` / `db.query` | ✅ 历史 `/tmp` 合成库两行；❌ 默认打开会写 WAL；❌ D0 禁止读取 agent 数据库 | `cat "$E/results.txt"`；`python3 "$Q/runner.py"`；`cat "$Q/filesystem.json"` |
| **真实会话列表**：官方 REST / hub | `std/http` + JSON 解码 | ✅ 历史真 hub/真窗口；保留 Go adapter，UI 可经 HTTP 读 | `scripts/asuka-v2-probe.sh up` / `shot`；[R1 截图目录](probes/asuka-v2-r1/)；历史报告 §3.1 |
| **transcript**：官方 messages / hub events 信封 | `http.get` + 结构体解码 + `List/Scroll` | ✅ 历史真窗口；官方返回 `{session_id,messages}`，hub 是 `{events}`，不能混用 | `scripts/asuka-v2-probe.sh r5-shot`；[真 transcript](probes/asuka-v2-r5/01-transcript.png) |
| **桌面进程能力** | `std/command` 的 `command.run` | ✅ 历史 `/bin/echo` rc=0；❌ 手机/Web unsupported；❌ 不得据此启动 agent | `cat "$E/results.txt"`（echo）；`"$A" doc std/command`；历史报告 §2.2/§4 |
| **发送**：hub HTTP；Hermes 直连 JSON-RPC WS | `http.request` / `std/websocket` | ✅ 历史 Linux/Web/Android 经 hub 真一轮；✅ 上轮 Linux 合成 WS Bearer/ticket 收发；未知：官方 WS 全套认证、发送、审批、中断 | `scripts/asuka-v2-probe.sh r4-shot` / `r7-shot` / `r7-android`；[Linux 回复 42](probes/asuka-v2-r4/03-replied.png)；`python3 "$W/runner.py"`；`cat "$W/requests.json"` |
| **事件**：hub HTTP+SSE，Hermes HTTP+WS | `http.events` / `websocket.connect` | ✅ 上轮 Linux WS 有序消息、1000/4401/1006、主动关闭；✅ 历史 Linux 合成 SSE Bearer、续接 ID、多行数据、401；未知：真流式闭环及移动续接 | `cat "$W/results.txt" "$W/requests.json"`；`cat "$S/results.txt" "$S/requests.json"`；`python3 "$S/runner.py"` |
| **Markdown**：`app/markdown.go` 核心子集 | `markdown.View(text) { streaming: …; on link(url) { … } }` | ✅ 历史 Linux 未闭合粗体/围栏→完成、表格、字面 HTML、链接回调；✅ 历史静态子集对照；未知：完整等价与跨端行为 | `python3 "$P/runner.py"`；`scripts/asuka-v2-probe.sh r5-parity`；`"$A" doc std/markdown` |
| **主题 黑/白/灰** | `appearance.setColorScheme` + 自定义 token/state | ✅ 历史三套颜色切换；黑/白可借系统，灰要自建 token；未知：全量对比度/≤100ms/可访问性 | `scripts/asuka-v2-probe.sh r2-shot` / `r2-test`；[R2 截图目录](probes/asuka-v2-r2/) |
| **液态/磨砂玻璃** | `material` + gradient/opacity/border/shadow | ✅ 容器视觉原语；❌ Linux/Android 原生 material 无真背景模糊；✅ 历史 Web 模糊截图；未知：自定义真玻璃、mac/iOS/Windows 实机 | `scripts/asuka-v2-probe.sh r2-shot`；历史报告 §2.1；上游 Linux `view.c` 明说 GTK 不能模糊 view 后方 |
| **设置页**：分组、逐项说明、连接反馈 | `TextField(secure)` / `Toggle` / `Segmented` + `std/store` | ✅ 历史控件/提示，本轮 Linux 保存重启；❌ 默认文件权限、失败反馈不满足凭据保存；未知：手机/Web 全页交互、粘贴即连 | `python3 "$T/runner.py"`；`cat "$T/rewritten-store.json" "$T/unwritable-results.txt"`；历史 `scripts/asuka-v2-probe.sh r3-shot` / `r3-test` |
| **i18n zh/en** | catalogs 编译成 `tr.*`，`i18n.setLocale` + 显式持久化 | ✅ 本轮三条文案即时切换、重启保持；未知：生产全量文案、时延与各端排版 | `"$A" i18n check "$T/store-app"`；`cat "$T/restart-boot-results.txt"`；历史 `scripts/asuka-v2-probe.sh r3-shot` / `r3-test` |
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
| R3 | 设置页连接闭环 | 内联说明、401/不可达/503 的可复制修法、保存反馈，重启保持；先解决 §4.8 的路径、权限保持和失败反馈，故障注入时不得显示保存成功 |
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
4. **传输协议不能混称**：hub 用 HTTP+SSE，Hermes 直连用 HTTP+WS；上轮合成 WS 收发/关闭通过，不等于官方认证、发送/审批/Stop 完成。
   Linux 握手拒绝未给可判别的 HTTP 状态，错误带完整 ticket URL；需脱敏及独立认证反馈，Web 又不支持 WS 自定义 headers。
   `http.postJSON` 默认 60s、无 timeout 参数，历史长轮次超时；应使用 `http.request(timeout:)` 并保留用户可解释的取消行为。
5. **刷新/布局不是自动成立**：远端列表变化不会让 `load` 自动重跑，需显式刷新或事件归并；固定侧栏需 `shrink: 0`。
   `SafeArea` 要逐屏使用；历史裸布局的 Send 中心落入手势栏，R6 探针已修，不能据此省略新屏的实测。
6. **测试能力不同**：历史 R8 对当时 199 条测试分类为 126 可搬 / 73 受阻，不是当前测试总量。
   fake host 无网络、`environment()` 固定 390×844、颜色为文本；文件级 state 跨 mount 保留。
   每个切片要有组件内状态隔离和真窗口/网络验收，不能把整套 Go 测试机械翻译。
7. **构建与平台缺口**：历史 gcc 16 在 std/svg 的 `-Werror` 失败，`CC=clang` 可绕过，本次沿用、未重测 gcc。
   Web 构建需相应工具链；macOS/Windows/iOS、跨端 Markdown、休眠恢复、GPU、无障碍和性能均未全面验收。
8. **设置存储不等价**：Linux `std/store` 在本轮 `umask 022` 下写明文 `0644`，替换时不保留 `0600`；
   目录不可写仍正常返回，直接在 `flush` 后显示 Saved 会误报成功。默认路径也不是 D0 允许的配置目录。
   R3 需有错误可观察、路径明确且保持 `0600` 的持久化实现；`std/storage` 仍依赖同一后端。
   其他平台权限/凭据存储与磁盘满、断电原子性未知，不能由此次 Linux 探针推断。

## 5. 三种走向的事实依据（不替用户拍板）

| 走向 | 支持它的已知事实 | 成本与未知 |
|---|---|---|
| **继续移植** | 本机 v0.2.10 真原生窗口可跑；数据网络、设置、i18n、Markdown 有实测；历史 Android/Web 有真一轮；可复用现有 Go hub/adapter | UI 与测试需改写；alpha 不保证稳定；Linux/Android 真玻璃、凭据存储/保存失败反馈、完整事件/审批/停止与逐端验收仍缺 |
| **暂缓留 v0.1.1** | 当前产品、Go UI 与既有测试继续可用；本次 build/vet/test 全绿，免立即承担语言重写 | 继续维护旧 CLI Linux 绕过；没有获得 v0.2 构建/语言体系；两版维护成本、稳定性和性能未同条件对拍 |
| **换 MyGo** | v0.2.10 随包 `docs/mygo.md` 描述 Go、自绘 UI/嵌入 WebView、软件截图渲染，存在复用 Go 数据层的可能 | **未安装、未实跑**；材料将手机列为 coming soon，不代表当前 MyGo 最新状态；浏览器发布、Android、玻璃、输入法、无障碍与成本均未知，不能判更适合 |

MyGo 资料复核：`sed -n '1,85p' /home/tar/go/pkg/mod/github.com/egoist/asuka@v0.2.10/docs/mygo.md`。
本报告结束于探针与方案；任何走向都不在本轮自动启动。

## 6. 门禁与已自决

本次实跑，完整输出在 `$T/go-{build,vet,test}.log` 与 `$T/gates.json`：

```text
go build ./...                rc=0  4.85s
go vet ./...                  rc=0  0.34s
go test -count=1 ./...         rc=0  12.35s
rg -n 'state[.]db' app internal cmd   rc=1（无匹配），引用数 0
```

**已自决（均可逆）**：

- 只修改已有 `docs/ASUKA-V2.md`；遵守本轮唯一文件约束，不另写 M 报告、不改 PLAN、不改 go.mod/app。
  这是随真 dev 进程、截图和外部探针源码交付的报告，不是只读资料的文档轮。
- 沿用既有映射表和分轮方案，补验设置落盘的权限、失败和类型/损坏边界；不重跑上轮 WS 或此前数据探针。
  模板启动只是本轮真跑基线。旧报告与历史仓库探针保留，不把历史 R1–R8 算作产品已移植。
- `/tmp/asuka-probe-app` 已有工程，另建独立目录避免覆盖；仅用合成凭据和本地存储，未连接 agent、读取其数据库或发模型请求。
  现有 `.pi-lock` / `.pi/` 忽略规则满足要求，没有额外提交。Web 构建可选，本轮未做。
