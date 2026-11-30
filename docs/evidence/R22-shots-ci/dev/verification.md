# R22 截图门禁进 CI

## 起点更正

原先的核对报告说「24 张图的语义门不在 CI 里」。**这条不成立**：`.github/workflows/ci.yml`
早在 `3989d3d`（M4/M5）就有一个 `window` job，跑
`ROOST_SHOTS=$RUNNER_TEMP/shots go test ./internal/app -run TestShots -v` 并上传 artifact，
而语义门（`shot_expectations_test.go`）与几何门（`shot_geometry_test.go`）都在 `TestShots`
里调用，所以它们一直在 CI 里跑。

因此本轮不做「新增 job」，改为补这个 job 实际缺的三件事：

| 缺口 | 后果 | 本轮改动 |
|---|---|---|
| 没有 `-count=1` | `go test` 命中构建缓存时只打印 `(cached)`，图像不会重写，门不会重跑；日志里看到 `ok` 不代表这一棵树上跑过 | 加 `-count=1`（`cache-proof.txt` 实测：不加时第二次是 `(cached)`） |
| 没有确认图真的写出来了 | 门全绿但目录为空也算通过（例如写入路径变了） | 加一步 `Every scene was actually written`，断言 ≥ 24 张 PNG |
| 手机设置布局的截图与门没进 CI | `TestSettingsMobile*` 自带 `ROOST_SETTINGS_SHOTS` 截图与断点断言，只在本地跑过 | 加一步 `Render the settings layouts`，artifact 一并上传 |
| 失败时不传 artifact | 门红的时候恰恰最需要看图 | `upload-artifact` 加 `if: always()`，并把 `shots.log` 一起传 |

## 本地复现（与 CI 同命令行）

- `shots-run.txt`：`ROOST_SHOTS=… go test ./internal/app -run TestShots -count=1 -v` → PASS，24 张。
- `settings-run.txt`：`ROOST_SETTINGS_SHOTS=… go test ./internal/app -run 'TestSettingsMobile' -count=1 -v` → PASS，12 张。
- `cache-proof.txt`：不加 `-count=1` 时第二次运行输出 `(cached)`，加 `-count=1` 后重新跑 4.558s。

## 故意破坏的对照（预期红）

用 `-overlay` 挂载改过的源码，产品代码不动：

| 破坏 | 结果 | 文件 |
|---|---|---|
| 把期望文案 `Don't run it` 改成 `Do not run it` | `expected "Do not run it" is missing` | `broken-semantic-red.txt` |
| 深色背景 `#0B0B0C` → `#000000` | `G1.2: frame has 387844 pure-black pixels, want 0`、`G1.3 bottom 40 rows…` | `broken-geometry-red.txt` |

两条分别打在语义门与几何门上，说明这两层都在真实执行，不是恒真。

## 已知限制

- 本地无法运行 GitHub Actions 本身；本轮证明的是「同一命令行在本地通过 + 门被破坏时会红」，
  未在 runner 上实跑。首次推送后应看一次 Actions 结果。
- `-count=1` 只是防缓存，不防「测试文件被删」。删测试的情况由 `-v` 日志里的
  `geometry checks=` 行与 ≥ 24 张图的存在性兜住，不是强证明。
