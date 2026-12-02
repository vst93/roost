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
- **玻璃只在浮起来的东西上**：composer、对话框、命令面板、悬浮标题栏。它采样的是
  本帧画在它下面的内容，所以正文从它下面滑过时会被磨砂，而不是被切断。
- **一个强调色**：系统蓝，只给选中、链接、主行动，不做大面积填充。
- **标题用衬线**，正文用系统无衬线，等宽只给代码与路径。
- **桌面密度**：行高 44、字级 11–17，不是网页的 16px 起跳。

不抄：
- 不做高饱和光斑、不做渐变、不做彩色发光。
- **不用 1px 描边分区**。全仓库的 `Border(` 调用只剩一处（对话框外沿的 `Stroke`）。
  分隔靠留白和 1 档明度差；真正浮起来的东西靠 `Palette.Elevation` 的柔和投影分层。
- 层级不靠阴影堆叠：行、卡片、列表没有阴影。只有**浮层**有，因为它真的浮在上面。
- 不做超过 20 的圆角。

## 2. 令牌（`internal/app/theme.go`，深色为默认，浅色同名换值）

| token | dark | light | 用途 |
|---|---|---|---|
| `Bg` | `#1c1c1e` | `#ffffff` | 最深处：窗口底、侧栏（无材质时） |
| `Panel` | `#2c2c2e` | `#f5f5f7` | 内容区、列表行 |
| `Elevated` | `#3a3a3c` | `#ebebef` | 最亮层：tabBar、卡片、按钮底 |
| `Hover` | `#3d3d3f` | `#e6e6e8` | 行 hover（白 8% 合成后的实色） |
| `Selected` | `#263c54` | `#c3d8f2` | 选中行（系统蓝 18% 合成后的实色） |
| `Hairline` | `#45454a` | `#d8d8dd` | **仅剩三处真结构缝**：侧栏/内容、终端分栏、设置两栏 |
| `Glass` | `rgba(28,28,30,.80)` | `rgba(245,245,247,.80)` | **只有侧栏**：它采桌面，需要窗口材质 |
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
18% 蓝选中行，以及玻璃的两种极端合成——`rgba(28,28,30,.80)` 压在白桌面上（`#49494b`，
最亮）和压黑桌面上（`#161618`，最暗）。玻璃是 80% 不透明的，人读到的是「材质 + 桌面」，
只测 `Glass` 本身等于什么都没测。`Unknown` 只当 6pt 图形，按 ≥3:1。
图形用蓝按 ≥3:1，因此不是 `#0a84ff` 本身（hover 行上 2.97:1、玻璃上 2.78:1），
而是 `#3d9dff`（最差 3.19:1）；它只画图形，填充按钮另用 `AccentFill`/`AccentHover`，
两者都保证白字 ≥4.5:1。
门禁：`internal/app/theme_contrast_test.go`。

**圆角**：`RadiusPanel` 20（composer、对话框、悬浮标题栏）／`RadiusCard` 14（卡片、
代码块、消息气泡）／`RadiusControl` 10（按钮、输入、行）／`RadiusPill` 999（所有
胶囊：状态标签、工具栏按钮、toast、chip）。6px 的角配 44px 的行，视觉上就是方块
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
字号变）；11pt 的分区标题用 `TrackingLabel(size)` = +0.02em。二者都不写在调用点，
免得每个调用点各算一遍。
**动效**：`MotionDuration` 120ms（hover、选中、焦点——行要在指针还在的时候到位）、
`MotionQuick` 100ms（工具行展开，开在刚点它的指针底下）、`MotionOverlay` 180ms
（浮层出现；没有离场动画，见第 4 节）。**在流里的东西只动颜色**；浮层额外做
`OverlayScale` = 2% 的缩放，这是整个窗口里唯一会动位置的动画，且只给浮层。
手机导航手势的位移另算。Reduce Motion 由 `motionFor` 返回负时长（不是 0：mygo 把
0 读成默认 200ms，正好相反）。

## 3. 布局

