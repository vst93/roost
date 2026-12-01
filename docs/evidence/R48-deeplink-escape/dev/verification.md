# R48 深链的转义分隔符被错误切分（真实缺陷）

## 缺陷

`SessionURL` 会转义来源与会话 ID：

```go
return scheme + "://session/" + url.PathEscape(string(k.Source)) + "/" + url.PathEscape(k.ID)
```

但 `HandleURL` 拆的是**已解码**的 `u.Path`：

```go
path := strings.Trim(u.Host+u.Path, "/")
parts := strings.Split(path, "/")
```

`url.Parse` 已经把 `%2F` 解回 `/`，所以来源 `a/b`、会话 `x/y` 的链接
`roost://session/a%2Fb/x%2Fy` 被切成 `["session","a","b","x","y"]`，
于是 `parts[1]="a"`、`parts[2:]` 拼成 `"b/x/y"`，**打开的是另一个会话**——`Source: a`、
`ID: b/x/y`，无报错、无提示。

同理 `pct%25` 被解成 `pct%`（多解一层），`hash#tag` 因为 `#` 已在 `PathEscape` 中转义为
`%23` 反而没问题。

这是本项目反复出现的那类缺陷：**代码与它声称做的事不一致，而没有任何东西失败**。
通知和托盘菜单都靠这个链接把人送回会话。

## 交付

- `HandleURL` 改为：先取 `u.EscapedPath()` **按未解码的 `/` 分段**，再对每段 `PathUnescape`。
- 会话链接要求**恰好三段**（`session` / 来源 / ID）：含 `/` 的 ID 由 `SessionURL` 转义成
  一段，所以四段以上是另一种（未知）链接，不是「ID 里带斜杠的会话」。
- `u.Hostname()` 仍作为第一段参与（`roost://settings` 的动词在 host 里），两种链接形式都保留。

## 判据

| 测试 | 守什么 |
|---|---|
| `TestDeepLinksSurviveEscapedSeparators` | 斜杠、冒号、空格、百分号、井号、问号、与号的来源/ID 往返正确 |
| `TestALinkNeverOpensSomeOtherSession` | 四段链接被拒；无 ID 的链接被拒且不移动选中项 |
| `TestBothLinkFormsStillWork` | `roost://settings`、`roost://search?q=`、`roost://open` 仍然工作 |
| `TestASessionLinkOpensThroughTheSameGuardAsAClick` | 链接走 `open()` 的同一道草稿保护：存储写失败时不切目标、不改草稿 |

## 父提交上确实红

```
--- FAIL: TestDeepLinksSurviveEscapedSeparators
    roost://session/a%2Fb/x%2Fy opened {Source:a ID:b/x/y}, want {Source:a/b ID:x/y}
    roost://session/pct%2525/hash%23tag opened {Source:pct% ID:hash#tag}, want {Source:pct%25 ID:hash#tag}
--- FAIL: TestALinkNeverOpensSomeOtherSession
```

两条失败都是**误解析到另一个会话**，不是拒绝链接。

## 已知限制

- 未改 `SessionURL`（它的转义是对的），也未改 `CommandLineURL` 的识别规则。
- 未测 Windows 注册表/Linux desktop 入口把 URL 作为参数传入的实际链路（那是打包与环境问题）。
- `u.Hostname()` 会做小写化与 IDN 处理；当前 scheme 下的 host 只承载动词，不受影响。
