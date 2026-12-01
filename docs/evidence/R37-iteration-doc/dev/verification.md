# R37 迭代文档与台账对齐

## 两处缺口

1. **`docs/ALMA-ITERATION.md` 停在批次 27**。它是这份项目「每轮做了什么」的主线记录，
   但批次 28 起（R21–R36，共 16 轮）完全没写进去——台账 `docs/ledger/` 里有，主线文档没有。
2. **INDEX 有行、文件缺失**：`docs/ledger/INDEX.md` 列了 R25，但没有 `R25.md`。这是人工
   双写（一份索引 + 一份轮次文件）必然出现的漂移，和 R34/R35 修的数字是同一类问题。

## 交付

- 补 `docs/ledger/R25.md`（需求池并入 + R4-P1 定案的三条硬门）。
- `docs/ALMA-ITERATION.md` 续写三个批次：
  - 批次 28：A+B 台账遗留与仓库健康（R21–R25）；
  - 批次 29：队列与状态的真实缺陷（R26–R32）；
  - 批次 30：让「对代码的声称」与代码同源（R33–R36）。
  并在末尾单列一节说明本批的验证方式与批次 1–27 的差别，以及仍然未验的项目。
  批次 1–27 原文不改写，作为当时状态的存档。
- 新门 `internal/d0/docs_test.go::TestLedgerIndexAndFilesAgree`：
  - INDEX 每一行都要有对应 `R<n>.md`；
  - 每个 `R<n>.md` 都要在 INDEX 里有一行；
  - 每个 R 文件必须写明 `- 父提交：`（说不出建立在什么之上的轮次不可复核）。

## 判据

| 项 | 结果 |
|---|---|
| 交付树 | 26 轮 / 26 文件，双向一致 |
| INDEX 加一行、无文件 | 红：`INDEX.md lists R37 but docs/ledger/R37.md does not exist` |
| 加 R99.md、INDEX 无行 | 红：`docs/ledger/R99.md exists but INDEX.md has no row for it` |
| 基础门禁 | 411 passed / 18 packages；`-race` 271 passed；24 张截图门；d0 14 项 |

## 已知限制

- 只校验「有文件、有行、写了父提交」三件事。索引里的**状态**列（PASS / 带记录）与轮次文件
  里的状态是否一致、证据目录是否真的存在，本轮没有做成门。
- `ALMA-ITERATION.md` 的批次小节数没有与台账轮次数做交叉校验：两者粒度不同（一个批次可含
  多轮），强行对齐会制造假约束。