```
┌──────────────┬───────────────────────────────────────────┐
│ sidebar 240  │ ╭─ 悬浮玻璃条 52 ───────────────────────╮  │
│ 会话行 44    │ ╰───────────────────────────────────────╯  │
│              │  transcript（阅读列 720，从 y=0 开始，      │
│              │  正文从玻璃条下面滑过并淡出）               │
│              │                                           │
│              │ ╭─ composer（圆角 20，玻璃，边距 16）────╮  │
│              │ ╰───────────────────────────────────────╯  │
└──────────────┴───────────────────────────────────────────┘
```
- 侧栏与内容之间**只有 1px**：材质上是半透明白，不透明表面上是 hairline。
- **只有侧栏浮在窗口材质上**。内容区永远不透明——正文压在壁纸上没法读。
- **标题栏是浮在正文之上的**，不占布局高度：正文从窗口顶端 y=0 开始滚，经过
  `headerEdge` 高的 `glass.ScrollEdge`（Hard）淡进窗口底色，再从玻璃条下面穿过。
  为此 header 是那一列里**在流里的孩子**，内容才是铺满整列的 absolute 层——
  mygo 把在流的孩子排在 absolute 之前，accessibility 树与 Tab 顺序都如此，
  反过来会让 Tab 从正文跳回窗口顶部。
- 阅读列 `max-width` 720，窗口窄于 880 时切到单栏（`narrowWidth`）。
- 手机（ios/android）在底部多一条 tabBar（52）：三个线性图标（列表 / 对话 / 齿轮），
  画在 16 点网格上、按 22px 渲染（`TouchTarget/2`，见 `ICONS.md`），不带文字；
  可访问名与 Tooltip 仍是词；并启用左缘滑动返回。
- 门禁：`internal/app/desktop_layout_test.go`（1240×820 与 640×820 无横向溢出、
  令牌真被画出、窄窗保持同密度）。

## 4. 组件

**会话行（高 44，左右外边距 Space8，内边距 Space12）**
- 第一行：标题 13/600 单行省略 + 右侧相对时间 10 `Text3`。
- 第二行：`目录 · agent` 11 `Text3`，右侧固定标记条（状态点 / failed / 队列 / 未读）。
- 标记条每格**固定宽度**，空着也占位：没有标记的行不能让邻居左右跳。
- hover → `Hover`；选中 → `Selected`，**整块淡蓝底**。不做左侧 2px 竖条、不做
  描边指示器、不做任何「侧边竖线选中标记」：一行同时有底色和边缘标记是把同一件事
  说两遍，而且每一行都长出一根脊柱。门禁 `TestSelectedRowIsOneFilledBlock` 读这一行
  左右两端的像素——竖条会在那里露馅。
- **材质下静止态不画底**，否则整行会盖住玻璃。

**悬浮标题栏（高 52，圆角 20，`glass.Glass`）**
- 左：会话标题 15/600，下面一行「状态胶囊 · `sourceID · cwd`」；右：动作组。
- 动作组是**一整块** `glass.Group`：pane 之间 4pt 间距，玻璃在那里融合成一个外沿，
  不是一个格子一个格子。按钮用 `bareIconSquare`——主题的 `Button` 会给每个按钮画
  Surface 底色和描边，四个并排就是四个矩形压在玻璃上，group 永远融不起来。
- 桌面 34×34，手机 44×44。
- 玻璃**带 `Tint`**（`pal.Panel` 82%）：不压色的话磨砂会把上一段正文留在标题背后
  当鬼影，15pt 的字压不住。压了之后折边与高光还在，正文不透。
- 底下 `headerEdge` 高的 `glass.ScrollEdge`（**soft**，不是 Hard），正文在那里淡进
  窗口底色：soft 是真正的渐变，Hard 是磨砂加一条 hairline，而这里要的是「淡出」。
  它比 `headerReserve` 高 `Space16`，否则被截断的那一行正好卡在条子下沿。

