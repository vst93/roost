# 验收记录

> 2026-11-26 · 对应目标「持续迭代和优化整体，到达正式产品级别」
> 每一条都写明证据，或如实写明未验及原因。未验的不算已验。

## 当前截图覆盖（R1 只读夹具）

当前 `TestShots.cases` 为唯一清单，共 **34 张**，其中 28 个无窗口材质的场景，加 6 个
`*-glass` 场景（`wide-dark-glass`、`conversation-dark-glass`、`palette-dark-glass`、
`settings-dark-glass`、`no-session-dark-glass`、`wide-light-glass`），用
`SetVibrancy(true)` 打开窗口材质。此前 24 张全部跑在无材质路径上，玻璃那一支
一张都没有被看过；`*-glass` 场景与它镜像的场景共用同一条期望行——材质不允许
改变屏幕上任何一个字，否则就是两条会各自漂移的副本。

保留原有场景，新增
`readonly-dark.png`（英语）与 `readonly-dark-zh.png`（简体中文），两张均为 1240×820。
搜索高亮图通过预置正文与查找状态展示固定尺寸右侧查找模块、目标行强调和黄色匹配背景；只读图通过连接前设置 fake `CapList|CapRead`、等待连接和历史读取后正常渲染 View；
无草稿，展示 `Read-only` / `只读` 及原有回复通道说明，不展示发送、新建会话或空输入框。
本轮修正的是向连接副本赋值的测试夹具，不改变真实生产连接行为；fake 零值仍保留原全量能力。

新增 `palette-light`、`filters-light` 与 `turns-dark`，覆盖浅色弹窗、筛选和问答导航，以及长命令错误的折叠状态。

尺寸清单：`narrow-dark`、`conversation-narrow`、`settings-narrow`、`header-long-narrow`、
`offline-source-narrow` 为 640×820，其余 28 张为 1240×820。以下旧轮次的数字与结论
仅为历史记录，不代表本轮全量测试已通过。

## Hermes / herdr 工作区视图

- herdr 0.9.5 实机只读检查覆盖 `workspace.list`、`tab.list`、`pane.list` 和 `pane.read`。同一窗格的 workspace、tab 和 pane 标识对应正确。
- 隔离的 Socket 夹具验证普通 shell 列表、读取、单行发送，并验证终端标识变化后拒绝向旧目标发送。界面测试覆盖普通 shell 直达 Terminal、agent 切换时保留阅读位置和草稿撤销，以及手机返回侧栏。
- `TestHerdrWorkspaceShots` 补充深色双栏、浅色单栏和中文手机截图。`TestNativeTerminalRendersAndRoutesFocusedInput` 检查 Ghostty 彩色渲染、聚焦、中文输入及按键寻址。herdr 0.9.5 实机复查了 ANSI 读取，键盘投递由隔离夹具验证。
- `TestTurnPickerJumpsAndTracksScrolling` 覆盖 1240、640 和 390 点。测试检查刻度跳转、中途手动滚动、减少动态效果，以及快速切换时蓝色标记的起点。

## 怎么复跑

```sh
export GOPROXY=https://goproxy.cn,direct GOTOOLCHAIN=auto GOSUMDB=sum.golang.google.cn

go build ./... && go vet ./... && go test ./...      # 单元测试，无窗口无网络
go test -tags live ./internal/adapter/...            # 对真实运行时，跳过没有的
ROOST_SHOTS=/tmp/shots go test ./internal/app -run TestShots   # 窗口渲染成 PNG

scripts/smoke/hermes-live.sh        # 只读：health/错令牌/列表/正文/404
scripts/smoke/hermes-live-write.sh  # 写入侧的前置检查（ws ticket）
scripts/smoke/herdr-live.sh         # herdr socket 的 8 项契约
```

## 六条成功标准的证据

### 1. Hermes 实机验收（鉴权 / 列表 / 正文 / 流式 / 审批 / 澄清 / 停止）

**已验**，对真实 `hermes 0.23.4`（127.0.0.1:9119，`auth_required=true`）：

| 项 | 证据 |
|---|---|
| 鉴权 | `providers=[basic, session-token]`；`X-Hermes-Session-Token` 与 `Bearer` 都返回 200；错令牌 401 且错误可读 |
| 列表 | 100 个会话，`id/title/cwd/message_count/last_active/model` 字段全部核对吻合 |
| 正文 | 一个 294 条消息的会话解析出 445 个事件（26 message / 121 thinking / 298 tool） |
| 流式 | 自建会话里发出 `ROOST_LIVE_OK`，收到 6 个 delta，完成帧 13 字节 |
| 停止 | `session.interrupt` 接受；结束后再停返回 `stale_generation`，已按「那一轮已结束」处理 |
| 澄清 | **实机全链路通过**（`TestLiveClarifyRoundTrip`）：让真实 agent 调用 clarify 工具，读到 `kind=clarify`、3 个选项、标题 `"Which branch should I use?"`，回答后问题消失、turn 继续 |
| 审批 | **契约与映射已验，端到端未触发**：`snapshotPrompt` 的 approval 形状有单测（标题、三个选项、danger 标记、重复折叠）。实机跑不出来——本机实例是 yolo 模式，我用 `yolo=false` 建的会话跑了 12 条消息也没被询问。不为验收去改用户的配置 |

