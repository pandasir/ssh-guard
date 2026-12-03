#!/usr/bin/env bash
set -euo pipefail

archive="$(realpath "$1")"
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

export GDK_BACKEND=x11 NO_AT_BRIDGE=1 LANG=C.UTF-8
export SSH_GUARD_DATA_DIR="$work/vault" XDG_CONFIG_HOME="$work/config"
export XDG_CACHE_HOME="$work/cache" XDG_DATA_HOME="$work/data"
cd "$work"
if ! xvfb-run -a -s '-screen 0 1440x1000x24 -nolisten tcp' bash -euxc '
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
  window=$(timeout 25s xdotool search --sync --onlyvisible --classname "^ssh-guard$" | head -n 1)
  test -n "$window"
  test -f "$SSH_GUARD_DATA_DIR/ssh_guard.db"
  kill -0 "$pid"
  xdotool windowfocus --sync "$window"
  xdotool mousemove --sync --window "$window" 8 8
  xdotool click 1
  sleep 0.2
  xdotool key --clearmodifiers Tab
  xdotool type --clearmodifiers --delay 5 linux-smoke-test
  xdotool key --clearmodifiers Tab
  xdotool type --clearmodifiers --delay 5 linux-smoke-test
  xdotool key --clearmodifiers Return
  sleep 2
  for attempt in {1..15}; do
    if grep -q "$3" "/proc/$pid/maps"; then
      break
    fi
    xdotool mousemove --sync --window "$window" 8 8
    xdotool click 1
    xdotool key --clearmodifiers ctrl+shift+t
    sleep 1
  done
  grep -F "$3" "/proc/$pid/maps" >/dev/null
  grep -q libgtk-3 "/proc/$pid/maps"
  if grep -qiE "libwebkit|javascriptcore" "/proc/$pid/maps"; then
    exit 1
  fi
' smoke "$work/app/ssh-guard" "$work/launch.log" "$work/app/libghostty-vt.so"; then
  cat "$work/launch.log" >&2
  exit 1
fi
