# roost · 视觉规范（参考 Codex app）

> 2026-11-14 · 依据：Codex app 实拍截图（会话视图 + composer 视图）的视觉语言，落到 Asuka 可实现的范围
> 目标：**像 Codex 那样克制**——灰阶为主、零阴影、单一主行动、等宽只给工具行、信息密度高但留白大

## 1. 从 Codex 抄什么 / 不抄什么

抄：
- **中性灰阶**：背景近黑、面板只比背景亮一档、分隔线是 1px 的极浅灰，不靠阴影分层。
- **composer 是唯一"大件"**：大圆角、内嵌底部、里面塞 chips + 圆形主按钮。
- **一个圆形实心主行动**（发送），其余按钮全是无边框文字/图标。
- **元信息极小**：11–12px 的灰字（模型、目录、耗时），永远不与正文争。
- **工具调用一行搞定**：等宽、灰、可折叠，展开才是代码块。
- **大留白 + 大字重对比**：标题 34px 中等字重，正文 15px，行高 1.6。

不抄：
- 不抄它的浅色底（本项目默认深色）。
- 不抄粉色/青色那种插件标识色；我们只保留**状态色**。
- 不用半透明白做按钮底色（用户偏好：实色）。

## 2. Tokens（深色为默认，浅色同 token 名换值）

| token | dark | light | 用途 |
|---|---|---|---|
| `bg` | `#0B0B0C` | `#FFFFFF` | 窗口底 |
| `panel` | `#111113` | `#FAFAFA` | 侧栏 / 面板 |
| `elevated` | `#17171A` | `#F2F2F2` | composer、代码块、卡片 |
| `hover` | `#1C1C20` | `#EFEFEF` | 行 hover |
| `selected` | `#232327` | `#E8E8E8` | 选中行的 L3 玻璃底（`theme.chosen` 从 `selected` 混出，M238-U4） |
| `hairline` | `#26262B` | `#E6E6E6` | 1px 分隔线 / 边框 |
| `text` | `#EDEDEF` | `#111111` | 正文 |
| `text2` | `#A0A0A8` | `#5C5C63` | 次级（元信息） |
| `text3` | `#8C8C94` | `#66666E` | 三级（占位符、工具行） |
| `accent` | `#EDEDEF` | `#111111` | 主行动（发送按钮底色） |
| `onAccent` | `#0B0B0C` | `#FFFFFF` | 主行动上的图标 |
| `working` | `#D9A441` | `#8F5C00` | 干活中：状态点 + 「answering …」 |
| `blocked` | `#E06C75` | `#B22C1F` | 等你：状态点 + 每一条失败句 |
| `done` | `#6BAF7B` | `#276B43` | 完成：状态点 + 「answered …」 |
| `unknown` | `#6C6C74` | `#84848B` | 状态点：未知/空闲（只填 6pt 点，不写字） |

**状态色的地板按玻璃算**（`app/theme/theme.asuka` 的 `lumCard`/`lumChosen`）：
`working` / `blocked` / `done` 三个也会写句子（11–15pt），在卡片与选中行两张玻璃上都 ≥ 4.5:1；
`unknown` 只填 6pt 点，按图形对象 ≥ 3:1。白主题的 `working` 因此从 `#B8791A`（选中行 2.97:1）压到 `#8F5C00`。

**圆角**：composer `18`、行/卡片 `8`、代码块 `12`、chip/按钮 `999`（pill）。
**间距**：4 / 8 / 12 / 16 / 24 / 32。
**字号**：正文 `15`、UI `13`、元信息 `11`、大标题 `34`、等宽 `12.5`。
**字重**：400 正文 / 500 标题与按钮 / 600 只给会话标题。
**行高**：正文 1.6，元信息 1.4，代码 1.5。

## 3. 布局

```
┌───────────────┬──────────────────────────────────────────────┐
│ sidebar 264   │ header 44：标题 + 计数 + Refresh(icon)        │
│               ├──────────────────────────────────────────────┤
│ [Hub]  ● 194  │ transcript（滚动，max-width 760 居中）        │
│               │                                              │
│ session rows  │                                              │
│ (52px each)   │                                              │
│               ├──────────────────────────────────────────────┤
│               │ composer（margin 16，圆角 18）                │
└───────────────┴──────────────────────────────────────────────┘
```
- 侧栏与主区之间**只用 1px hairline**，不要投影。
- transcript 内容列 `max-width: 760`，左右留白自动；窗口窄于 900 时取消居中。
- 移动端（<700）：侧栏变成可切换的全屏列表；composer 贴底并留 24px 安全区。

## 4. 组件

