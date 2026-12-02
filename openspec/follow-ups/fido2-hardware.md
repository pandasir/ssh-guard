# FIDO2 实体密钥验收

来源为 [v1.2.0 安全与审计提案的任务 5.3](../changes/archive/2026-12-02-release-v1-2-0-security-audit/tasks.md)。归档时已完成可控 Agent 测试，实体密钥尚未取得。

- [ ] 在 macOS 或 Linux 上，将需要触摸的 OpenSSH 安全密钥身份加载到当前 SSH Agent，运行以下测试。首次签名时触摸密钥，第二次保持不触摸，确认等待可以取消。通过后，将系统、Agent 版本、设备型号和密钥算法写入使用说明。

```sh
SSH_GUARD_FIDO2_REAL=1 go test -v ./internal/sshproxy -run '^TestRealFIDO2AgentTouchAndCancellation$' -count=1
```
