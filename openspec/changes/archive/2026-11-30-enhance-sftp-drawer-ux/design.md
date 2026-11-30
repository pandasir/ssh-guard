# Design

## Context

`internal/desktopui/workspace.go` currently stacks the Ghostty terminal above a fixed `280px` bottom panel rendered by `internal/desktopui/sftp_panel.go`. The backend in `internal/sshproxy/sftp.go` and `sftp_protocol.go` provides a serial, single-operation-per-tab SFTP v3 adapter (`withSFTP`) over the tab's existing authenticated `ssh.Client`, with strict `0600` staging, atomic publish, and bounded 2-second cancellation/cleanup. The desktop UI uses `github.com/egoist/mygo/ui` (immediate-mode GPU/CPU native UI) and a unified Midnight Navy design system in `theme_tokens.go`. See `proposal.md` for motivation and `specs/sftp-drawer-ux/spec.md` for behavioral requirements.

## Goals / Non-Goals

**Goals:**
- Deliver a responsive, resizable right-side SFTP drawer that matches SSH-Guard's Midnight Navy aesthetic using existing MyGo UI primitives and zero new third-party dependencies.
- Keep steady-state memory overhead negligible (pre-parsed static SVG icons, cached filtered/sorted slices, virtualized list rendering).
- Preserve all existing zero-trust, single-connection reuse, staging, atomic publish, bounded cancellation, and `.cast` recording exclusion invariants.
- Add safe remote directory creation and non-overwriting entry rename through the same `withSFTP` lifecycle.

**Non-Goals:**
- Dual-pane local + remote file manager.
- Recursive directory upload/download or multi-file transfer queues.
- Remote file deletion or inline remote file editing.
- Automatic tracking of terminal `cd` working directory changes.

## Decisions

1. **Horizontal `ui.SplitPercent` workspace layout (`workspace.go`)**
   - When `active != nil && active.remoteFiles != nil`, wrap the terminal container (`first`) and `renderRemoteFiles` (`second`) inside `ui.SplitPercent(c.Key("workspace-sftp-split"), &a.sftpSplitPct, ...).SplitReset(defaultSFTPSplitPct)`.
   - Default `sftpSplitPct` to `0.68` (leaving ~32% / ~360px for the right drawer on a standard 1180px window) and clamp drawer minimum/maximum usability cleanly. Keeping `sftpSplitPct` on `App` preserves the user's preferred drawer width across SSH tabs while each `SessionTab` continues to own its own `remoteFilePanel` state.
   - *Alternative considered*: Bottom `ui.SplitVertical` table. Rejected because even when resizable, a bottom panel reduces vertical terminal lines for logs and TUIs.

2. **Virtualized `ui.List` with adaptive narrow-drawer rows (`sftp_panel.go`)**
   - Replace the `pageSize = 50` pagination + `ui.Scroll` loop with MyGo's virtualized `ui.List(c, &panel.listState, len(visible), ...)`.
   - Each row renders: static SVG type icon (`iconFolderSVG`, `iconFileSVG`, `iconSymlinkSVG`, `iconSpecialFileSVG`), single-line truncated filename (`Grow(1)`), right-aligned human-readable size (`formatByteSize`), and on row hover reveals compact icon buttons (Download for regular files, Rename, Copy full path). Secondary metadata (modification time and file mode) is shown via row tooltip (and optionally inline when drawer width is wide).
   - Double-clicking a directory row calls `loadRemoteFiles(tab, panel, path.Join(panel.list.Path, entry.Name()))`. Right-clicking opens `ui.ContextMenuBase` with context-aware actions (Open / Download / Rename / Copy Path / New Folder / Refresh).
   - *Alternative considered*: `ui.Table` with fixed columns. Rejected because in a ~340–380px side drawer, multi-column tables truncate filenames severely.

3. **Dual-mode path bar: clickable breadcrumbs + direct path input**
   - Record `panel.homeDir` from the first successful `ListRemoteFiles(ctx, "")` result so the Home (`~`) button always returns to the server's initial working directory.
   - By default, split `panel.list.Path` into POSIX segments and render clickable breadcrumb pills (truncated from the left when deep, with `/` always reachable).
   - Clicking an edit button (or clicking the path bar background) sets `panel.editingPath = true` and focuses a `ui.TextField` initialized with `panel.list.Path`. Pressing Enter submits `loadRemoteFiles(tab, panel, strings.TrimSpace(panel.pathDraft))` and exits edit mode; pressing Escape or clicking cancel exits edit mode without navigating.