**transcript 块**
- 用户 / 助手：`You`、`roost` 11 `Text2` 标签，正文 15 `Text`，块间距 20。
- 工具行：等宽 11.5 `Text2`，折叠后一行；展开是 `RadiusCard` 的代码块，
  右上角复制图标。展开时只淡入，不位移。
- 正文**每处都必须向令牌要字号**，回落平台默认会出现「元信息比正文大」。

**composer（圆角 20，玻璃，无描边）**
- 输入：无边框无底色，15px；单行起、最多 8 行后内部滚动。
- 外壳**没有描边**：玻璃自己有一圈 hairline 外沿，再套一条硬边就把材质压平了。
  门禁 `TestComposerIsOneSurface` 反过来数：内外都不许出现 hairline。
- 工具行：左侧快捷键提示 10.5 `Text3`；右侧已保存 `check` 图标、展开、停止、发送。
- 发送是主行动（`AccentFill` 底 + 白字/图标）；只读来源不出现发送。

**空态 / 错误**
- 居中 `nest` 图标（32）、标题 14.5/600 `Text2`、说明 12.5 `Text3`、
  然后一个明确动作。错误用 `alert` 图标，`Blocked` 色写一句失败原因，不加红底。

**浮层（RadiusPanel 20 + 1px `Stroke` = 白 10%）**
- **永远是玻璃**，不看窗口有没有材质：它采样的是本帧画在它下面的内容，不是桌面。
  `App.floatGlass()` 一处回答，`overlaySurface` 是唯一的调用点（十二个对话框都走它）。
  上一版按 `c.Vibrancy()` 分流，结果 Linux 上每个对话框都是一块没有层次的灰。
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
- 外沿与投影都在 `overlaySurface` 里，不在十二个调用点：十个各写了一遍
  `.Border(1, Stroke)`、两个写了自己的 `Shadow`，现在一个答案。

**图标（`internal/app/icons/`，26 个）**
- 16 点画布、线宽 1.5、圆端圆角、单色 `currentColor`、无渐变无滤镜。
- 纯图标按钮**必须有 `Label`**：图标对读屏是装饰，没有名字的按钮等于没有名字。
- 规范与理由见仓库根 `ICONS.md`；门禁 `internal/app/icons_test.go`。

## 5. 材质落地（mygo）

- 窗口 `Transparent: true` + `Vibrancy: mygo.VibrancySidebar`。

**两个开关，不是一个是非题。** 这是本文件上一版最大的错，值得单独写一段：

- `App.glass(c)` 问的是 `c.Vibrancy()`——**窗口有没有系统材质**。只有侧栏该问它，
  因为只有侧栏后面是桌面。真时 root 不画底、侧栏画 `pal.Glass`（深灰 80%）；
  假时 root 画 `Bg`、侧栏也画 `Bg`，整窗不透明。侧栏**不是一个洞**——不上色的话
  桌面会未经调色地透出来。两端都有像素门禁（`glass_test.go`）：有材质时侧栏须有
  ≥30% 的像素 alpha 正好等于 `pal.Glass.A`，无材质时一个都不许有。
- `App.floatGlass()` 问的是**浮层要不要玻璃**，答案永远是「要」。`glass.Glass` 采样
  的是本帧画在它下面的内容，那是 shader 的活，全平台一样。composer、十二个对话框、
  背板模糊、悬浮标题栏全部走它。
- 上一版把这两件事合成一个开关，于是 Linux 和 Win11 22H2 之前拿到的是整窗一块不透明
  灰，一个玻璃都没有。这不是配色问题，是**大部分平台看不到设计**。
- `Reduce Transparency` 由插件自己读、自己回退不透明表面，`floatGlass()` 不参与判断：
  这个决定只有一处该做。

**每个界面都要画自己的表面。** root 在有材质时不画底（为了让侧栏透出桌面），所以
任何「没有画自己那一列」的界面会直接压在桌面上。设置页曾经就是这样，一开材质整个
表单糊掉——第一次给 `settings-dark-glass` 拍照才看见。门禁
`TestSettingsIsOpaqueOverTheMaterial`。

