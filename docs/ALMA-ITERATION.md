# Alma 客户端体验对标

参考：[Alma 官网](https://alma.now)的 Herdr GUI 部分（本轮实际读取页面）：
「Needs you, first」「Transcripts, not scrollback」「Answer in a tap」「The terminal is still there」。
官网还包含模型宿主、Skills/MCP、浏览器、远程屏幕等功能；这些不属于 Roost 本轮范围。

保留 D0 边界，不启动 agent、不修改其配置、不读私有数据库、不接管既有终端；
保留 A 同步方案：正式正文来自历史快照，推送只用于独立临时预览。

## 1. 待处理导航与多来源整理

借鉴的是“谁需要你优先”的工作流；下列筛选和快捷键是 Roost 的实现，不宣称逐项复制 Alma。

- 来源筛选使用来源 ID，名称相同也不会混选；下拉菜单同时显示名称和 ID。
- 本地快速筛选标题、项目路径和 agent；全部/待处理/进行中/未读四种范围。
- 分组可折叠，标题保留当前筛选下的会话数量；筛选无结果给出清除入口，不误称没有来源。
- “下一条待处理”及 Cmd/Ctrl+Shift+J 遍历全部来源的待处理会话，清除筛选、展开目标组，
  不触发发送、审批或终端操作。Cmd/Ctrl+1…9 仍按当前显示列表顺序切换。
- 右键未读会话可标记已读；筛选和折叠只存在本窗口，不写入来源配置。

实现：`internal/app/sidebar.go`、`view.go`、`system.go`、中英文案及 README。
验证：`go build ./...` 通过、源码差异检查通过。未运行测试、截图、实机或用户服务；
窄窗控件布局、键盘交互和长列表实际体验未观察，不能将构建通过视为实测通过。

## 2. 回答反馈与队列恢复

- 审批/澄清按来源与请求 ID 记录提交状态，提交期间禁用重复操作；失败原文留在原卡片，
  保留已填答案供主动重试。成功后移除本地 pending 请求，不依赖适配器额外推送 AskDone。
- 问题字段按来源、请求和题目隔离；单题单选仍可一键回答，多题先收集完整答案再提交。
  使用输入控件当前值，避免 Enter 提交上帧内容。多选题尚无明确传输格式，显示回原运行时处理，
  不把多选静默降为单选，也不改适配器协议。
- 秘密输入使用密码掩码，只保存在内存；成功、请求撤销或设置重连清理输入 holder 与草稿。
  重连前启动的异步回答结果不会修改新连接的卡片。
- 队列可展开查看所有项，任一项可取回到空 composer 编辑；已有草稿或发送中的消息不会被覆盖。
  取回同时保存为本地草稿，并校验原项位置和内容。长列表使用限高滚动区域。
- 运行中/待回答时发送按钮明确显示“排队”；失败或拒绝发送不会因 Enter 回调无条件清空输入。
  排队发送使用发起时的 client，结果通过 UI 线程回填；失败回到原会话队列而非当前草稿。

实现：`internal/app/answers.go`、`queue.go`、`app.go`、`settings.go`、`view.go` 与中英文案。
验证：基础构建和差异检查通过；英文/中文各 199 个 key，集合一致、无重复。
未运行测试、截图或用户运行时；审批按钮、表单、多来源隔离、队列交互均未实测。

## 仍未覆盖

- 附件/照片、子 agent 导航、配对与移动推送没有在本轮实现，不会用入口占位冒充可用能力。
- Herdr 真实终端切换需要继续核对现有 pane 接入边界；本轮没有向任何 pane 注入输入，
  没有新建或关闭用户 workspace。
- 既有自动排队投递、断线重试和保存错误的完整恢复语义尚未全面复核；本轮改善队列查看与
  草稿保护，不声称覆盖所有传输时序和崩溃恢复。

## 当前一轮：差距核对（基线 `14ca9e8`）

只读核对 [Alma 官网 Herdr GUI 段落](https://alma.now)，不连接运行时。官网描述不是实测证据。
下列搜索/恢复设计是 Roost 对该工作流的补齐，不宣称 Alma 逐项具有相同实现。

| 对标工作流 | 当前源码事实 | 状态与本轮动作 |
| --- | --- | --- |
| Needs you, first | `internal/app/sidebar.go` 已有来源/状态筛选、折叠和下一条待处理 | 已具备；不重复实现 |
| Transcripts, not scrollback | `app.go` 已分离历史快照/实时预览；`view.go` 已有代码、折叠工具 | 已具备；保留 A 同步方案 |
| 找到会话并继续阅读 | `search.go` 将本地标题结果与远端结果一起延迟提交，关闭面板重置序号；`view.go:jumpToMatch` 总跳首条且开启底部跟随 | 部分具备；本地先显示、取消与序号隔离、部分失败可见、正文匹配计数和前后跳转 |
| Answer in a tap / queue the next message | `answers.go` 已有回答反馈；`queue.go` 发送失败回到队首却不暂停，`view.go` 的发送重试覆盖 composer | 部分具备；统一投递入口、失败暂停与主动恢复、保护原草稿，持久化发送中状态以避免重启盲发 |
| The terminal is still there | `terminal.go` 的 `terminal.New` 是新本地 shell；TUI `readPane` 私有，`Transcript` 优先返回会话文件；core `Transcript` 返回屏幕 | 原 pane 入口缺失；不能把新 shell 或会话文件冒充终端。TUI 屏幕独立读取需要暴露已有接口，超出默认 adapter 边界，实施前须征求授权 |

顺序：搜索与阅读 → 队列恢复 → 原 pane 入口。最后一项的 TUI 读取接口是已识别的范围依赖，
不从 app 直接绕过 adapter 调 RPC，不通过猜测 Event ID 来判断拿到的是屏幕。

本轮不做：官网的附件/照片、子 agent 跳转、移动推送/配对、远程屏幕、模型宿主、MCP、浏览器，
以及新建 agent/workspace。它们的缺失不阻塞本轮，也不以空入口伪装实现。

### 搜索与阅读交付

- 本地标题/项目/agent 匹配立即显示，远端查询只补充结果；部分来源失败不隐藏已有结果。
- 清空、关闭、重开与设置重连均取消旧查询，序号单调递增；结果在 UI 线程校验 client/序号/面板状态。
- 结果按来源+会话去重，键盘上下选择会滚动到对应行；选择前重新确认会话存在。
- 正文查找计数单位明确为“匹配消息”，Enter/Shift+Enter 或上下按钮循环导航；工具命中展开，
  当前项有标记。查询变化、历史刷新不隐式滚动，退出也不回到底部；“回到最新”显式恢复跟随。
- 本地正文查找不依赖来源具备远端搜索能力。保持现有深浅主题，不做视觉重设计。

检查：首次构建发现 mygo Size/ScrollTo API 用法不符，已按现有接口修正；随后 `go build ./...`
与 `git diff --check` 通过。未运行测试、截图或用户服务，键盘/布局/实际滚动效果未实测。

### 队列恢复交付（本轮续作）

- 普通发送、自动释放与主动恢复共用一个投递入口；提交先将文本与草稿清空原子写入本地队列，
  然后才允许传输。发送中的队首不出队，持久化 sending 标记；只有返回成功并保存结果后才移除。
- 所有传输错误均保守暂停，保留原项与错误；重启残留的 sending 标记表示结果未知，不自动重发。
  “恢复…”二次确认提示先核对运行时；恢复与新 sending 标记在同一次保存中完成，不留自动重发窗口。
- 仅已连接、可发送、明确 Idle/Done 且没有待回答请求时释放队列；未知状态不会当空闲。
  成功后等待观察到 Working/Blocked 再允许后续空闲释放下一项。若轮次太短、状态缺失或通知遗漏，
  可能保持等待，用户可核对后主动恢复；不靠重复 Idle 轮询连续发送。
- 取回仅进入空草稿，校验原项位置和内容；取回队首后暂停后续项。发送期间不可取回，但可继续
  编辑草稿或追加新项，后续项不能越过队首。移除旧的“失败重试覆盖 composer”旁路。
- 设置重连前暂停已有队列；旧连接完成结果仅结算原来源/会话的队列，不改当前草稿、不释放新连接队列。
- 本地状态保存按锁内顺序落盘，失败回滚内存并返回错误；队列动作和草稿保存显示错误，不假称已保存。
  若传输成功但结果落盘失败，保留 sending 标记，要求核对而非自动重复投递。
- 旧版本未暂停的 Failed 记录迁移到队列头；旧镜像草稿与失败文本完全相同时仅保留队列副本，
  不清除不同内容的草稿。已使用新暂停标记的数据不重复做此迁移。

证据：检查统一 Send 调用、队列状态转换、错误分支及实际 diff；基础 `go build ./...` 与
`git diff --check` 通过。未新增/运行测试，未连接用户服务；实际投递时序、退出恢复、磁盘故障和窗口交互
均未实测。服务端缺少幂等保证，主动确认重发仍可能重复送达；不宣称恰好一次或断电级持久性。

### 原终端快照交付（用户确认最小适配器读取扩展后）

- 新增可选 `adapter.ScreenReader`，经 `client.ReadScreen` 检查连接、能力、会话和返回目标。
  未修改 core、原 Transcript、Send、Interrupt 或协议；app 不直接调用 RPC。
- TUI 复用 `agent.list` 与 `agent.read {target, source: recent}`，读取与历史文件分离。
  必须找到所选 pane 的 workspace，校验读取响应的 pane ID，并在读取后复核 workspace 未变。
  再次刷新若 workspace 与首次快照不同，拒绝替换，要求用户重新选择。
- core 复用 `terminal.get`，校验返回的 terminal.address。该既有响应无独立 workspace 字段，
  显示此限制而不从地址编造 workspace；来源+明确的 terminal 地址是其定位依据。
- 头部/会话右键“原终端快照”绑定当前选择，显示来源 ID、pane/terminal ID、可用时的 workspace、
  上次成功读取时间、只读说明、空屏、截断和错误。刷新是显式手动操作，不新增轮询或键盘发送。
  断线或目标已移除时禁用刷新并说明；缓存始终带上次读取时间，不声称仍是当前屏幕。
- 读取有 20 秒上限；关闭、切会话、设置重连或退出取消请求。结果核对 client、视图实例和序号，
  旧结果不能填入新视图。始终保留返回聊天入口。
- 本地辅助 shell 保留为独立、明确命名的右键动作；原终端缺能力时不创建替代 shell。
  本地目录不存在时显示错误，不静默降到其他目录。没有新增 PTY 或原 pane 输入通道。

证据：实际差异检查、`go build ./...` 与 `git diff --check` 通过；没有运行测试、截图或用户服务，
没有读写用户 pane、创建/关闭 workspace。未实测窗口布局、目标变更时序、各版本响应兼容性及读取延迟。
TUI 的读取前后复核不是服务端原子租约；core 原终端地址是否可能在同一连接中重用也没有运行时证据，
因此仅交付有目标和时间标记的只读快照，不声称完整交互终端或跨重建身份保证。

本轮范围到此结束。前面基线差距表记录的是 `14ca9e8`，其终端接口阻断已由用户修订目标授权解决；
旧“队列尚未全面复核”段落是上一轮记录，当前以本轮队列恢复说明和上述未实测限制为准。

## 本地验证补充：目标仍未通过审计

用户随后明确授权本地测试与窗口观察，取代此前“本轮不测试”的验证限制。本次未修改生产代码，
没有通过更多截图掩盖审计问题，也没有再次申请目标完成。

### 执行与证据

- 被观察版本：`6e9065b`。构建 `go build -tags e2e -o <隔离目录>/roost-e2e ./cmd/roost` 成功。
- `go run ./scripts/local-observe`：仅连接自己创建的临时 Unix fixture，**退出码 1**。
  原始日志与窗口证据保存在 [`evidence/alma-local/`](evidence/alma-local/)；复跑说明见
  [`scripts/local-observe/README.md`](../scripts/local-observe/README.md)。
- Linux 真窗口使用独立 HOME/XDG 目录、D-Bus、Xvfb `:107` 与 automation socket；没有连接用户
  Hermes/Herdr。窗口用真实 Herdr TUI adapter 连接隔离 fixture，history 也为隔离生成文件。
  首次启动因纯 Go 构建使用可执行文件名作为数据目录而落到 demo；确认实际目录后重启到 fixture。
- 打开查看了三张 1240×820 截图：`queue-uncertain.png`、`find.png`、`screen.png`。
  未检查窄窗/实体显示器/全部平台；并列终端标题在当前宽度换为三行，正文与按钮可见，不算视觉完美。

### 观察到可用的路径（限本次 fixture）

- 启动恢复显示结果不确定并暂停；存在 `KEEP THIS DRAFT` 时“取回”禁用。
- 明确点击“恢复…”与二次确认后，模拟发送失败仍保留原草稿；没有自动继续发送第二项。
- 手动清空草稿再取回队首，composer 变为 `Uncertain message`，队列只剩 `Second message` 并暂停；
  隔离 local.json 同步保存此状态。一次 automation 旧 ref 被拒，刷新 ref 后完成操作，没有误点别项。
- 全局搜索 `Alpha` 得到明确来源的结果，并可打开；没有在本次窗口中验证真实远端搜索时序。
- 正文查找 `needle` 显示 6 条匹配，Enter 两次从 1/6 到 2/6，Shift+Enter 返回 1/6。
- 原终端显示 `Isolated fixture / p-one / w-isolated`、读取时间和不同于历史正文的屏幕文字，
  “返回聊天”可用；这证明隔离读取路径可用，不证明真实 Herdr 版本兼容或底层取消可靠。

### 已复现的失败，不得称通过

1. **发送回退会再次投递**：fixture 接收 `agent.prompt` 后关闭连接、不发响应；观察到
   `[agent.prompt pane.send_input]`，Send 最终返回 nil。窗口确认重试也记录了两种发送方法。
   app 的统一队列入口没有消除适配器内部重发/自动通道切换。
2. **取消未终止读取**：TUI/core 各自 cancel 后 150ms 仍在等待；释放 fixture 响应后才返回。
   TUI 取消后还执行了第二个 `agent.list`。本次两者最终返回 nil，不是取消错误。
3. **core 锁等待不响应 deadline**：50ms 超时的 List 等待被占用连接，150ms 仍未返回；
   释放前一读取后才返回 I/O timeout。
4. **新增窗口回归：关闭查找丢失阅读位置**。`find.png` 显示当前首条匹配 Message 1；
   `find-closed.txt` 记录 Escape 关闭后可见内容跳到 Message 13–18，而不是保持首条附近。
   因此此前“退出不抢阅读位置”的实现说明不能当作已验证成立。

上述传输问题修复需要超出“只暴露屏幕读取接口”的原授权：取消不确定写入自动重发/通道回退，
让锁等待和 socket I/O 真正响应取消。等待用户明确授权；正文退出滚动问题属于 app 范围，但本次
先如实记录验证结果，不将测试工作自动扩成另一轮无边界修复。所有本次启动的 app、fixture、Xvfb
均已结束，既有用户 pane/workspace 未操作。目标仍未满足完成条件。

## 早期可用性迭代：单一投递路径

- TUI 的写操作使用新连接、只尝试一次；只有明确的 `agent.list`/`agent.read` 可重试池中失效连接。
  不再把 ECONNRESET 等传输错误当作“请求未送达”的证明。
- `agent.prompt` 失败直接返回原错误，不自动改为 `pane.send_input`；中断只发送一次 Ctrl+C，
  不因响应错误再发送 Escape。原 shell pane 若不支持 prompt，现会报告失败，需要回原终端操作，
  这是避免自动切换通道的明确取舍，不新增选择通道功能。
- 隔离复跑 `go run ./scripts/local-observe -only delivery` 退出 0：服务端收到请求后丢弃响应，
  仅观察到 `[agent.prompt]`，Send 返回错误。原始结果：`evidence/alma-local/delivery-after.txt`。
- 既有 app 队列错误分支仍保留队首、暂停和草稿，未增加第二发送入口；上轮隔离窗口已观察的
  草稿保留/主动取回路径未在本小组重新跑全套。基础构建与 diff 检查通过；未验真实服务兼容性。

### 原终端取消与连接等待

- TUI/core 将 context 取消接入在途 socket：关闭当前连接以唤醒 I/O，返回取消原因；归还连接前
  停止并等待取消回调，避免旧请求的回调误伤后续请求。RPC 入口拒绝已取消的 context。
- core 在取得/建立共享连接前使用可取消的等待，替代不可取消的连接互斥锁等待；默认超时覆盖等待
  和 I/O，用户提供的更短 deadline 仍生效。没有在错误后重发写入。
- 复用四项隔离探针，退出 0。TUI/core cancel 均在 150ms 内结束、返回 context canceled；TUI
  仅发 `[agent.list agent.read]`，未继续尾部复核。core 50ms 等待在约 50ms 返回 deadline exceeded。
  原始输出见 `evidence/alma-local/transport-after.txt`。探针同时修正了此前快速返回分支漏记录错误的问题，
  现在不仅检查时延，也检查返回取消类型及请求数量。
- 基础构建和差异检查通过；无真实 Herdr 服务验收，不把隔离计时当作所有环境的硬延迟保证。

### 阅读位置与本批窗口复核

- 根因是查找栏出现/消失改变正文列表的控件身份；已有消息 ID 只稳定行，不能稳定列表控件。
  现用 `ui.List(c.Key("transcript"), ...)` 在构造前固定列表身份。首次尝试构造后调用 Element.Key
  被 mygo 在运行时拒绝并退出，已按错误提示改用 Context.Key；未把构建通过当作运行可用。
- 隔离 Linux/Xvfb 真窗口复跑：6 条匹配，Enter 1/6→2/6，Shift+Enter→1/6；关闭后 Message 1
  仍在顶部（坐标 y=72），不再跳到 13–18；显式点击“回到最新”后 Message 18 可见。
  已打开检查 `evidence/alma-local/after/find-after-close.png`；前后控件树、坐标及操作记录在同目录。
- 同一窗口复核队列：恢复并确认后 fixture 只收到一次 `agent.prompt`，没有 `pane.send_input`；
  错误后队列两项保留、暂停，草稿仍为 `KEEP THIS DRAFT`。屏幕快照正常打开，返回聊天后屏幕文本、
  时间和返回按钮消失；头部原终端入口仍在，这是正常入口，不是旧快照回填。
- 两个 Herdr 的底层取消/超时证据沿用本批 `transport-after.txt`；未模拟窗口与服务端在每个指令间隙
  竞态。既有 view/client/seq 校验保留。所有本次启动的窗口、fixture、Xvfb 已结束。
- 最终基础构建、diff 检查通过；没有全套旧测试、跨平台验收或真实用户服务测试。此处是上述具体
  本地路径的观察通过，不推断未知协议版本、断电恢复或所有视觉状态无缺陷。

本批止于这三项可用性改进。已披露、非关键后续候选：收紧并列终端标题布局；优化“队列暂停”时
composer 的提示；在同一有界批次中补窄窗布局观察。原终端仍只读、shell pane 不支持 prompt 时
需要回原运行时操作、快轮次可能需主动确认恢复。没有自动实现附件、子 agent 或其他产品线。

## 后续迭代：队列详情与准确的发送提示

本轮补齐客户端“查看与管理下一条消息”的实际操作，不扩展 agent 宿主或适配器协议。

- 每条队列消息新增“查看”入口：展示完整纯文本而非三行摘要，可选择、复制，长内容限高滚动。
  详情注明来源与会话，支持 Escape/关闭；详情打开时屏蔽后台会话导航快捷键。
- 支持二次确认后单独移除队列项，不覆盖 composer；移除队首会暂停后续项。结果不确定的消息
  明确提醒“移除本地队列不能撤销已送达内容”。发送中禁止移除/取回。
- 详情绑定打开时的队列快照；队列变化或开始发送即使原文本重复也使旧详情操作失效，要求重新打开，
  不把过期确认作用于后来进入该位置的消息。保存失败留在详情中显示错误，不假称已移除。
- composer 按实际投递条件说明行为：暂停、结果待确认时显示“加入队列”，不承诺自动发送；
  正在发送、等待下一轮、状态未知与已有队列各有独立提示。中英文同步。
- 保留 A 同步、只读原终端、单次发送和已有恢复边界；没有 core/adapter/store 协议修改。

### 本地观察与交付检查

基础构建和差异检查通过。使用临时 HOME/XDG、D-Bus、Xvfb `:109`、真实应用窗口和既有隔离 TUI fixture，
不连接用户服务。先生成 17 行长消息、三项队列和 `KEEP THIS DRAFT`；另一个会话保留独立草稿/队列。

已观察：
- 1240×820、640×820 的完整消息详情及操作均可见；复制后粘贴到隔离草稿，确认包含最后一行。
- 取消移除保留全部内容；确认移除队首保留草稿并暂停后续项，另一会话未变。
- 从展开队列中移除非队首，仅删除选中项。
- 暂停状态的输入区正确显示加入队列；追加草稿后顺序保留，fixture 日志没有发送请求。
- 草稿为空时可从详情取回消息编辑，剩余队列仍暂停。

两张截图已打开查看；摘要与最终隔离本地状态见 [`evidence/queue-management/`](evidence/queue-management/)。
本次启动的应用、fixture 和 Xvfb 已清理。未复跑全套旧测试，未实测发送过程中每种竞态、保存故障、
其他平台或真实 Herdr 版本；这些不作为本次观察通过的隐含范围。

## 常用会话：分组内置顶与草稿筛选

- 置顶/取消置顶放在会话右键菜单，状态仅保存在来源+会话键对应的 Roost local.json；
  保存失败显示错误，不改变已保存状态。置顶标记在摘要行显示。
- 组顺序仍为待处理、进行中、最近；组内先保留待回答/失败优先级，再按置顶和更新时间排序。
- “有草稿”是独立复选筛选，可与来源、关键词及状态组合；清除筛选一并复位。不选择或发送会话。
- 隔离真窗口验证：置顶 A/p-two 后重启保留，最近组内第一而待处理仍在上方；B/p-two 未被置顶；
  取消置顶成功保存。来源 B + 有草稿 + Beta 无匹配，改为 Alpha 只显示 B/p-one，正文选择未变化。
  fixture 无发送 RPC。截图已查看，证据在 `docs/evidence/session-navigation/`。
- 基础构建与 diff 检查通过；未测试真实用户运行时或磁盘故障。fixture 增加可选状态文件，以便
  后续同一隔离环境模拟屏幕截断/延迟/错误，不改变生产适配器。

## 全局搜索 → 正文定位

- 结果保留来源/会话键与来源提供的历史消息 ID。即时标题匹配可被远端结果补充，不重排已显示项。
  选择后保留查询、打开正文查找；已有 ID 只与历史消息 ID 精确比较，不从摘要猜身份。
- 有 ID 且存在时优先定位；不存在则使用快照中的首条实际文本匹配并解释降级。无 ID 同样查找实际文本。
  仅标题命中、历史未载入或失败均有独立提示；Enter/Shift+Enter 可继续，普通后台刷新不重复跳转。
- 目标只消费一次，关闭查找、修改查询、切会话、重连和重新打开全局搜索均取消待定位目标。
  保留既有历史/临时预览分离与稳定 transcript 控件身份。
- 隔离窗口首次鼠标选择复现崩溃：行回调关闭 palette 时重置尚在处理输入的 ListState。
  已将选择动作移到 List 构建/输入处理结束之后；复核鼠标选择和键盘 Down/Enter 均可用。
- 本地 Hermes-shaped loopback fixture 验证通过：选择 J/h-one 精确到消息4（2/3），加载反馈；
  缺失 ID / 无 ID / 仅语义 ID / 无正文匹配及继续查找；关闭后仍可见消息4，主动回到最新才到18；
  迟到历史、切会话、关闭查找、旧远端查询、关闭 palette 都未重新导航。历史失败可 Retry 后 Enter。
  fixture 未收到发送、审批或新建请求。两张截图已查看；证据 `docs/evidence/search-location/`。
- build/diff 检查通过。仍按会话聚合一条搜索结果；未做更多远端分页或真实 Hermes 版本兼容验收。

## 原终端快照：可复制、可辨认的旧内容与恢复路径

- 保持现有近黑灰阶与紧凑字号；标题独占一行，复制/刷新或重试/返回聊天在独立可换行操作栏，
  元信息与正文共用内部滚动。来源、明确目标、workspace、完整本地读取日期/时间/时区分别呈现。
- 复制包含完整已读取文本（不做展示层截断或 trim），并附来源、目标、workspace/不可用说明、
  成功读取时间和运行时截断提示。空屏成功也有可复制元信息；未读成功时禁复制。剪贴板失败有独立错误。
- 首次加载、带缓存刷新、首次失败、刷新失败、离线缓存与空屏是不同状态。失败不改旧 screen/readAt；
  Retry 成功才更新。仍不自动刷新、不开 PTY、不发送按键、不切换原运行时焦点。
- Escape 返回聊天；窄窗返回会话列表同样关闭/取消原屏幕。补齐该返回按钮的中英文可访问名称。
- 第一轮观察发现窄窗滚动区延伸到窗口底部之外52px，已将面板高度从 Fill 改为剩余空间 Grow；
  复核1240/900/640×820的操作栏可见且滚动区不越界，最后一行可滚到，滚动时操作栏不消失。
- 隔离 Unix fixture + Xvfb 原生窗口通过：80行与末尾空格/换行的复制逐字核对；来源/目标/workspace/
  时间/截断提示保留；延迟刷新、缓存失败、复制旧内容、首次失败、重试更新与空屏；Escape与返回列表
  后迟到读取未重开面板。5.5秒静置无自动读屏，fixture无发送/焦点/workspace创建RPC。
  EN/ZH各264键一致无重复，中文窄窗也已查看。截图与记录在 `docs/evidence/terminal-snapshot/`。
- 基础构建与 diff 检查通过；自己的 app、两种 fixture、Xvfb 和隔离 HOME/XDG 辅助进程已清理。
  未测试实际剪贴板拒绝、真实 Herdr Core 版本、多平台窗口、服务端原子目标租约；复制完整“已读取内容”
  不等于完整滚屏。既有单次投递、底层取消、队列与 A 同步逻辑未改。

### 本批边界与下一批候选

本批只交付常用会话、搜索定位、快照使用三组；保留此前全部验证材料，不恢复正式发布与全套全绿门槛。
后续可优先考虑：
1. 搜索按命中消息展开同一会话的多个结果，减少反复开关全局搜索；仍只使用现有接口。
2. 会话来源诊断与重连后的恢复说明，优先改善用户能自行处理的断线路径。
3. 长历史中的阅读进度/本地书签入口，保持用户主动导航与草稿隔离。
这些是下一批候选，不增加本批完成条件。

## 下一批 1：同会话的多条搜索命中

- 即时会话信息匹配不再被远端结果改写；正文消息另列多条，类型、来源名称/ID、会话ID与消息ID可辨认。
  远端只追加，不移动等待期间键盘已选中的会话信息行。
- 列表身份为来源+会话+结果类型+消息ID；同来源同会话同消息ID去重，但相同ID跨来源保留。
  未提供ID时每个来源/会话聚合一条并明确标注；不拿摘要文本或位置当消息身份，选择后仍查找真实历史。
- 沿用此前历史ID定位、文本降级、一次性导航与关闭/切换隔离。结果数量仅为现有接口返回范围，未新增索引/分页。
- 两个隔离HTTP/WS来源各返回消息1/4/10及重复4：观察到2条即时信息+6条独立正文；等待期间选中J后
  远端完成仍打开J。鼠标H/10、键盘J/4分别定位3/3、2/3；缺ID、缺失ID、旧查询、关闭、切会话均按预期。
  两来源草稿与暂停队列未变，fixture无发送/审批/新建RPC。
- 已查看1240/640×820截图；发现旧“esc”按钮文字被省略，改为既有关闭符号并复核可关闭。
  证据 `docs/evidence/search-multiple/`；基础构建和工作区差异检查通过。只验证隔离fixture，未连接真实服务。

## 下一批 2：来源诊断与安全恢复

- 设置中的每个来源显示已保存连接的结构化状态、声明能力和原屏幕可用性，以及本地草稿/队列/待确认数量。
  HTTP401、403、5xx分别说明认证拒绝、访问受限和服务端错误；其余没有可靠类型的错误明确“原因未知”，
  不用错误正文中的“unauthorized”等词猜原因。诊断不展示可能带凭据的原始响应正文/包装URL，令牌输入遮蔽。
- 离线聊天保留缓存并解释草稿/暂停队列，设置入口直接到所选来源；手动重试前持久化暂停该来源保留队列，
  不清除不确定发送标记。重试读取列表而不写入运行时，禁重复点击；正常来源刷新沿用原行为。
- 表单测试捕获来源与字段快照，并在UI线程回填；换来源后不回填，检查期间修改字段不报告旧结果为成功。
  成功只说明读取检查通过，未测试发送。原始错误改为可解释的类型，不对未知协议猜测解决命令。
- 隔离窗口验证401/403/418/503、延迟重试、成功恢复、来源切换、表单修改、保存重连：三份草稿保留，
  暂停队列和不确定sending标记未被解除，fixture只有GET和WS-ticket初始化，无发送/审批/新建RPC。
  1240/640截图均已查看；首次截图因状态尚未更新实际为Connected，重新等待并断言401后截图，未以旧图冒充失败态。
- 新定向分类用例20个子用例通过（中英文、网络/路径/超时/能力、未知错误与私有正文标记）；EN/ZH各296键一致。
  build和工作区diff检查通过，证据 `docs/evidence/source-recovery/`，隔离进程已清理。
- 未验证真实服务版本、所有网络错误类型或磁盘故障；仍不把已有能力位当成健康保证，不将重试宣传为恰好一次投递。

## 下一批 3：本地发现与选择接入

- 新 `internal/discovery` 只生成三个已知候选：Hermes 标准 loopback、现有 TUI `Discover()` 和 core `Discover()`。
  单次最多32个输入、全局4秒、单端点750ms；不遍历目录、不扫端口/局域网、不读外部凭据。
  Hermes 只读官方 `/api/health`，禁代理与重定向、限制响应读取；socket只核对类型并零负载连接/关闭。
  这些只是端点证据，文案不把它称为服务身份或能力验证。
- 启动/进入本地管理探索，可取消和重探；用户开启后才建立会话列表/Watch/正文接入。
  新安装不再自动放入演示会话。设置默认呈现本地候选列表，地址仅展示；高级手工地址仍可用。
  已开启来源的名称/认证可编辑，但锁定发现端点和类型，避免变相改绑目标；停用来源不可运行读取列表测试。
- `Settings.Access` 是 Roost 自有元数据；旧手工来源默认启用，不迁移、不覆盖。
  按适配器类型与规范化端点去重（loopback localhost固定为127.0.0.1），不同名称不用于判定身份；
  已有手工配置链接到原来源，消失/重现保留原ID。无法证明的不同地址别名不合并。
- 开启/停用前保存当前草稿并暂停保留队列；写失败不改变接入状态，未知sending marker不清除。
  复用已有全client重连，**因此其他来源也会保守重连、队列暂停**，界面明确说明；没有重写传输或发送协议。
  旧client同步关闭并拒绝后来进入的请求，创建会话回填绑定旧client；已经开始的请求无法承诺撤销。
  表单测试离开时取消，代次防同表单取消后的迟到回填。凭据写失败不再吞错，尽力回滚旧值；回滚失败明确要求核对。
- `e2e` 构建只允许 `ROOST_DISCOVERY_FIXTURE` JSON中的端点；缺失/坏文件不回退真实本机默认值。
  隔离观察证明开启前只有health GET/零负载socket，开启后才读列表；三适配器可开启停用，重启保持停用，
  停用后5秒以上无继续轮询。验证401→设置→只读恢复、手工重复、socket缺失重现、取消迟到、草稿及未知队列。
- 1240/640/520、中文最窄窗和键盘Enter均观察；截图已查看，地址与动作可换行且末项可滚达。
  定向测试通过：有界/取消/拒重定向/禁止远端、去重、存储失败回滚、凭据回滚和关闭client拒新请求；
  EN/ZH各319键一致，build/工作区diff通过。证据 `docs/evidence/local-discovery/`，隔离进程已清理。
- 限制：仅标准端点/当前Discover返回路径，不枚举所有命名实例；非标准安装用高级地址。
  socket类型/连通不证明运行时身份，地址重用不承诺服务端租约；真实运行时、平台矩阵及真实keychain拒绝未验。
  手工远端入口的独立分区在下一批完成，不将当前“Sources”侧栏冒充最终远端分流。

## 下一批 4：远端逐项配置与本地分区

- 设置侧栏分为本地服务、远端来源、高级本地配置，各显示已保存数量；来源列表独立滚动，新增入口固定。
  行的可访问名称和副标题包含来源ID，同名不混淆。远端仅新增现有支持的 Hermes HTTP 接口，
  高级本地保留 TUI/core socket 和 Codex/Claude 只读历史，不虚构SSH或远程socket能力。
- 旧配置只按已有 Remote/ViaHub 及明显非loopback HTTP地址做显示分类，不写迁移、不覆盖原标记。
  新远端明确保存 Remote；空URL不能落到默认本机服务。URL要求HTTP(S)及主机，拒内嵌凭据/query/fragment；
  本机已建隧道可手工填回环URL，Roost 不会创建隧道或扫描远端。
- 独立测试/保存/移除沿用来源和字段绑定；切分区/表单取消测试并清除旧移除确认。成功只声明读取检查。
  凭据字段遮蔽且不写JSON；空值保留旧凭据，新增明确确认的“清除已存凭据”，可在切换认证方式前删除旧token/account/pass。
  删除连接才清理该ID全部三类钥匙串项，失败诚实提示可能残留。存储失败保留配置，不假称移除成功。
- 最窄窗口发现旧确认栏把长说明和按钮压在同一行，改上下结构后复核520：全文和取消/确认均可达；
  清凭据的确认动作单独命名，不再错误复用“Remove”。1240/640/520、中文及键盘进入来源均通过窗口观察。
- 重新审查端点去重时收紧手工localhost边界：它可能解析到IPv6/自定义hosts，不能与发现层固定的127.0.0.1认作同一监听器。
  手工别名不自动合并；保留原配置，未知别名可能对应同服务的限制明示，不用名称猜身份。
- 隔离 Remote=true loopback fixture 验证已有R/Q、同名来源、本地分区、远端新建/读测试/保存/移除，
  迟到结果不串表单、字段变更使结果失效、认证遮蔽、取消/清除/移除确认、重启、20项列表滚达末行。
  全程R未知队列和三份草稿保持，无send/approval/create请求；EN/ZH各334键一致，定向测试/build/diff通过。
  证据 `docs/evidence/remote-management/`；隔离app/fixture/Xvfb及HOME/XDG辅助进程已清理。
- 限制：没有把回环fixture当作真实远端部署或账号登录兼容性；真实钥匙串故障未注入，回滚/清除由内存keychain用例验证。
  使用已有全client保守重连，其他来源队列也暂停；范围内后续再按收益改善，不为本组引入新的连接协议。

## 下一批 5：会话本地分组与列表归类

- `groups.json` 只存 Roost 本地组ID、名称和来源/会话键，独立于草稿与队列。
  创建、改名、删除、调整归属使用单文件原子写；失败保留旧状态，损坏/重复身份文件拒绝覆盖。
  名称为1–64字符单行、同名检查；稳定随机ID不随改名变化。每个会话可加入多个组，相当于本地标签。
- 侧栏增加全部/未分组/指定组筛选，与来源、关键词、状态、草稿组合，不改变所选会话或投递目标。
  全局“下一待处理”仍跨组跨筛选；Needs you优先、原组内待处理/失败/置顶排序不变。
  分组管理显示当前列表成员数与保存成员数，离线/缺失成员不会因为刷新丢失。
- 管理入口：侧栏“分组”、标题栏`#`、会话右键、Ctrl/Cmd+Shift+G；弹层绑定打开时的来源/会话，
  全局发送/导航快捷键不穿透，Escape退出。删除需确认，仅删除本地组及归属，不删除消息、草稿或队列。
- 来源选择按本地发现/远端/高级本地分类；同名来源保留ID，行摘要先显示ID以避免长名称把身份挤掉。
  草稿摘要不再取代来源身份行，分组名独立显示；正文/发送路径不变。
  两种筛选下拉有界滚动；短于600的窗口折叠附加筛选，保留活动计数和主列表空间，展开可继续编辑。
- 隔离三源H/J/L同会话ID：创建/改名/多组归属、无匹配与组合草稿筛选、来源隔离、待处理跨组、置顶、
  折叠/展开、保存失败、删除取消/确认、重启均实际验证。14组可滚达末项；520×460最小窗口主操作可见，
  1240/640与中文截图已看。初次脚本误把虚拟列表未实例化行当缺失，改核对总数/宽窗，不冒称生产缺陷。
- 本地三份草稿、pin和未知sending/paused队列保持，fixture零写RPC；定向存储/筛选/排序/发送隔离测试通过，
  build/diff通过，EN/ZH各363键一致，证据 `docs/evidence/session-groups/`，验证进程已清理。
- 限制：仅在 Roost 存储组及归属，不同步到运行时/其他设备；导航筛选与折叠仍是窗口状态。
  当前组列表采用简单完整本地列表，无全文索引/后台组织服务；没有把fixture验收当真实服务或多平台兼容性。

## 下一批 6：输入区、多行编辑与草稿安全

- 将输入区实现收拢到 `internal/app/composer.go`，显式清除原生 TextArea 的80px默认最小高度，
  单行实测35px、自然增长至4行后内部滚动；可展开至12行（有视口上限），小高度且有待处理项时进一步压限。
  展开/收起使用同一来源/会话键的编辑器，不重建草稿、不改目标；按钮操作后焦点回编辑区。
- 当前草稿、保存失败、队列/审批面板分层，待处理区域有界滚动，不再把发送按钮顶到最小窗口外。
  暂停/未知投递仍“加入队列”，运行中“排队”；底部快捷键直接采用实际动作，不重复整段队列恢复警告。
  离线保留可编辑本地草稿、禁用发送，提供重试/设置；只读来源无发送按钮，已有草稿仍可查看复制。
- Enter与Ctrl/Cmd+Enter提交，Shift+Enter换行；其他修饰键不误当提交；Escape只导航、不隐式中断运行时。
  提交前仅判断trim后的内容是否为空，队列保存/取回保留原文缩进、空行与首尾空白，不改适配器语义。
  原生100行剪贴板粘贴/复制逐字一致，Ctrl+Z可撤销粘贴，切到同ID另一来源后撤销不串入其他草稿。
- `persistDraft`失败保留内存编辑内容并阻止换会话/重连；提供就地“重试保存”。搜索结果及原终端后续动作
  核对换会话是否真正成功，避免错误目标。发送入口阻挡背景modal/settings/palette提交。
  队列详情增加Modal层，队列取回按钮的可访问名称包含序号，防背景操作及相同名字歧义。
- 隔离HOME/XDG、两来源同paneID、Xvfb原生窗口：60行草稿、Shift+Enter/Enter/Ctrl+Enter、展开/收起、
  1240/640/520×460、中英文、保存失败/恢复、切会话、离线编辑/恢复、取回、设置重连、重启均实际验证。
  原未知队列未自动恢复；只有一次明确提交的 `agent.prompt`，fixture拒绝后保留暂停，刷新/重连/重启均无重发、
  无 `pane.send_input` 回退，也无interrupt/approval/create。不是用户真实服务发送测试。
- 直接相关5项测试通过、build/diff通过、EN/ZH各375键一致；截图已查看，证据 `docs/evidence/composer-polish/`。
  初次自动化命中背景同名取回按钮与设置临时零尺寸snapshot分别记录并修正，不隐藏失败或把脚本问题当真实投递。
- 限制：未覆盖IME预编辑或跨平台；存储失败后必须保留窗口/复制/重试，不能保证强制退出仍保存。
  本轮不修改底层传输、不承诺恰好一次。下一批为按真实历史ID定位的本地阅读书签。

## 下一批 7：按历史消息 ID 的本地阅读书签

- 新 `internal/store/bookmarks.go`：独立 `bookmarks.json` 保存来源/会话键、消息ID、180字符以内标签摘要与本地收藏时间。
  原子写成功才更新内存；添加幂等，移除仅影响精确身份；读取损坏/重复身份不覆盖原文件，独立于草稿/队列。
- 已加载历史消息旁 ☆/★ 添加/移除；标题栏☆或Ctrl/Cmd+Shift+B打开当前会话书签列表，显示来源ID与会话ID。
  列表使用有界滚动、Done/Escape退出，模态层阻挡背景发送；切会话、设置、重连关闭旧面板。
- 定位只查完整历史快照中的唯一消息ID，摘要完全不参与匹配；命中才退出面板并跳转，显示可关闭定位标记。
  缺失/身份重复、首次历史失败、尚未加载分别解释；已缓存快照可离线按ID定位，失败刷新明确不代表新快照。
  “只刷新历史”不触发发送/源重连；读取完成不会自动跳转，需再次点击Go，关闭/换会话后无迟到定位意图。
- **真实ID边界**：当前仅Hermes服务端正整数message-row ID有可靠支持；工具/推理子行ID、push预览、
  Codex/Claude/pi文件行号以及 Herdr pane/screen ID不冒充稳定消息ID。相应来源提示不可用，已有书签仍保留可移除。
  没有为扩展覆盖修改core或适配器解析契约；待适配器真实身份支持具备后再扩展，不按文本或行号猜位置。
- 隔离H/J同名同session ID及R文件来源验证：添加/星标移除/列表移除、独立归属、重启、精确ID4/10/18定位、
  保存失败保留原星标/列表、消息4缺失但相同文本在7仍拒绝替代、慢读关闭切会话、缓存/首次失败、恢复均通过。
  18条实际收藏可滚达末项，鼠标与键盘Enter定位；1240/640/520×460、中英文截图均已查看。
- 初版显式刷新漏设loading导致沿用旧缺失提示，已修正并重建复验；脚本字段名称/虚拟列表/过期ref误判单独记录。
  fixture仅GET和WS-ticket，无发送/审批/新建；三份草稿和未知sending/paused队列不变，验证进程已清理。
- 直接相关8项存储/身份/导航/输入区回归测试通过，build/diff通过，EN/ZH各399键一致；
  证据 `docs/evidence/reading-bookmarks/`。未把fixture当真实服务、多平台或地址重用保证。

## 持续批次 8：本地草稿/队列损坏保护与显式恢复

- 发现原 `OpenLocal` 把损坏或不可读的 `local.json` 当空状态，随后普通阅读位置/未读写入就可能覆盖它。
  现在只有首次文件不存在视为新安装；读取失败会封住所有Update/Forget，运行时历史仍可阅读。
  严格拒绝空/null/坏JSON、重复来源会话键、重复或大小写别名字段、未知字段、无效归属与空队列文本，
  不根据部分解码结果重建状态，不回显原始文件内容。
- 聊天、短窗列表及设置均显示持久警告和“检查本地数据”；发送禁用，Enter、新会话与需要重连的变更都进入恢复说明。
  保留当前编辑内容，提示仅在窗口内尚未保存。弹层展示 Roost 自有路径、可复制路径、明确修复/自有备份指引及显式重读。
  不增加自动reset/删除/猜测恢复，不读取用户运行时文件或凭据作为捷径。
- `Local.RetryLoad` 仅对封住的初始读取有效，不替换健康store；验证候选文件、处理当前草稿后，
  **先原子保存所有保留队列为暂停**，再发布内存并开放写入。`QueueSending/QueueWait`不清，失败文件/内存保持原样。
  当前草稿与恢复草稿不同则拒绝，两份不覆盖；当前文本可复制后手动清空，再加载原草稿。
- 窄窗Back原先可先隐藏编辑器，绕过后续`hasSel`草稿检查。现在隐藏前必须成功保存，
  存储失败仍留在原编辑器；持久化绑定selected键，不因暂时列表导航丢目标。
- 隔离损坏文件、目录型不可读、消失文件、冲突草稿、修复后权限不允许原子写、重试成功与重启均实际检查。
  三源/会话本地状态按键恢复，全部队列暂停，未知marker/pin/另一来源草稿保持；fixture只GET+WS-ticket，零发送/新建。
  1240/640/520×460、中文、路径剪贴板、键盘重试与短窗footer检查，截图已查看，验证进程已清理。
- 定向store/app恢复及composer/bookmark相关回归通过，build/diff通过，EN/ZH各413键一致，
  证据 `docs/evidence/local-state-recovery/`。初次Back隐藏与banner高度问题已局部修正并复验。
- 限制：这是初始读失败与显式重读保护，不是已打开文件的外部修改监视器，也不保证强杀进程/硬件失败时保存；
  本机文件需要用户自己修复或还原，Roost 不虚构备份。未按全套旧测试或真实服务兼容性声明。

## 持续批次 9：跨会话本地草稿入口

- 侧栏“草稿”与Ctrl/Cmd+Shift+D打开本地总览；现有“有草稿”仍是运行时会话列表筛选，
  新入口补足停用/移除来源、暂时不在runtime列表中的草稿。只读取 Roost 自有`local.json`和当前editor，
  按来源/会话确定性排序，支持本机文本/来源/会话筛选，不虚构draft更新时间、不建全文索引。
- 列表区分已存/当前未存/未列出；完整纯文本详情可滚动、选择与精确复制。
  sourceID/sessionID在来源名之前，避免同名或长名掩盖身份。标题/Done和操作固定，520×460长草稿仍可读到最后。
- 打开只接受client当前列表中的精确key，先保护当前草稿，再选中并读history；缺失目标解释可复制/移除，
  无自动重建、切通道、重连或发送。模态阻挡背景Enter/Ctrl+Enter，Escape详情→列表→关闭。
- 移除需确认、绑定展示时的完整text与stored draft，观察到变化即永久stale；失败原状态不动。
  原子保存只清Draft，成功后才同步清同key的当前editor；Queue/Paused/Sending/Wait/Failed/pin均保留，另一来源同ID不受影响。
- 封住的损坏store显示“仅显示当前编辑内容”，不把无法读取冒称0条草稿；可复制内存文本、跳转既有恢复说明，
  移除禁用；恢复仍必须显式修复/重读，保留未知队列暂停语义。
- 隔离26草稿/同名H-J/disabled-D/missing/removed来源、60行保空白复制、20项滚动、失败落盘/取消/确认移除、
  当前草稿失败切换、重启与损坏store恢复均验证。中文/宽窄/键盘/末行滚动截图已查看；
  fixture仅GET和WS-ticket，零send/create/approval/control。
- 定向app/store相关测试、build/diff通过；EN/ZH各439键。证据`docs/evidence/local-drafts/`。
  修正源码中的身份展示顺序/错误计数暗示与两个脚本Label猜测；同时纠正前批文档误写的i18n数量414→实际413。
- 限制：过滤/详情选择仅窗口状态；打开目标基于现有client快照，不保证服务端ID租约或来源已恢复。
  不把排队消息混为草稿，不新增草稿同步/自动备份/外部文件watcher，不承诺强退保住仅内存草稿。

## 持续批次 10：跨会话本地队列总览

- 原队列只在当前已列出的会话里可见，来源停用/移除后保留内容难以找到。新增侧栏底部“队列”和
  Ctrl/Cmd+Shift+O，按来源/会话列出全部本地保留消息，含缺失目标，显示当前投递/暂停/未知状态与数量。
  支持本机文本/来源/会话筛选，草稿独立，不虚构更新时间或投递回执；空QueueWait不作为排队消息列出。
- 查看不暂停、不恢复投递；无批量恢复或全局取回。可明确暂停某个目标后续队列，原子保存只改QueuePaused，
  不清Sending/Wait、不取消在途请求。打开只选中现有client中精确key并读history，先保护当前草稿；
  缺失目标不新建、不重连、不换通道。来源缓存存在仍不等于服务在线/身份租约。
- 复用单项队列详情，额外绑定本次总览实例；保留完整queue快照、index/text、active-send和永久stale保护。
  支持完整原文复制与确认单项移除，不能把任意来源消息取回到背景选中草稿；原会话详情仍保留空草稿才能取回。
  删非队首不清未知标记，删队首后暂停后续；写失败保留原消息/草稿。复制改用可返回错误接口，失败不假称成功。
- 初次将队列塞到顶部挤短Search，实际截图发现后移到底部设置同一行，不新增竖向负担。
  详情剩余高度独立scroll、动作固定，确认时去重复警告，发送中明确提示正在发送且禁移除；完结后旧详情仍stale。
- 隔离23队列/28消息、同名H-J、disabled-D、removed及18额外归档项；60行逐字剪贴板、末行滚动、失败暂停/移除、
  同文不同位置、当前草稿保护、原详情取回、重启与损坏store恢复通过。中文/1240/640/520×460截图已查看。
  两次明确的隔离拒绝prompt用于验证在途暂停（第二次6秒延迟捕获Sending+Paused+Wait），每次只一次agent.prompt；
  无重试/回退/新建/审批/终端控制，其他fixture仅只读与WS-ticket。验证环境已清理。
- 定向app/store相关测试、build/diff通过；EN/ZH各456键，证据`docs/evidence/queue-overview/`。
  Take it back脚本Label猜错和一次restart socket尚未监听均修正观察，不冒充产品错误或真实服务兼容。
- 限制：非投递回执日志/批量恢复/跨设备同步，不保证取消、恰好一次或来源ID租约。
  未测全历史套件、真实服务、多平台、剪贴板拒绝注入或超大本地消息列表性能。

## 持续批次 11：会话访问后退/前进

- 新`conversationTrail`只保留本窗口最多64个来源+会话key；连续重复选择不加步，后退后新访问截断forward分支，
  后退/前进自身不重复append。所有成功`open`入口（sidebar、搜索、待处理、草稿/队列打开等）自然参与，
  不保存搜索结果/单条消息级历史，不写runtime时间或新活动记录。
- 标题栏←/→、窄窗列表顶栏和View菜单可操作；Linux/Windows Alt+左右，macOS Cmd+方括号，
  不拦截macOS Option+左右编辑。模态/设置中不可穿透导航。标题元信息新增sourceID前缀，同名来源在窄窗也可辨别。
- 使用既有`open`草稿落盘与loadSeq保护：保存失败不移动目标、cursor或分支；缺失目标说明并留在原处，
  不跳过/同名替代/重连/新建，不安装迟到跳转。重现后必须再次点击。只在client快照可找到目标时导航，
  不冒充runtime身份租约。侧栏筛选保持，已打开辅助shell仅隐藏不终止。
- 窄窗返回列表前补存阅读位置，避免hasSel=false后遗漏保存；复用既有ScrollID/Follow恢复，不承诺每次访问的精确像素位置。
  实际观察首行ID1及中间ID7返回可见，搜索H/10的延迟读取不会在返回J后重跳，跨组待处理也能返回。
- 隔离H/J同名同ID、T临时消失重现、草稿落盘失败、branch/dedupe、模态守卫、重启清window trail、
  宽窄中文与键盘通过；所有草稿和unknown queue保留，fixture只有GET/WS-ticket/agent.list/read，零写操作。
  脚本标签/虚拟列表/已分支后期望目标误判均记录与修正。证据`docs/evidence/conversation-history/`，截图已查看。
- 定向app相关测试、build/diff通过，EN/ZH各459键；验证进程清理。
  限制：访问栈只在窗口内，当前只实测Linux键盘；其他平台/真实runtime/完整旧测试未覆盖，未扩大书签ID保证。

## 持续批次 12：明确搜索范围与覆盖边界

- 全局搜索新增指定来源与“仅会话信息”，独立于sidebar筛选；来源按ID显示和选择，包含已保存但停用的来源，
  不按同名合并。只搜索缓存信息时不调用正文Search，匹配标题/path/agent/来源名及source/session ID；
  不等于停止正常连接轮询/Watch或不联网模式。打开结果仍按既有路径读取history。
- 复用Client.Search的source参数与60条限制；disabled/offline/不支持/已移除的指定范围不回退All。
  显示当前连接且实现Searcher的来源数与总数，不将其当请求成功或历史全覆盖。无可搜索来源时区别
  “缓存信息无匹配”与“正文不可用”，空查询提示也改为当前范围，不虚称所有来源所有历史。
- scope/mode变化cancel+seq，完成时校验client/open/seq/source/mode；保留即时metadata结果、按source/session/type/event
  多命中去重、追加时键盘选择不跳、缺ID真实文本降级等既有路径，不重做1b4109d已交付功能。
- 搜索失败不再直接回显provider错误原文/URL，使用保留结果且可能不完整的安全说明，可在原scope重试。
  palette真正Modal，短窗高度有界，固定控件与错误说明、结果独立填剩余空间，520×460末项仍键盘可选。
- H/J使用两个独立fixture核对请求数：J-only仅J查询，metadata模式换query/source均无正文请求；
  H迟到、切metadata、关闭/重开均不串范围。H返回私密marker错误时J结果保留且marker/URL不展示。
  disabled与readonly、H离线缓存/恢复、24来源下拉末项、EN/ZH/宽窄/键盘、partial error末项精确ID10已观察。
  三份草稿及unknown queue不变，所有请求仅GET/WS-ticket。
- 定向app测试、build/diff通过，EN/ZH各465键；截图已查看，证据`docs/evidence/search-scope/`，进程清理。
  初始fixture source名未写settings与脚本role/Label/原生Select焦点误判均记录并纠正；disabled空态措辞已修正。
- 限制：scope是当前面板状态，关闭后重开All/正文模式；未增加并发增量搜索、pagination/全文索引，
  仍沿用Client.Search逐源查询和总deadline，不保证完整覆盖、真实服务或跨平台兼容。

## 持续批次 13：慢来源隔离与增量搜索结果

- 新`Client.SearchProgress`只编排已有Searcher：同一client最多4个在途adapter调用，结果逐来源回填；
  query取消、client关闭会取消等待并终止回调，不合作的adapter保留槽位到返回，不能靠反复查询无限加I/O。
  原`Search`聚合接口保留来源排序、partial结果+joined error；先复制hits再加source前缀，不改adapter自有切片。
- palette沿用client/open/seq/source/mode守卫，增量批次追加并对已有行去重，不重排键盘选择。
  显示已结束来源数（含失败，并非成功率或全历史覆盖）；可停止并保留已有结果，再按同一范围重试。
  停止是中性状态，不伪装无匹配；部分错误不清可用结果、不展示provider原文。
- 隔离H延迟4秒、J约0.080秒显示正文，H到达后已选J不变；未完成时可打开J/message10。
  EN/ZH宽窄、键盘停止后仍可打开已收结果，早失败+慢成功、20秒总deadline保留部分结果、重试去重、
  metadata/scope变更取消均观察；草稿和unknown queue不变，仅GET/WS-ticket，无投递/审批/新建。
- client定向race、app/client相关测试、build/diff通过，EN/ZH各469键；截图已查看，证据`docs/evidence/search-progress/`。
- 限制：4个不合作慢源仍可占满槽位；新client独立限流，不承诺进程级或服务端取消。正文按完成顺序追加，
  仍为每源60条/总20秒，不增加分页/全文索引或真实服务兼容性保证。

## 持续批次 14：跨会话本地书签总览

- `Bookmarks.All`提供独立副本；新总览包含disabled/removed/未列出目标，不要求先找到原会话。
  按SavedAt倒序、身份稳定平局排序；本机literal筛选摘要/当前标题/来源名及source/session/event，
  不调用正文搜索、不把旧摘要当全文或身份。侧栏footer ☆、View菜单及会话书签内“全部”入口，
  无当前会话时原Ctrl/Cmd+Shift+B直接打开总览，保留原有当前会话快捷路径。
- 总览查看绑定精确来源/会话/ID与本次面板；只有显式Open才读取原会话，并先保存当前草稿。
  未列出禁打开，不create/reconnect/同名替代；读取完成仍须新Go，关闭/切换不装迟到跳转。
  Go沿用Hermes唯一真实ID校验，缺ID但相同摘要仍拒绝。可回当前会话全部书签。
- 单引用移除明确确认，仅改bookmarks.json；失败保持文件/列表，旧panel/mode/event动作无效。
  损坏文件显示无法读取，不冒称0条已存；未新增自动恢复覆盖。筛选/查看保草稿与unknown queue。
- 隔离22条含同ID跨源/禁用/移除/缺失，长列表末项键盘、长中文摘要、保存失败、1.4秒延迟读、
  关闭后迟到、缺ID刷新、新Go、21条重启与无来源读取、腐坏文件、宽窄EN/ZH均观察；只有GET/WS-ticket。
  首轮发现Cancel翻译key缺失，已改用已有settings.cancel并重建观察；脚本猜label与测试fixture配置错误已记录。
- 定向app/store测试、bookmarks store及library app范围race、build/diff通过，EN/ZH各482键；
  截图已查看，证据`docs/evidence/bookmark-library/`。未新增全文索引、bulk操作、远端协议或跨设备同步，
  未声明真实runtime/跨平台/超大库性能。下一批继续其他实际使用路径，不以单组完成停止。

## 持续批次 15：快捷键与导航可发现性

- F1、侧栏标题?、设置工具栏?及View菜单打开可筛选的本地指南。分导航/阅读搜索/编辑退出，
  同时显示键位与焦点条件；Linux/Windows用Ctrl/Alt箭头，macOS用Cmd/方括号，不抢Option编辑习惯。
  filter仅本机匹配文案/键位，重开清空，不是服务端搜索或快捷键重绑定。
- 只允许明确Open导航：搜索、草稿、队列、书签、分组、待处理、后退前进、设置和会话find。
  发送/换行/搜索Enter/数字选会话等为说明，不提供执行按钮；filter Enter不执行，Tab到Open后Enter才导航。
  指南是真模态，send/后台快捷键与本应用菜单回调守卫；已有轮询/在途请求和已启用队列调度不因打开指南暂停。
- 设置中可查说明，但导航按钮禁用并解释，保留未存表单；无selection/find、无trail和缺失target都有原因。
  旧panel/改变的screen或新modal再次核对，顶层切换/重连清旧指南。后退前进复用草稿保存与精确身份路径。
- 隔离EN/ZH、1240/520×460、F1/Tab/Enter/Escape、最后条目scroll、无匹配、重启、未选会话、
  未存草稿阻Back、设置表单保留、按钮导航与原快捷键并存通过；没有误发送/新建/审批，unknown queue不变。
  原生首版全宽Open过于抢眼，改紧凑右侧按钮；测试filter多命中与脚本label假设修正有记录。
- 新6项定向测试、guide-only race、相关回归、build/diff通过，EN/ZH各518键；证据`docs/evidence/shortcut-guide/`，
  截图已查看。不声明真实服务、多平台原生键位/菜单、IME或全历史suite验收。

## 持续批次 16：来源隔离的会话本地标题

- 会话右键及F1指南新增本地标题编辑器：明确source/session、运行时原名与本地名称；单行最多64个Unicode码点，
  空值恢复运行时标题，reset只改输入，显式Save才落盘。Enter输入不发送/保存，Tab到Save后Enter可用。
- 标题作为`SessionLocal.Title`保存在 Roost 自身local.json。`SetTitle`在原子持久化同一锁内比较原值，
  写失败不发布、冲突不覆盖；观察冲突后panel永久stale，重新打开才产生新意图。坏文件沿用seal与显式恢复。
  不调用服务端rename，不改core Session.Title/source/session/Updated、Needs优先或pin顺序。
- 统一显示到sidebar/header（本地标题标记）、search命中、草稿/队列/书签/分组入口；标题复制与通知body也复用。
  sidebar/global metadata仍同时匹配运行时标题和本地名；来源消失后本地库存继续显示已存名称，不猜替代目标。
- 隔离同名H/J同ID、未选行右键不换目标、重启、中文64字/65字失败、保存故障、reset取消/保存、
  元信息搜索/原名搜索、本地库存、来源移除、坏local文件禁Save、恢复原fixture后重启及editor undo均观察。
  三份草稿与unknown queue/pin保持，仅GET/WS-ticket。脚本label/坐标偏移/启动就绪纠正如实记录。
- 新store/view/app定向及相关回归、title-only race、build/diff通过；EN/ZH各528键，截图已查看，
  证据`docs/evidence/local-titles/`。旧严格reader可能拒绝新title字段，不承诺降级兼容；不实现runtime rename/同步，
  不宣称真实服务、多平台通知/剪贴板、IME或全历史suite验收。

## 持续批次 17：已加载正文查找范围与大小写

- Ctrl/Cmd+F增加全部已加载条目/用户消息/助手消息/工具与推理，以及区分大小写。literal匹配历史text/title/tool名，
  单条出现多次只计一个条目；默认大小写不敏感、全部范围。正式历史与临时preview仍分离，不额外发Search/Transcript。
  常规轮询及历史刷新继续，不把查找宣传成离线模式或暂停队列。
- 改范围/大小写只重算，不滚动或展开；清当前marker及pending结果定位，新Enter才导航。关闭/换会话/全局结果重置默认，
  保留精确ID优先与缺ID文本降级、快照刷新按ID保选择。工具名也可定位，工具/推理只有显式步进时展开。
- 选项使用原生有界Select/Checkbox，第二紧凑行；发现Select无障碍值是数字，已改成本地化名称。计数改为条目而非消息，
  EN避免单数grammar，F1说明同步。EN/ZH各534键。520×460带暂停queue时正文区较小，实测可滚到命中，未重做composer。
- 4个新定向test+相关回归、find-only race/build/diff通过；隔离H/J混合历史、大小写/中文/Unicode、literal正则字符、
  工具名、Enter/反向循环、popup/Escape、跨源同ID、semantic精确ID、延迟读后换范围取消jump、503保缓存、modal禁后台提交。
  三份草稿/本地标题/pin/unknown queue均保留，只有GET/WS-ticket。实际截图已读，证据`docs/evidence/find-options/`。
- 不做regex/whole-word/逐次出现高亮、locale完整case-fold、额外历史分页或全文index；未验真实runtime、多平台/IME、
  超大历史性能或全旧suite。脚本label、虚拟列表和resize旧ref纠正与真实无障碍修复分开记录。

## 持续批次 18：显式专注阅读布局

- 针对短窗正文被查找/queue/composer挤压，增加composer“阅读”、Ctrl/Cmd+Shift+L、View菜单及F1入口。
  先持久化当前草稿，失败不隐藏/不换目标；坏local文件拒进入。原生Hidden保留editor buffer/undo与内存answer holders，
  不销毁再造输入器。隐藏期间send/interrupt/answer额外守卫，恢复不自动聚焦或提交。
- 固定简洁摘要保留草稿、实时待回答数、队列数及sending/uncertain-paused/paused/wait/armed状态。
  明示只改布局、已有请求与队列继续；不dispatch/pause/resume/cancel。隐藏旧resume确认后不会迟到恢复确认。
- 新目标/回列表/成功重连/本地恢复回普通布局；同一目标保持，失败切换不改变布局；settings与modal守卫。
  Escape分层退find/overlay后再退阅读；terminal视图先返回。模式不持久化、不改正式历史/preview边界。
- 5个新定向tests及相关composer/find/guide/navigation/queue/draft/recovery、focus-only race/build/diff通过，EN/ZH549键。
  私有H/J中英短窗/宽窗、40行原文和undo、保存目录故障、同ID跨源、active focus重启、离线缓存、F1/keyboard均观察。
  实际短窗正文list高度从40增至205；新clarify/approval在收起时更新摘要，已输入回答恢复保留，cancel减少计数不自动展开。
- 隔离fixture新增可选append-only ws_frames（仅验证服务端来帧）；所有client WS仍记录，最终零WS response/零runtime mutation。
  三份草稿/本地名/pin/unknown queue不变。截图实际read；`docs/evidence/reading-focus/`含失败headless通知栈及修正说明。
- headless未禁通知导致首测无event-loop挂起，已改fixture禁notify并限时重跑；无进展120秒保守扣除。未做真实平台通知、
  多平台/IME/full-suite或真实自动queue投递验收；focus不是暂停服务/队列，也不保证强退保内存回答。

## 持续批次 19：跨来源待回答请求总览

- 侧栏请求数（保留下一待处理箭头）、View菜单、F1及专注阅读摘要打开只读总览，按已有source/request身份隔离。
  筛选仅当前client已收到的prompt/类型/身份/缓存显示名，支持缺失原会话；不声称全来源完整、不发额外Search/历史读取。
- Review保留深拷贝snapshot，观察到结束/变化后永久stale，关panel或换detail的旧动作无效；新Review才新意图。
  详情只显示请求说明及静态选项，不展示已输入回答/秘密，不提供审批/忽略/bulk操作。
- Open精确核原source/session与草稿持久化，失败保panel/editor/target；成功回原会话并恢复回复区，再由用户回答。
  不自动定位具体question/focus/回答，不自动reconnect/create/同名替代；offline缓存请求诚实标注。
- 真Modal守背景send/stop/answer/navigation，Escape详情→列表→关闭，filter Enter无动作；正常poll/in-flight/armed queue继续。
  标题、退出、身份和主要动作固定，列表/长说明独立滚动，Review由全宽改紧凑右对齐。
- 6个新定向tests及相关回归、request-only race/build/diff通过，EN/ZH568键。隔离H/J同ID、17请求、长approval末尾、
  secret prompt-only、unlisted、保存失败/显式重试、变化/取消/回原文仍stale、typed answer保留但不可搜、离线及无来源空态均验。
  中英宽窗/520×460截图实际read；最终零runtime mutation/零client WS response/零provider Search，三draft/title/pin/unknown queue不变。
- `docs/evidence/pending-requests/`记录实现、原生证据和脚本纠正。复用已有fixture ws_frames，未改core/adapter/transport/storage格式。
  无真实approval/自动queue投递、多平台/IME/full-suite或超大请求列表验收；只是已收到请求的导航目录，不是完整server inbox或身份lease。

## 持续批次 20：从请求总览精确回到原请求卡片

- 补齐批次19“只回会话，还需在多个问题中找”的路径：成功Open后创建复制Ask的一帧reveal意图，
  精确source/session/完整snapshot匹配才对原card执行ScrollIntoView(Start)，不聚焦input、不填回答、不审批。
- View入口捕获指针，结束只消费同一意图；本帧晚些时候新建的Open留给下一帧。变化/消失/隐藏也消费，
  不装history callback/timer，不迟到跳转；切目标/面板/settings/reconnect丢弃旧意图。先有草稿保存与stale guard。
- 3个新定向test及相关Requests/focus/composer/find/navigation/guide、request+reveal-only race/build/diff通过。
  EN/ZH568键不增字段格式；只更新Open hint。原生中英520×460/1240×820、同ID跨源、最后请求、长approval标题、
  同会话/专注阅读回原card、typed answer保留不聚焦、手动滚开后history/请求更新不拉回均验。
- 2200ms受控history delay时已知请求约0.055秒可见；新Review才定位变更后的请求。小窗长card并非全卡可见，
  单独wheel后实际回答按钮可见；恢复回复区缩小正文，保留message9锚点后单独滚动读到其正文，不承诺整消息/像素不变。
- 真实截图read，`docs/evidence/request-reveal/`含脚本同名按钮/未ready和错fixture query纠正。
  最终零runtime mutation/WS response/provider Search，三draft/title/pin/unknown queue不变，进程清理。
  无adapter/core/transport变更；不是request lease/迟到重定位/auto-answer，未验真实服务、多平台/IME/full-suite或大列表。

## 持续批次 21：回答表单版本绑定与迟到结果保护

- 发现原answer只核source/request ID，同ID内容替换可把旧holder带给新问题，旧成功callback也会无条件AskDone。
  新answerForm深拷贝完整Ask；观察变化后永久stale（含timestamp/session/kind/choices），保旧prompt+旧input只读，
  choice/Answer禁用，秘密保持mask。旧普通input可原生选择复制，不自动导出；Cancel保留。
- 明确Review→确认丢弃旧输入后，按最新exact snapshot新建空表单及editor identity/undo，停止当前帧继续构造旧holder；
  显式Review一帧定位新标题、不focus/submit。原summary/overview不展示回答，Open不暗自丢旧input。
- app再核selected/modal/focus/stale，client AnswerCurrent在既有adapter入口前核snapshot/closed/context/连接/cap。
  CompleteAnswer锁内比较后复用原notice路径，仅清仍匹配请求；旧form/client/result不清新输入，排队的旧AskDone遇现存同ID
  保留并保守stale。已有在途不能撤销，busy时不能换表单。错误改安全未确认说明，先核runtime再决定重试。
- 3 client+5 app新tests及相关回归、answer-only client/app race/build/diff通过；并发替换/完成100轮、迟到success/error、
  same-text回归、queued notice、modal/secret/source/session/confirmation/readonly/空holder均覆盖。EN/ZH575键。
- 原生EN宽窗、ZH520×460：同ID H/J不同回答、变化只读+精确copy、旧输入稳定widget ID、Cancel、确认新ID/空值/Undo不复活、
  hidden update、mask/restart/cancel重发/长prompt滚动。局部修正Review紧凑、新标题从头可读；关键截图read。
- 仅一次明确私有fixture J/shared clarify回答，exact branch值，单条WS result后J消失/H保留；无H/秘密回答、额外写RPC或重试。
  三draft/title/pin/unknown queue原字段保留，answers/forms不落盘，零Search，进程清理。`docs/evidence/answer-forms/`。
- 仅保护已观察的local snapshot，不能保证检查后runtime不变或提供wire原子身份；未改core/adapter/transport，未验真实服务、
  多平台/IME/full-suite。timestamp改变保守要求重看；真实cancel/reconnect/exit仍清内存回答，非安全擦除或持久回答备份。

## 持续批次 22：自由文本问题多行编辑与明确提交

- 原clarify单行输入改为有界TextArea，普通Enter/Shift+Enter换行，Answer或Ctrl/Cmd+Enter才提交；所有问题需非空，
  多题选项不自动回答，单题choice与秘密输入语义不变。保留缩进、空行和尾换行，trim仅判空。
- 键盘提交取原生editor最新文本，避免末次输入尚未binding时漏字；原snapshot/owner/target/modal/focus/busy guards继续有效。
  未填齐只保留当前字段，不dispatch；stale旧多行输入可复制、不能提交，明确替换后为空且Undo不复活旧值。
- 原生1–6行/120px及窗口比例上限，长文本内部滚动，待回答外层独立滚动；焦点提示与F1说明中英同步，EN/ZH578键。
  回答仅内存，不进入草稿/请求总览/持久化。跨宽窄布局保留原文，不承诺native widget ID/undo跨breakpoint不变。
- 3个新定向tests及answer/request/reveal/focus/composer/guide关联回归、editor+answer-form-only race/build/diff通过。
  私有EN宽窗/520×460、ZH宽窄：40行精确copy/当前布局Undo、hide/show、H/J同ID、换行/混合modifier/incomplete拒提交，
  stale只读与空replacement、30行中文末尾、F1说明、外层wheel后末尾Answer完整可见；关键截图实际read。
- 恰好一次明确私有fixture H/shared Ctrl+Enter，exact plan/notes/choice包含最后刚输入的FINAL；J同ID输入保留且零回答。
  除该WS result外零runtime写、零Search；三份draft/title/pin/unknown queue字段不变，进程已清理。
- `docs/evidence/clarify-editor/`记录初始test modifier别名/label焦点修正、跨布局ID断言失败和首次未真正滚到动作的探测。
  失败不计为通过；最终wheel图而非accessibility存在证明可见。不验真实runtime、多平台/IME、full-suite或跨布局Undo。
- 下一合理路径：缩短已收到多问题的处理导航，检查原请求卡片身份/焦点与可用动作的发现性；不加入批量审批或新协议。

## 持续批次 23：原会话多个请求的直接导航

- 多请求会话回复区增加紧凑“跳到请求”原生菜单，避免经全局总览再找当前请求；零/单请求不加入口。
  展示类型/请求ID/标题，snapshot深拷贝、时间+ID稳定排序，只读当前已收到asks，不带typed answer/secret、不持久化。
- 菜单一次打开冻结条目，变化/结束即禁用且永久stale，恢复同文也需重开；新到达不挤动当前选择。
  client/精确source-session/当前snapshot/modal/focus/terminal guards后复用单帧reveal，不聚焦/提交/替换旧表单。
  源离线仍可定位保留card，原回答能力禁用；不声称请求仍在server pending，不触发history/Search/retry。
- 菜单宽高有界、长标题两行截断，原生Home/End/上下/Enter/Escape；label含身份/标题/禁用原因，description含实时计数。
  当前草稿、答案、queue/调度与正文reading state不变；小窗仍独立滚原card，不承诺全卡可见。
- 4个新tests及request/reveal/clarify/answer-form/focus/composer/guide回归、jump+reveal-only race/build/diff通过，EN/ZH583键。
  中英1240×820/520×460原生首末/重复定位、14本会话请求、同ID跨源、source/session排除、旧答案保留、stale/cancel/new、
  long中文title、F1/modal/focus、offline禁答均观察；实际截图read，零runtime写/WS回答/Search，三draft/title/pin/unknown queue不变。
- 修复初版MenuBase item构造后Key导致选中能定位却菜单不关闭；移除后用冻结顺序保身份，加关闭断言并重跑窗口。
  另补可访问label中的title/变化解释和count description；脚本的旧resize ref、猜question/offline文案及过早重开分别纠正。
- `docs/evidence/request-jump/`保留失败证据及限制，owned进程清理。离线后额外all-cancel未观察到，不冒充native零请求验收；
  零请求入口隐藏由unit、单请求由native覆盖。未改core/adapter/protocol，未验真实runtime、多平台/IME/full-suite或超大请求列表。
- 后续转回列表组织路径：检查“只看置顶”与现有来源/分组/草稿筛选组合，保持下一待处理跨筛选可达。

## 持续批次 24：会话列表只看置顶

- 既有置顶排序补上Pinned only/只看置顶筛选，与draft同一行，稳定checkbox key，不新增常驻行。
  按已有view.Row.Pinned作本机过滤，source/group/status/query/draft取交集，不改selected/composer/runtime/order。
- 空结果保原会话与草稿；Clear清条件、不unpin；nextNeeds仍跨来源/组/置顶可达且清筛选。
  短窗折叠的active count计入pin，收起不失效；pin持久化，filter仍窗口状态，重启复位。
- 3个新tests覆盖跨源同ID/组合/Needs优先/empty/reset、Space原生切换/短窗count/nextNeeds、成功pin与失败unpin保持结果。
  相关group/title/navigation/composer/requests/view回归、pin-filter-only race/build/diff通过，EN/ZH584键。
- 原生H/J中英1240×820/520×460：两pin仅一份draft，source+group+draft+pin无匹配保H editor，query、clear、nextNeeds到未pin请求，
  restart保pin不保filter，Space、折叠3条件数与末J行实际wheel可见。三份draft/title/pin/unknown queue语义值不变，零runtime写/WS回答/Search。
- `docs/evidence/pinned-filter/`记录native unpin未完成（不冒充覆盖，成功/失败路径有unit），脚本猜Label/Select焦点/Unicode修正。
  额外筛选展开时短窗列表视口很小，收起+独立wheel后的末行截图才是可见证据。J空draft由既有omitempty省略，不是文本丢失。
  owned进程已清理；无新增store格式/core/adapter/协议，不做full-suite/真实runtime/多平台验收。
- 后续继续列表恢复路径：让已生效筛选更易发现/一键清除，尤其结果非空但当前会话被筛掉的情况；不自动改选中项。

## 持续批次 25：生效筛选的可见状态与直接清除

- source/group/query/status/draft/pin任一条件生效都显示匹配数/本地已列数和唯一Clear，不再只有空结果才可清除。
  短窗与More filters同行，不增计数行；宽窗active才出现。计数使用一份groups投影，折叠bucket仍计匹配，非server全量/可见row数。
- 精确selected仍listed但不匹配时说明当前会话在筛选之外；不改选中、不替用户展开/恢复目标，未列/回列表不误标filtered。
  Clear复用原reset，不write、不换target、不改pin/queue/草稿/正文reading，不展开用户主动折叠的bucket。
- 首测暴露动态插入summary兄弟节点使checkbox Space失焦；改固定key单一Column/Hidden包裹，使query和后续控件保持身份。
  4个新tests覆盖六条件/空白query/计数/同ID/折叠/未列、local写失败时Clear、query连续键入/Undo、compact翻译；pin回归重过。
- 中英1240×820/520×460/1240×460隔离native：非空/零结果直接Clear、current notice、query nativeID/focus/Undo、bucket折叠计数、
  source+group+pin+draft、短窗折叠单Clear、重启、故障目录下clear保输入目标。截图实际read；EN/ZH587键，相关tests/race/build/diff通过。
- `docs/evidence/filter-status/`；最终零runtime写/WS回答/Search，三session原draft/title/pin/unknown queue语义值不变，进程清理。
  expanded短窗仍需收起条件留列表空间；未改core/adapter/store格式，不做fullsuite/真实runtime/多平台或完整source覆盖承诺。
- 下一批检查暂停队列条目的直接编辑路径：避免为修改一条尚未投递的文字而取回替换当前草稿，仍不触发自动恢复或重发。

## 用户追加批次：窄屏设置与 Android 竖屏预览

- 修复固定232-DIP左栏挤压手机表单：<720可用DIP单栏、Sources/返回内容，宽窗双栏。稳定key+Hidden保未保存name/address/auth及hide/show Undo；同分类/当前来源只返回，不重载。只布局不持久化、重连或扫描。
- 高级类型改窄屏Select；字段/导航/来源动作最小44DIP，来源行56；共享小窗会话页移除重复safe-area扣除。未重做所有app触摸控件。
- 5个新tests和相关回归、settings-only race/build/diff通过；EN/ZH六尺寸布局观察。最终测试用e2e空allowlist；一次旧入口测试误走默认最小发现，已记录并隔离重跑，不冒充全程零接触。
- 私有Android15模拟器同签名覆盖安装`.2`，全宽表单、Sources往返、软键盘确认输入保留、kind实际选择、滑动后44-DIP保存/测试及空地址校验观察，截图实际read。
- `docs/evidence/settings-mobile/`保留失败：横屏树已变但渲染仍旧尺寸，竖回也不能保证恢复；预览建议锁竖屏。冷启动发生过ANR后恢复，未归咎为已证明的唯一外因；不宣称完整手机/IME/后台/真实服务验收。
- 桌面辅助shell依赖隔离已独立交付`45c4ce2`；未升级mygo/改adapter契约。`.2`仍含未提交queue editor，不等于该批完成。下一批收好暂停队列编辑的最后审计/证据，继续范围内迭代。

## 持续批次 26：暂停队列条目直接编辑

- 无需取回替换会话草稿，在当前会话/全本地队列的详情直接编辑指定项；来源已不可用也可纯本地保存。全队列须paused且无draining/Sending/Wait/Failed/FailErr，tail不能绕过不确定head。
- store锁内比较完整ordered snapshot与index，精确空白/有效非blank UTF-8，只改目标项，atomic失败保旧内存。app绑定owner/editor，观察改变或unsafe永久stale；取消需discard确认，新editor不继承旧Undo，Enter/Ctrl+Enter不保存/发送。
- 最终审查补通知回调/外部深链接绕过modal清输入的缺口：直接导航/reconnect前阻止，说明先save/discard，不积压重放；Search深链接也不启动请求。正常polling不暂停。临时编辑不承诺app退出持久化。
- 3个store+5个app tests、相关回归、edit-only race/build/diff通过，EN/ZH600键。隔离双源宽窄中英窗口覆盖重复index、失败retry、unknown/unpaused禁、removed local、长多行copy/Undo/discard和重启；最终原生三种second-instance link保editor，Save后无迟到跳转。
- `docs/evidence/queue-edit/`：完整私有RPC零runtime写/WS payload/Search；原draft/title/pin/uncertain markers不变，仅明确编辑项改变，armed unavailable不被暗pause。actual截图read、owned进程清理。未验真实OS通知、真机/完整IME或fullsuite。
- APK`.2`含较早queue草稿版本，缺最终外部导航保护；另构建`.3`覆盖更新，手机设置布局不再改动，横屏/冷启动限制继续有效。
- 后续检查本地草稿/队列入口在空列表、筛选排除当前会话及离线状态下的可达性；不改变投递调度或runtime身份。

## 持续批次 27：本地草稿/队列筛选上下文与直接清除

- 草稿与队列筛选增加匹配/全库存数和单一Clear；队列heading不再随query缩成局部数。保持whole-queue匹配，消息数明确为匹配队列“内含”，不误称逐条命中/屏上可见数。
- 每帧一份全量本地投影后纯筛选，当前composer仍权威；stable Hidden summary保query/list身份。Clear只清窗口query，不写入、不换目标、不改sidebar filter/queue调度；detail返回保query。
- 真正空库存和无匹配分别说明；sealed草稿只说明当前编辑、queue仍unreadable，不给虚假0/0完整库存。
- 4组新tests、相关回归、inventory-only race/build/diff通过，EN/ZH605键。source-free私有HOME/XDG、空discovery allowlist、EN宽/ZH窄窗口覆盖partial/zero/clear/Undo/detail返回/失败写路径；sealed EN窄窗不误报空。完整local.json语义值不变，owned进程清理。
- `docs/evidence/local-inventory-filter/`保留诊断纠正、ListState DeepEqual测试错误、猜错All drafts label与resize未settle截图限制；只把实际read的settled图作可见证据。无runtime/Android/IME/fullsuite/大库存性能保证；本批不在已分享`.3`里。
- 后续继续检查只读库存与运行时不可用状态的恢复路径，优先减少需要先换会话才能查看本地保留内容的步骤，维持身份和投递隔离。

## 持续批次 28：A+B 台账遗留与仓库健康（R21–R25）

本批起接入 `docs/ledger/` 台账：一轮一文件、父提交与证据路径明确。此前批次 1–27 的记录
保持原样不改写，作为当时状态的存档。

- **R21 composer 焦点环**（`87194c3`）：R17 记下的已知缺陷是「mygo 不给 `kindInput` 画环，
  composer 只有 1px 光标」。改为编辑器自绘（`DrawOver` + `p.FocusRing`），沿用 R17 的
  双向环带门：聚焦 dark/light 各 3652 像素、未聚焦 0；鼠标点入不点亮（`:focus-visible`
  语义）；阅读布局隐藏时不画。父提交上为红。
- **R19 缺项补齐**（`ad8efac`）：结轮时「审批卡换行」不可观测（夹具文案恰好一行）。
  新增 `fake.World.LongAsk()` 三段落夹具与 `TestAskCardWrapsLongCopy`，1240/640 各判行数、
  卡内宽、阅读列、省略号、末句。有牙证明：把说明改成 `MaxLines(1)` 后旧门仍全绿、新门双宽红。
- **R22 CI 门禁起点更正**（`890e088`）：原先「截图门禁不在 CI」的结论**不成立**——`ci.yml`
  自 `3989d3d` 就有 `window` job 跑 `TestShots`。实补三个真缺口：`-count=1` 防缓存
  （实测不加则第二次 `(cached)`）、断言 ≥24 张 PNG 真的写出、手机设置截图进 CI、
  `upload-artifact` 加 `if: always()` 并传日志。
- **R23 D0 源码级检查重建**（`86288e4`）：`PRINCIPLES.md` 链接的 `internal/d0` 在 mygo 重写时
  被删，文档却继续宣称有门。重建 8 条可运行判据（扫描器自检、规则 1/2/4×2/5/10、覆盖率守卫），
  顺带删掉 herdrtui 的 `var _ = exec.Command` 与空 `os/exec` 导入——规则 10 抓出的真实违规。
  8 类违规注入全部为红。
- **R24 文档与仓库卫生**（`6b6438f`）：README 计数 80 → 实测值、架构图补 `internal/discovery`
  与 `internal/d0`、`roostd` hub 段落改写（中继与手机配对不在本二进制里）、12 处死链改指
  `docs/legacy/`；删 `cmd/_tt.go`、`rmdir cmd/roostd` 与 `internal/hub` 空壳；删除 21 个已合并
  `iter/*` 分支（本地+远端）与 10 个 `/tmp` worktree，清单记入 `HYGIENE.md`。
- **R25 需求池并入与 R4-P1 定案**（`8e1db33`）：需求池/未验/流程并入 `POOL.md`；R4-P1 定为
  「可滚动即可」，并写成三条硬门（G0 记录仍准确、G1 控件真的滚进视野、G2 最小窗口全部可见）。

## 持续批次 29：队列与状态的真实缺陷（R26–R32）

本批全部来自「文案说 A、实际是 B」或「一次点击被当成两次」这类可核对的具体缺陷。

- **R26 队列三种投递状态**（`e8f778c`）：`queueReason` 用
  `case a.draining[k] || st.QueueSending:` 把「本进程正在发」与「上一进程留下的标记」并成
  「Sending the first message now…」。`draining` 只在内存，标记却写盘且只有拿到结果才清，
  于是进程在两者之间退出后，窗口永久宣称正在发送。新增 `queueDeliveryOf()` 八态枚举，
  遗留标记改为「投递结果未确认，已暂停自动发送」。不改 store 格式与发送语义。
- **R27 专注摘要与双语键**（`f110b73`）：`focusQueueState` 同样把「确定失败」并进「未确认」，
  拆出 `readingFocus.failed`；并发现 4 条 palette 文案只有英文、靠回落显示英文句子而无人察觉，
  补齐后加双语键一致性门（键集合相同、无空串、回落顺序）。
- **R28 失败队首的重试**（`2f75f30`）：文案承诺「Retry sends this message again」，但失败队列上
  只有「Take it back」与被禁用的「Resume…」，而 resume 在失败时拒绝是有意的。新增
  `retryFailedHead`/`startRetry`：单条重发、标记先写盘、成功只出队一条且保持暂停；
  UI 加二次确认，失败状态不再并列不可用的 Resume。
- **R29 工具行书签**（`8b581c9`）：Hermes `role=tool` 行也是同一种存储行、ID 就是行号，却被
  「只认消息行」一刀切拒掉。放开到 `EventMessage`+`EventTool`，仍要求规范正整数 ID；
  `foldedRow` 把「可点开的一行」与星标改成兄弟节点——实测嵌套时星标不进无障碍树且点击会
  连带展开/收起。
- **R30 确认绑定会话与队首**（`4befbd5`）：resume/retry 确认是窗口上的裸 bool，在 A 队列打开
  确认后切到 B，确认仍开着并直接解除 B 的暂停（探测：`B paused: true → false`）。改为
  `queueConfirmState{kind, key, head}` + `open(k, head)`。
- **R31 数据竞争清零**（`a266d59`）：`go test ./internal/app -race` 报 135 处。根因是 `update()`
  在无窗口时直接在 worker 上执行回调，而整个视图测试套件都在无窗口的 `ui.Tester` 里跑。
  改为排队 + `View()` 构帧前 drain，测试轮询辅助 `waitTickOf(a)` 每 tick drain。135 → 0，
  并加进 CI（仅 Linux）。过程中三处被「同步投递」掩盖的行为按意图修正并记录。
- **R32 停止只发一次**（`8079c30`）：停止按钮由运行时 working 状态驱动，状态要等中断落地才变；
  真实运行时秒级，在这段时间按钮仍可点，第二次 Ctrl+C 落在 pane 已开始收尾之后。
  新增 `interrupting` 按会话标记，在途时按钮改为「正在停止…」并禁用。用阻塞到放行的夹具复现：
  连按三次 → 运行时被要求停止 3 次。

## 持续批次 30：让「对代码的声称」与代码同源（R33–R36）

R26–R32 修的是代码行为；这四轮修的是**关于代码的说法**——它们同样是可核对的断言。

- **R33 消息表只留有人读的 key**（`b40c61d`）：R27 的双语键门只比键集合、不看有没有人读，
  于是 623 条里沉淀 24 条无人引用（上一版头部/空态的措辞）。删除 23 条（键数 → 601），
  9 条同状态短形式保留并逐条写明理由。新门识别 `S("k")`、字面量直传、`"prefix." + x`、
  `S(key + "Hint")` 四种引用形状。自查记录：第一版门禁把 `source.authHint`/
  `source.deniedHint` 误判为死键并删除（它们由 `S(key + "Hint")` 读），恢复后补上拼接后缀
  形状并写下这次误判。
- **R34 README 测试计数实测**（`8721e52`）：该数字曾写 80 而实测 364（R24 修过），随后又漂到
  304 而实测 341。新门从源码统计顶层测试函数与包数，与 README 那句比对；子测试数只校验
  量级（漂得最快）。对照：写回 304 → 红。
- **R35 截图场景数与 expectation 一一对应**（`33ba054`）：`TestShots` 的 24 个场景若有一行
  没写 expectation，图会被写但不被判——正是 R19 之前 22 张只 `t.Logf` 的状态。新门要求
  双向一一对应，并校验 README 与 ACCEPTANCE 的张数。加进来第一件事就抓到 README 计数过期。
- **R36 文档点名的测试必须真的存在**（`11ebc9b`）：R34 在 PRINCIPLES 里写了一个边写边编的
  测试名。新门要求 README 与 `docs/**.md` 中反引号包裹的测试名都能在源码找到。这条门三次
  抓到我：编造的名字、因加测试而过期的计数、以及台账里把不存在的名字放进反引号当反例。

## 本批的验证方式（与批次 1–27 的差别）

早期批次以「隔离 fixture + 原生窗口观察 + 截图」为主；批次 28–30 的门全部可以在
无窗口、无显示、无 GPU 下运行：

```sh
go build ./... && go vet ./... && go test ./...
go test -race -count=1 ./internal/app        # R31 起进 CI（仅 Linux）
ROOST_SHOTS=/tmp/shots go test ./internal/app -run TestShots
```

门槛口径也有变化：早期强调「每张图人眼看过」，现在改为「语义行 + 几何门 + 场景对应关系」
三层可判的条件；人眼看图只在设计新场景时使用。原因是 24 张图的人眼复核无法每轮重做，而
判据可以。

**仍未验**（与早期一致，不因本批变绿而改变）：真实 `hc serve` / 真实 Hermes 多版本 /
Herdr 真实停止延迟、Android 横屏渲染与冷启动 ANR、多平台原生键位与 IME、`Copy` 拒绝注入。
这些记录在 `docs/ledger/POOL.md`。