4. **Cached in-memory filter, hidden-file toggle, and sorting**
   - Add `filterQuery string`, `showHidden bool`, `sortBy sftpSortField` (`name | size | modTime`), `sortDesc bool`, and a cached `visible []fs.FileInfo` slice on `remoteFilePanel`.
   - Recompute `visible` only when `panel.list` updates or when `filterQuery`, `showHidden`, `sortBy`, or `sortDesc` changes, avoiding per-frame allocations and sorting.
   - Directories are always sorted ahead of non-directories; within each group, entries are ordered by the selected field with case-insensitive name as tie-breaker.

5. **Native single-file drag-and-drop upload (`ui.DataDragOver` / `ui.DropData`)**
   - Attach drop handling to the SFTP drawer container when connected, not busy, and `panel.list.Path != ""`.
   - During `ui.DataDragOver`, render a translucent Midnight Blue dashed overlay over the list area displaying `"松开以上传到 " + panel.list.Path`.
   - On `ui.DropData`, extract local file paths via a small testable helper (`extractDroppedLocalFile`). If more than one path is dropped or the dropped path is a directory/non-regular file, show an error notice in the drawer without starting a transfer. For a single regular file, bind `(live, dir, local, remote)` and feed directly into `preflightRemoteTransfer`, reusing all existing stale-session checks and staging protections.

6. **Overwrite-only modal confirmation and bottom progress dock**
   - In `preflightRemoteTransfer`, remove `|| transfer.upload` from the confirmation gate so only `if exists` sets `panel.pending`. Non-existent remote targets begin `startRemoteTransfer(tab, panel, transfer, false)` immediately.
   - When `panel.pending != nil`, render a centered modal via `ui.DialogBase` + `styleModalPanel` displaying the exact destination (`host:remote` or local path) and the existing permission/ownership replacement notice, with `subtleButton("取消")` and `dangerActionButton("确认覆盖")`.
   - Store structured transfer state (`activeTransfer{upload, fileName, copied, total, cancelling}`) on `remoteFilePanel`. While active, render a compact docked bar at the bottom of the drawer with direction icon, filename, `ui.Progress(c, ratio)`, percentage + `formatByteSize(copied) / formatByteSize(total)`, and a cancel button.

7. **Safe remote directory creation (`SSH_FXP_MKDIR`) and non-overwriting rename (`SSH_FXP_RENAME`)**
   - In `internal/sshproxy/sftp_protocol.go`, add `mkdir(name string) error` using `&sshfx.MkdirPacket{Path: name}` and `rename(oldPath, newPath string) error` using `&sshfx.RenamePacket{OldPath: oldPath, NewPath: newPath}`.
   - In `internal/sshproxy/sftp.go`, expose `CreateRemoteDir(ctx, dir, name)` and `RenameRemoteEntry(ctx, dir, oldName, newName)` via `withSFTP`. Validate `name` / `newName` locally (`validRemoteName` + no control runes), join via `RemoteFilePath`, and for `RenameRemoteEntry` perform an `lstat(newPath)` pre-check before sending `SSH_FXP_RENAME` so even non-strict SFTP servers cannot silently overwrite an existing entry.
   - In `internal/desktopui/sftp_panel.go`, present `ui.DialogBase` + `styleModalPanel` modals for New Folder and Rename, binding `(live, dir, oldName)` before async execution, rechecking `remotePanelConnected` and `panel.list.Path == dir` on completion, and refreshing the directory listing on success.

## Risks / Trade-offs

- **[MyGo drop payload representation across macOS and Windows]** → Isolate path extraction and file-type validation in a pure helper function covered by unit tests, and verify real Finder drag-and-drop on macOS Apple Silicon.
- **[Lenient SFTP servers allowing overwrite on `SSH_FXP_RENAME`]** → Perform an `lstat` existence check on `newPath` inside `RenameRemoteEntry` before sending `SSH_FXP_RENAME`, rejecting any existing target with a clear conflict error.
- **[Terminal focus contention when typing in drawer search/path/modals]** → Only pass `.AutoFocus()` to the terminal view when no drawer text field or modal dialog is active, preventing keystrokes from leaking into the remote shell while typing a filter, path, folder name, or rename target.
- **[Existing tests asserting old button labels]** → Update `internal/desktopui/sftp_panel_test.go` to match the redesigned drawer while keeping all security regression tests (stale picker, vault lock cleanup deadline, local tab isolation) intact.
