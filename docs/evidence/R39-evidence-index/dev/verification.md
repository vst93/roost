# R39 证据目录必须被文档引用

## 缺陷

`docs/evidence/` 下 54 个目录中，两个 Android 预览（`android-preview/`、
`android-preview-third/`）没有被任何文档引用。而 `android-preview-third/verification.md`
里正写着这个项目一条重要的未解决结论：

> Cold-start ANR recurred… **Startup reliability remains unresolved**, not merely presumed
> host pressure. Rotation was not re-certified… Recommend locked portrait.

即：唯一的入口是一个没有任何文档指向的文件。R38 修的是「文档点名的路径不存在」，这一条
是反面——路径存在，但没人点名。

## 交付

- `POOL.md` 的未验项拆开：「真实运行时验证」只留 `hc serve` 与真实 Hermes 多版本；Android
  横屏渲染与冷启动 ANR 单列一行，状态写 **未解决**，并指向那份记录及其结论。
- 新门 `TestEveryEvidenceDirectoryIsReferenced`：`docs/evidence/` 下每个目录都必须被某份
  shipped 文档（README、`docs/**.md`、台账）点到名字。

## 判据

| 项 | 结果 |
|---|---|
| 交付树 | 54 个证据目录，全部被引用 |
| 造一个没人提到的目录 | 红：`docs/evidence/zz-unreferenced-probe is not named by any document` |
| 基础门禁 | 413 passed / 18 packages；`-race` 271 passed；d0 16 项 |

## 自查：门自己差点被骗过

第一版对照造了 `orphan-probe`，门禁却**通过**——因为我在写 R39 台账时把这句预期失败输出
写进了正文，于是「名字被某份文档提到」这个条件被自己满足了。改用任何文档都没有的名字
（`zz-unreferenced-probe`）后立刻红；`unreferenced-red.txt` 保存的是后者。

这说明了门的边界：它校验**提及**，不校验**作为证据引用的正确性**。

## 已知限制

- 只校验名字被提到，不校验引用处的说法与目录里的结论是否一致（可能引用一句却与
  verification.md 的结论相反）。
- 提及即通过：把目录名写进任何文档的任意句子都能满足它。它拦的是「谁都不知道它存在」，
  不是「引用得对不对」。
