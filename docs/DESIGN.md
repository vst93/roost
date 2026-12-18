# roost · 视觉规范（液态玻璃 · 一块大面 + 悬浮层）

> 2026-12 重写（第二次）。上一版写的是「macOS Vibrancy：三层灰、一层材质、零装饰」，
> 它的问题不是不好看，是**大部分平台看不到**：材质只在有窗口材质的平台上画，而
> composer、十二个对话框、背板模糊全都跟着那个开关走，于是 Linux 和 Win11 22H2 之前
> 的用户拿到的是整窗一块不透明灰。这一版描述**现在真正画出来的东西**，每一条都有
> 代码或测试对应。
>
> 目标：一块大面板，上面浮着少数几片玻璃。层次靠留白、明度差和材质，不靠线。

## 1. 抄什么 / 不抄什么

抄（Liquid Glass，`plugins/glass` 的 shader 实现，全平台一致）：
- **玻璃只在浮起来的东西上**：composer、对话框、弹出菜单、悬浮标题栏。它采样的是
  本帧画在它下面的内容，所以正文从它下面滑过时会被磨砂，而不是被切断。
- **一个强调色**：系统蓝，只给选中、链接、主行动，不做大面积填充。
- **标题用衬线**，正文用系统无衬线，等宽只给代码与路径。
- **桌面密度**：会话行高 48、字级 11–17；导航留白优先于把目录和 agent 挤进每一行。

不抄：
- 侧栏透镜用低对比度的主题色叠层和边缘高光。布局用留白和明度分区，浮层用柔和投影分层。
- 层级不靠阴影堆叠：行、卡片、列表没有阴影。只有**浮层**有，因为它真的浮在上面。
- 不做超过 20 的圆角。

## 2. 令牌（`internal/app/theme.go`，深色为默认，浅色同名换值）

| token | dark | light | 用途 |
|---|---|---|---|
| `Bg` | `#1c1c1e` | `#ffffff` | 编辑区、深色代码块、降低透明度时的侧栏 |
| `Panel` | `#2c2c2e` | `#f5f5f7` | 整窗共享底色 |
| `Elevated` | `#3a3a3c` | `#ebebef` | 最亮层：tabBar、卡片、按钮底 |
| `Hover` | `#3d3d3f` | `#e6e6e8` | 行 hover（白 8% 合成后的实色） |
| `Selected` | `#263c54` | `#c3d8f2` | 选中行（系统蓝 18% 合成后的实色） |
| `Hairline` | `#45454a` | `#d8d8dd` | 终端分栏与少量控件边缘 |
| `Stroke` | `rgba(255,255,255,.10)` | `rgba(0,0,0,.08)` | 对话框外沿；也是 `theme.Border`（输入框、下拉、步进器） |
| `Text` | `#f2f2f4` | `#111114` | 正文 |
| `Text2` | `#c4c4c6` | `#4f4f56` | 次级（元信息） |
| `Text3` | `#bbbcc2` | `#4a4a52` | 三级（占位符、工具行） |
| `Accent` | `#3d9dff` | `#0058b0` | **图形用蓝**：焦点环、1px 标记、勾选 |
| `AccentFill` | `#0072e5` | `#0058b0` | 主行动底色（白字 4.63:1） |
| `AccentHover` | `#0064ca` | `#004d99` | 主行动 hover 底色（白字 5.71:1） |
| `AccentText` | `#8fc6ff` | `#004d99` | 蓝字 |
| `OnAccent` | `#ffffff` | `#ffffff` | 主行动上的字 |
| `Working` | `#ffb340` | `#6f4700` | 干活中：状态点 + 「answering …」 |
| `Blocked` | `#ffa39b` | `#94140d` | 等你：状态点 + 失败句 |
| `Done` | `#4be07a` | `#1a522d` | 完成：状态点 + 「answered …」 |
| `Unknown` | `#9a9aa3` | `#565660` | 未知/空闲：只填 6pt 点 |
| `Bubble` | `#3a3a3c` | `#ebebef` | 自己的消息：抬起的表面（= 最亮层） |
| `Code` | `#1c1c1e` | `#ffffff` | 代码块：压进页面（= 最深处） |

**对比度按材质算**，不是按单一底色算，并且**含材质本身**。写句子的颜色（正文、次级、
三级、三个状态色、蓝字）在**七层表面**上都 ≥ 4.5:1：`Bg`、`Panel`、`Elevated`、行 hover、
18% 蓝选中行，以及侧栏透镜在 `Panel` 上的两端叠色。`Unknown` 状态点和强调色图形按 ≥3:1。`AccentFill` 与 `AccentHover` 上的文字按 ≥4.5:1。
门禁：`internal/app/theme_contrast_test.go`。

