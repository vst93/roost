# M264-R4 spec (2026-11-25) — mac 门禁要真的看签名，不能只看文件在不在

## 为什么（一句话）

P0 的根因是「门禁全绿、mac 包里没东西」。R1–R3 把三个包补上了，但门禁本身还是同一类：
`mac-native.sh` 只断言 `Package.swift` 在、`swift/` 里有文件、`@objc` 类名对、`native check` 不 stale；
CI 那侧只跑 `swiftc -parse`。**没有一处比对「手写 Swift 的签名 == 生成协议要求的签名」。**

实测（本轮开工就验）：把 `app/net/swift/Net.swift` 的 `func search(...)` 整段删掉 →
`mac-native.sh net --strict` 仍 `MAC_NATIVE_NET=PASS` / `exit 0`；把 `lines: Int` 改成
`lines: Int32` → 同样 PASS。而这两种改动在 macOS 上都是**编译错误**（`final class
SwiftTransport: Transport` 不满足协议），也就是用户 `asuka build -p mac` 才会看到的失败。
`swiftc -parse` 只做语法分析，不做类型检查，抓不到。

## 交付物

1. 新 `scripts/smoke/swift-conformance.py`：读 `app/<pkg>/swift/<Name>.asuka.swift` 里的
   `public protocol <P>` 的每个要求，和 `swift/*.swift`（非生成物）里
   `class Swift…: <P>` 的实现逐条比对**完整签名**（外部标签 + 形参类型 + 返回类型 + `async`/`throws`）。
   缺方法、多参数、类型漂移、返回类型漂移都红；退出码 0/1。
2. `scripts/smoke/mac-native.sh` 第 6 步接上它（三包各自一条），失败即该包 FAIL。
3. `.github/workflows/native.yml` 的 `macos-settings` 三个包各加一步。
4. `internal/ui/` 不加东西（这不是 UI 轮）。

## 判据

- 控制组必须真红：删 `search`、`Int`→`Int32`、返回类型 `Response`→`String`、方法名改 `screen→terminalScreen`，四条都要 FAIL。
- 正常树三包全 PASS；`mac-native.sh store net sock --strict` 全绿。
- `go build ./... && go vet ./... && go test -count=1 ./...` 全绿。
- 推上去后 `macos-settings` job 绿。

## 不做

- 不在本机装 swift（本机没有，mac 真编译仍在 CI 与用户机器上）。
- 不碰 R1–R3 已冻结的 Swift 实现；本轮只加门禁（若比对发现真实不一致再单独一轮）。
