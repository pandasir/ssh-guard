# Proposal

## Why

当前工作区已实现主机分组标签、OpenSSH Config 导入、共享密钥库、本机 Agent、Keyboard-Interactive、多跳跳板与端口转发、SFTP 批量与远程权限管理、保险库备份/恢复/改密以及 Linux 官网文案等六组 P0 工作流，但在代码审查中暴露出若干高/中优先级缺陷（列表遍历期删除 panic、锁屏/退出与保险库异步操作竞态、终端抢占新增弹窗焦点、编辑私钥残留旧口令、OpenSSH 含 `/` 别名漏匹配 `Host *`、SFTP 同名目录冲突未阻断子项等），同时新增界面整体信息密度偏平、入口可发现性与状态反馈不足。现在集中修复这些缺陷并打磨一版 UI/UE，可在合并发布前消除崩溃与安全边界隐患，并显著提升日常操作体验。

## What Changes

- **稳定性与安全边界缺陷修复**：
  - 修复 SFTP 批量上传列表移除非末尾项的越界 panic（并同步加固跳板链移除）。
  - 修复 `LockVault` 与 `shutdown` 先清零 KEK 再关闭保险库弹窗的竞态顺序。
  - 补全 `terminalShouldAutoFocus` 对所有新增弹窗与交互认证提示的焦点让渡。
  - 修复编辑内联私钥替换为无口令私钥时旧口令密文未清除的问题，以及私钥文件选择回调缺少锁屏/会话状态校验的问题。
  - 修复 `internal/sshconfig` 中含 `/` 的 Host 别名无法匹配 `Host *` 导致漏继承跳板/代理配置的问题。
  - 修复 `internal/sshproxy` SFTP 批量规划阶段同名目录冲突未阻断子项的问题。
  - 修复表单校验失败前提前清空明文凭据、保险库取消选文件误关弹窗与恢复密码错误文案不对、批量上传完成无 Toast 且状态被目录刷新覆盖、禁用按钮无禁用视觉、批量复选框重复渲染文件名等问题。
- **桌面端 UI / UE 优化**：
  - **主机配置弹窗**：拆分为「连接与认证 / 路由与网络 / 分组与备注」3 个轻量分栏，认证方式改为 2×2 紧凑选择，已配跳板时隐藏冲突的直连确认项，共享密钥旁增加「管理密钥库」快捷入口。
  - **侧边栏**：搜索框置顶，下方合并为紧凑单行筛选条 `[分组 ▾] [标签 ▾] [⚙]` 与清除筛选按钮；主机卡片补充显示分组、标签芯片（最多 2 个 + `+N`）及跳板/代理标识，区分认证徽标语义色；空主机状态增加「导入 OpenSSH 配置」入口。
  - **端口转发与工作区顶栏**：顶栏显示运行中转发计数与状态点；转发面板补齐空状态、运行中绿点与一键「复制地址」、仅在存在 `-R` 规则时显示远程绑定确认项，并支持回车提交与保存后重置目标输入。
  - **SFTP 抽屉与弹窗**：高亮「批量」开启状态，补齐全选/清空、批量进度条、结果条关闭按钮、统一右对齐弹窗底栏、0 冲突时的清晰清单确认，以及权限弹窗的 `600`/`644`/`755` 快捷预设与主色确认按钮。
  - **密钥库、导入与保险库弹窗**：补齐空状态、当前编辑项高亮、标题栏关闭按钮、导入统计与全选/全不选控制、保险库导出/恢复两步式引导，以及各新增弹窗的回车提交与自动聚焦。
- **官网布局与文案对齐**：
  - 修复 `.install-notes` 3 张安装说明卡片在桌面端 2 列网格留空的问题，并对齐 `index.html` 与 `zh` 词条的 `hero.platform`、`faq.a6` 文案。

## Capabilities

### New Capabilities

（无新增独立能力，全部变更归属既有能力规格。）

### Modified Capabilities

- `desktop-native-ui`：修复锁屏/退出与保险库异步任务的关闭顺序、终端焦点让渡、凭据编辑/回调安全校验、表单校验与禁用态反馈及 OpenSSH Config 别名匹配边界；优化主机配置弹窗分栏、侧边栏筛选与卡片元信息、端口转发状态与复制交互，以及密钥库/标签/导入/保险库弹窗的引导与键盘可用性。
- `sftp-drawer-ux`：修复批量上传移除项越界 panic、复选框重复文件名与批量完成反馈缺失；优化批量模式高亮、批量预览/进度/结果交互以及权限修改弹窗的预设与按钮语义。
- `sftp-file-transfer`：确保批量传输规划阶段遇到同名目录冲突时立即阻断其所有子项，与执行阶段行为一致。
- `product-homepage`：修正三卡片安装说明的桌面端网格布局并保持 HTML 与中文词条文案一致。

## Impact

- 桌面 UI：`internal/desktopui/`（`app.go`, `workspace.go`, `sidebar.go`, `host_modal.go`, `jump_chain.go`, `host_labels.go`, `host_import.go`, `ssh_keys.go`, `forward_panel.go`, `sftp_panel.go`, `sftp_batch_panel.go`, `sftp_mutation.go`, `vault_dialog.go`, `interactive_auth.go`, `theme_tokens.go` 及对应测试）。
- 核心解析与传输：`internal/sshconfig/config.go`、`internal/sshproxy/sftp_batch.go` 及对应单元测试。
- 官网静态站：`website/styles.css`、`website/index.html`、`website/lib/i18n.mjs`。
- 无数据库 schema 变更，不破坏现有加密存储格式与配置兼容性。