只用了自建会话（`roost live probe`），没有 resume、prompt、interrupt 或回答任何既有会话。

### 2. herdr 实机验收

**已验**，对真实 `herdr 0.9.5`（`~/.config/herdr/herdr.sock`）：

- `agent.list` 回 1 个 agent（pi · tui · working）
- `agent.read` 读到 5242 字节滚动缓冲，`truncated` 字段存在
- 未知 pane 被拒为 `agent_not_found`
- 窗口里运行时徽标显示 `pi · tui`
- 会话文件路径接通：同一个 pane 从 653 字节屏幕变成 **1770 个事件**（909 消息 + 641 工具调用）

**未验**：`hc serve`（herdr-core）。本机没有安装 `hc`，也没有 core socket。core 适配器只有 fake server 的测试覆盖。

**发送：实机验证通过**，但只在自己建的 workspace 里。`TestLiveSendReachesAPane` 建一个临时 workspace、往它的 shell pane 发 `echo ROOST_SEND_PROBE_OK`、从 `pane.read` 读回标记（出现 3 次：键入的命令、回显、输出），然后用 defer 关掉 workspace——失败路径也关。跑完核对：用户原有 `w4G/w4H/w4J` 三个 workspace 与那个 pi agent 原样还在。

这一步抓到一个真实缺陷：按键原来走 `agent.send_keys`，而它寻址的是 **agent**，普通 shell pane 没有 agent，真实运行时回 `agent_not_found: agent target w4P:p1 not found`——「往终端里敲一个回车」这个最普通的操作，对最普通的 pane 是坏的。改成 `pane.send_input` 同时带 `text` 与 `keys`。

**仍未做**：往用户自己的 pane 里打字。那是正在用的 pi 会话，D0 第 6 条不允许。

### 3. 实机暴露的缺陷都已修复并有回归测试

实机验收一共抓到 **14 个只有真实运行时才暴露的缺陷**，每个都有测试守着：

| # | 缺陷 | 修法 |
|---|---|---|
| 1 | `session.create` 的 `source` 被拒 | 从 `"roost"` 改为枚举里的 `"gui"` |
| 2 | `prompt.submit` 缺 `input_id` | 每次提交生成 uuid v4 |
| 3 | `session.interrupt` 缺 `execution_generation` | 停止前重读 generation；`stale_generation` 视为「已经停了」 |
| 4 | RPC 错误丢掉 `data`，只剩 `invalid_params` | 把 kind/detail/field/hint 一并带出 |
| 5 | cron 会话的系统提示显示成用户消息 | 识别为 notice |
| 6 | `agent.read` 参数名错 | `target` + `source`（visible/recent/recent_unwrapped/detection） |
| 7 | `agent.read` 结果读错层 | 文本在 `read.text` 下 |
| 8 | `agent.prompt` 参数名错 | `target` + `text` |
| 9 | herdr 标题字段错 | `terminal_title`，不是 `title` |
| 10 | 列表顺序与服务端不一致 | `Updated` 改用 `last_active` 优先 |
| 11 | 裸 X 下建托盘阻塞主线程 | Linux 上要求 `XDG_CURRENT_DESKTOP` 才建托盘 |
| 12 | 待回答的问题不在实时帧里，只在快照 `prompts` 里 | 从 session.resume / session.create 的快照读；阻塞型工具一启动就重读 |
| 13 | 澄清与审批是两个方法、两套参数 | `clarify.respond{session_id, execution_generation, prompt_id, answer}` / `approval.respond{session_id, prompt_id, choice}` |
| 14 | `agent.send_keys` 对普通 shell pane 是 `agent_not_found` | 改用 `pane.send_input` 同时带 text 与 keys |

另外修了 5 个单元测试层就能发现的缺陷：流式完成帧重复追加、停止不通知界面、`AtEnd()` 对短正文恒真、审批选项重复渲染、设置页右侧编辑时左侧列表为空。

### 4. 产品级缺口

| 项 | 状态 | 证据 |
|---|---|---|
| 应用图标 | ✅ | `tools/icongen` 用代码画；deb/rpm/tar 内 256/512 规范路径；`.desktop` 带图标 |
| 单实例锁 | ✅ | 第二个实例 exit=0，只留一个进程 |
| `roost://` 深链 | ✅ | `roost://session/demo/s2` 在运行中的窗口打开了对应会话；四种链接有单测 |
| 托盘未读数 | ✅ | 菜单栏图标 + 标题数字；`trayIcon()` 有 PNG 断言 |
| 未读状态 | ✅ | 侧栏数字徽标、标题「N 新」、打开即清零；5 个单测覆盖隔离与计数规则 |
| herdr 会话文件读取 | ✅ | 同一 pane 从屏幕快照变成 1770 个结构化事件 |

### 5. 三平台打包与自动更新

**已产出**（`mygo build -platform darwin/universal,windows/amd64,linux/amd64`）：

