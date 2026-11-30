# Proposal

## Why

The initial SFTP file panel in `internal/desktopui/sftp_panel.go` is a fixed-height (`280px`) bottom strip with raw text rows, manual 50-item pagination, static path display, inline confirmation prose, and byte-only progress text. It compresses vertical terminal space and feels disconnected from the rest of SSH-Guard's Midnight Navy native desktop UI, making everyday file browsing and transfers tedious.

## What Changes

- **Replace bottom SFTP strip with a resizable right-side drawer**: Use `ui.Split` / `ui.SplitPercent` beside the Ghostty terminal so opening SFTP preserves full terminal vertical height and allows dragging the divider (with double-click reset).
- **Upgrade navigation, filtering, and sorting**: Add clickable path breadcrumbs with click-to-edit direct path input, quick Home (`~`) / Parent / Refresh actions, in-directory instant `ui.SearchField` filtering, a hidden-files (`.` prefix) toggle, and column/mode sorting (name, size, modified time) with directories always pinned first.
- **Modernize the file list and interactions**: Replace manual 50-item pagination with a virtualized scrollable list, SVG type icons (directory, regular file, symlink, special file), human-readable file sizes (`B/KB/MB/GB`), hover metadata/actions (download, rename, copy remote path), double-click to enter directories, and a right-click context menu.
- **Streamline uploads, drag-and-drop, progress, and overwrite confirmation**:
  - Support native OS single-file drag-and-drop directly into the drawer with a drop-zone overlay targeting the displayed directory.
  - Skip the redundant confirmation step when uploading to a non-existent remote target; show a unified `styleModalPanel` modal confirmation only when replacing an existing destination (preserving all existing destination/permission warnings and atomic staging guarantees).
  - Replace inline byte text with a compact bottom transfer dock featuring a `ui.Progress` bar, percentage, human-readable transferred/total bytes, and one-click cancellation.
- **Add lightweight remote management actions**: Support creating remote directories (`SSH_FXP_MKDIR`) and renaming remote entries (`SSH_FXP_RENAME`, non-overwriting SFTP v3 semantics) through the existing single-operation `withSFTP` lifecycle and modal input dialogs.

## Capabilities

### New Capabilities
- `sftp-drawer-ux`: Resizable right-side SFTP drawer workspace, interactive path navigation (breadcrumbs + direct path entry), virtualized file list with filtering/sorting/context actions, native single-file drag-and-drop upload, overwrite-only modal confirmation, visual transfer progress dock, and remote directory creation and entry renaming.

### Modified Capabilities
<!-- No existing archived specs under openspec/specs/ are modified; note that the in-flight change `add-sftp-file-transfer` defines the baseline SFTP transport and safety model, and this change refines its desktop upload-confirmation UX so non-overwrite uploads start immediately while overwrite confirmation remains mandatory. -->

## Impact

- **Desktop UI**: `internal/desktopui/workspace.go`, `internal/desktopui/sftp_panel.go`, `internal/desktopui/theme_tokens.go` (new SFTP SVG icons), `internal/desktopui/sftp_panel_test.go`.
- **SFTP Backend**: `internal/sshproxy/sftp_protocol.go`, `internal/sshproxy/sftp.go`, `internal/sshproxy/sftp_test.go` (adding `mkdir` and non-overwriting `rename` methods reusing `withSFTP`).
- **Dependencies**: None. Uses widgets already provided by `github.com/egoist/mygo/ui` (`SplitPercent`, `List`, `Breadcrumbs`, `SearchField`, `Progress`, `DropData`, `DataDragOver`, `ContextMenuBase`, `DialogBase`) and standard SFTP v3 packets from `github.com/pkg/sftp/v2/encoding/ssh/filexfer`.
- **Security & Privacy**: Preserves all existing zero-trust, single-connection reuse, private `0600` staging, atomic publish, bounded cancellation, and `.cast` recording exclusion guarantees. Remote deletion remains intentionally out of scope.
