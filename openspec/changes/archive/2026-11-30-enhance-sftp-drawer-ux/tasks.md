# Tasks

## 1. Backend SFTP directory creation and non-overwriting rename

- [x] 1.1 Add `mkdir` (`SSH_FXP_MKDIR`) and `rename` (`SSH_FXP_RENAME`) helpers to `internal/sshproxy/sftp_protocol.go` and expose `CreateRemoteDir` and `RenameRemoteEntry` (with single-segment name validation and `lstat` target-existence pre-check to prevent silent overwrite) in `internal/sshproxy/sftp.go`; verify with `go test -race ./internal/sshproxy -run TestSFTP` covering valid creation, invalid names, successful rename, and existing-target conflict rejection.

## 2. Right-side split layout and design tokens

- [x] 2.1 Add pre-parsed SFTP vector icons (folder, file, symlink, special file, upload, download, new folder, refresh, home, rename, copy, edit path) in `internal/desktopui/theme_tokens.go` and verify `go test ./internal/desktopui` compiles without SVG parse panics.
- [x] 2.2 Refactor `internal/desktopui/workspace.go` and `App` state to render the SFTP drawer on the right side of the terminal using `ui.SplitPercent` with default ratio (`~0.68`) and `SplitReset`, keeping local tabs free of SFTP controls and disabling terminal `.AutoFocus()` while drawer inputs or modals are active; verify with `go test -race ./internal/desktopui -run TestSFTPPanelRendersWithTerminalTabs`.

## 3. Navigation, filtering, sorting, and virtualized file list

- [x] 3.1 Implement dual-mode path bar in `internal/desktopui/sftp_panel.go` with clickable POSIX breadcrumbs, click-to-edit direct path `TextField` (Enter to navigate, Escape to cancel), Home (`~`) returning to the initial directory, Parent, and Refresh controls; verify with unit tests in `internal/desktopui/sftp_panel_test.go` covering breadcrumb click, direct path submission, and home navigation.
- [x] 3.2 Implement cached in-memory filtering (`ui.SearchField`), hidden-file (`.` prefix) toggle, and sorting (name, size, modified time with directories pinned first) plus human-readable byte size formatting (`formatByteSize`), replacing manual 50-item pagination with virtualized `ui.List`; verify with unit tests in `internal/desktopui/sftp_panel_test.go` covering >50 entries without pagination buttons, dotfile filtering, and directory-first sort order.
- [x] 3.3 Implement row selection, double-click to enter directories, hover action buttons (download, rename, copy full remote path), row metadata tooltips, and right-click `ui.ContextMenuBase` menu (open, download, rename, copy path, new folder, refresh), ensuring symlinks/special files disable download while allowing path copy; verify with `ui.NewTester` tests in `internal/desktopui/sftp_panel_test.go`.

## 4. Drag-and-drop upload, overwrite-only modal, progress dock, and folder/rename modals

- [x] 4.1 Update `preflightRemoteTransfer` in `internal/desktopui/sftp_panel.go` so uploads to non-existent remote targets start immediately without confirmation, while existing-target uploads and downloads open a `ui.DialogBase` + `styleModalPanel` confirmation modal with exact target path and permission/ownership notice; verify with unit tests in `internal/desktopui/sftp_panel_test.go` covering immediate non-overwrite upload, overwrite modal prompt, and modal cancel.
- [x] 4.2 Add native single-file drag-and-drop handling (`ui.DataDragOver` / `ui.DropData`) with a drop-zone overlay displaying the target directory and a testable path-extraction helper that rejects multi-item or directory drops; verify with unit tests in `internal/desktopui/sftp_panel_test.go` covering single regular file drop, multi-file drop rejection, and directory drop rejection.
- [x] 4.3 Replace inline byte-progress text with a compact bottom transfer dock (`ui.Progress` bar, percentage, human-readable transferred/total bytes, direction/filename, and cancel button); verify rendered progress dock state and cancel behavior in `internal/desktopui/sftp_panel_test.go`.
- [x] 4.4 Wire New Folder and Rename `ui.DialogBase` + `styleModalPanel` modals to `CreateRemoteDir` and `RenameRemoteEntry` with local name validation, connection/directory rechecks, and automatic directory refresh on success; verify with `internal/desktopui/sftp_panel_test.go` tests covering valid submit, invalid name rejection, and stale-directory safety.

## 5. Integration verification

- [x] 5.1 Run `go test -race ./...` and `go tool mygo vet .`, confirming all SSH, SFTP, vault lock, and desktop UI tests pass with zero race warnings.
- [x] 5.2 Run `openspec validate enhance-sftp-drawer-ux --strict` and build the macOS Apple Silicon bundle (`make build-desktop-mac-m4`), verifying clean compilation and valid codesign.
