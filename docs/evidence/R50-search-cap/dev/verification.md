# R50 结果被截断时，面板什么都不说

## 缺陷

`searchAll` 向每个来源索取 60 条匹配：

```go
cl.SearchProgress(ctx, source, query, 60, func(batch client.SearchUpdate) { … })
```

来源返回正好 60 条时，它几乎肯定是**被截断**的。面板此前把这 60 行照原样排出来，
没有任何一句说明。人读一份 60 条的列表，不会想到「后面还有」——这和正文里静默截断
属于同一类谎，而本项目已经把静默截断当作缺陷处理过。

实测（`CrowdHistory(20)` 夹具，1 个来源共 120 条匹配）：

```
body hits=60; panel says capped=false
```

## 交付

- `searchLimit = 60` 成为具名常量：它是**请求大小**，不是承诺。注释写明这一点。
- `palette.capped`：某个来源返回了整整一个请求大小，就是 roost 唯一能拿到的「被截断」
  证据。逐批观测（`appendPaletteSearch` 与 `finishPaletteSearch` 两处），新查询开始时清除。
- 面板在结果列表**上方**说明：

  > Showing the first 60 matches. Narrow the query to see the rest.
  > This is a limit on how many matches roost asks each source for, not the end of the results.

  第二行刻意防住「结果到此为止」的误读，也说明这是索取上限而非全部。
- 新增中英文案 `palette.capped` / `palette.cappedHint`（R27 的键对齐门要求两侧同步）。

## 判据

| 测试 | 守什么 |
|---|---|
| `TestACappedSearchSaysItIsCapped` | 120 条匹配的夹具 → 恰好 60 条 + `capped` 为真 + 面板出现文案 |
| `TestAListBelowTheLimitClaimsNothing` | 对照：短列表**不**出现该文案、`capped` 为假 |
| `TestTheCapNoticeIsPerQuery` | 宽查询 → 窄查询时提示消失；再回宽查询时提示回来（不是全局一次性开关） |
| `TestTheCapNoticeIsNotAStop` | 「被截断」与「已停止」是两种状态，互不冒用 |
| `TestAFullBatchFromOneSourceIsEnough` | 单元级：单来源满批即算截断；少一条则不算 |

## 父提交上确实红

```
zz_parent_cap_test.go: body hits=60; panel says capped=false
RED: 60 matches shown, panel never says the list is capped
```

父提交树上测试文件无法编译（`palette.capped` 是新增字段），所以这条红灯用只依赖**面板文本**
的探针取得——它证明的是行为缺失，不是编译错误。

## 一处设计判断

「已停止」时**不**显示截断提示。停止面板自己已经说了「未完成或失败的来源可能还有匹配项」，
面板里同时出现两套「结果可能不全」的解释，读起来像两个不同的问题。已在测试里钉住。

## 已知限制

- 判据是 `len(hits) >= searchLimit`：恰好 60 条且来源确实只有 60 条时也会提示。这是保守的
  一侧——宁可多提醒一次，也不让人以为看全了。
- 没有分页，也没有「载入更多」；本轮只让截断**可见**，没有改变索取数量。
- 夹具 `CrowdHistory` 只加正文消息，不改状态；真实来源的返回数仍取决于各自后端。
