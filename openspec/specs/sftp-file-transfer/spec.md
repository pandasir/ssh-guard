# sftp-file-transfer Specification

## Purpose

Enable local-first browsing and safe single-file transfer over an existing authenticated SSH session in the native desktop workspace.

## Requirements

### Requirement: SFTP is scoped to an authenticated SSH tab
The application SHALL provide SFTP only within a connected SSH tab using that tab's authenticated connection, without opening a separate network listener or requesting stored credentials again.

#### Scenario: Open remote files on a connected host
- **WHEN** the unlocked user opens remote files in a connected SSH tab
- **THEN** the application opens an SFTP channel on that connection and displays the server's initial working directory

#### Scenario: SFTP is unavailable without a live SSH connection
- **WHEN** the active tab is local, disconnected, connecting, or the vault is locked
- **THEN** the remote files action is unavailable and no SFTP connection is initiated

#### Scenario: Server lacks SFTP support
- **WHEN** the server rejects the SFTP subsystem
- **THEN** the application displays an actionable error and the SSH terminal remains usable

### Requirement: Navigate remote directories
The application SHALL display the current remote path and directory entries and allow the user to enter directories, navigate to the parent, and refresh the listing without blocking the terminal.

#### Scenario: Listing and navigation
- **WHEN** the user opens a directory or navigates to its parent
- **THEN** the application displays its path and entries with names, types, sizes for files, and modification times when available. It clearly marks the listing if it reaches the 2,000-entry safety limit

#### Scenario: Listing fails
- **WHEN** the server rejects a directory listing or the connection fails
- **THEN** the application displays the error and does not present the failed directory as a successfully loaded listing

#### Scenario: Symbolic links and special files
- **WHEN** a listing contains symbolic links or special files
- **THEN** the application identifies them without following them automatically and rejects them as transfer sources or overwrite targets when observed during validation

### Requirement: Upload and download regular files
The application SHALL support uploading one selected local regular file to the displayed remote directory and downloading one selected remote regular file to a user-selected local path using native file selection.

#### Scenario: Successful upload
- **WHEN** the user selects a local regular file and confirms upload to the current remote directory
- **THEN** the application transfers its contents, reports success, and refreshes the directory listing

#### Scenario: Successful download
- **WHEN** the user selects a remote regular file and chooses a local destination
- **THEN** the application transfers its contents and reports success at the chosen path

#### Scenario: Unsupported source type
- **WHEN** the user selects a directory, symbolic link, or other non-regular file for transfer
- **THEN** the application rejects any unsupported type observed in preflight and checks the opened source handle is a regular file before copying. The UI documents that SFTP v3 cannot guarantee that remote paths stay unchanged between requests

### Requirement: Bind transfers to the selected connection and paths
The application SHALL bind each transfer to the SSH connection and original directory or file selected before opening a local picker. It SHALL display the destination when confirming an overwrite.

#### Scenario: Session or directory changes while a picker is open
- **WHEN** the user returns from a native picker after switching tabs, changing directories, or reconnecting
- **THEN** the operation uses the original live connection and paths or is rejected if that connection or selection is stale. It never targets the newly active tab or directory

### Requirement: Protect existing destinations and partial transfers
The application SHALL require explicit confirmation before replacing an existing regular file and SHALL avoid exposing an incomplete transfer as the destination file.

#### Scenario: Existing destination
- **WHEN** the selected destination already exists as a regular file
- **THEN** the application asks for confirmation and leaves it unchanged if the user declines

#### Scenario: New destination appears during transfer
- **WHEN** a destination that was absent at confirmation is created before publication
- **THEN** the application does not overwrite it and reports a conflict

#### Scenario: Confirmed replacement
- **WHEN** the user confirms replacement of an existing destination
- **THEN** before confirmation, the application identifies the exact destination and explains that the path may change and the replacement uses the staged file’s permissions and ownership. It publishes only after the complete transfer succeeds

#### Scenario: Transfer fails or is cancelled
- **WHEN** a transfer fails or is cancelled before publication
- **THEN** any pre-existing destination remains unchanged and the application attempts to remove its temporary partial file, reporting the path if cleanup fails

#### Scenario: Result of remote publication is unknown
- **WHEN** the client submits the final remote publish operation but loses the reply or the connection, or receives no reply within 15 seconds
- **THEN** it reports that the result is unknown, identifies the destination, and instructs the user to reconnect and verify. It does not retry publication automatically

#### Scenario: Safe replacement is unavailable
- **WHEN** the server or local filesystem cannot provide the guarantees needed to publish safely
- **THEN** the transfer fails visibly without destructive in-place overwrite. Known missing capabilities are reported before staging or sending file contents

### Requirement: Restrict staging file access
The application SHALL exclusively create staging files with access restricted to the transferring user from creation. If the destination cannot meet that requirement, the application SHALL fail before copying contents.

#### Scenario: Destination file is staged privately
- **WHEN** a transfer creates a staging file
- **THEN** it requests owner-only access from creation and verifies the applicable permissions before copying bytes. The published file inherits the staging file's permissions, ownership and ACL, which can differ from those of a replaced file

### Requirement: Transfer progress and cancellation
The application SHALL display transfer direction, file name, byte progress and final status, and allow the user to cancel an active transfer without blocking terminal interaction.

#### Scenario: User cancels a transfer
- **WHEN** the user cancels an in-progress upload or download
- **THEN** before submission of the final publish operation, the client stops starting new I/O and attempts bounded cleanup. After submission, the result reflects the acknowledgement or unknown outcome. If a server is unresponsive, the UI reports after at most two seconds that cancellation could not be confirmed, with the temporary path when known

### Requirement: SFTP lifecycle and privacy
The application SHALL close the SFTP channel and cancel its operations when its SSH tab disconnects or closes, the host is deleted, the vault locks, or the application exits; SFTP payloads SHALL NOT be included in terminal recordings.

#### Scenario: Vault locks during transfer
- **WHEN** the vault locks while a transfer is active
- **THEN** the application invalidates all transfers immediately, allows at most two seconds total for remote cleanup across tabs, and closes the transports to interrupt pending I/O before completing lock

#### Scenario: Disconnect and reconnect
- **WHEN** the SSH connection ends during browsing or transfer and the user reconnects
- **THEN** the old operations terminate and any new SFTP access uses a newly opened channel rather than resuming the prior transfer

#### Scenario: SFTP content is not recorded
- **WHEN** files are browsed, uploaded, or downloaded alongside a recorded SSH session
- **THEN** the file payloads are not written to the session's `.cast` recording
