# R25 需求池并入与 R4-P1 定案

## 1. 需求池并入

`docs/ledger` 分支里的 `docs/LEDGER.md`（PM 草稿，`72ffe9e`）在本轮并入 main：

| 原来的内容 | 去向 |
|---|---|
| 需求池 6 条（R3-P1、R4-P1、R4-P2、截图缺口 ×2 等） | `docs/ledger/POOL.md` 的需求池表，逐条给现状 |
| 未验（长期） | `POOL.md` 的未验表 |
| 流程（判据定稿即锁） | `POOL.md` 末尾 |
| R1–R4 的逐条验收细节 | **不并入**，理由写在 `POOL.md` 的「并入来源」：那些数字描述当时那棵树，写进 main 会被误读成现状；结论已由 INDEX 的 R1–R4 行保存，原文仍在 git 历史里 |

`docs/ledger` 分支**已删除**（本地与远端）。它的两个提交 `327ef71`、`72ffe9e` 只增改了
`docs/LEDGER.md` 与 `docs/ledger/INDEX.md`；前者内容已并入 `POOL.md`，后者的 12 行内容
本就在 main 的 INDEX 里。

## 2. R4-P1 定案：可滚动即可

原记录：「设置页「外观」区是否该回到 820 高首屏内（1240×820：外观标题 y=876、主题 y=948、
语言 y=1025）」，状态是「待证」。

**定案**：不拉回首屏；要求改为「Tab 可达，且滚动真的把它带进视野」，并写成三条硬门。

理由：设置页长度随所选来源的字段数变化（Hermes 有地址/令牌/账号/密码四组），没有固定
高度能保证所有分区都在首屏；硬拉只能靠挤压表单或折叠字段，那才把人推离需要看的东西。

### 硬验（`internal/app/r25_settings_appearance_test.go`）

| 门 | 判据 | 1240×820 | 520×460 |
|---|---|---|---|
| G0 | 外观标题仍在首屏之外（原记录准确） | y=876 ≥ 820 | y=986 ≥ 460 |
| G1 | Tab 到「Dark」后它完整可见，且确实是向上移（真滚了） | 948 → 796 | 1058 → 436 |
| G2 | 标题 / 主题 / 语言各自都在最小窗口内完整出现 | — | 通过 |

### 有牙证明

`no-scroller-red.txt`：把 `settings-content` 的 `ui.Scroll` 换成 `ui.Column`（去掉滚动容器），
G1 报「the theme control did not move up (948 -> 948)」与「outside the 820-high window」，
G2 在 520×460 报三个标签从未完整出现。还原后全绿。

## 3. 交付清单

| 文件 | 内容 |
|---|---|
| `docs/ledger/POOL.md` | 需求池、未验、R4-P1 定案、并入来源留档 |
| `docs/ledger/INDEX.md` | 指向 POOL.md 与 HYGIENE.md |
| `internal/app/r25_settings_appearance_test.go` | G0/G1/G2 三条门 |
| `docs/evidence/R25-pool/dev/` | 三条门的输出、破坏对照、链接检查 |

## 已知限制

- G0 是「记录仍然准确」的守卫，不是缺陷门：若将来首屏变短到容纳外观区，G0 会红并要人
  更新 POOL.md，而不是自动判为回归。
- 未覆盖窄窗以外的新断点（例如 320 宽手机竖屏下的外观区），那属于手机布局批次。