**圆角**：`RadiusPanel` 20（composer、对话框、悬浮标题栏）／`RadiusCard` 14（卡片、
代码块、消息气泡）／`RadiusControl` 10（按钮、输入、行）／`RadiusPill` 999（所有
胶囊：状态标签、工具栏按钮、toast、chip）。6px 的角配 48px 的行，视觉上就是方块
挖了个缺口；10 是「还是一行，但角不再是眼睛落脚的地方」的位置。
**间距**：`Space4/8/12/16/24/32`，所有空隙取其一。
**字号**：正文与控件 11–15（`FontLabel` 11、`FontCode` 13、`FontBodySm` 13、
`FontInput` 14、`FontBody` 15）；衬线展示档 24/32/40（`FontTitle`/`FontHeading`/
`FontDisplay`），**只用在空态面板**——那是窗口里唯一的展示级表面（没有数据、
没有控件，一句话加一个动作），按可用宽度取档：≥1100 用 40，宽窗 32，
≥760 用 24，再窄用 `FontSubhead` 17。正文与控件仍守桌面密度。
**字体**：正文系统无衬线（`SansUI`，空串即平台默认）；`SerifDisplay`（Georgia 系）
给空态标题与窗口标识「roost」；等宽只给代码、路径、工具行。
**字距**：展示衬线用 `Tracking(size)` = −0.01em（按字号换算成 DIPs，因为 em 随
字号变）；12pt 的分区标题用 `TrackingLabel(size)` = +0.02em。二者都不写在调用点，
免得每个调用点各算一遍。
**动效**：`MotionDuration` 120ms（hover、选中、焦点——行要在指针还在的时候到位）、
`MotionQuick` 100ms（工具行展开，开在刚点它的指针底下）、`MotionOverlay` 180ms
（浮层出现；没有离场动画，见第 4 节）。浮层使用 `OverlayScale` = 2% 的缩放。切换会话时同一块底色在会话行间滑动，由绘制回调更新位置。问答跳转平滑滚动正文，手势可以中断。
手机导航手势的位移另算。Reduce Motion 由 `motionFor` 返回负时长（不是 0：mygo 把
0 读成默认 200ms，正好相反）。

## 3. 布局

```
┌──────────────┬───────────────────────────────────────────┐
│ 品牌 / 模块切换    │ ╭─ 悬浮玻璃条 46 ──────────────────╮  │
│ 搜索（当前列表）   │ ╰───────────────────────────────────╯  │
│ 标题 / 来源 / 工具 │  transcript（阅读列 720，从 y=0 开始， │
│ 会话行 48          │  正文从玻璃条下面滑过并淡出）               │
│              │  正文从玻璃条下面滑过并淡出）               │
│              │                                           │
│              │ ╭─ composer（圆角 20，玻璃，边距 16）────╮  │
│              │ ╰───────────────────────────────────────╯  │
└──────────────┴───────────────────────────────────────────┘
```
- 顶栏集成 Hermes / Herdr 切换（有已连接的 Pi / Codex / Claude / DSH 来源时提供「历史」）。下一行是当前模块的搜索框与主要动作：搜索框占满剩余宽度，新建、提醒和筛选按钮紧跟在右侧，统一使用同尺寸玻璃图标；清除按钮预留固定槽位，输入时不会改变宽度或让列表跳动。再下一行只保留来源范围（左）和筛选后的计数（右），原先固定的「会话／工作区／历史」模块描述已移除，侧栏缩窄时不再出现省略号。桌面端设置按钮悬浮在左下角，带独立的液态玻璃底和柔和投影，悬停向上展开玻璃快捷设置（跟随系统、浅色、深色、中英文），点击进入完整设置；底部连接状态和演示标记为它留出左侧缩进，不会重叠。筛选面板按当前模块组织，条件即时生效；来源与筛选菜单悬浮于列表上方，开合不改变列表高度。
- **三个模块的筛选面不同**，因为三个列表装的是不同的东西：Hermes 是会话（状态、发起方、草稿／置顶、分组按状态）；herdr 是终端窗格（窗格类型、运行时顺序、分组按工作区／窗格类型／状态）；历史是只读档案（工具与项目分组，无状态、无草稿、无发起方）。面板由 `sidebarSurfaceFor` 一张表生成，控件不可能落在该模块无法回答的条件上；侧栏不再重复固定模块描述，计数只在筛选后出现在来源行右侧，形式是「命中/总数」。
- **群聊是第二种容器，不是会话**：Hermes 运行时把群聊存在自己的日志里（`groups.*`），有自己的成员、序列号和 id，不是 `/api/sessions` 的一行。所以侧栏在会话列表之上、同一个 inventory 内给它一个独立段「群聊 N」，行内容是 room 名 + `N 个智能体` + 活跃态（`driver_status.member_activity` 的 status 与 tool）。点行正文显示 `groups.log`，复用 transcript 渲染，成员回复在正文上方标出发言者（`Event.Speaker`，来自 `message.member` 的 actor profile）——一个日志里有几个声音，不标就变成同一个 agent 自说自话。房间没有草稿、没有状态、没有置顶，所以**群聊段不受会话筛选影响**，也不进标题计数：筛选面板没有一条条件 room 能满足。实时更新走 `groups.changed` 事件（250ms 合帧重读一次 `groups.list` + `groups.state`），不轮询；老 gateway 回 `-32601` 时群聊段整段不出现，不当错误。`groups.context` 是写方法，读房间上下文一律取 `groups.state` 的 `context` 字段。门禁 `TestGatewayWithoutGroupsDrawsNoRoomSection`、`TestRoomRowOpensTheLogAsTheTranscript`、`TestGroupsChangedReReadsRoomsAndKeepsTheListKeys`。
- 面板头部固定标题与一行说明（当前模块的列表是什么），中段条件独立滚动，底部「草稿与分组工具」和「重置」固定可见；短窗口不会把出口挤到折叠线以下。说明在窄面板里省略为单行加 Tooltip。
- **筛选是视图状态，不是通知**：没有横幅、没有清除按钮，条件的效果长在拥有它的控件上——计数进标题，条件数进筛选按钮。标题只在筛选生效时显示「命中 / 总数」，分子是这一屏能看到的行，分母是来源说自己有多少条（`adapter.ListReporter`；来源不报数时回落到本窗口实际持有的行数，绝不编造），两者用不同深浅的墨色区分。未筛选时标题不带数字：分组计数已经加得出总数，再印一遍就是同一个数字说两次。门禁 `TestUnfilteredHeadingShowsNoCount`、`TestFilteredHeadingCountsOnce`、`TestSidebarCountIsTheSourceTotalNotThePageLength`。
- 桌面侧栏默认宽 320，可在 260–480 之间拖动侧栏右缘调整（正文至少保留 520；窗口窄于 880 时切换单栏，不显示拖动手柄），宽度持久化到设置；拖动时显示默认宽度 320 的虚线和标签，松手后消失；拖到基准线 8 点以内会吸附到默认宽度（基准线变实线、标签填充强调色），离开该范围即释放。设置新增「侧栏」页，可调整 Hermes / Herdr / History 的显示顺序与显隐（至少保留一个）；隐藏的模块不建立连接、不轮询、不扫描历史文件。会话行高 48；顶栏只有品牌和模块切换（仅剩一个可见模块时切换直接隐藏），搜索与新建/提醒/筛选共用第二行，来源范围与计数共用第三行，设置按钮悬浮在左下角，不占用列表行高。
- 桌面侧栏和正文共用整窗 `Panel` 底色。侧栏透镜四周留 4 点。会话列表的滚动滑块宽 3 点。
- 会话标题与动作分别悬浮，留白可直接点选、滚动正文。普通阅读时正文从窗口顶端开始滚动，经过短渐隐进入标题栏。查找、存储或加载提示，以及开启「降低透明度」时，内容从标题栏下方开始。
- herdr 侧栏按来源、工作区和 tab 顺序组织现有窗格。每行固定两行：第一行是自定义标签／终端标题（没有时回落到目录名）；第二行左侧先标出类型（Agent 用厂商图标和名称，终端用终端图标），随后是工作区（仅平铺／按类型分组时显示）、分支、目录名，以及草稿／置顶／只读／未读等标志；状态灯固定在行最右侧。过长字段省略并保留 Tooltip，侧栏缩窄时仍能读清标题和分支。普通 shell 打开整块终端详情，agent 在抬头切换「对话／终端」。桌面用 MyGo Ghostty 组件渲染 ANSI 彩色屏幕；终端选中内容默认复制到剪贴板，可在设置中关闭，内边距也可调整。右侧用同一片玻璃承托终端正文和操作，原生终端的默认背景透出玻璃底色。右上角用居中线性图标提供聚焦输入、复制和刷新。手机和仅支持单行提交的来源把输入留在玻璃底部。对话重新显示时保留原来的阅读位置和编辑状态。
- 阅读列 `max-width` 720。正文和输入框共用阅读列的宽度和中心线；查找是靠右固定宽度和高度的玻璃模块，不改变阅读列宽度。搜索目标行用淡黄色强调，匹配文字使用黄色底色。窗口窄于 880 时切到单栏（`narrowWidth`）。
- 手机（ios/android）在底部多一条 tabBar（52）：三个线性图标（列表 / 对话 / 齿轮），
  画在 16 点网格上、按 22px 渲染（`TouchTarget/2`，见 `ICONS.md`），不带文字；
  可访问名与 Tooltip 仍是词；并启用左缘滑动返回。