**「40px 模糊」落在哪**：参考写的是 `backdrop-filter: blur(40px)`。本实现里有一个
真正的 40px 模糊，但**不在窗口材质上**——mygo 的窗口材质是系统的（`Vibrancy` 只有
`sidebar`/`glass` 这类命名材质，半径由系统决定），采样的是桌面，没有可设的旋钮。

浮层不同：它是本帧画出来的，`plugins/glass` 的 `Blur{Radius: 40}` 采样的正是浮层
背后的本帧内容，所以 `OverlayBlur = 40` 就是参考给的那个数，用在对话框背后的模糊层
（`overlayBack`）上，再叠 34% 遮罩，最后是面板自己的 Liquid Glass
（`glass.Glass{}`，负责折边与高光）。侧栏没有这一层：它靠窗口材质，那个半径给不出
来，本文件不假装给得出。

## 6. 验收（可由测试回答）

1. 三层灰可分辨、每层之间比值 ≥1.05；hover 与选中都不等于所在表面。
2. 所有写句子的颜色在七层表面上 ≥4.5:1（含玻璃压白/压黑两种极端合成）；图形 ≥3:1。
3. 1240×820 与 640×820 的无障碍树里没有节点超出窗口宽度。
4. 会话行 44、行宽 = 侧栏减两道边距、窄窗同密度。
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
| composer 内外都没有描边 | `TestComposerIsOneSurface` |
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

书签补充：消息星标属于历史行，临时push预览与终端快照不提供收藏。标签摘要帮助识别，但定位只用来源/会话/消息ID。
书签列表固定标题、身份、恢复操作与退出，下方列表独立滚动；缺失、未加载、失败、协议身份不支持均不能伪装为空成功。

本地状态恢复：未知不等于空。草稿/队列初始读失败显示持久而简短的警告，正文继续可读；恢复说明用独立模态面板。
安全恢复动作固定可见，说明可滚动，短窗列表中的警告放在其布局内，不能把底部设置挤出窗口。
草稿未保存时，返回列表与切换会话具有相同保护，不能用隐藏编辑器绕过保存失败。

本地草稿总览独立于运行时会话筛选：列表显示来源/会话身份、未存或未列出状态及简短摘要，详情再显示完整纯文本。
缺失目标不提供伪“恢复会话”；只禁用打开并解释复制/移除边界。删除确认说明不影响队列。
无法读取存储时只展示当前编辑内容，不使用“0条已存草稿”暗示文件为空。中性复制成功与失败提示使用不同色义。

跨会话队列入口放在侧栏底部设置同行，避免搜索/草稿/新增动作被横向挤短；短窗不额外增加footer高度。
总览把队列身份、状态、暂停及单条查看分层，正文详情与总览不叠两个活动模态。打开总览不是隐含暂停。
在途请求优先说明“正在发送”，完成后旧详情明确失效；移除确认只解释本地撤下，不能暗示服务端撤回。

会话访问导航与“返回列表”分开：标题前的左右箭头只访问本窗口会话轨迹，窄窗列表顶栏也提供同一入口。
同名来源切换必须在标题元信息看到sourceID，不依赖侧栏或草稿内容辨认。缺失目标保持当前画面并给原因，
不悄悄跳过历史项或推迟执行。窄窗隐藏正文前先保存既有阅读位置，模态内禁止背景导航。

搜索范围在query下方显式显示：来源选择按ID、仅会话信息开关与覆盖说明同行分层，不暗中继承sidebar筛选。
覆盖数是能力/连接范围，不是成功率。短窗搜索面板按viewport限高，错误与重试可见，剩余空间给结果列表。
未查询正文的空态不能只写“无结果”；失败不回显provider原文，已到达的可用结果仍能选择。

增量搜索：已有结果先可选，慢来源不占据整个结果区；新来源只向后追加，不按完成度重新排序当前选择。
进度只在仍有请求时显示，“已完成来源”包括失败而不是成功率。Stop保留已收到的结果并明确可能不全，
与红色错误分开；进度、Stop和安全错误恢复在短窗固定，结果列表独立滚动。完成后去掉常驻成功计数。

