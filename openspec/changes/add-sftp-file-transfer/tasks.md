# Tasks

## 1. SFTP connection and browsing

- [x] 1.1 Select and add a compatible maintained Go SFTP dependency and test server; verify license, dependency resolution, and existing build commands.
- [x] 1.2 Add a lazy, tab-scoped SFTP service on the authenticated SSH client; verify with integration tests that subsystem rejection leaves the terminal usable and does not redial or bypass TOFU.
- [x] 1.3 Implement initial directory resolution, listing, parent navigation and metadata using remote paths; test empty directories, permissions, special files, symlinks and stale results.
- [x] 1.4 Connect SFTP cancellation and channel closure to session close, host deletion, lock and reconnect; test concurrent shutdown, a two-second shared cleanup budget, a stalled subsystem, and stale callbacks with the race detector.

- [x] 1.5 Verify and pin the upstream packet codec. Exercise the serial adapter and private creation permissions against the in-memory SFTP server.

## 2. Safe transfers

- [x] 2.1 Implement single-file streaming upload and download with exclusive temporary siblings and bounded buffers; test byte-for-byte success, private permissions at creation, source handle type checks and large files without whole-file buffering.
- [x] 2.2 Implement platform/server-specific atomic publication and destination type validation; test both branches of the publication matrix, extension absence before copying, same-name conflicts, and unsupported filesystem semantics. Windows runtime acceptance is tracked in 4.3.
- [x] 2.3 Implement cancellation, partial cleanup and progress reporting; test permission failures, bounded cancellation, known pre-publication failure, lost publication acknowledgement, and failure to clean a temporary file.
- [x] 2.4 Verify SFTP payloads are excluded from `.cast` recordings and no new credential storage or listening port is introduced using integration tests and resource inspection.

## 3. Native desktop workflow

- [x] 3.1 Add connected-tab remote file panel with listing, navigation, refresh and clear errors; verify local, disconnected and locked states disable access and terminal interaction remains responsive.
- [x] 3.2 Add native local-file and save-location selection for macOS and Windows, binding the original connection and paths before the picker, with overwrite confirmation and unsupported-type feedback. Verify stale picker results in automated tests and exercise both native pickers and their cancellation on macOS.
- [x] 3.3 Add per-tab transfer status, progress, cancellation and completion feedback; verify tab switching, simultaneous tabs, disconnect and reconnect do not apply stale results.
- [x] 3.4 Update user documentation with supported platforms, single-file scope, remote link race limitations, safe publication compatibility, permissions, cleanup and unknown outcomes; verify instructions match the implemented UI.

- [ ] 3.5 Verify native upload and save dialogs on Windows x64, including selecting a file or destination and cancelling each dialog without starting a transfer.

## 4. Integration verification

- [x] 4.1 Run `go test -race ./...` and `go tool mygo vet .`, addressing regressions in SSH, vault, terminal and recording behavior.
- [x] 4.2 Exercise the packaged macOS Apple Silicon build against OpenSSH SFTP. Verify directory navigation, refresh, upload, download, cancellation during transfer, reconnect and vault lock.
- [ ] 4.3 Exercise the packaged Windows x64 build against an SFTP-capable SSH server. Verify directory navigation, upload, download, cancellation, reconnect, vault lock and staging DACLs on a supported filesystem.

### Platform verification

- Ran the race suite and MyGo vet on macOS. The protocol tests exercised an in-memory SFTP server and the system OpenSSH SFTP subsystem, including upload, download, overwrite, cancellation, missing extensions, target conflicts, and a lost publication acknowledgement.
- On 2026-11-30, exercised the signed macOS arm64 app bundle with isolated data and a local OpenSSH SFTP subsystem. Open and Save dialogs both handled selection and cancellation. The app navigated into a directory, returned to its parent, and refreshed its listing. Upload and download matched the original bytes, with mode 0600 on both destinations. Cancelling a 24 MiB upload after progress was visible left no final file or staging file. A server-side disconnect exposed Reconnect in the same tab, and the reconnected tab browsed and downloaded successfully. Locking returned to the vault screen.
- Cross-compiled the Windows amd64 app and built the application files with MyGo. The Windows native pickers, staging DACL, and packaged workflow require a Windows runtime.
