# M262-R2 spec (2026-11-25) — 收口：mac 包里 net 也在，门禁不再自相矛盾

## 交付物
1. `scripts/smoke/store-manifest.py`：product 依赖比较从整元组改成前两项。
   `swift package dump-package` 实际输出 `["Asuka","asuka",null,null]`，脚本比 `["Asuka","asuka"]`
   → macOS CI run 45541536708 `STORE_MANIFEST=FAIL`，而包本身是对的。
2. 复核 R2 已落地的代码（`a18ccfa`/`61b2056`）：`app/net/Package.swift` + `swift/Net.swift`
   + `Net.asuka.swift`，行为对齐 `desktop/net_linux.c` + `request_linux.c`。
3. 门禁：go build/vet/test、`mac-native.sh store net --strict`、`asuka build -p linux`。
4. 推上去后 macOS CI 的 `macos-settings` job 绿。

## 判据
- 本机（Linux，无 swift）能验：`store-manifest.py` 对真实 dump-package JSON 片段 PASS；
  用 CI 日志里那份 `["Asuka","asuka",null,null]` 形状构造的 JSON 回归，改前 FAIL / 改后 PASS。
- CI：run 链接 + `macos-settings` conclusion=success。

## 不做
- app/sock 的 Swift（R3）。
- UI 轮（V3 起）暂停。
