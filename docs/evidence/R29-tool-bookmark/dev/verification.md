# R29 工具行也可以加书签

## 缺陷/限制

`bookmarkable()` 只接受 `EventMessage`：

```go
if kind != core.KindHermes || e.Kind != core.EventMessage || e.Streaming { return false }
```

理由写在注释里：「只有 Hermes 消息行带服务端 ID」。但 Hermes 的 `role=tool` 行**也是同一种
存储行**，`eventsOf` 给它的 ID 就是行号（`strconv.FormatInt(m.ID, 10)`）。被拒的真实原因
是派生 ID（`4-r` 推理、`4-t0` 工具子调用）不可靠，而那条限制应该按 ID 形状判，不该按行类型
一刀切。结果是：工具行有稳定身份却永远没有星标，长对话里最想回到的那条命令反而不能收藏。

## 交付

- `bookmarkable` 允许 `EventMessage` 与 `EventTool`，仍要求「ID 是规范的正整数」——
  所以 `4-r`、`4-t0`、`l42`、`042`、空串继续被拒；`EventThinking`/`EventNotice` 也继续被拒
  （它们只会以派生 ID 出现）。
- 星标位置：`foldedRow` 里把「可点开的一行」与「星标」做成兄弟节点，而不是把星标塞进
  那一行内部。原因是实测发现两个问题：嵌套在带 `Role(Button)` 的行里时星标**不进无障碍树**；
  而且点星标会同时触发展开/收起。截图与无障碍树都证实了这个修法。
- `bookmarks.noMessages` 文案改为按 ID 形状解释（「派生 ID（推理行、工具子调用）无法收藏」），
  中英同步。

## 判据

| 门 | 结果 |
|---|---|
| G0 `TestToolRowCanBeBookmarked` | 工具行出现星标，点击后书签键是 `42` 而非行号或标题 |
| G1 `TestDerivedIDsStayUnbookmarkable` | `4-r`、`4-t0`、`l42`、`""`、`042` 与非 Hermes 来源全部仍被拒 |
| G2 `TestBookmarkedToolRowGoesBackToIt` | Go 定位到那条工具行本身（`bookmarkID="42"`，transcript 命中项 Kind 为 tool） |
| 回归 | `TestBookmarkRequiresRealLoadedUniqueMessageID` 由「工具行必须被拒」改为「工具行必须被接受 + 派生 ID 必须被拒」 |

## 有牙

父提交 `2f75f30` 上 G0 红：`no star labelled "Bookmark message 42"`（`parent-red.txt`）。

## 已知限制

- 只在 Hermes 上成立；herdr/Codex/Claude 的行身份仍是行号或 pane 引用，未改变。
- 工具行的书签摘要取工具输出正文，可能与相邻消息相似；定位只按 ID，不按摘要。
- 未覆盖「工具行在长对话中折叠时星标是否仍可见」的视觉检查以外的像素门；折叠行的高度
  因为多了一个 22×18 的兄弟按钮而变化，几何门（24 张截图）本轮仍全过，但没有专门为
  工具行加一张截图场景。
