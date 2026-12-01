# R35 截图场景数与 expectation 一一对应

## 缺陷

「24 张截图」这个数字写在三处：README（「only writes its 24 pictures」）、
`docs/ACCEPTANCE.md`（「共 24 张」）、以及 `shot_test.go` / `shot_expectations_test.go`
的两处注释。加一个场景就要改四处，漏一处没人会发现——R34 修的测试计数是同一类问题的
另一个数字。

更要紧的不是数字本身，而是**对应关系**：一个 `cases` 行如果没写 `shotExpectations` 行，
它的图会被写出来但不被判——那正是 R19 之前 24 张里 22 张只 `t.Logf` 的状态。

## 交付

`internal/d0/readme_test.go::TestREADMEAndAcceptanceStateTheRealSceneCount`：

| 判据 | 失败时说什么 |
|---|---|
| `cases` 里每个场景都要有 expectation 行 | `scene "x" has no expectation row, so its picture is written but not judged` |
| 每条 expectation 都要有对应场景 | `expectation row "x" has no scene, so it judges nothing` |
| README 的张数 == cases 数 | `README says N pictures, the cases table has M` |
| ACCEPTANCE 里出现该张数 | `ACCEPTANCE does not state the M scenes` |

数字从 `cases` 表本身数（正则读源码），不依赖 `ROOST_SHOTS`，所以无显示环境也能跑。

## 对照（都会红）

| 注入 | 输出 | 文件 |
|---|---|---|
| README 写 22 张 | `says 22 pictures, the cases table has 24` | `stale-readme-red.txt` |
| 加一个没有 expectation 的场景 | 三行同时报：无 expectation 行、README 24≠25、ACCEPTANCE 未写 25 | `scene-without-expectation-red.txt` |

## 本轮门禁第一件事就是抓我自己

新增这个测试后 `go test ./...` 立刻红：`README says 341 tests, the tree holds 342`——我加了一个
测试，README 的计数就过时了。已更新为 342 / 410。

## 已知限制

- 只数「场景数」及其与 expectation 的对应关系；不校验每张图的几何/像素（那是
  `shot_geometry_test.go` 与各 expectation 行的职责）。
- 「24」在源码注释里还提到两处，未纳入门禁：注释不是读者依赖的声明，且改注释不影响判断。
- ACCEPTANCE 只检查「该数字 + 张」这一子串存在，不检查上下文措辞。