```
dist/darwin-universal/roost.app      AppIcon.icns、CFBundleShortVersionString 0.3.0、CFBundleURLSchemes=[roost]
dist/windows-amd64/roost.exe         15.2 MB + ghostty-vt.dll
dist/linux-amd64/                    deb 6.9 MB、rpm 6.9 MB、tar.gz 6.9 MB、PKGBUILD、install.sh
dist/SHA256SUMS
```

版本与 `mygo.json` 的 `0.3.0` 一致。

**已完成**：`v0.3.0` 已发布到 `vst93/roost`（私有仓库），9 个产物：

```
roost_0.3.0_amd64.deb                 6.9 MB
roost-0.3.0-1.x86_64.rpm              6.9 MB
roost-0.3.0-linux-amd64.tar.gz        6.9 MB
roost.exe                            15.2 MB
roost-macos-universal.zip            13.3 MB
update-linux-amd64.json               签名清单
update-windows-amd64.json             签名清单
update-darwin-universal.json          签名清单
SHA256SUMS
```

验证方式：用 `gh release download` 把 `update-linux-amd64.json` 从 release 拉下来，版本 `0.3.0`、URL 指向该 release 的 tar.gz、`signature` 存在。所以自动更新这条链路是真的通的，不是配置看起来对。

`scripts/release.sh` 把打包与发布收成一条命令（`--dry-run` 只构建并列产物）。

**未完成**：
- **平台签名**：macOS 公证需要开发者证书与 `xcrun notarytool` 凭据；Windows 需要代码签名证书。两者都不在这台机器上。注意这与更新签名不同：更新清单已经用 Ed25519 私钥签过名，缺的是「操作系统信任这个 app」的那一层。
- **CI 在 GitHub 上跑过**：`.github/workflows/ci.yml` 已写（三平台 test、live 冒烟、六目标交叉编译、窗口截图产物），本地用同样的命令逐条跑通，但没有在 GitHub Actions 上实际执行过。

### 6. 移动端保持可编译

**部分验证**。本机是 Linux，没有 Xcode 也没有 NDK，所以 `cmd/roost` 的移动端目标编译不了（缺工具链）。

能做的是平台无关的那几层：`internal/{core,view,adapter,store,client,i18n}` 在 `GOOS=ios GOARCH=arm64 CGO_ENABLED=0` 与 `GOOS=android GOARCH=arm64` 下**都编译通过**，说明领域模型、适配器与视图逻辑没有绑定桌面。剩下的是 `cmd/roost` 里 mygo 的移动端宿主，需要 Xcode / NDK 才能验。

移动端打包本轮不做（目标里写明的范围）。

## 界面打磨（「精致可交付」轮）

> 本节为历史记录；当前截图清单见上文“当前截图覆盖（R1 只读夹具）”。
>
> 对应目标「把界面从能用到精致可交付」。每条都给截图或测试，截图由
> `ROOST_SHOTS=<dir> go test ./internal/app -run TestShots` 生成，共 22 张。

### 1. 消息层级：用户与助手一眼可分，连续事件成组，时间只出现一次

**已验证**。`conversation-dark.png`、`conversation-light.png`、`conversation-narrow.png`
三张从对话顶部开始渲染（聊天默认跟随末尾，否则看不到自己的气泡），用户消息是右对齐
圆角气泡、时间在气泡下方；助手是一整轮连续排版。分组按「哪一边」而不是按事件类型：
工具调用是 agent 的活儿，`[段落, 工具, 工具, 段落]` 属于同一轮，一整轮只在开头出现
一个时间。此前按类型分组，一段对话里冒出四个时间，且时间排在内容之后像是分隔符。

### 2. 空/错/加载三态各有视觉与文案

**已验证**。各状态使用独立截图，不再把未选会话冒充空会话：

| 情形 | 证据 | 文案与动作 |
| --- | --- | --- |
| 没有来源 | `no-source-dark.png` | 来源说明 + 添加来源；不要求从空侧栏挑选会话 |
| 首次连接中 | `connecting-source-dark.png` | Connecting to Demo… + 等待说明 + 打开设置 |
| 来源连接失败 | `offline-source-dark.png`、`offline-source-narrow.png` | Can't reach Laptop + HTTP 错误原话 + 检查服务/地址/凭据的建议 + 重试/打开设置 |
| 已连接但无会话 | `connected-empty-dark.png` | No sessions yet + 在 agent 中创建会话的说明 |
| 没有选中会话 | `no-session-dark.png` | Choose a session 只在正文出现一次，不画输入框 |
| 已选但无消息 | `empty-session-dark.png` | 空会话说明与输入框；不同于未选会话 |
| 正文读取中 | `loading-dark.png` | 转圈 + 正在读取对话 |
| 正文读取失败 | `error-dark.png` | 错误原话 + 来源建议 + 重试/设置；这是正文加载的 fixture，不代表初次连接路径 |

离线来源截图经真实 Hermes 适配器向本机隔离 `httptest` 服务发起 `GET /api/sessions`，
收到 HTTP 503 后由 client 自行进入错误状态；没有手动写 `loadErr`，不访问用户运行时。
`TestOfflineSourceSaysItCannotBeReached` 和 `TestConnectingSourceSaysSo` 约束两种状态不宣称已连接。
`TestOfflineRetryRecovers` 在 1240 与 640 宽下点击重试，确认重新 List 后恢复为已连接的空列表。
无适配器的配置错误只提供打开设置，避免显示不能工作的重试按钮。

