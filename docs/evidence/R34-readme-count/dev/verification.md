# R34 README 的测试计数由门禁实测

## 缺陷

README 的「runs N tests (M counting subtests) across K packages」是读者判断项目规模的
唯一数字。它曾写 80 而实测 364（R24 修过一次），随后又漂到 304 而实测 341 —— 每轮都要
有人记得手改，这种差事必然被跳过。R24 加的链接门只保证链接不失效，不管数字。

## 交付

- `internal/d0/readme_test.go::TestREADMEStatesTheRealTestCount`：从源码统计顶层 `Test*`
  函数与含 Go 文件的包目录数，与 README 那句逐项比对；不符即红并报出实际值。
- README 数字更新为 341 tests / 409 counting subtests / 18 packages。
- `docs/PRINCIPLES.md` 的验证范围段落补一句：这类数字现在由门禁实测，不再靠人记得。

## 判据与口径

| 数字 | 来源 | 门禁 |
|---|---|---|
| tests | 源码里的顶层 `Test*` 函数 | 精确相等 |
| packages | 含 `.go` 文件的目录 | 精确相等 |
| counting subtests | `go test -v` 的 `=== RUN` 总数（含子测试） | 落在 `[tests, 2×tests]` 区间 |

子测试数漂得最快（一个表驱动用例、一个断点就是一个），所以只校验量级：写 409 而实测
382 是诚实的四舍五入，写 409 而实测 41 则不是。

## 对照（都会红）

| 注入 | 输出 | 文件 |
|---|---|---|
| README 写回 304 | `README says 304 tests, the tree holds 341` | `stale-count-red.txt` |
| 包数写成 17 | `README says 17 packages, the tree holds 18` | `stale-packages-red.txt` |

## 已知限制

- 只校验这一句。README 与文档里其他数字（截图 24 张、键数 601、各轮时长）仍需评审核对，
  本轮没有把它们一起做成门，因为它们的口径各不相同（有的是「场景数」，有的是「一次运行的
  观测值」）。
- 顶层测试数按函数统计，若将来出现用 `-run` 分组的构建标签测试，可能与 `go test` 的
  实际执行数不一致。
