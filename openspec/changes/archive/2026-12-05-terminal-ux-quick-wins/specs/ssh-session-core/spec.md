# Spec Delta

## ADDED Requirements

### Requirement: Session-scoped OSC 133 command completion metadata
The SSH session core SHALL observe bounded OSC 133 command lifecycle sequences (`133;C` command execution start and `133;D[;<exit_code>]` command completion) on the authenticated target PTY output stream and emit session-scoped completion metadata (execution duration and optional exit code) without altering the terminal byte stream or recording pipeline.

#### Scenario: Command start and exit code are reported with elapsed duration
- **WHEN** an authenticated SSH session receives `OSC 133;C` followed later by `OSC 133;D;0` or `OSC 133;D;1`
- **THEN** the session emits a completion event bound to that session carrying the elapsed duration and parsed exit code while leaving terminal output and `.cast.enc` recording unchanged

#### Scenario: Malformed or oversized OSC 133 sequences are ignored safely
- **WHEN** the PTY stream contains a malformed, incomplete, or oversized (`> 4 KiB`) OSC 133 sequence
- **THEN** the bounded observer ignores the sequence without allocating unbounded memory, blocking the PTY pump, or disrupting existing OSC 7 directory tracking