### 3. 设置页排版收敛，640 宽可用

**已验证**。`settings-dark.png`（1240）与 `settings-narrow.png`（640）对比：输入框
宽 420 封顶、随窗口收缩；分「连接」「认证」两组，组标题下有发丝线；说明文字在字段
下方而不是 placeholder（填了值就没了）；操作按钮跟着字段走。640 宽下不溢出、不需要
横向滚动——此前输入框写死 420 宽，Kind 分段控件直接切出右边界。

### 4. 窄窗头部不挤压

**已验证**。`conversation-narrow.png`（640，普通标题）与 `header-long-narrow.png`
（640，一个比真实标题长得多的标题）两张：标题单行省略，状态徽标完整显示在第二行，
四个操作按钮始终完整、可点，没有「⋯」。此前标题与按钮抢宽度，状态徽标被挤成两行
把路径顶出头部；按钮最小宽度也从 28 提到 34，否则字形加内边距放不下会被省略。

### 5. 键盘可达与焦点环

**已验证**，五个测试（`internal/app/k_test.go`）：

- `TestKeyboardSwitchesSession` — Cmd+1..9 切会话
- `TestKeyboardOpensSearch` — Cmd+F 开搜索，Escape 关
- `TestKeyboardSendsMessage` — Tab 进入输入框，Enter 换行，Cmd+Enter 提交原文，收到确认后清空草稿
- `TestKeyboardOpensSettings` — Cmd+, 进设置，Escape 退出
- `TestFocusRingIsVisible` — 深浅两套主题下焦点环与背景亮度差 ≥0.15、环宽 ≥1.5

写这批测试时抓出三个真缺陷：Escape 退不出设置页、Escape 关不掉搜索栏（原来只写在
输入框按键回调里）、输入框没有可访问名字导致焦点无从判断。都已修复。

### 6. 动效克制且尊重「减少动态效果」

**已验证**。动效只有两处：流式回复下的「still writing…」提示，与工具行展开的 140ms
过渡。`streaming-dark.png` 与 `streaming-still.png` 是同一时刻的对照——后者打开了
Reduce Motion：转圈消失、文字保留，过渡时长变为负数（mygo 的「立刻切换」语义）。
时长由 `motion()` 一处决定，读当帧的系统偏好而不是启动时的快照。

测试：`TestMotionRespectsReduceMotion`、`TestWritingCueAppearsWhileStreaming`。

### 7. 每组的构建与交叉编译

**已验证**。每组提交前 `go build ./... && go vet ./... && go test ./...` 全绿，
桌面六目标（linux/darwin/windows × amd64/arm64）交叉编译通过。

### 8. 每组即提交推送

**已验证**。P1 `a586151`、P2 `0291133`、P3 `24ea980`、P4 `c960f93`、P5 `0f8811f`、
P6 `4cc0873`、P7 `0b6b703`，以及复审修复 `6e70535`，均已 push 到 origin/main。

### 复审后修掉的四个问题（上一版证据里的真缺陷）

上一版提交被独立复审驳回，四条都成立，已修复并各自补了回归测试（`internal/app/audit_test.go`，
每条都验证过「在修复前的代码上会失败」）：

1. **未选会话时文案自相矛盾**。标题写「Choose a session」，正文却说「这个会话还没有消息 /
   在下面说点什么」，而输入框是禁用且写着「正在读取历史 / 只读」。三句话互相打架。
   原因是没有会话时走了「会话为空」的分支。现在未选会话是独立状态，且**不画输入框**——
   没有会话可输入，就不该摆一个输入框。测试：`TestNoSessionSaysChooseASession`。

2. **空来源与空会话没区分**。`sidebarEmpty()` 无条件说「没有连接任何来源」，即使来源
   已连上、只是没有会话。第一次修复按连接对象是否存在分流，第二次复审发现离线也有连接对象；现按 `conn.State` 分流，只有 StateConnected 才说「还没有会话」。
   测试：`TestConnectedSourceWithNoSessionsSaysSo`。

3. **提示条把整个界面压矮**。toast 原本是一个 `Fill()` 的列，参与根布局，结果有提示时
   整个窗口按比自身更矮的高度排版，底部留一条黑带，界面每次弹提示都跳一下；提示条
   自己还被顶出窗口（820 高的窗口里文字底边到 829）。现在它是绝对定位、画在所属窗格
   底部预留的留白上。测试：`TestToastStaysInsideTheWindow`。

4. **「回到最新」出现时正文提前裁切**。正文现在可以滚入按钮和输入框的半透明区域，滚到末尾时
   输入框上方留有阅读空间。`TestJumpToLatestFloatsAboveTranscript` 验证桌面和手机的正文仍延伸到浮层下方，
   并检查按钮可操作以及跳转后恢复跟随。

### 第二次复审修复：连接对象不等于已连接

- `emptySpec` 统一无来源、连接中、失败、已连接空列表的判断，侧栏与正文不再互相矛盾。
- 宽窗侧栏保留标题与动作，正文解释原因；640 宽只显示侧栏时保留完整说明。
- 删除重复的 `empty-dark` 截图，`no-source-dark` 改用没有连接的 fixture；已连接空列表单独命名。
- 删除头部重复的 Choose a session；文档两处截图数量统一为 22。
- 新增中英文案各 5 个 key；本次只改 app、i18n 与验收记录，适配器/领域运行时不变。

