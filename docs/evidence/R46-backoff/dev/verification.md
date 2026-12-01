# R46 重连退避：把「计时」从「规则」里拆出来

## 缺口

R45 明确留下一条未覆盖项：

> **仍未覆盖退避本身**（1s → 2s → … → 30s 封顶）：需要注入时钟，本轮未引入 fake clock。

这句话本身是对的，但它把可测的部分一起挡住了。退避由**两件纯事实**组成，都不需要时钟：

1. 翻倍规则与 30 秒封顶；
2. 「等待可以被取消」——否则一个已关闭窗口的 goroutine 会多活最多 30 秒，
   `Close()` 在旁人看来就是卡住了。

同时发现原实现有一个真实缺陷：`backoff *= 2` 只判断 `backoff < 30s`，于是 16s 之后得到
**32s**——超过自己声明的上限 30s，只是很少走到那一步。

## 交付

- 把常量提出来：`backoffFirst = 1s`、`backoffMax = 30s`。
- `nextBackoff(d)`：翻倍并**精确封顶**（16s → 30s，不是 32s），在顶部幂等。
- `waitOut(ctx, d)`：可取消的等待，返回「是否等满」；`run()` 用它，取消即返回。
- 修掉那处越界（原实现会到 32s）。

| 测试 | 守什么 |
|---|---|
| `TestBackoffDoublesAndStopsAtTheCeiling` | 1→2→4→8→16→30→30→30；顶部幂等 |
| `TestTheWaitEndsWhenTheClientDoes` | 已取消的 ctx 立刻返回 false，不是等 30 秒 |
| `TestTheWaitFinishesWhenTheTimeDoes` | 活着的 ctx 真的等满再返回 true |

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| `nextBackoff` 不再封顶 | 红 | `no-ceiling-red.txt` |
| `waitOut` 忽略 ctx | 红（**30 秒后**才失败） | `uncancellable-wait-red.txt` |

第二个变异要等满 30 秒才报错，这本身说明了缺陷的代价：等待不可取消时，关闭窗口最坏要等
这么久。

## 已知限制

- 没有把 `run()` 整体的「连续失败多少次后如何」做成判据：目前实现是无限重试 + 封顶 30s，
  这是设计选择而非可断言的正确性。
- 未引入 fake clock：`waitOut` 直接测「取消立刻返回」与「等满返回」，两条合起来覆盖了
  `run()` 依赖的全部信息。
- `NextBackoff`/`waitOut` 是包内未导出函数，测试与实现在同一包内。
