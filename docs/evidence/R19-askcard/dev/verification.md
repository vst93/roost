# R19 证据

| 文件 | 内容 |
|---|---|
| `delivered.txt` | `go test ./internal/app -run TestAskCard -v` 在交付树上全绿 |
| `mutation-cut-old-gate-green.txt` | 把说明改成 `MaxLines(1)` 后，**旧** G0/G1 门仍 `ok`（结轮时不可观测的原因） |
| `mutation-cut-new-gate-red.txt` | 同一变异下，新 G2 门在 1240/640 同时红 |

夹具：`internal/adapter/fake.World.LongAsk()`，标题一段、说明三段，末句为
"…leaves nothing behind."，用于证明画出的不是前缀。
