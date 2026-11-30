# Tasks

## 1. 核心逻辑与安全边界 Bug 修复

- [x] 1.1 修复 `internal/sshconfig/config.go` 中 `section.matches` 使用 `path.Match` 导致含 `/` 的 Host 别名漏匹配 `Host *` 的问题，并在 `internal/sshconfig/config_test.go` 补充含 `/` 别名继承 `Host *` `ProxyJump`/`ProxyCommand` 的单元测试，运行 `go test ./internal/sshconfig/...` 验证通过
- [x] 1.2 修复 `internal/sshproxy/sftp_batch.go` 中 `checkTargets` 遇到同名目录冲突 (`seen[key]`) 时未将目录加入 `blocked` 集合的问题，并在 `internal/sshproxy/sftp_batch_test.go` 补充同名/大小写冲突目录阻断子项的回归测试，运行 `go test ./internal/sshproxy -run TestSFTPBatch` 验证通过
- [x] 1.3 修复 `internal/desktopui/app.go` 中 `LockVault` 与 `shutdown` 先 `a.vault.Lock()` 后 `a.closeVaultDialog()` 的顺序竞态，在 `internal/desktopui/vault_dialog_test.go` 补充锁屏/关闭等待在途保险库操作后再清零 KEK 的回归测试，运行 `go test ./internal/desktopui -run TestVault` 验证通过
- [x] 1.4 修复 `internal/desktopui/workspace.go` 中 `terminalShouldAutoFocus` 遗漏 6 个新增弹窗与交互认证提示的问题，并在打开互斥顶级弹窗时关闭兄弟弹窗；补充焦点拦截单元测试并运行 `go test ./internal/desktopui/...` 验证通过

## 2. 凭据表单与列表安全修复

- [x] 2.1 修复 `internal/desktopui/sftp_batch_panel.go` 批量上传列表 `Rows` 回调内直接 `slices.Delete` 导致的越界 panic（并同步加固 `internal/desktopui/jump_chain.go` 的移除逻辑），在 `internal/desktopui/sftp_batch_panel_test.go` 补充移除非末尾项的回归测试并运行验证
- [x] 2.2 修复 `internal/desktopui/host_modal.go` 中编辑内联私钥替换为无口令私钥时未清空旧 `EncPassDEK`/`EncPassData` 的问题，并为 `triggerPickPrivateKey` 回调补齐 `!a.unlocked`、`!a.hostOpen`、`editingID` 与 `secretGen` 校验；补充回归测试并运行 `go test ./internal/desktopui/...` 验证
- [x] 2.3 调整 `internal/desktopui/host_modal.go` 与 `internal/desktopui/ssh_keys.go` 的校验顺序（先校验端口/地址/代理/KeepAlive/跳板环路等非敏感字段，端口非法时显式报错而非静默回退 22），校验失败时保留已输入明文，并修复 `ssh_keys.go` 名称输入框静态 key 问题；补充测试验证通过

## 3. 通用 UI 组件与弹窗交互打磨

- [x] 3.1 在 `internal/desktopui/theme_tokens.go` 及调用处为禁用态按钮统一视觉降权（降低透明度、取消 pointer 光标），并补齐 `interactive_auth.go`、`sftp_mutation.go`、`host_labels.go`、`forward_panel.go` 的 `AutoFocus` 与 `.Submitted()` 回车提交支持，运行 `go test ./internal/desktopui/...` 验证通过
- [x] 3.2 修复 `internal/desktopui/vault_dialog.go` 取消文件选择器误关整个弹窗及恢复密码错误文案错误问题，并增加“步骤 1 选择文件 → 步骤 2 设置/输入密码”视觉引导；在 `vault_dialog_test.go` 验证取消选文件保持弹窗与恢复错误文案正确
- [x] 3.3 优化 `internal/desktopui/ssh_keys.go`、`internal/desktopui/host_labels.go`、`internal/desktopui/host_import.go`：补齐空列表引导文案、当前编辑项高亮、标题栏关闭按钮 `×`，以及导入预览顶部的统计摘要与“全选可导入 / 全不选”控制；更新并运行 `host_import_test.go`、`host_labels_test.go` 及 `internal/desktopui` 测试验证

## 4. 主机弹窗、侧边栏与端口转发 UI/UE 优化

- [x] 4.1 重构 `internal/desktopui/host_modal.go` 为 3 分栏结构（`连接与认证`、`路由与网络`、`分组与备注`），路由分栏标题带配置摘要徽标，4 种认证方式改为 2×2 紧凑布局，标签改为紧凑流式芯片，有跳板时隐藏 `confirmDirect`，共享密钥旁增加「管理密钥库」入口；更新并运行 `go test ./internal/desktopui/...` 验证通过
- [x] 4.2 优化 `internal/desktopui/sidebar.go` 与 `internal/desktopui/host_labels.go`：搜索框置顶，下方合并紧凑单行筛选条 `[分组 ▾] [标签 ▾] [⚙]` 与清除筛选按钮；主机卡片展示分组、最多 2 个标签芯片（`+N`）与跳板/代理标识，区分认证徽标语义色，空列表增加「导入 OpenSSH 配置」入口；运行 `go test ./internal/desktopui/...` 验证通过
- [x] 4.3 优化 `internal/desktopui/workspace.go` 与 `internal/desktopui/forward_panel.go`：工作区顶栏显示运行中转发计数与状态点；转发面板补齐空状态、运行中绿点、一键「复制地址」按钮、仅存在 `-R` 规则时显示远程绑定确认项，并在保存规则后清空目标输入；更新并运行 `forward_panel_test.go` 验证通过

## 5. SFTP 抽屉与批量/权限弹窗 UI/UE 优化

- [x] 5.1 修复 `internal/desktopui/sftp_panel.go` 批量复选框重复渲染文件名问题（仅保留无障碍 `.Label`）并高亮开启态的「批量」按钮，在批量操作条补齐「全选 / 清空」与结果条关闭按钮 `×`；运行 `go test ./internal/desktopui -run TestSFTP` 验证通过
- [x] 5.2 优化 `internal/desktopui/sftp_batch_panel.go`：批量完成时发送 `pushToast` 反馈摘要，执行中增加 `ui.Progress` 进度条与取消中禁用态，统一弹窗底部右对齐操作栏，0 冲突时展示待传输清单与清晰确认文案；更新并运行 `sftp_batch_panel_test.go` 验证通过
- [x] 5.3 优化 `internal/desktopui/sftp_mutation.go`：权限修改弹窗改用主色确认按钮，新增 `600` / `644` / `755` 快捷预设按钮与八进制输入联动，并支持自动聚焦与回车提交；更新并运行 `sftp_mutation_test.go` 验证通过

## 6. 官网布局与文案对齐及整体回归验证

- [x] 6.1 更新 `website/styles.css` 使 `.install-notes` 在宽屏桌面端采用 3 列平衡网格并在窄屏回落，同时对齐 `website/index.html` 与 `website/lib/i18n.mjs` 中 `hero.platform` 和 `faq.a6` 的文案差异，运行 `node --test website/tests/*.test.mjs` 验证全部通过
- [x] 6.2 运行跨模块回归测试 `go test ./internal/crypto/... ./internal/store/... ./internal/sshconfig/... ./internal/desktopui/...`、`go test ./internal/sshproxy/...`（本地非受限环境）及 `node --test website/tests/*.test.mjs`，确认全部通过
