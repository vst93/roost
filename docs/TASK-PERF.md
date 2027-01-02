# Tasks 调度性能基线

测量 roostd 内置 tasks 模块的调度开销，便于以后对比回归。只覆盖本仓库的
Go 代码路径（SQLite + 调度循环），不含 agent 进程。

## 环境

- 日期：2026-12-29
- `go version`：`go version go1.27.3 linux/amd64`
- CPU：`11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz`（8 逻辑核）
- 内核：Linux 7.0.10-2-cachyos x86_64

## 实测基线

| Benchmark | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| `BenchmarkSchedulerDispatchIdle` | 99,705 | 8,268 | 210 |
| `BenchmarkListTasks1000` | 1,518,985 | 288,982 | 4,880 |

- `BenchmarkSchedulerDispatchIdle`：空库（1 个 space、0 个 queued 任务）下一次
  `Module.dispatch` 的耗时。这条路径不碰 Herdr，成本主要来自三次查询：
  host settings、spaces、全表 task 状态与 active runs 快照。
- `BenchmarkListTasks1000`：同一 space 里 1000 个混合状态任务，取 API 最大页
  （200 条）的 `Store.ListTasks` 耗时，包含 cursor 判断与 `deps` JSON 解码。

## 未测项（有意不做）

- **真实 Agent 进程的内存/CPU**：agent（pi / codex / claude）由 Herdr 启动，
  其资源消耗属于 Herdr + agent，不在 roostd 的进程统计内，因此不在这里测。
- **未启用任务模块时的额外开销**：为 0。tasks 模块是配置开启的，不启用时
  不加载、不建 SQLite 库、不起 ticker，只多一行配置。
- **真实 Herdr 往返延迟**：Herdr 的 unix socket RPC 延迟随环境变化，单测里
  统一用 fake Herdr，不作为本仓库的性能指标。

## 测量方法

```sh
cd /tmp/roost-lane-rel16
go test ./internal/tasks/ -run '^$' -bench . -benchmem -benchtime=200ms
```

重测时用同一条命令、同一台机器，对照上面的表格。benchmark 文件是
`internal/tasks/perf_test.go`；`TestSchedulerIdleDoesNotSpin` 验证空转 tick
不会写库、不调用 Herdr，并在 `Close` 时立即退出。
