# Design

## Context

`SSH-Guard` 桌面端基于 `github.com/egoist/mygo v0.10.0`（即时模式原生 GPU UI）与 `libghostty-vt` 构建，所有 UI 状态变更都在主线程或 `a.runUI(...)` 回调内串行执行。当前工作区已完成 `complete-p0-desktop-workflows` 对应的六组 P0 功能，但审查发现了若干高/中优先级缺陷及多处弹窗与列表的 UI/UE 体验短板（背景与动机见 `proposal.md`）。

## Goals / Non-Goals

**Goals:**
- 消除即时模式列表遍历期切片修改 panic、锁屏/退出与异步保险库操作竞态、终端焦点抢占、私钥编辑残留口令、OpenSSH 通配符漏匹配与 SFTP 批量规划不一致等缺陷。
- 在不改变底层数据库 schema、加密格式与安全边界（零监听、明文缓冲及时清理、显式覆盖确认）的前提下，提升新增工作流的视觉层次、可发现性与键盘交互效率。
- 保持 `internal/desktopui`、`internal/sshconfig`、`internal/sshproxy` 及 `website` 全量单元测试通过并补充回归测试。

**Non-Goals:**
- 不改动 SQLite 表结构、信封加密算法、备份文件格式或 SSH 协议层握手/转发安全模型。
- 不引入新的 UI 框架或第三方依赖；全部 UI 优化基于现有 `mygo/ui` 原语和 `theme_tokens.go` 视觉体系完成。
- 不在本变更中新增 P1/P2 功能（如终端多窗格分屏、命令片段库等）。

## Decisions

### 1. 即时模式列表安全删除：延迟索引删除模式
- **决策**：在 `sftp_batch_panel.go`（以及防御性加固 `jump_chain.go`）中，不在 `ui.List(...).Rows(...)` 回调内直接 `slices.Delete`，而是记录 `removeIdx := -1`，待 `Rows` 循环结束后统一执行删除。
- **备选方案**：在循环内检查 `row.Index >= len(slice)` 并提前返回。该方案仍会导致当帧跳过后续行且隐藏逻辑耦合，不如延迟删除干净。

### 2. 保险库锁定与退出顺序：先收敛异步操作再清零 KEK
- **决策**：在 `App.LockVault` 和 `App.shutdown` 中，将 `a.closeVaultDialog()` 调整到 `a.vault.Lock()` 之前。
- **依据**：`vault_dialog.go` 后台 goroutine 在调用 `a.runUI(...)` 之前已先 `close(done)`，因此主线程执行 `d.cancel(); <-d.done` 不会与 `runUI` 产生死锁，同时可确保 `ExportVault`/`RotateVault` 退出后再清零 KEK。

### 3. 统一模态焦点管理与互斥打开策略
- **决策**：抽离统一的 `hasBlockingModal(active *SessionTab) bool` 辅助方法供 `terminalShouldAutoFocus` 使用，覆盖 `vaultDialog`、`hostLabels`、`hostImport`、`sshKeyEditor`、`forwardPanel`、`active.authPrompt` 及既有弹窗；在打开新的顶级业务弹窗时关闭互斥兄弟弹窗，避免快捷键触发多层 `DialogBase` 叠加。
- **依据**：单点维护弹窗集合可避免后续新增弹窗再次遗漏焦点让渡。

### 4. 主机弹窗 3 分栏结构（状态保留在 `hostFormState`）
- **决策**：在 `hostFormState` 中新增 `activeTab`（0=`连接与认证`, 1=`路由与网络`, 2=`分组与备注`），切换分栏不清空已填字段；保存校验按“先非敏感字段、后敏感凭据”顺序执行，校验失败时自动切回出错字段所在分栏并保留明文输入，仅在进入加密保存或关闭弹窗时清零明文。
- **备选方案**：使用可折叠手风琴（Accordion）。在固定 `maxHeight: 680` 的弹窗内，手风琴展开后仍需要频繁滚动，且用户不易一眼判断当前主机是否配了跳板/代理；3 分栏带摘要徽标（如 `1 跳 · SOCKS5`）视觉更稳定。

### 5. 按钮禁用态与交互一致性收敛至 `theme_tokens.go`
- **决策**：为按钮辅助函数提供显式禁用态处理（或统一 helper，禁用时应用 `Opacity(0.45)` 并移除 pointer 光标与激活高亮），并统一为 `interactive_auth`、`sftp_mutation`、`host_labels`、`forward_panel` 补齐 `AutoFocus` 与 `.Submitted()` 回车提交。

### 6. `internal/sshconfig` 通配符匹配替换 `path.Match`
- **决策**：在 `internal/sshconfig/config.go` 中实现轻量 OpenSSH `*`/`?` 匹配函数（不将 `/` 视为路径分隔符），替代 `path.Match`，同时保持大小写不敏感与 `!` 否定模式语义。
- **备选方案**：在 `parse` 中禁止别名含 `/`。但运维人员常用 `Host prod/web` 风格命名，支持 `/` 更符合 OpenSSH 行为。

### 7. `internal/sshproxy` SFTP 批量规划目录冲突阻断
- **决策**：在 `SFTPBatchPlan.checkTargets` 中发现 `seen[key]` 目录冲突后，在 `continue` 前立即标记 `blocked[item.Relative] = true`，使预览计划与 `RunSFTPBatch` 运行时阻断逻辑完全一致。

## Risks / Trade-offs

- **[测试选择器兼容性]** → 重构 `host_modal.go` 为 3 分栏或调整 `sftp_panel.go` 复选框文本时，现有 `internal/desktopui/*_test.go` headless UI 测试可能按标签查找控件。缓解：保留关键控件的 `.Label(...)` / `.Key(...)`，在实现阶段同步更新并运行全量 `internal/desktopui` 测试，必要时在 `host_modal` 切换分栏测试覆盖三栏交互。
- **[表单明文留存时间]** → 非敏感字段校验失败时保留明文缓冲，会略微延长明文在表单中的停留时间。缓解：仅在当前打开的弹窗内保留，关闭弹窗、取消保存、锁屏或退出时依然立即 `clearSecrets()`。
- **[三列官网网格在窄桌面端拥挤]** → `.install-notes` 改为 3 列后，在中等宽度（如 768px–960px）可能过窄。缓解：在宽屏使用 `repeat(3, minmax(0, 1fr))`，在平板/移动端断点回落至 1 列。
