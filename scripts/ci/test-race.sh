#!/usr/bin/env bash
set -euo pipefail

# v2.1.0: 122/210 desktop tests, 533/463 seconds on Intel. Using one
# expression and its complement also puts newly added tests in a shard.
ai_tests='^Test(Agent|AI|Chat|Memory|HostMemory|Observation|Remediation|Fleet)'
race=(go test -race -count=1 -v -timeout=35m)
case "$1" in
  desktop-ai)
    "${race[@]}" -run "$ai_tests" ./internal/desktopui
    ;;
  desktop-other)
    "${race[@]}" -skip "$ai_tests" ./internal/desktopui
    ;;
  packages)
    # Let Go run other packages in parallel without filtering their test names.
    desktop=$(go list -race ./internal/desktopui)
    all=$(go list -race ./...)
    packages=()
    while IFS= read -r pkg; do
      if [[ "$pkg" != "$desktop" ]]; then
        packages+=("$pkg")
      fi
    done <<< "$all"
    "${race[@]}" "${packages[@]}"
    ;;
  macos)
    # Exercise the real system sftp-server, embedded terminal library,
    # platform shortcuts and native process/connection teardown on both Macs.
    "${race[@]}" -run '^Test(Darwin|LocalTerminalTab|LocalAndSSHTabs|TabConnLifecycle|LazyTerminalRuntime|HardwareSigningDrained|NonBlockingCloseAndReconnect|LockVaultAndShutdown|SFTPRoundTrip|SFTPOpenSSH)' ./internal/desktopui ./internal/sshproxy
    ;;
  *) echo "Unknown race shard: $1" >&2; exit 2 ;;
esac
