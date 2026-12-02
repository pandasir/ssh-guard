# SFTP 抽屉增量规格

## ADDED Requirements

### Requirement: Native remote text editor
SFTP 抽屉 SHALL 提供绑定原主机、窗格、会话和完整远端路径的原生小文件编辑器。用户须通过显示该目标的保存操作确认替换。

#### Scenario: Open and save a small remote file
- **WHEN** 用户从活动 SSH 窗格双击符合限制的普通文本文件，并在编辑器内确认保存
- **THEN** 编辑器显示绑定的目标和保存结果，保存沿用远端原子替换及审计规则。专用下载入口继续可用

#### Scenario: Ineligible files retain their download workflow
- **WHEN** 双击的普通文件超过 1 MiB 或检测为不支持的文本格式
- **THEN** 抽屉解释编辑限制并提供下载入口。识别为符号链接或特殊文件时，维持已有的安全限制

#### Scenario: The editor remains bound to its original connection
- **WHEN** 用户取消或关闭编辑器、切换活动窗格、断开或重连原会话，或锁库
- **THEN** 编辑器结束并清除明文缓冲，不会将数据提交到其他窗格或新连接。未完成操作按现有取消规则报告

### Requirement: Toggleable follow-terminal-directory mode
SFTP 抽屉 SHALL 提供按窗格控制的 OSC 7 目录跟随，默认关闭。跟随只作用于已打开的活动 SSH 窗格抽屉。

#### Scenario: Follow a directory from the active pane
- **WHEN** 用户开启跟随，活动窗格在抽屉可导航时报告有效目录
- **THEN** 抽屉通过原连接列出该目录，显示实际路径，不改变其他窗格的目录或自动打开抽屉

#### Scenario: Manual navigation and in-flight actions take precedence
- **WHEN** 用户关闭跟随、切换窗格、进行手动导航或正在编辑、确认或传输
- **THEN** 抽屉忽略或延后旧提示，不打断手头操作，也不把已选目标换成提示目录。无法列出的路径保留当前目录，并给出非阻塞反馈

## MODIFIED Requirements

### Requirement: Resizable right-side SFTP drawer layout
When SFTP is open in a connected SSH pane, the application SHALL display that pane's remote file drawer to the right of the terminal workspace with a draggable divider so the SSH workspace retains full vertical height, and SHALL keep SFTP actions hidden in local tabs.

#### Scenario: Open SFTP drawer beside terminal
- **WHEN** the user opens SFTP from a connected SSH workspace
- **THEN** the drawer appears beside the terminal workspace and uses the active pane's connection and directory. Switching panes shows the newly active pane's own drawer state

#### Scenario: Reset drawer width
- **WHEN** the user double-clicks the drawer's split handle
- **THEN** the drawer returns to its default width

#### Scenario: Local tab hides SFTP drawer
- **WHEN** the user switches to a local terminal tab
- **THEN** the SFTP drawer and its toggle are hidden and the local terminal occupies the full workspace width

### Requirement: Direct file and folder row interactions
The SFTP drawer SHALL support selecting rows, opening directories or eligible small text files via double-click, revealing quick row actions on hover, and opening a context menu for common file and directory actions.

#### Scenario: Double-click enters a directory
- **WHEN** the user double-clicks a directory row while the drawer is idle
- **THEN** the drawer navigates into that directory

#### Scenario: Copy full remote path
- **WHEN** the user invokes the copy-path action from a row hover control or context menu
- **THEN** the entry's full remote POSIX path is copied to the system clipboard and a brief confirmation is shown

#### Scenario: Non-transferable entry actions
- **WHEN** a row represents a symbolic link or special file
- **THEN** downloading and editing are unavailable for that row while copying its remote path remains available
