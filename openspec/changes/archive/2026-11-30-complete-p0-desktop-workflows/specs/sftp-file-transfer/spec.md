# Spec Delta

## MODIFIED Requirements

### Requirement: Upload and download regular files
The application SHALL support uploading a selected local regular file to the displayed remote directory and downloading a selected remote regular file to a user-selected local path using native file selection. Directory trees SHALL use the batch transfer flow.

#### Scenario: Successful upload
- **WHEN** the user selects a local regular file and confirms upload to the current remote directory
- **THEN** the application transfers its contents, reports success, and refreshes the directory listing

#### Scenario: Successful download
- **WHEN** the user selects a remote regular file and chooses a local destination
- **THEN** the application transfers its contents and reports success at the chosen path

#### Scenario: Unsupported source type
- **WHEN** the user selects a directory in the single-file flow or selects a symbolic link or other unsupported file type for transfer
- **THEN** the application directs directory transfers to the batch flow, rejects any unsupported type observed in preflight, and checks the opened source handle is a regular file before copying. The UI documents that SFTP v3 cannot guarantee that remote paths stay unchanged between requests

## ADDED Requirements

### Requirement: Confirmed remote file deletion
应用 SHALL 允许用户在已连接的 SSH 标签中，经展示原主机和完整路径的二次确认后，删除当前目录中的单个远端普通文件。应用 SHALL 验证目标路径和类型，拒绝已观察到的符号链接、目录、特殊文件或失效选择。

#### Scenario: Deletion is confirmed or declined
- **WHEN** 用户请求删除远端普通文件
- **THEN** 只有确认后才发送删除请求，成功后刷新原目录。取消确认时不发出删除请求

#### Scenario: A remote mutation loses its acknowledgement
- **WHEN** 删除或权限修改请求已发送，但连接中断或未在有界等待内收到服务端确认
- **THEN** 应用标记结果未知并显示原路径，提示重新连接后核对，不自动重试

### Requirement: Octal remote file and directory permissions
应用 SHALL 允许用户查看并在确认后更新远端普通文件或目录的标准读、写、执行权限。接受三位八进制或带一个前导零的四位表示，并显示当前模式与提交模式。

#### Scenario: User changes a supported mode
- **WHEN** 用户对同一个已验证条目确认输入 `640`、`0640` 或其他有效权限
- **THEN** 应用只提交该条目的权限变化，不递归，不新增特殊权限位。若目标已有特殊权限位，确认页明确显示本次会清除它们。成功后刷新权限

#### Scenario: Mode or target is invalid
- **WHEN** 权限含非八进制字符或试图设置特殊位，或者目标已失效或被发现为符号链接或特殊文件
- **THEN** 应用不提交修改，保留用户可见的校验错误

### Requirement: Bounded recursive batch transfer
应用 SHALL 支持在同一已认证会话内向所选远端目录上传多项本地文件和目录，以及将选定的多个远程文件和目录下载到同一指定本地目录。遍历 SHALL 有界并保留安全的相对目录结构。每个文件 SHALL 沿用现有的私有暂存、覆盖确认和原子发布保障。

#### Scenario: A batch includes nested and empty directories
- **WHEN** 用户确认包含普通文件、嵌套目录及空目录的上传或下载
- **THEN** 应用在选定根下重建目录层级，逐文件发布并报告逐项结果，终端仍可交互

#### Scenario: A path is unsafe or enumeration is incomplete
- **WHEN** 批次遇到超限、无法完整列出目录、观察到链接或特殊文件、重叠选择、越界路径或不兼容的本地文件名
- **THEN** 应用拒绝相关项并给出原因。目标路径不得越出选定目录，达到枚举限制时不得把未完整枚举的目录报告为成功

#### Scenario: Conflicts or partial success occur
- **WHEN** 批量预检遇到既有目标，或传输中出现取消、失败或断线
- **THEN** 只覆盖明确确认的普通文件，保持未授权目标原状。已成功发布的文件和已创建的目录按原状保留，应用报告成功、跳过、失败、取消及结果未知的条目，不自动重试结果未知的发布