### 本轮顺带修掉的缺陷（都从截图里看出来）

- 正文列写死 720 宽，640 窗口里整行字被右边界切断 → 改为按当帧尺寸计算
- 排队卡片「Take it back」按钮写死 88 宽，被省略成「Take it…」→ 按标签自适应
- 错误面板同一句意思说两遍（「不会启动 Hermes」+「不会启动或管理 agent」）→ 具体建议替换通用建议
- `settings-narrow` 截图变体没匹配到打开设置的分支，拍出来是聊天页
- demo 来源没声明 Kind，错误面板认不出该给哪条命令

## 数字（历史统计）

- 单元测试：**125 个顶层测试通过 + 1 个跳过**（`TestShots` 未设 `ROOST_SHOTS` 时跳过），14 个包，无窗口、无外部网络、无 GPU（连接失败测试使用本机隔离 HTTP fixture）
- 实机测试（`-tags live`）：hermes 8 项（含澄清全链路）、herdr 5 项（含发送全链路）、history 2 项
- 界面截图：**22 张**（1240 与 640 两种宽度、深色与浅色两套主题、中英两种语言、五种空态、两种动效偏好）
- 代码：约 12k 行 Go（含测试）
- 适配器：hermes / herdr-tui / herdr-core / history(pi,codex,claude) / fake

## 下一轮该做什么

1. 在一个非 yolo 的实例上跑 `TestLiveApprovalRoundTrip`，把审批补成实机全绿。
   （本机 hermes 0.23.4 `approvals.mode: smart` 对 `rm -rf`、`sudo -n`、`kill -9`
   都不询问，测试如实 SKIP。）
2. 装 `hc`，验 herdr-core 的实机链路。
3. 打 tag 发 release，让自动更新真的能拉到东西。
4. 拿到签名证书，把 macOS/Windows 的分发补齐。
5. 移动端：需要 Xcode 与 NDK，或一个能跑两者的 CI。

## 实际使用体验迭代（修订目标）

用户已确认 `80c4b33` 可运行，但指出自动加载、更新和展示仍不足。本节取代旧打磨轮的
交付门槛：不新增或运行自动化测试、截图测试、vet 或六目标编译；每组只做源码差异检查与
`go build ./...`，并提交推送。旧章节中的测试/截图证据仅对应其历史版本。

### 对话加载与更新

- 启动选择改为由来源通知驱动，不再等待 10 秒后永久放弃；一旦选择会话，后续来源到达不抢选择。
- 所有来源每 5 秒重新读取列表，推送连接也保留此刷新；当前会话随列表通知静默重读正文。
  推送中的正文不被轮询覆盖；读取期间收到实时事件则丢弃过期快照，流结束后再同步。
- 正文请求有取消和序号校验，防止快速切换 A → B → A 时旧请求覆盖新正文；
  加载结果、通知与滚动恢复交回 UI 线程。
- 后台更新保留正文与 ListState，不重置阅读位置；失败保留已读内容并显示错误。
  恢复历史位置后仍可在手动滚到底部时重新跟随；保存位置使用真实 AtEnd 而非末行是否部分可见。
- 设置重连时停止旧轮询并忽略旧通知；新会话复用正常打开路径。发送结果不再覆盖另一会话的输入框。
- 经源码核对后保留此前三处未提交的小修：设置来源行可聚焦、字段可访问名称；
  工具正文显式 Enter 过渡；只读空会话不提示发送。

**验证范围**：基础构建已通过；未运行测试、未连接用户运行时、未进行窗口或动效实测。
5 秒轮询的实际刷新延迟、长对话开销和运行时快照/推送一致性仍需使用反馈，不能视为实机已验。

### 左侧列表

- 保留待处理、进行中、最近会话三组；闲置和未知状态不再误称“已完成”。待回答/发送失败靠前，
  同组按更新时间排序，同时间用来源与会话 ID 稳定排序；离线来源不显示仍在工作的假状态。
- 行内第一层为单行标题与独立时间，第二层为来源（多来源时）、项目、agent 和只读提示；
  有草稿时显示草稿摘要，不编造服务端没有提供的“最后一句消息”。
- 选中使用整块圆角背景，不再用左侧竖条；标题按可用空间省略，窄窗列表填满窗口。
  列表增加稳定会话 key、保留滚动偏移；行和设置入口可键盘聚焦。
- 修复本地 unread 未映射到展示行导致计数始终消失；保留排队和发送失败标记。
  周期列表刷新也保留已有待回答请求，不把需要处理的会话刷回普通状态。
- 侧栏提供已有的全局搜索和新会话入口；新会话仍按来源能力显示。

**验证范围**：源码差异检查、基础构建通过。未做窗口实测或截图；窄窗与超长标题的实现依据
是 FillWidth / Grow / MaxLines 约束，实际视觉仍需用户使用反馈。

### 正文渲染

