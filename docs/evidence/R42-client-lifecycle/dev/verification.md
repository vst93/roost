# R42 连接生命周期的四条判据

## 缺口

`internal/client` 有 15 个测试，覆盖合并、排序、同名来源隔离、只读来源、失败记录与键解析，
但**连接生命周期本身没有测试**：这些语义都是「roost 是观察层」在运行时的前提。

- `Close` 被调用两次会怎样？（窗口的关闭回调与测试 cleanup 都会调）
- `Add` 在锁外构建 adapter；若 `Close` 正好落在这段时间里，那个 adapter 还有主人吗？
- 客户端关闭后再 `Add`，会不会又建一个 adapter？
- 工厂失败时，来源是消失了还是带着原因留下？

## 交付

`internal/client/lifecycle_test.go` 四条：

| 测试 | 守什么 | 变异 |
|---|---|---|
| `TestCloseIsIdempotentAndClosesEachAdapterOnce` | 连调三次 `Close`，adapter 恰好被关一次 | 去掉幂等守卫 → `panic: close of closed channel` |
| `TestCloseWhileBuildingDoesNotLeakTheAdapter` | `Close` 落在构建窗口内时，建好的 adapter 被关闭而非丢弃 | 去掉那个 `a.Close()` → `an adapter built after Close was closed 0 time(s): it leaked` |
| `TestClosedClientRefusesToBuild` | 关闭后 `Add` 不调用工厂；`SearchProgress` 直接报错而不是等一个永不到来的槽位 | — |
| `TestFailedBuildIsRecordedAndDoesNotStick` | 工厂失败记入 `Conn`，`StateError` 且 `errors.Is` 到原因 | — |

## 过程中修正的两处测试自身问题

1. `Add` 是**同步**调用工厂的，所以第一版把「让 Close 落在构建中途」写成直接调用 `Add`
   就永远阻塞（600 秒超时）。改为在 goroutine 里 `Add`，主线程等构建开始后 `Close`。
2. 关闭后断言 `c.Conn("slow")` 存在是错的：`Conn` 的契约就是关闭后返回 false。改为断言
   它**不**报告存活连接，把真正的断言留给「adapter 被关了一次」。

## 已知限制

- 未覆盖重连退避（`run` 的 backoff）与 `pump` 的 watch 分支：它们需要可控的失败注入与
  时间推进，本轮没有引入 fake clock。
- 未覆盖 `Status` 竞争窗口（此前 R31 已把 `internal/app` 的竞争清零，`client` 自身的
  `-race` 用例本轮全过，共 19 项）。
