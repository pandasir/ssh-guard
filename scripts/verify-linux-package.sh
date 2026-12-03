#!/usr/bin/env bash
set -euo pipefail

archive="$(realpath "$1")"
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
case "$2" in
  amd64) machine='Advanced Micro Devices X86-64' ;;
  arm64) machine='AArch64' ;;
  *) exit 2 ;;
esac
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/app"
tar -xzf "$archive" -C "$work/app"
for file in ssh-guard libghostty-vt.so; do
  readelf -h "$work/app/$file" | grep -F "$machine"
done
test -x "$work/app/ssh-guard"
go version -m "$work/app/ssh-guard" | grep -F 'CGO_ENABLED=0'

export GDK_BACKEND=x11 NO_AT_BRIDGE=0 LANG=C.UTF-8
export SSH_GUARD_DATA_DIR="$work/vault" XDG_CONFIG_HOME="$work/config"
export XDG_CACHE_HOME="$work/cache" XDG_DATA_HOME="$work/data"
cd "$work"
if ! xvfb-run -a -s '-screen 0 1440x1000x24 -nolisten tcp' dbus-run-session -- bash -euc '
  "$1" >"$2" 2>&1 &
  pid=$!
  cleanup() {
    status=$?
    if (( status != 0 )); then
      echo "SMOKE: application process:" >&2
      ps -o pid=,stat=,cmd= -p "$pid" >&2 || true
      echo "SMOKE: relevant dynamic library mappings:" >&2
      grep -E "libgtk-3|libghostty-vt|libwebkit|javascriptcore" "/proc/$pid/maps" >&2 || true
    fi
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  }
  trap cleanup EXIT
  timeout 45s /usr/bin/python3 "$4" "$pid"
  test -f "$SSH_GUARD_DATA_DIR/ssh_guard.db"
  for attempt in {1..20}; do
    kill -0 "$pid"
    if grep -Fq "$3" "/proc/$pid/maps"; then
      break
    fi
    sleep 1
  done
  if ! grep -Fq "$3" "/proc/$pid/maps"; then
    echo "SMOKE: local terminal did not load the packaged libghostty-vt.so" >&2
    exit 1
  fi
  grep -q libgtk-3 "/proc/$pid/maps"
  if grep -qiE "libwebkit|javascriptcore" "/proc/$pid/maps"; then
    echo "SMOKE: the native application loaded a browser engine" >&2
    exit 1
  fi
  echo "SMOKE: opened the local terminal with the packaged libghostty-vt.so"
' smoke "$work/app/ssh-guard" "$work/launch.log" "$work/app/libghostty-vt.so" "$script_dir/verify-linux-ui.py"; then
  cat "$work/launch.log" >&2
  exit 1
fi