- 同轮消息间距 10 点、连续工具行 2 点、换轮 24 点，不再给每个工具行留相同的大段空白。
- 阅读列计算扣除侧栏及并列终端占宽，用户气泡不超过阅读列的 88%；窄窗代码换行，
  宽窗保留框架原有的语法高亮、横向滚动与复制按钮。
- Markdown 标题明确分为 1.5/1.3/1.15 等字号层级，代码使用等宽字体和更清晰的正文色；
  调整段落间距、表格列宽与交替底色，避免默认大标题压过对话。
- 工具/思考行可聚焦，标题单行省略；展开有 140ms Enter 过渡，减少动态时瞬时显示。
  输出区有行数、复制、按能力提供的读取完整内容按钮，正文最大高 320 点并可滚动。
  展开时 HoldPlace 保住触发行，异步完整内容只写回发起请求的会话。
- 只读会话以简短说明代替禁用输入框和发送按钮；空态保持独立的只读文案。

**验证范围**：基础构建通过，已检查代码差异与中英文案；没有运行测试、截图或窗口实测。
嵌套输出滚动、实际动效、Markdown 长表格和运行时长对话效果尚需使用反馈。

### 本轮链路复核修正（历史记录；正文合并方案已被下方 A 方案替代）

- 首次加载不再因同期收到推送而丢掉历史：首读快照与已归并的实时尾部合并，稳定 ID 优先，
  不同 ID 的末尾完整文本/前缀/流式后缀匹配避免明显重复；不能匹配时保留两侧内容，
  安静后的权威快照继续同步。后续刷新仍拒绝覆盖更新的实时内容。此策略未做运行时实测。
- client 单独保留推送的会话状态，周期列表合并时实时状态优先于 REST 默认 Idle，
  结束/闲置通知更新该状态，来源失败时失效；待回答请求仍优先。避免轮询刷掉 Working。
- 头部优先显示连接健康状态，窄窗也显示离线/连接中；离线 composer 改为恢复说明，
  隐藏发送、停止、回答等操作，保留草稿与队列。发送、停止、回答和排队投递也检查连接状态。
  新会话来源仅取已连接者；工具展开离线禁用；无适配器的错误仅提供设置，不显示无效重试。

基础构建通过；本次同样没有运行测试或访问用户运行时。

### 持续同步的补正（取代上文“流式期间跳过重读”的策略）

- 推送状态缓存只接收具备 CapWatch 来源的真实通知；本地 Apply（例如停止成功）只改变当前显示，
  不作为后续列表的永久覆盖值。herdr TUI/core 的下一次列表状态继续作为权威结果。
- 应用单独保留尚未被历史接口确认的实时尾部。每次正文读取都合并历史与该尾部，不再仅在首读
  合并，也不因 Streaming 跳过读取；于是只存在于历史接口中的用户问题可在助手输出期间接入。
  完整匹配的已结束事件从尾部移除，仍在流式或只有部分匹配的事件继续保留，避免新推送被抹掉。
- 连接、请求序号和会话校验不变；读取更新不重置 ListState。基础构建通过，未运行测试或实机验证。

断线恢复补正：来源报错时保留屏幕上的缓存正文，但清除旧流的未确认尾部，取消并失效旧请求。
恢复后的快照仅与新连接收到的尾部合并；文本确认也接受历史完整文本包含旧片段的前缀/后缀，
保留较完整历史，结束片段得到确认后移除，仍在流式的新 delta 继续保留。基础构建通过，未实机验证。

有序确认补正：从实时尾部和历史的末端向前寻找最新共同锚点，不再要求内容匹配只发生在历史末行。
历史中的锚点之后若已有新问题，旧回答在原位置确认，不会再追加到新问题之后。合并出的完整文本
同时写回待确认尾部（保留其推送 ID），后续 delta 使用同一文本基线；历史后继事件确认结束的旧流
不再显示 writing。基础构建通过，仍无测试或实机验证。

设置重连补正：主动替换 client 时也结束旧 Streaming 并清空 liveTail，保留缓存正文；旧读取仍由
已有取消和 loadSeq 失效处理。基础构建通过，未运行测试。

**此前暂停原因**：Hermes 历史事件 ID 与推送帧 ID 不同，文本匹配会误配不同轮次。
用户随后明确选择 A（历史快照优先、实时输出独立临时展示），见下节。


### 当前方案 A：历史快照与临时实时预览分离（用户确认）

- 正式正文只采用历史接口返回的完整快照，删除 `joinHistory` 和跨通道文本前缀/后缀匹配。
  推送不能追加、覆盖或重排历史消息，因此不会因两轮回答开头相同而覆盖旧回答。
- 推送仅更新独立的「实时预览」行，明确说明它是最新输出节选、不是已保存的历史。
  最多保留末尾 1200 字符，显示最多 8 行；它不承诺完整展示流式期间的所有工具和段落。
- 历史读取在输出期间继续进行，正式正文中的用户问题与回复以服务端入库时间为准。
  预览结束后，由其后发起且成功的历史读取移除预览；读取期间有新输出则保留新预览。
  这只表示临时预览退场，不意味着已逐条确认服务端落盘；服务端延迟入库时正文仍等待后续轮询。
