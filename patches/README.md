# MyGo v0.10.0 桌面补丁

`mygo-v0.10.0.patch` 涵盖终端显示和 macOS 菜单快捷键。

1. **增强搜索**：将区分大小写、Unicode 忽略大小写和 Go 正则搜索接入 MyGo 终端。搜索遍历 Ghostty 网格，逐行复用文本和坐标缓冲，匹配结果只保存坐标。软换行连成一个逻辑行，硬换行分隔逻辑行。原有搜索 API 仍可供 MyGo 自身使用。
2. **渲染层行高亮钩子**：暴露 `HighlightStyle`、`HighlightSpan`、`RowHighlighter`、`Terminal.SetHighlighter` 和 `Terminal.InvalidateHighlight`，在 `paint.go` 脏行重建（`buildRow`）阶段叠加前景色、背景色和字体样式。默认保留原生 ANSI 前景色并在备用屏幕（Alt Screen）自动静音，同时利用既有 `rowCache` 缓存避免滚屏重复扫描。
3. **macOS 菜单快捷键** 将带 Shift 的字母键转换为 AppKit 需要的大写字符。更新时应分别测试 `⌘K` 打开命令面板、`⌘⇧K` 清屏，以及分屏方向和关闭范围对应的 `D`、`W` 组合键。

开发和发布命令通过 `go run ./scripts/with-mygo-patch` 调用 Go。它从 Go 模块缓存读取固定版本，在临时工作区应用补丁，并在命令结束后清理。更新 MyGo 时应重新检查补丁和以下原生测试。

```sh
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuard' -count=1 -v
# macOS
go run ./scripts/with-mygo-patch test github.com/egoist/mygo/internal/darwin -run '^TestSSHGuardShiftedMenuKeys$'
```

## 256 KiB 回滚验收

2026-12-02 在 Apple M4（Mac16,12）、macOS 15.7.1 arm64、Go 1.27.3 测量。向 256 KiB 回滚配置写入约 1.50 MiB 混合 UTF-8 文本，回滚保留 517 行。每组采集 20 次测量，原生测试帧从提交查询运行到搜索和绘制完成。

| 模式 | 命中扫描 p95 | 未命中扫描 p95 | 命中测试帧 p95 | 未命中测试帧 p95 |
| --- | ---: | ---: | ---: | ---: |
| 区分大小写 | 0.61 ms | 0.45 ms | 0.80 ms | 0.57 ms |
| 忽略大小写 | 1.02 ms | 0.83 ms | 1.18 ms | 0.95 ms |
| 正则 | 0.67 ms | 0.46 ms | 0.81 ms | 0.58 ms |

用例还检查 Unicode、宽字符、软换行、上下跳转、输出更新和无效正则清理。测试帧耗时由 MyGo 的原生界面测试器测得，系统窗口的显示刷新时延需在发布包验收时另测。
