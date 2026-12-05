# Spec Delta

## ADDED Requirements

### Requirement: Navigate SFTP drawer from clicked terminal file paths
When the user `Cmd+Click`s (macOS) or `Ctrl+Click`s (Windows/Linux) a remote file path printed in a connected SSH terminal pane (excluding `pty_jump` sessions where SFTP is unavailable), the application SHALL open that pane's SFTP drawer if closed and navigate to the target directory (or the parent directory when the clicked path refers to a file), reusing the pane's authenticated SSH connection and path safety rules.

#### Scenario: Clicking an absolute remote path opens and navigates the pane SFTP drawer
- **WHEN** the user `Cmd/Ctrl+Click`s a valid absolute path such as `/var/log/nginx/error.log:42` in a connected SSH pane
- **THEN** the application strips any `:line:col` suffix, opens the pane's SFTP drawer if not already open, navigates to the target directory (or parent directory when the target is a regular file), and leaves other panes' SFTP drawers unchanged

#### Scenario: Clicking a path in an ineligible session fails safely
- **WHEN** the user `Cmd/Ctrl+Click`s a file path in a disconnected SSH pane, a `pty_jump` pane, or a local terminal tab, or the remote path cannot be listed
- **THEN** the application does not disrupt the active terminal or alter other panes' SFTP state, and surfaces non-blocking feedback when a connected SFTP lookup fails