- 切会话、断线、设置重连及新一轮开始均清除旧预览。读取保留原有请求序号、会话和 client
  身份隔离；列表使用独立临时行 key，历史滚动位置仍由现有 ListState 管理。
- 中英文案同步。不修改适配器、core 或测试文件；旧合并逻辑相关测试未随本轮重跑或更新。

**验证范围**：`go build ./...` 通过，源码差异检查通过。未运行测试、vet、截图、交叉编译，
未连接用户运行时，未实际观察窗口效果。上方关于文本合并的尝试均为历史记录，不代表当前实现。

## 2026-12 界面质感重做（液态玻璃 · 一块大面 + 悬浮层）

> 对应目标：「按已确认的设计方向重做界面质感——一块大面板 + 悬浮的液态玻璃层、
> 更软的圆角、去掉大部分硬分隔线——分阶段实施，每个阶段验收通过后立即 push」。

六个阶段各自一个提交，全部已 push 到 `origin/main`：

| 阶段 | 提交 | 内容 |
|---|---|---|
| 1 令牌与去线 | `15fba85` | 圆角 20/14/10/999；Border 调用 41 → 1；悬浮表面改用 `Palette.Elevation` 投影 |
| 2 玻璃全平台 | `cffd0f2` | `floatGlass()`；composer/对话框/背板模糊不再受窗口材质限制；修设置页无表面 |
| 3 悬浮标题栏 | `239e1f7` | header 改 Absolute + `glass.Glass` + `glass.Group` 动作组 + `ScrollEdge`；修 Tab 顺序 |
| 4 表面收敛 | `9eda04b` | 气泡改 RadiusCard；设置分组去横线；选中态门禁 |
| 5 动效 | `76d5e32` | 120/100/180ms；浮层 2% 缩放；修「对话框 Enter 从未触发」 |
| 6 文档 | 本提交 | DESIGN.md 重写；本节 |

### 逐条对照

**1. 玻璃不再被 `c.Vibrancy()` 挡住。**
`App.floatGlass()` 恒为真，composer、全部对话框、背板 40pt 模糊、悬浮标题栏都走它；
`App.glass(c)` 只剩侧栏在用。证据：`TestComposerIsGlassWithOrWithoutAWindowMaterial`、
`TestOverlaySurfaceIsGlassWithOrWithoutAWindowMaterial`、`TestDialogIsASurfaceEverywhere`
（三者都对旧代码会红，已逐个验证）。截图 `wide-dark-glass.png` 与 `wide-dark.png` 对比可见
composer 从一块实色变成磨砂面板。

**2. header 是浮在正文之上的玻璃条，正文从它下面滑过并淡出。**
`view.go` 的 header 为 `Absolute + Top(Space8) + Radius(RadiusPanel) + glass.Glass`；
正文从 y=0 起滚，`glass.ScrollEdge{Hard}` 在它与内容之间淡出。
证据：`TestHeaderFloatsOverTheTranscript`、`TestTranscriptStartsUnderTheHeader`；
截图 `conversation-dark.png` 里用户气泡滚到顶部时被玻璃条磨砂后透出。

**3. 工具栏动作组用 `glass.Group` 合成一整块。**
四个动作是 `cluster.Pane(bareIconSquare(...))`，4pt 间距，玻璃融合成一个外沿。
`bareIconSquare` 是新的：主题的 `Button` 会给每个按钮画底色和描边，四个并排就永远
融不起来。截图 `wide-dark.png` 右上角是一整片玻璃里的四个图标，不是四个方块。

**4. 圆角上调并真正生效。**
`RadiusControl` 6→10、`RadiusCard` 10→14、`RadiusPanel` 14→20、`RadiusPill` 999。
门禁 `TestPaletteTokensMatchSpec` 断言这四个数。截图 `settings-narrow.png` 里 44pt 高的
字段现在是 10 的角。

**5. Border/Hairline 从 41 处减到 1 处。**
`grep -rn "\.Border(\|BorderWidth(" internal/app/*.go | grep -v _test` 现在只剩
`overlaySurface` 的一处描边（对话框外沿）。1px 的 Box 只剩 3 处真结构缝：侧栏/内容、
终端分栏、设置两栏。删掉的有：header 下边线、tabBar 上边线、find 条下边线、设置分组
横线、七处列表行间横线、代码块描边、composer 描边、十个对话框各写一遍的描边。

**6. 会话行选中态是整块淡蓝底，全仓库没有侧边竖条。**
`TestSelectedRowIsOneFilledBlock` 读这一行左右两端的像素，都必须是 `Selected`；
竖条会让右端露馅。`grep` 全仓库无 2–4pt 宽的竖条元素。

**7. 动效：120ms 状态、180ms 浮层淡入 + 2% 缩放，reduce-motion 保留且不崩。**
`MotionDuration` 120ms、`MotionQuick` 100ms、`MotionOverlay` 180ms、`OverlayScale` 0.02。
门禁 `TestMotionDurations`（三个具体数字）、
`TestMotionIsColourOnlyForThingsInTheFlow`（在流里只动颜色，浮层缩放 ≤5%）、
`TestReduceMotionTurnsTransitionsOff`（三个时长在 Reduce Motion 下都返回负值）、
`TestOverlayScalesAsItArrives`（pose 真的作用到画面上）、
`TestDialogsOpenUnderReduceMotion`（十二个对话框在两种偏好下各开一遍，并在打开状态下
翻转偏好——这条是本轮补的，见下面第 2 条缺陷）。