书签总览与当前会话书签共用模态，不叠第二个遮罩：全局列表→引用查看→显式打开→历史核对→新Go。
总览先按source/session显示身份，再给摘要与查看动作；未列出是引用状态，不是假“消息已删除”。
只读摘要不触发后台取全文；Open与Go是不同动作，不能把加载完成变成迟到自动跳转。
footer ☆复用一行入口避免挤压Search；确认按钮复用已存在的本地化键，交付前同时检查key集合与实际引用。

快捷键指南是“发现与导航”，不是新执行器：按任务类别分组，键位旁解释焦点条件；筛选框Enter不执行。
真正导航需Tab/点击到明确Open。发送与编辑键位只作说明，不把危险动作塞进命令列表。
标题/筛选/退出固定，条目独立滚动；Open用紧凑右侧按钮，避免每条全宽按钮争夺主视觉。
无当前会话/无访问记录/设置中等禁用必须给原因；Settings里的指南不能丢弃原表单。

本地标题编辑必须同时展示来源/会话和运行时原名，不能把本机标签伪装成远端重命名。
空值回落原名；“使用运行时标题”只填空，保存才生效。列表/搜索/本地库存采用同一显示投影，保留身份与活动顺序。
输入器key绑定source/session而不是可变panel内容；长标题只视觉截短，不挤出窄窗来源身份/动作。

正文查找范围与大小写属于临时阅读意图，不改变正文是否显示、不隐式滚动、不保存在local.json。
查找条第二行用有界原生Select与Checkbox，scope同时提供本地化无障碍value（不能暴露enum数字）。
计数按历史条目，不冒充词频；关闭find或外部结果进入时重置，保持全局搜索ID定位优先且不继承旧局部范围。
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

筛选恢复不藏在空结果中：有任一source/group/query/status/draft/pin条件就提供唯一的Clear与匹配/已列数。
短窗复用“更多筛选”同一行，不再另加计数行；宽窗只在active时显示摘要。计数基于同一批本地session投影，
折叠分区仍计匹配，不能描述成屏内可见数或server总量。只有hasSel且当前target仍在inventory、却不匹配时提示被筛掉；
unlisted或回列表不套用此解释。Clear只重置filters/侧栏offset，不切target、写local、展开bucket或滚动正文。
摘要用固定key单一Column，inactive Hidden；不能通过条件插入兄弟节点破坏后续query/checkbox原生身份、焦点和Undo。

### Compact settings

Below 720 available DIPs, show either source navigation or settings content, not a fixed sidebar squeezing a form. Sources is explicit; Back/Escape first returns from navigation to the current form. Preserve the editor ancestry with stable keys and Hidden: layout changes and selecting the current source/category must not clear unsaved fields or trigger discovery/reconnection. Wider settings retain two independent panes. Compact source controls/actions are at least 44 DIPs, source rows 56; kind selection is a native dropdown. Keep the existing grayscale/native look; no animation or decorative redesign. Android rotation rendering remains a separate known limitation, not a passed responsive-layout claim.

### Paused queue editing

Keep queue text editing separate from the conversation composer. The dialog identifies exact source/session and item index, uses a bounded native multiline editor, and exposes one explicit Save to paused queue. Enter is editing, not delivery. Full-queue uncertainty disables editing, including tail items; stale and failed-save messages leave text available. Dirty Cancel/Escape requires explicit discard. Background navigation, notification callbacks and deep links must not destroy the temporary edit; blocked links are not deferred. Do not imply an unsaved edit survives app exit.

### Local inventory queries

Local draft/queue headings retain full inventory context while queries narrow the content. A nonempty query exposes one Clear and matched/total status with stable query/list identity. Queue matches are conversation-level; count messages contained in matching queues, not “individual message hits.” Distinguish genuinely empty, no matches and unreadable local storage. Clear is window-only, not a local-data deletion or delivery action.