**会话行（min-height 52，padding 8/12）**
- 第一行：标题 15px/600（`theme.bodyStrongFont()`，M235-U1），单行省略；右侧状态点 6px 圆（`working/blocked/done/unknown`）。
- 第二行：`source · 相对时间 · message_count` 11px `text2`，等宽可选。
- hover → `hover`；选中 → **L3 液态玻璃底**（`theme.chosen`，由 `selected` 混出）+ 左侧 2px `accent` 竖条（`accent` 色、随行高，M238-U4 / M239-U5）。
- 竖条**任何状态都占位**，只换颜色：只在选中时出现的竖条会让整行内容在选中瞬间右移 2 点。
- **不要**用卡片/描边包裹每一行。

**header**
- 左：会话标题 20px/600（`theme.titleFont()`）单行省略；右侧 `194 sessions` 11px `text2` + `Refresh` 图标按钮（28×28，hover 才出现底色）。
- 底部 1px hairline。

**transcript 块**
- 用户：`You` 11px `text2` 大写字母间距 0.06em；正文 15px `text`；块间距 20。
- 助手：`roost` 11px `text2`；正文同上；块间距 20。
- 思考：12px `text3` 斜体（或 `text3` 正体），左缩进 12。
- **每一行正文都必须向 theme 要字号**：V5 发现 21 个 `Text(` 一个 `font:` 都没写，落回平台默认（GTK 上 11pt，比旁边的元信息还小）。`internal/ui/text_test.go` 是这条的门禁。
- 工具行：等宽 12 `text3`，`▸ name(args…)` 单行省略；hover 变 `text2`；点开 → `elevated` 圆角 12 的代码块（等宽 12，padding 12，最大高 320 内部滚动），右上角一个 `Copy` 图标按钮。
- 代码块顶部标签：`text` 11px `text3`，像 Codex 的 "text" 小标。
- 分隔：相邻块之间**不加线**，靠间距；只有"新一轮"（user 消息）前可加 24px 间距。

**composer**
- 容器：`elevated`、圆角 18、1px `hairline`、padding 12/14、min-height 96。
- 输入：无边框无底色（继承容器），15px，占位符 `Message the agent…` 用 `text3`；最多 8 行后内部滚动。
- 底部工具行（距输入 8）：左 = 小 chips（`agent · source`，pill，`hover` 底 + `text2` 字，11px）；右 = `Cancel`（文字按钮，`text2`，仅发送中可见）+ **发送按钮**：32×32 实心圆，底 `accent`、图标 `onAccent`（↑）；禁用时底 `hover`、图标 `text3`。
- 发送中：输入框保持可见但不可编辑，按钮换成 32×32 的 `Stop`（方块图标）。

**空态 / 错误**
- 未选会话：主区居中 34px/500 `Pick a session` + 12px `text2` 一行提示。
- 未配 hub（web）：居中 `Set a hub to continue` + `Hub URL` / `Token` / `Save`（纵向 8 间距，输入框 `elevated` 圆角 8）。
- 错误：composer 上方 12px `blocked` 色一行文字，不加红底。

**图标**
- 统一 16×16 线性图标（stroke 1.5），只用：refresh / send / stop / copy / chevron / plus。没有就用文字字符（`↑` `■` `▸` `＋`），**不要 emoji**。

## 5. Asuka 落地注意

- `ui.Style` 的字段名以 `asuka.egoist.dev/docs/layout.md` 为准（corner/border/font/color 各平台一致性），**先查文档再写**。
- 等宽字体：优先系统等宽（`SF Mono`/`Cascadia Mono`/`DejaVu Sans Mono`）；Asuka 若只支持自定义字体，就把 `JetBrainsMono-Regular.ttf` 放 `app/assets/fonts/`（**本轮不引新资产**，先退到系统字体并记录）。
- 不要用 `backdrop-filter`/阴影/渐变；分层只靠 `bg → panel → elevated` 三档。
- 深色是默认；`light` 只换 token 值，不改布局。

## 6. 验收（视觉）

1. 桌面 1100×800 截图：三档灰阶可分辨、无阴影、composer 圆角明显、发送按钮是实心圆。
2. 会话行两行排版、状态点颜色正确、选中行有左侧 2px 竖条。
3. transcript：正文 15px、工具行等宽灰、展开是圆角代码块。
4. 与 Codex 截图并排看：**"克制"程度一致**（无多余描边、无彩色块、无卡片堆叠）。
5. 窄窗 700px：侧栏可切换，composer 不被遮挡。

## 2026-11 本地接入管理补充（mygo 实现优先）

沿用当前灰阶/原生控件，不采用本文件旧 Asuka 竖线装饰或旧宽度示例。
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