- 门禁：`internal/app/desktop_layout_test.go`（1240×820 与 640×820 无横向溢出、
  320/46/48 令牌真被画出、窄窗保持同密度）。

## 4. 组件

**会话行（高 48，左右外边距 Space12，内边距 Space16）**
- 第一行独占整行，显示标题 13，超长时单行省略。
- 第二行把来源标签和一份更新时间放在一起，本地用中性色，远端用淡蓝色。近期活动用相对时间，较早的用日期，悬停可看完整时间。草稿、置顶、只读和状态标记按需显示。
- 完整会话身份可在无障碍名称和右键菜单查看。正文抬头只显示会话标题、状态和路径或来源名称。
- hover → 行内 wash（白/黑 8%）；选中 → `Selected`，**整块淡蓝底**。不做左侧 2px 竖条、不做
  描边指示器、不做任何「侧边竖线选中标记」：一行同时有底色和边缘标记是把同一件事
  说两遍，而且每一行都长出一根脊柱。门禁 `TestSelectedRowIsOneFilledBlock` 读这一行
  左右两端的像素——竖条会在那里露馅。
- **分组标题与会话行同宽**：都是侧栏减 `paneInset` 与 `Space12` 两道边距、`RadiusControl`
  圆角的块。分组标题曾经是全宽行，hover 时底色一路画到窗口边缘，看起来像横跨面板的一道
  横杠而不是指针下的一行。门禁 `TestSidebarSectionHoverStaysInsideTheLens`（读像素）与
  `TestSidebarHeadingAndRowShareOneInset`（读几何）。
