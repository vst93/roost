# R40 `internal/adapter` 的契约第一次有自己的测试

## 缺陷

`internal/adapter` 是每个连接都要实现的契约，也是错误类型（`Unavailable`、`NoSession`、
`NoAsk`、`Unsupported`）的家。它是所有适配器里唯一**没有任何测试**的包：各适配器测自己，
但没有任何测试守着契约本身的保证。而 app 的分类逻辑正好依赖这些保证：

- `sourceFailure()` 用 `errors.Is` / `errors.As` 判断 401、403、5xx、超时、路径缺失；
- 包装层若吞掉原因，一条 401 就会显示成「Connection error · cause unknown」——正是诊断
  最不该在**已知原因**时给出的答案。

## 交付

`internal/adapter/adapter_test.go` 三条判据：

| 测试 | 守什么 |
|---|---|
| `TestAReadOnlyConnectionIsComplete` | 只实现 `Adapter` 的连接就是完整连接；它**不**满足 `Sender` / `Approver` / `ScreenReader`（可选接口分开，app 才能按需询问而不是相信能力位） |
| `TestErrorsKeepTheirCause` | `Unavailable` / `NoSession` 都 unwrap 到原因；`Unavailable` 名字里有地址；无地址时不产生「: 原因」这种空前缀 |
| `TestIsUnsupportedAndIsNoSessionSeeThroughWrappers` | 谓词能看穿 `errors.Join` 包装；对普通错误不误判；`NoAsk` 作为 sentinel 也能穿过包装 |

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| `Unavailable.Unwrap()` 返回 nil | 红：`Unavailable does not unwrap to its cause` | `unwrap-nil-red.txt` |
| `IsUnsupported` 退化成 `err.(*Unsupported)` 类型断言 | 红：`IsUnsupported does not see through a wrapper` | `predicate-red.txt` |

两个变异都是「看起来等价、实际改变了可分类性」的改动，正是这类测试该拦的。

## 已知限制

- 只覆盖契约与错误类型；`Screen` / `ScreenReader` 的语义（只读、不聚焦、不回退历史）由
  各适配器的测试与 `client.ReadScreen` 守。
- 结构体的字段值没有逐一断言（`Unavailable.Addr` 已断言，其余靠使用处）。
- 未新增对 `expand` / `Pending` / `Answer` 等可选接口的实现约束测试：它们的行为属于适配器。
