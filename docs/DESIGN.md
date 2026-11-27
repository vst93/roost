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