**没有离场动画**：mygo 的 `Exit` 与 `Enter` 一样要求父节点还在，对话框关闭时整棵子树
一起消失。上一版 ACCEPTANCE 与 DESIGN 都写了「离场快 1/4」，那是 `overlayTransition`
里的死代码，已删除；文档改成如实描述。

**8. 截图同时覆盖玻璃开与关两条路径。**
`TestShots` 从 24 张到 30 张，新增 6 个 `*-glass` 场景，与镜像场景共用同一条期望行
（材质不允许改变屏幕上任何一个字）。此前 24 张全在无材质路径上，玻璃那一支一张都没
被看过——`settings-dark-glass` 第一次拍就暴露了设置页没有表面这个真 bug。

**9. `docs/DESIGN.md` 重写。**
删掉了「不做玻璃拟态」「动效只改颜色」「面板圆角不超过 14」「1px 描边分层」等与
现实现冲突的条款；补上玻璃层（两个开关）、圆角、无描边分层、动效三档、悬浮标题栏的
布局与 Tab 顺序理由。第 6 节新增「本轮新增的门禁」表，每条断言指向具体测试。

**10. 每阶段 build + vet + test 全绿、六目标交叉编译通过、已 push。**
当前状态：`go build ./... && go vet ./... && go test ./...` = **510 passed, 0 failed**
（18 包，1 skip 是 `TestShots` 未设 `ROOST_SHOTS`）；`linux/windows/darwin ×
amd64/arm64` 六目标交叉编译通过；六个提交都在 `origin/main`。

### 过程中发现并修掉的真缺陷

这些不是设计改动，是打开材质路径之后才暴露的 bug：

1. **设置页没有自己的表面**。root 在有材质时不画底，设置页是唯一没画自己那一列的
   界面，整个表单直接压桌面上，文字糊到不可读。`TestSettingsIsOpaqueOverTheMaterial`。
2. **所有对话框的入场动画从来没跑过**。`Transition` 的 `Enter` 只在「元素出现在上一帧
   已存在的父节点里」时触发，而对话框是从零建起来的，所以十二个对话框一直是无动画
   直接蹦出来。改用 `AnimatePose`。`TestOverlayScalesAsItArrives`。
   ——而改完之后又引入了一个更严重的：第一版把 `motion(c, MotionOverlay)` 直接传给
   `AnimatePose`，但 `motion()` 在 Reduce Motion 下返回 **−1**，那是 `Transition` 的
   约定；`Animation` 对负时长 **panic**。于是开着 Reduce Motion 的用户打开任何一个
   对话框都会让窗口崩掉，而当时没有一道门禁覆盖它（`TestReduceMotionTurnsTransitionsOff`
   只单独调 `motionFor`，唯一的 Reduce Motion 截图里没有对话框）。现在 Reduce Motion 下
   根本不 pose，并补了 `TestDialogsOpenUnderReduceMotion`——它在旧代码上会红，已验。
3. **Tab 顺序**。header 建在内容之后，它的四个动作排在 composer 后面，从正文 Tab 出去
   会跳回窗口顶部。mygo 把在流的孩子排在 absolute 之前，`ZIndex` 只动绘制不动焦点。
   改成 header 在流里、内容 absolute。
4. **`fake.World.Watch` 在 `Clear()` 之后除零 panic**，从一个 goroutine 里炸掉整个测试
   二进制，表现为随机某个测试失败。
5. **几何门禁把半透明缝误判成未绘制**。它把「未绘制」当成 `RGB(0,0,0)`，而浅色主题的
   分隔缝是黑色 8% 半透明，于是画对的缝被判成没画。改成只有 `A==255` 的黑才算。

### 截图证据位置

`docs/evidence/glass-rework/`：

- `wide-dark.png` / `wide-dark-glass.png` — 同一界面的玻璃关/开对照；composer 与标题栏
  从实色变磨砂。
- `conversation-dark.png` / `conversation-dark-glass.png` — 正文从悬浮玻璃条下方滑过。
- `settings-dark.png` / `settings-dark-glass.png` — 设置页两条路径（这一对是发现
  「设置页在材质下没有表面」的那张图）。
- `narrow-dark.png`、`wide-light.png` — 窄窗与浅色。
- `settings-en-390x844.png`、`settings-en-520x460.png`、`settings-zh-Hans-390x844.png`
  — `ROOST_SETTINGS_SHOTS` 的手机设置截图，本轮重新生成，确认手机布局继承了新样式
  （字段圆角 10、无描边、分组靠留白）。

### 已知未做

- 真实窗口上的玻璃观感（GPU 渲染）只有 CPU tester 的截图证据；shader 与 CPU 渲染器
  的一致性由 `plugins/glass` 自己的测试保证，不在本仓库门禁范围内。
- 对话框**没有离场动画**：mygo 的 `Exit` 与 `Enter` 一样要求父节点还在，而对话框关闭时
  整棵子树一起消失。这是能力边界，不是遗漏。
