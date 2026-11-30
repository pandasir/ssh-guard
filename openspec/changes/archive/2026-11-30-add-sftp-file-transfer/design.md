# Design

## Context

`LiveSession` owns the authenticated `ssh.Client`, PTY, recorder and close lifecycle; closing it currently closes the underlying client. `SessionTab` and `TabConn` own per-tab state, and lock and host deletion close tabs. The SSH handshake already performs strict TOFU and just-in-time credential cleanup. The native UI uses MyGo dialogs and the application has a tight memory budget. See `proposal.md` for motivation.

## Goals / Non-Goals

**Goals:** Reuse the verified connection without a second handshake; isolate SFTP errors from PTY operation; bound resources and prevent partially transferred data from replacing an existing file.

**Non-Goals:** Separate SFTP connections, recursive transfers, queued/background transfers across tabs, file editing, deletion, resume, and server-side privileged operations.

## Decisions

1. **Reuse the authenticated SSH transport.** Own the SFTP subsystem channel explicitly so it can be closed independently of the shell. Wait for only one outstanding SFTP operation per tab. A stuck operation occupies that slot until it drains or the SSH transport closes. Reject opening additional channels while a stalled channel is unresolved.
2. **Use the upstream SFTP packet codec with one request in flight.** The v2 preview client stalled after a lost acknowledgement in verification. Use its packet codec for a narrow serial adapter that requests exclusive creation with a mode and returns directly on channel loss. Use the v1 server as an independent test fixture. Exclude transfer data and credentials from recordings and logs.
3. **Bind operations before invoking dialogs.** Store the original live connection, tab/panel identity, selected path, and current directory. Recheck the identity and selection after any asynchronous callback or confirmation. Display the exact target in the confirmation. Change directories using POSIX paths and show the server's initial directory.
4. **Validate types at the path and the open handle.** Inspect source and target with `Lstat` or the local equivalent, then verify that the opened source handle is a regular file before reading. Use OS no-follow support for local sources. The remote check rejects observed links and special files. SFTP v3 cannot atomically enforce that the server path stays bound to the inspected entry.
5. **Stage privately before publication.** Exclusively create an unpredictable staging sibling with mode `0600` on POSIX/SFTP and an owner-only DACL on Windows. Check remote mode through the handle before sending bytes. Use a fixed-size copy buffer, report throttled byte progress, and verify that writes and close succeeded before publication. Replacement creates a file with the staged file's ownership, ACL and permissions. State this in the confirmation and keep new files private by default.
6. **Distinguish publication semantics.**

   | Destination | Initially absent | Confirmed replacement |
   | --- | --- | --- |
   | Remote OpenSSH-compatible | Use advertised `hardlink@openssh.com` v1 to publish without replacing an entry, then remove the staging name | Use advertised `posix-rename@openssh.com` v1 to publish by atomic replacement |
   | macOS | Same-directory hard link followed by removal of the staging name | Same-directory atomic rename |
   | Windows | Same-directory move without replace | Same-directory move with replace on a supported filesystem |

   Reject missing remote extensions before copying and surface filesystem refusals without falling back to truncate/delete. A directory that disallows hard links can still be browsed or downloaded from. Recheck confirmed targets before publishing. Concurrent mutation after that last check remains possible. Never delete a final path during cleanup. If the remote publish request was sent and the reply was lost, report an unknown result and show the exact target for manual verification. Give the publish reply 15 seconds before triggering the bounded cancellation path.
7. **Bound cancellation and lifecycle cleanup.** Stop starting new work after cancellation. Give cleanup up to two seconds, then interrupt the SFTP channel and surface an unconfirmed cancellation if necessary. A final publish already in flight can still succeed and must report success or uncertainty accordingly. During lock and app exit, cancel all tabs first and share one two-second cleanup budget across them. Then close the underlying SSH transport to release blocked SFTP and PTY work. Keep pending callbacks tied to their original generation so they cannot mutate a reconnected tab.

## Risks / Trade-offs

- [Different server and filesystem semantics] → Verify on OpenSSH as well as the in-memory server, with extension-off, rename rejection and target conflict cases.
- [Cleanup cannot be confirmed after a stall or network loss] → Report the temporary path when known. Preserve the unknown-publication result and avoid automatic retry.
- [Large listings and files] → Use bounded copy buffers and progress updates. Render only a bounded slice of each directory listing.
- [Native save dialogs and Windows filesystem policies] → Verify picker cancellation and private staging on both targets. Refuse staging when the local filesystem cannot apply the requested protections.

## Migration Plan

No database migration is required. Ship behind the connected-tab action; existing hosts and sessions remain compatible. Roll back by removing the action and SFTP integration; already transferred files are user data and are not removed.
