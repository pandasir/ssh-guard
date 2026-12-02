# SSH 会话核心增量规格

## ADDED Requirements

### Requirement: Guarded snippet insertion and execution
SSH 会话 SHALL 对 Snippets 的填入和直接执行应用目标主机的有效守卫规则及审计确认，即使该主机关掉了手工输入拦截。片段 SHALL 为有界单条命令，拒绝内嵌换行和终端控制字符。片段守卫审计 SHALL 记录决定和关联元数据，避免落盘明文命令。

#### Scenario: Insert performs preflight and waits for submission
- **WHEN** 用户将有效片段填入已通过 OSC 133 主提示符校验的目标窗格
- **THEN** 守卫先检查片段并拦截硬阻断命中。通过预检时显示可编辑的本地草稿，提交前不写 PTY。后续实际提交按编辑后的命令执行守卫，命中确认规则时使用原会话一次性确认

#### Scenario: Execute follows the original guard outcomes
- **WHEN** 用户明确选择在就绪的目标 shell 直接执行片段
- **THEN** 守卫许可时提交一次，硬阻断时显示原因并记录拦截，要求确认时只有原会话的有效请求及成功写入的放行审计可以释放一次原提交

#### Scenario: No submission from an ineligible or stale pane
- **WHEN** 目标处于认证、PTY 跳板引导、全屏应用、待确认、断连或锁库状态，或应用无法确认 OSC 133 主提示符已就绪及输入为空
- **THEN** 应用拒绝未开始的操作或丢弃过期操作，避免向错误的 shell 发送片段或 Enter。尚在有效连接中的暂存片段取消时清除对应未提交输入

### Requirement: Session-scoped OSC 7 working-directory hints
SSH 会话 SHALL 从已认证目标的 PTY 输出识别有界的 OSC 7 目录提示，并绑定到产生提示的会话和连接代次。解析只提供目录提示，终端输出和现有录像链路继续正常工作。

#### Scenario: Valid control string produces a directory hint
- **WHEN** 目标 PTY 发出合法 file URI 格式的 OSC 7，包括跨输出块或使用 BEL、ST 结束的序列
- **THEN** 应用接受与当前会话目标匹配或省略主机名的 URI，并发出解码后合法的绝对 POSIX 路径

#### Scenario: Invalid and stale hints have no navigation effect
- **WHEN** 序列破损、超限、包含控制字符、使用不受支持的 URI 形式、指向其他主机，或来自认证、PTY 跳板引导阶段或已失效连接
- **THEN** 应用忽略提示，不改变 SFTP 目录或启动新的连接

## MODIFIED Requirements

### Requirement: High-risk command interception with inline warning and audit trail
When command guard is enabled for a host, the SSH session core SHALL provide best-effort client-side fat-finger protection by tracking interactive line edits and analyzing submitted shell commands on newline submission. It SHALL apply the effective built-in and custom rules before execution and suspend interactive interception inside alternate-screen full-screen programs such as `vim` or `less`. Snippet actions SHALL follow the dedicated guarded snippet requirement.

#### Scenario: High-risk command is blocked and reported inline
- **WHEN** a guard-enabled host uses the default hard-block action and a user submits a matching command, including supported long flags, path normalization, `~`/`$HOME`, `cd` context, wrappers such as `sudo`/`env`/`bash -c`, `systemctl reboot`, `nft flush ruleset` or `wipefs`
- **THEN** the core forwards any preceding complete safe commands from the same chunk, sends Ctrl+C instead of executing the blocked submission, records a `WARN` severity `BLOCKED_CMD` audit entry, writes a red warning to the terminal and active encrypted recording, and invokes any registered block notification with the matched rule name and command

#### Scenario: Alternate-screen applications suspend interception
- **WHEN** remote PTY output enters an alternate screen buffer (e.g., `ESC[?1049h`)
- **THEN** the guard suspends interactive input interception until the remote PTY exits the alternate screen buffer so full-screen editors and pagers are not interrupted

#### Scenario: Guard disabled allows input pass-through
- **WHEN** command guard is disabled for the target host and no snippet insertion is in progress
- **THEN** interactive input bytes are forwarded directly to remote `stdin` without interception

#### Scenario: Host exceptions and rule precedence are deterministic
- **WHEN** a guarded submission matches several rules and the host has exempted selected rules by ID
- **THEN** the guard evaluates the remaining matches, gives any hard block priority over confirmation, and retains the behavior of the built-in rules for hosts with default policy

#### Scenario: Confirmation permits exactly the original submission once
- **WHEN** a submission matches confirmation-only rules and the user confirms while the originating session and request remain valid
- **THEN** the core persists an `OVERRIDE_CMD` entry identifying the host, session, request, matched rules, time and decision before releasing exactly that submission once. Any later pasted lines are discarded and a new submission goes through the rules again

#### Scenario: Cancelled or stale confirmation never sends a submission
- **WHEN** confirmation is cancelled, times out, loses its session, is invalidated by lock or shutdown, or its audit write fails
- **THEN** the core discards the held submission, cancels its pending terminal line when the session is still open, and cannot apply a late confirmation to that session or a replacement connection