- **分组标题挂在行的外面，不是一行**。这一条推翻了三版实现，值得写清它错在哪：
  第一版标题和行走同一个左缘，于是它只是「又一条左边缘」；第二版加了箭头和计数，
  名字落到 x=46，比它管辖的行标题（x=28）**还要靠右 18 点**——括号跑到了被括住的东西
  右边，整列看起来参差不齐，怎么调内边距都救不回来。
  现在的规则是两条边，都有理由：
  - **左缘交错**：标题块从 `Space8` 起，名字 x=20；行标题在 `Space16`，x=28。标题退在
    行的外面 8 点，读起来是「行挂在这道括号下」，而不是「同一列里的另一行」。
    8 点是能看见的最小一档；4 点和渲染误差分不开，等于没有。
  - **右缘对齐**：计数 12 常规 `Text3` 停在行元信息的同一列（都到 x=292），
    箭头 10 放在计数**左侧**。两个右对齐的列差 10 点，眼睛不用提醒就会发现。
  块高 `SectionHeaderHeight`（28，手机上仍受 `TouchTarget` 兜底），上下内边距为 0，
  标题与计数都设 16 点固定行高，文本在块内垂直居中。名字 12 `Semibold` `Text2`。
  分隔靠**标题外层的 `MarginTop`（`Space12`，首组不加）**，不靠内边距——
  内边距会把呼吸塞进标题自己身上，让它离上一组和下一组一样远，两边都不属于。
  折叠箭头只在折叠、hover 或聚焦时出现（`Opacity`，保留占位，所以计数不会横跳）：
  名字说明这一节是什么，箭头说明能对它做什么。
  所有分组共用 `sectionHeading` 一处实现：状态桶、工作区、历史工具、群聊段。
  门禁 `TestSectionHeadingHangsOutsideItsRows`、`TestTheHerdrListHoldsWorkspaces`、
  `TestSectionHeadingSeparatesGroups`、`TestSectionHeadingIsShorterThanARow`。
- **材质下静止态不画底**，否则整行会盖住玻璃。

**悬浮标题栏（高 46）**
- 左侧玻璃承托导航、标题、状态与路径。标题、状态和短路径共用一行：标题占弹性空间，路径按可用宽度省略；完整路径通过 Tooltip 保留。左侧身份块和右侧操作组使用同一高度。标题区域支持拖动窗口。问答导航覆盖在阅读内容右侧，不为自己预留列宽，只绘制轻量横杠并用平滑标记表示当前位置。
- 右侧动作共用一片胶囊玻璃。每个图标都有独立的居中点击区域、键盘焦点和悬停提示，桌面为 34×34，手机为 44×44。
- 两组之间的间隙允许操作下方正文。未选择会话时，阅读面板留给空态提示。

**transcript 块**
- 用户消息气泡右对齐，最长可占正文列宽的 80%。用户消息、助手回复和实时回复预览共用原生 Markdown 渲染。表格可横向滚动，代码块可复制。命令错误以等宽文本保留缩进和换行，长日志默认折叠，支持查看和复制。
- 每条用户提问开启一轮。宽度达到 520 点时，右侧用短刻度表示附近轮次。较长的蓝色标记随阅读位置滑到当前轮次。点击计数打开完整提问列表。更窄时从标题栏进入。点击刻度会平滑滚动正文，连续点击可以改变目标，手动滚动可以中断。开启“减少动态效果”时立即定位。
- 工具行：等宽 11.5 `Text2`，折叠后一行；展开是 `RadiusCard` 的代码块，
  右上角复制图标。展开时只淡入，不位移。
- 正文**每处都必须向令牌要字号**，回落平台默认会出现「元信息比正文大」。

