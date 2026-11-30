# R27 证据

| 文件 | 内容 |
|---|---|
| `i18n-gates.txt` | `go test ./internal/i18n -v`：两表 623 键一致、无空串、回落顺序 |
| `focus-gates.txt` | `go test ./internal/app -run TestReadingFocus -v`：六个测试全过 |
| `missing-zh-key-red.txt` | 删掉一条中文后键一致性门变红 |
| `focus-state-red.txt` | 把「失败」并回「未确认」后状态门变红 |

本轮改动的产品行为只有两处：专注摘要多出一个「已失败，已暂停」状态；中文界面补上 4 条
原本回落到英文的文案。其余都是新门。
