# Spec Delta

## MODIFIED Requirements

### Requirement: Native single-file drag-and-drop upload
The SFTP drawer SHALL accept a single local regular file dropped from the operating system file manager onto the drawer, visually highlighting the target remote directory during drag-over and binding the upload to the displayed connection and directory.

#### Scenario: Drop a single regular file to upload
- **WHEN** the user drags a single local regular file over the connected SFTP drawer and drops it
- **THEN** the drawer shows a drop-zone overlay naming the target directory during drag-over and initiates upload preflight for that file into the displayed directory upon drop

#### Scenario: Drop multiple files or a directory
- **WHEN** the user drops more than one item or drops a directory onto the drawer
- **THEN** the application does not start a transfer and directs the user to the batch upload action

## ADDED Requirements

### Requirement: Native SFTP batch selection and progress
SFTP 抽屉 SHALL 提供添加多个本地文件或目录的批量上传入口、多选远端文件和目录的批量下载入口，以及显示当前项、已处理项数和逐项结果的可取消进度区域。

#### Scenario: Select and start a batch
- **WHEN** 用户选定批次及目标目录并启动
- **THEN** 抽屉显示该批次的主机和目标位置，遇到覆盖时列出确切目标供用户选择。进度显示当前项和已处理项，期间终端保持可用

#### Scenario: A file picker becomes stale
- **WHEN** 用户从文件选择器返回前，连接、抽屉目录或对应保险库状态已失效
- **THEN** 应用放弃该批次，不将旧选择用于新标签或目录

#### Scenario: A batch ends with mixed outcomes
- **WHEN** 批次完成或终止
- **THEN** 抽屉展示逐项结果和失败原因，对未知结果给出原目标路径供核对

### Requirement: Visible controls for remote deletion and permission editing
SFTP 抽屉 SHALL 为普通文件提供删除入口，为普通文件和目录提供权限编辑入口。删除确认 SHALL 显示主机和完整路径，权限确认 SHALL 显示原模式和新模式。

#### Scenario: Rows expose only applicable mutations
- **WHEN** 当前目录同时包含普通文件、目录、符号链接和其他条目
- **THEN** 普通文件提供删除和权限修改，目录提供权限修改。符号链接和其他特殊类型保留复制路径入口且无上述修改入口