**composer（单片玻璃）**
- 输入区与待处理操作沿用正文列宽，上限 720。透明编辑区和发送动作共用一片玻璃。编辑器从单行随草稿增长，超过高度限制时内部滚动。对话尾部预留与输入浮层等高的滚动空间。
- 离开对话底部时，「回到最新」浮在底部操作区上方。按钮随底部操作区的实际高度调整位置，正文可以滚过两个半透明控件的下方。开启降低透明度时，正文在浮层上方结束。
- 编辑器占满上方可用宽度，停止和发送动作汇集在右下角。左下角汇集模型、Agent、运行状态和草稿标记。空间不足时省略较长的模型信息，悬停可查看全文。`Enter` 和 `Shift+Enter` 换行，`Ctrl/⌘+Enter` 将草稿提交给当前 Agent。未确认送达时保留草稿。编辑器和按钮提供提示，快捷键帮助也保留换行说明。草稿保存失败时显示独立的恢复操作。
- 「上下文」显示来源报告的占用比例，点开可查看容量、最近报告的回复用量、模型、推理强度和工作目录。来源未上报窗口容量时，显示可用的会话信息和缺失说明。
- 标题栏、分段轨道、查找条和浮层通过 MyGo 在已绘制的画面上计算折射和边缘高光。输入区和弹层采用各自的着色强度。组内普通控件用轻量着色区分悬停、按下和选中状态，主操作用强调色。系统启用「降低透明度」时采用不透明底色，动画遵守「减少动态效果」。参考 [Liquid Glass UI 的布局指南](https://liquidglass.onemorethink.dev/docs/layout)。

**设置**
- 设置使用共用的顶部栏，默认打开外观页。桌面左侧显示外观、终端、Roost Relay 和来源类别，右侧内容列宽最多 644 点；宽窗的来源页在左侧列出已保存来源并固定提供添加动作，右侧是编辑区，窄窗则分为列表页和详情页。外观包含主题、语言、阅读宽度和通知，终端与 Relay 各有独立页面。Relay 页面显示监听地址（可应用新地址）、可复制的令牌和共享来源列表；远端来源只列出可远端接入的类型，选择 SSH 或 Relay 后才显示对应字段，分组页面随发现结果、访问状态和连接状态更新。宽窗设置项使用标签与控件并排的行，窄窗切换为顶部导航，并在空间不足时将控件移到标签下方。切换设置页会保留来源表单和撤销记录。来源字段上限为 480 点，连接测试、保存和结果固定在编辑区底部。

**空态 / 错误**
- 居中 `nest` 图标（32）、标题 14.5/600 `Text2`、说明 12.5 `Text3`、
  然后一个明确动作。错误用 `alert` 图标，`Blocked` 色写一句失败原因，不加红底。

**浮层（圆角 20，紧凑菜单圆角 14）**
- 对话框、弹出看板、下拉菜单和提示都使用本帧画面作为玻璃背板。对话框提高着色强度，紧凑菜单保留更多透光。边缘高光由材质绘制，浮层共用一层偏移投影。
- 看板中的搜索图标与编辑器共用一层底色。草稿、队列和待处理列表用行距和分隔线组织。系统菜单采用平台样式。会话提示浮在编辑区上方。
- 出现方式：从 `Pose{Scale: 0.98, Fade: 1}` 长到原位，180ms。**不是 Transition 的
  `Enter`**——`Enter` 只在「元素出现在上一帧已存在的父节点里」时触发，而对话框是从零
  建起来的（遮罩、背板、面板同一帧），所以 `Enter` 从来不 fire，十二个对话框一直是无
  动画直接蹦出来。见 `AnimatePose` 的用法。
- **没有离场动画**。mygo 的 Exit 同样要求「父节点还在」，对话框关闭时整棵子树一起消失，
  拿不到那一帧。本文件不写「离场快 1/4」这种代码里没有的话。
- **Reduce Motion 下不 pose，而不是 pose 一个负时长**。`motion()` 返回负值是
  `Transition` 的约定（负 = 不要过渡）；`Animation` 正相反——`AnimatePose` 对负 Duration
  **panic**，而 0 是 spring，也就是动画。第一版把 `motion(c, MotionOverlay)` 直接传进去，
  于是开了 Reduce Motion 的用户打开任何一个对话框都会让窗口崩掉。门禁
  `TestDialogsOpenUnderReduceMotion` 把十二个对话框在两种偏好下各开一遍，并在打开状态下
  翻转偏好。
- 浮层共用 `floatingSurface` 进行绘制。打开的菜单会保留键盘焦点、当前选项与手机触控尺寸。

**图标（`internal/app/icons/`）**
- 16 点画布、线宽 1.5、圆端圆角、单色 `currentColor`、无渐变无滤镜。
- 纯图标按钮**必须有 `Label`**：图标对读屏是装饰，没有名字的按钮等于没有名字。
- 规范与理由见仓库根 `ICONS.md`；门禁 `internal/app/icons_test.go`。

## 5. 材质落地（mygo）

> **这一节以 [`docs/GLASS.md`](GLASS.md) 为准。** 那份文档是冻结的液态玻璃基线：
> 四层材质、各自的 tint/rim/折射、侧栏透镜、阴影与圆角。要改材质，先改 GLASS.md。
> 门禁 `internal/app/glass_baseline_test.go` 固定了其中的数值。

- 窗口根节点统一绘制一块背景（`conversationCanvas()`），侧栏与对话区共用。侧栏用半透明色层和边缘高光塑造透镜。
- 对话框和悬浮控件使用本帧内容作为玻璃背板。
- 开启「降低透明度」时，面板和浮动控件使用不透明底色，对话框关闭整窗模糊。

**对话框背板**由 `overlayBack` 绘制。浅色使用 16 点模糊及 22% 白色遮层，保留页面亮度。深色使用 40 点模糊及 32% 黑色遮层。

### 附件、命令与模型切换

- 输入框上方临时展示附件条：图片缩略图、文件名与大小；点击图片打开放大预览，点击文件交给系统打开，移除按钮在条内。粘贴剪贴板图片、拖入文件或点击「添加文件或图片」都进入同一个 `core.Attachment` 模型；发送时随 prompt 一起提交，失败不会丢失附件。
- 对话记录中的用户/助手消息同样展示附件：图片以可点击的缩略图卡片网格呈现，文件以带类型图标、文件名和大小的卡片呈现；点击图片打开同一预览浮层，Esc 或点击遮罩关闭。历史来源（Claude/Codex/Pi/DSH/Hermes/ACP）解析出的图片与文件块复用这套展示。
- 输入 `/` 在输入框上方弹出命令列表：按名称、别名和描述过滤，↑/↓ 选择，Enter/Tab 补全为规范命令并保留参数空格，Esc 收起。目录由各 Agent 的策划列表与运行时上报目录合并，别名统一归一化。
- 模型行右侧的路线控件打开后除模型/推理强度/上下文信息外，还提供模型列表：Hermes 走 `model.options` + `config.set model`，ACP 走会话配置项/`session/set_model`，终端型 Agent 仍使用其原生 `/model` 命令；切换后会话内热更新，不新建对话。

### 待发送队列（参考 T3 code / orca）

- 回合运行中再次发送进入当前会话队列：每条消息有稳定 ID 与等待/发送中/失败状态；发送中不消失，失败保留原文与附件并显示错误，可重试、立即发送或取回编辑器，不再静默丢失。
- 队列持久化到本机 `local.json`（含附件路径/字节与暂停标记）；异常退出时处于发送中的行恢复为「未确认失败」并暂停队列，避免重复发送。
- 每个会话同一时间只推进一条；成功提交后设置回合闸门，观察到 working→结束（或状态更新/超时兜底）后才自动发送下一条，多会话在后台也会继续排空，不依赖当前打开的会话。
- 停止当前回合会暂停队列并显示「继续队列」；「立即发送」只对所选一条生效。积压超过三条时默认显示最新的三条与「更早的 N 条」，展开后使用限高滚动区；侧栏计数与失败标记包含活动队列。
- 发送请求尚未返回时输入框保持发送锁，避免重复提交；发送结束后的下一轮会排在已启动回合之后。

## 6. 验收（可由测试回答）

1. 三层灰可分辨、每层之间比值 ≥1.05；hover 与选中都不等于所在表面。
2. 所有写句子的颜色在七层表面上 ≥4.5:1（含侧栏透镜的两端叠色）；图形 ≥3:1。
3. 1240×820 与 640×820 的无障碍树里没有节点超出窗口宽度。
4. 桌面侧栏 320、会话行 48、行宽 = 侧栏减两道边距、窄窗同密度。
5. 每个按钮都有可访问名称，且名称不是一个标点。
6. 界面源码里没有任何字符充当图标。
7. reduce-motion 下过渡为负时长（不是 0：mygo 把 0 读成默认 200ms）。
8. 手机：只有 ios/android 有 tabBar、动作 ≥44、左缘右滑回列表、桌面同样拖动不导航。

### 本轮新增的门禁

| 断言 | 测试 |
|---|---|
| composer 在没有窗口材质的平台上也是玻璃 | `TestComposerIsGlassWithOrWithoutAWindowMaterial` |
| 对话框在两条路径上都是玻璃、都不是洞 | `TestOverlaySurfaceIsGlassWithOrWithoutAWindowMaterial`、`TestDialogIsASurfaceEverywhere` |
| 设置页在材质上不透明（曾经整页糊掉） | `TestSettingsIsOpaqueOverTheMaterial` |
| 背板 40pt 模糊真的在模糊（对照裸条纹） | `TestOverlayBackdropBlursWhatIsBehind` |
| 标题栏浮在正文上，正文从 y=0 起滚 | `TestHeaderFloatsOverTheTranscript`、`TestTranscriptStartsUnderTheHeader` |
| 会话行选中态是整块淡蓝，不是左侧竖条 | `TestSelectedRowIsOneFilledBlock` |
| 浮层的 2% 缩放真的作用到画面 | `TestOverlayScalesAsItArrives` |
| 在流里的东西只动颜色；浮层是唯一例外且 ≤5% | `TestMotionIsColourOnlyForThingsInTheFlow` |
| 三个动效时长是具体数字，不是范围 | `TestMotionDurations` |
| 透明编辑器共用同一片玻璃 | `TestComposerEditorSharesItsGlass` |
| 圆角是 20/14/10/999 | `TestPaletteTokensMatchSpec` |

## 2026-11 本地接入管理补充（mygo 实现优先）

沿用当前灰阶/原生控件，不采用本文件旧 Asuka 竖线装饰或旧宽度示例。
（本节及其后各节写的是**行为**约束——谁在什么时候能做什么、什么状态不能伪装成
另一种状态。视觉部分以上面 1–6 节为准；其中「1px 分隔线」「圆角 14」等说法若与本
文件第 2 节的令牌冲突，以第 2 节为准。）
设置默认展示本地服务：类型 → 次要端点 → 探测状态 → 已保存接入状态 → 开启/停用、认证设置。
发现证据和已启用连接健康分开，不用绿色状态点暗示完整服务身份校验。
只需选开关，不把socket/端口输入当首次接入必要步骤；高级手工配置为补充。
520宽度动作行换行，右侧独立滚动，最后一项及高级入口可达。身份ID不缩成易混淆同名标签。

远端配置管理补充：侧栏三个分区的数量仅指已保存来源，不冒充发现总数。
同名来源用ID副标题及可访问名称区分，独立滚动列表保留底部新增入口。
移除/清凭据确认必须上下排布完整说明和操作行，520宽度下不能让正文与按钮争夺窄列。

会话组织补充：Needs you/Working/Recent 是第一层优先级，本地组作为组合筛选与标签，不打乱该顺序。
来源ID置于摘要前部，草稿不能覆盖来源身份；同名来源仍可区分。
组管理弹层绑定打开时的会话，可多选归属；创建/退出固定，组项在内部滚动；短窗口不让筛选占满列表空间。

输入区补充：当前草稿的保存状态放在编辑器工具行，队列/审批在上方有界区域独立滚动；不重复恢复警告。
单行增长必须清除组件默认最小高度；展开只是同一编辑器的高度变化，来源/会话身份不能变。
窄且短窗口优先留住编辑、实际提交动作和错误恢复，编辑器文本内部滚动；离线不是本地草稿只读。

本地状态恢复：未知不等于空。草稿/队列初始读失败显示持久而简短的警告，正文继续可读；恢复说明用独立模态面板。
安全恢复动作固定可见，说明可滚动，短窗列表中的警告放在其布局内，不能把底部设置挤出窗口。
草稿未保存时，返回列表与切换会话具有相同保护，不能用隐藏编辑器绕过保存失败。

本地草稿总览独立于运行时会话筛选：列表显示来源/会话身份、未存或未列出状态及简短摘要，详情再显示完整纯文本。
缺失目标不提供伪“恢复会话”；只禁用打开并解释复制/移除边界。删除确认说明不影响队列。
无法读取存储时只展示当前编辑内容，不使用“0条已存草稿”暗示文件为空。中性复制成功与失败提示使用不同色义。

旧版保存的消息可在快捷键帮助的「恢复的消息」入口查看。
总览按原会话组织恢复的消息，提供单条查看与本地管理。
在途请求优先说明“正在发送”，完成后旧详情明确失效；移除确认只解释本地撤下，不能暗示服务端撤回。

会话访问导航与“返回列表”分开：标题前的左右箭头只访问本窗口会话轨迹，窄窗列表顶栏也提供同一入口。
同名来源切换必须在标题元信息看到sourceID，不依赖侧栏或草稿内容辨认。缺失目标保持当前画面并给原因，
不悄悄跳过历史项或推迟执行。窄窗隐藏正文前先保存既有阅读位置，模态内禁止背景导航。

会话列表搜索是当前列表的搜索，不是居中的全局命令面板：范围跟随当前模块（Hermes / Herdr / History）与已有筛选
（来源、位置、状态等），不搜索其他模块或其他筛选范围。Cmd+K 只把焦点放到侧栏搜索框，不打开浮层。
标题/元数据匹配同步完成，正文匹配按当前范围内的可搜索来源增量追加；结果在侧栏内以单行标题 + 正文片段展示，
不重新排序已有行，也不移动键盘选择。点击结果打开会话并保留查询；正文结果同时打开正文查找定位到消息 ID。
搜索框内 ↑/↓ 选择结果、Enter 打开、Escape 清空查询；最近搜索通过搜索框右侧的历史下拉选择或清除，
下拉选项复用统一的悬停/聚焦/选中玻璃反馈。失败只显示安全的通用说明与重试，不回显 provider 原文；
结果超过单来源索取上限时显示截断提示，已有结果仍可选择。

快捷键指南是“发现与导航”，不是新执行器：按任务类别分组，键位旁解释焦点条件；筛选框Enter不执行。
真正导航需Tab/点击到明确Open。发送与编辑键位只作说明，不把危险动作塞进命令列表。
标题/筛选/退出固定，条目独立滚动；Open用紧凑右侧按钮，避免每条全宽按钮争夺主视觉。
无当前会话/无访问记录/设置中等禁用必须给原因；Settings里的指南不能丢弃原表单。

本地标题编辑必须同时展示来源/会话和运行时原名，不能把本机标签伪装成远端重命名。
空值回落原名；“使用运行时标题”只填空，保存才生效。列表/搜索/本地库存采用同一显示投影，保留身份与活动顺序。
输入器key绑定source/session而不是可变panel内容；长标题只视觉截短，不挤出窄窗来源身份/动作。

正文查找范围与大小写属于临时阅读意图，不改变正文是否显示、不隐式滚动、不保存在local.json。
查找条第二行用有界原生Select与Checkbox，scope同时提供本地化无障碍value（不能暴露enum数字）。
计数按历史条目，不冒充词频；关闭find或外部结果进入时重置，保持来源消息 ID 定位优先且不继承旧局部范围。
短窗有暂停队列时阅读视口密集，仍须能实际滚到命中正文，不能仅以accessibility树存在文本作为可见证据。

短窗的正文/待处理/编辑区争抢空间时，提供显式“专注阅读”，不因resize自动隐藏未存输入。
隐藏前先保存草稿，失败留原编辑器；使用原生Hidden保持buffer/undo及answer holders，隐藏控件不可聚焦/访问/提交。
阅读摘要保留实时待回答和队列状态，明确布局不暂停已有工作；退出不自动把焦点送进可提交的composer。
新窗口/新会话恢复普通布局，避免用户误以为输入功能消失；Escape遵守已存在面板/find优先的层级。

待回答请求总览是“先看，再回原会话处理”的导航目录，不是第二个审批表单。
请求身份始终包含来源/会话/请求ID；静态选项不做成可点击choice，用户输入的answer/secret不带入总览。
列表用轻分隔和紧凑Review，详情说明独立滚动，身份、退出和Open固定；长文本必须验证实际末尾可见。
变化/结束使旧详情不可继续，返回列表重新看；离线保留与已知数不表示完整或最新，空态不宣称所有来源空闲。
Open先保存草稿，再回精确原会话；模式只改导航，不冻结轮询、不暂停已armed队列、不隐式回答。

请求总览“打开会话”成功后，可把既有pending区一次定位到刚查看的完整请求snapshot。
定位从卡片标题开始，不能默认把审批按钮或回答输入框聚焦；只在紧接的可用渲染帧执行，之后用户可自由滚开。
迟到history/请求更新不能拉回。小窗仍允许卡片局部可见并独立滚到回答动作，阅读锚点保持不等于回复区展开后整条正文都在屏内。

回答表单绑定完整请求snapshot而不是只绑定source/request ID。变化时保留旧prompt与旧输入，标“旧请求”并只读，
绝不把旧答案静默带到新问题。更换表单须明确确认丢弃，Cancel保留；新表单从空输入与新的undo身份开始。
Review是紧凑次动作，确认文字说明秘密也被丢弃、不会提交；显式换表单定位新标题，不聚焦答案。
未知回答结果用安全反馈，不回显provider原文；已开始的请求不能由换表单撤销。小窗把banner/旧输入/确认放入原pending滚动区，
实测各段能看见，不宣称全表单同时在屏内。

自由文本澄清使用有界原生TextArea：1–6行，高度上限120px且随短窗收紧；内部长文本与外部待回答区各自滚动。
Enter/Shift+Enter只换行，明确Answer或单Ctrl/Cmd+Enter在所有问题非空后提交；trim仅用于判空，不改payload。
焦点内显示平台键位提示，F1提供只说明、不执行的入口。多题choice先收集，不自动提交；单题choice/秘密输入不变。
请求snapshot/stale/owner/client/目标/modal/busy守卫继续生效。仅内存回答不宣传为持久草稿；宽窄布局保留值，
跨布局breakpoint的原生widget ID和undo连续性不作保证。小窗长卡不强塞所有字段，独立滚动后可到达末尾动作。

同一会话有多个已收到请求时，在pending滚动区外增加紧凑“跳到请求”菜单；零/单请求不占额外一行。
菜单按本次打开的深拷贝snapshot稳定排列（时间、同时间ID），只显示请求类型/ID/截短标题，不读取typed answer/secret。
打开期间变化或结束的项禁用并解释，原文回来不复活；新到达项需重开菜单。触发器计数为实时已知数，不宣称全server inbox。
原生MenuBase承担键盘Home/End/箭头/Enter/Escape和有界滚动；accessible label包含身份/标题/变化说明，description包含计数。
当前client/精确source-session/snapshot及modal/focus守卫后，复用一帧reveal；不focus answer、不换会话、不续看history，
不重置stale表单、不保存/丢弃输入、不改queue。卡片仍独立滚动，小窗不保证整卡同时可见。
MenuBase item构造后不要改Key：内部点击/关闭已使用构造身份。此菜单冻结row顺序，按原身份构建即可。

侧栏“有草稿”与“只看置顶”复选框共用一行，稳定原生控件key，不增加常驻控件行数。
置顶筛选是纯窗口条件，与来源/本地组/状态/文字/草稿取交集，既有Needs优先与组内pin顺序不变。
结果为零不清selected/composer；Clear只清筛选、不是unpin；下一待处理先清条件再走已有草稿安全导航。
短窗附加条件计数包括pin，收起仅隐藏控件、不停条件；展开时列表视口很小，可收起来恢复列表空间并独立滚动。

条件生效时筛选按钮不画任何东西——标题的「命中/总数」已经把条件做了什么说清楚，按钮上再数一遍条件是同一件事的弱化版本；点开它就是设置这些条件的同一张面板，重置也只在面板里，
和空结果里的「清除筛选」一起构成仅有的两个出口。计数基于同一批本地session投影，折叠分区仍计匹配，
不能描述成屏内可见数或server总量。只有hasSel且当前target仍在inventory、却不匹配时，在列表顶部（滚动区内）
出现一行11点次级色陈述句「当前会话不在筛选结果中」：不可点、无图标、无关闭，target回到列表即消失；
unlisted或回列表不套用此解释；结果为空时不出现，因为空状态自带解释和出口，再叠一句就是同一件事说两遍。门禁 `TestExcludedSelectionIsExplainedOnce`、`TestEmptyResultIsExplainedOnce`。
Clear只重置filters/侧栏offset，不切target、写local、展开bucket或滚动正文。
摘要用固定key单一Column，inactive Hidden；不能通过条件插入兄弟节点破坏后续query/checkbox原生身份、焦点和Undo。

### Compact settings

Below 720 available DIPs, show either source navigation or settings content, not a fixed sidebar squeezing a form. Sources is explicit; Back/Escape first returns from navigation to the current form. Preserve the editor ancestry with stable keys and Hidden: layout changes and selecting the current source/category must not clear unsaved fields or trigger discovery/reconnection. Wider settings retain two independent panes. Compact source controls/actions are at least 44 DIPs, source rows 56; kind selection is a native dropdown. Keep the existing grayscale/native look; no animation or decorative redesign. Android rotation rendering remains a separate known limitation, not a passed responsive-layout claim.

### Paused queue editing

Keep queue text editing separate from the conversation composer. The dialog identifies exact source/session and item index, uses a bounded native multiline editor, and exposes one explicit Save to paused queue. Enter is editing, not delivery. Full-queue uncertainty disables editing, including tail items; stale and failed-save messages leave text available. Dirty Cancel/Escape requires explicit discard. Background navigation, notification callbacks and deep links must not destroy the temporary edit; blocked links are not deferred. Do not imply an unsaved edit survives app exit.

### Local inventory queries

Local draft/queue headings retain full inventory context while queries narrow the content. A nonempty query exposes one Clear and matched/total status with stable query/list identity. Queue matches are conversation-level; count messages contained in matching queues, not “individual message hits.” Distinguish genuinely empty, no matches and unreadable local storage. Clear is window-only, not a local-data deletion or delivery action.