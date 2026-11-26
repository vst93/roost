# M263-R3 spec — roostsock 进 mac 包（P0 · Round 3，P0 收尾）

**本轮让用户多能做什么**：mac 版 roost 的 herdr 直连通道能用（本机 herdr TUI socket 的
panes/agents 列表、读屏、发 prompt），`unsupported: no Swift roostsock` 消失。

## 改动（只有这些）

1. `app/sock/Package.swift` — 与 store/net 同形：`swift-tools-version:5.9`、
   `.iOS("16.0")`/`.macOS("11.0")`、依赖 asuka `from: "0.1.0"`、target path `swift`。
   文件本身即开关（`nativegen.HasPlatform(dir,"swift")` = `exists(dir/Package.swift)`）。
2. `app/sock/swift/Sock.swift` — `final class SwiftSocket: Socket` + `makeSocket()`，
   逐条对齐 `desktop/sock.c`：
   - AF_UNIX SOCK_STREAM，connect 在超时内重试等待（socket 文件存在但未 listen 是常态）；
   - 写 `line + "\n"` 全量，读到第一个 `\n`（或 EOF），去掉 `\r`；
   - 单次调用一个连接，用完即关，不缓存、不常驻（D0 1/6/7）；
   - 超时 `timeout_ms`（0 → 10000ms），整轮预算；回复上限 8 MiB；
   - 失败 throw，消息与 C 的 errbuf 同义（`cannot reach the socket at …` /
     `timed out waiting for the answer` / `the socket closed before an answer` /
     `reply too large`）。
   - 非 unix 平台（Windows）→ `AsukaNativeError.unsupported`，与 C 的 `_WIN32` 分支一致。
3. `app/sock/swift/Sock.asuka.swift` — `asuka native generate app/sock` 产物。
4. `scripts/smoke/mac-native.sh`：sock 从「列出但红」变 required（R3 落地）。
5. `.github/workflows/native.yml`：macos-settings 加 sock 的 manifest + swiftc -parse。

## 验收

- `bash scripts/smoke/mac-native.sh store net sock --strict` → `MAC_NATIVE=PASS`（三包各自 PASS）
- `python3 scripts/smoke/store-manifest.py --pkg sock` → `SOCK_MANIFEST=PASS`
- `go build ./... && go vet ./... && go test -count=1 ./...` 全绿
- `asuka build app -p linux` 出包（回归）
- 推送后 macOS CI `macos-settings` job 绿（贴 run 链接）
- mac 真机构建仍由用户验证
