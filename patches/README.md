# MyGo v0.10.0 桌面补丁

`mygo-v0.10.0.patch` 涵盖终端显示、选区、右键菜单和桌面快捷键。

1. **增强搜索**：将区分大小写、Unicode 忽略大小写和 Go 正则搜索接入 MyGo 终端。搜索遍历 Ghostty 网格，逐行复用文本和坐标缓冲，匹配结果只保存坐标。软换行连成一个逻辑行，硬换行分隔逻辑行。原有搜索 API 仍可供 MyGo 自身使用。
2. **渲染层行高亮钩子**：暴露 `HighlightStyle`、`HighlightSpan`、`RowHighlighter`、`Terminal.SetHighlighter` 和 `Terminal.InvalidateHighlight`，在 `paint.go` 脏行重建（`buildRow`）阶段叠加前景色、背景色和字体样式。默认保留原生 ANSI 前景色并在备用屏幕（Alt Screen）自动静音，同时利用既有 `rowCache` 缓存避免滚屏重复扫描。
3. **选区与右键菜单**：`(*Terminal).SelectionText() (string, bool)` 在终端锁内读取当前选区，合并软换行并保留硬换行。空选区及已关闭的终端返回空字符串和 `false`。创建终端前调用 `(*Options).SetContextMenuExtension(func(*ui.Menu, string))` 可在内置菜单项后追加动作。菜单打开和选择时分别取当前选区，解锁后调用扩展。调用者应把窗格、连接代次及选区摘要绑定到菜单项 ID，在选择时核对来源。右键配置为粘贴或复制时沿用原行为。
4. **桌面快捷键**：macOS 将带 Shift 的字母键转换为 AppKit 需要的大写字符，区分 `⌘I` 与 `⌘⇧I`、`⌘K` 与 `⌘⇧K`，以及分屏和关闭时的 `D`、`W` 组合键。在 Windows 的原生菜单和窗口分发中，Ctrl 与右 Alt 同时按下且左 Alt 松开时按 AltGr 文本输入处理。使用 Ctrl 与左 Alt 触发快捷键。Linux 沿用 GTK 的 Mod5 与 Ctrl+Mod1 映射。
5. **当前连接的输出**　`(*Terminal).RecentLines(lines, maxBytes)` 从网格末尾逐行回读，按软换行拼接逻辑行，跳过宽字符的占位格，限定为请求的字节预算和最多 64 KiB。超限返回错误。读取期间保留视口、选区和剪贴板。SSH 的 `TabConn.TerminalOutputEpoch` 随连接和本地状态消息划分输出边界，`OutputReady()` 在当前连接的首批输出进入主屏幕后才返回真。每个 SSH 窗格最多持有一个 Ghostty 跟踪引用，随网格重排和回滚淘汰更新边界。内置清屏后重新核对保留的提示符。跨帧跟踪插行、反向滚动等会把旧行移入当前区域的操作。来源不确定时同时停用选区和最近输出，终端确认主屏已清空后以保留的回滚为界恢复采集。扩展菜单和 `SelectionText()` 都校验选区的两个端点，内置复制仍可读取更早的回滚。独立本地终端以实例为界，`AltScreen()` 指示全屏程序是否占用终端。

本地开发通过 `go run ./scripts/with-mygo-patch` 调用 Go。它从模块缓存读取固定版本，在临时工作区应用补丁，并在命令结束后清理。GitHub Actions 在每个作业开始时执行一次 `go run ./scripts/with-mygo-patch prepare-ci`，通过 `GITHUB_ENV` 设置 `GOWORK`，供同一作业的测试、检查和打包复用。

更新 MyGo 时应重新检查补丁和以下原生测试。

```sh
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuard' -count=1 -v
# macOS
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/internal/darwin -run '^TestSSHGuardShiftedMenuKeys$'
# Windows 或 Linux，在对应系统运行
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/internal/windows -run '^TestSSHGuardAltGr$'
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/internal/linux -run '^TestSSHGuardAltGr$'
```

## 256 KiB 回滚验收

2026-12-02 在 Apple M4（Mac16,12）、macOS 15.7.1 arm64、Go 1.27.3 测量。向 256 KiB 回滚配置写入约 1.50 MiB 混合 UTF-8 文本，回滚保留 517 行。每组采集 20 次测量，原生测试帧从提交查询运行到搜索和绘制完成。

| 模式 | 命中扫描 p95 | 未命中扫描 p95 | 命中测试帧 p95 | 未命中测试帧 p95 |
| --- | ---: | ---: | ---: | ---: |
| 区分大小写 | 0.61 ms | 0.45 ms | 0.80 ms | 0.57 ms |
| 忽略大小写 | 1.02 ms | 0.83 ms | 1.18 ms | 0.95 ms |
| 正则 | 0.67 ms | 0.46 ms | 0.81 ms | 0.58 ms |

用例还检查 Unicode、宽字符、软换行、上下跳转、输出更新和无效正则清理。测试帧耗时由 MyGo 的原生界面测试器测得，系统窗口的显示刷新时延需在发布包验收时另测。
