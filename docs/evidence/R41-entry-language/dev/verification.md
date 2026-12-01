# R41 入口的国产语言判定第一次有测试

## 缺陷

`cmd/roost` 是唯一没有测试的 Go 包。它大部分是 mygo 的窗口管线，没有显示器跑不起来，
但有一小块是**每个平台都可能出错的纯策略**：用哪个系统语言决定界面是否中文。

```go
for _, k := range []string{"LANG", "LC_ALL", "LC_MESSAGES", "LANGUAGE"} {
    if v := os.Getenv(k); len(v) >= 2 && v[:2] == "zh" { return true }
}
```

它直接切片 `v[:2]`，所以一个**单字母**的环境变量就是「英文」与「启动即 panic」的差别；
而选哪几个变量、按什么顺序看，各平台并不一致，写错了也没人会发现。

## 交付

- 把规则提成 `languageIsChinese(getenv func(string) string)`，环境作为参数注入；
  `isChinese()` 保留为读真实环境的薄壳。行为不变。
- 新 `cmd/roost/main_test.go`：
  - 15 个用例覆盖空值、单字母、`en_US`、`zh`、`zh_CN.UTF-8`、`zh-Hans`、`zh-Hant`、
    只看 `LC_ALL`/`LC_MESSAGES`/`LANGUAGE` 的情形、两条变量的优先级、`zhx`/`zhu`（同前缀
    但不是 `zh`）、以及大写 `ZH_CN`（**不**匹配，与实现一致）；
  - 单独一条 `TestShortEnvironmentValuesDoNotPanic`，用 recover 确认短值不会崩。

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| 去掉 `len(v) >= 2` 守卫 | `panic: runtime error: slice bounds out of range [:2] with length 0` | `no-length-guard-red.txt` |
| 只看 `LANG`（漏掉另三个变量） | 三个子用例同时红 | `only-lang-red.txt` |

## 已知限制

- 只测语言判定。`main()` 本体仍是 mygo 管线，无显示器无法测；`configDir()` 依赖
  `mygo.App.Path`，同样未覆盖。
- 「大写 `ZH_CN` 不匹配」是**按当前实现**钉住的，不是设计判断；若将来认为应大小写不敏感，
  要连同这条断言一起改。
- 变量优先级（`LANG` 先于 `LC_ALL`）同样按现有实现钉住。glibc 的语义是 `LC_ALL` 覆盖
  `LANG`，两种都能让「任一变量为 zh 即中文」的结果一致，但若将来改成严格优先级，这里要重写。
