#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 2 ]]; then
  echo "usage: $0 <archive.tar.gz|already-installed.deb> <amd64|arm64>" >&2
  exit 2
fi
package="$(realpath "$1")"
arch="$2"
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
case "$arch" in
  amd64) machine='Advanced Micro Devices X86-64' ;;
  arm64) machine='AArch64' ;;
  *) exit 2 ;;
esac
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
case "$package" in
  *.tar.gz)
    app="$work/app"
    mkdir "$app"
    tar -xzf "$package" -C "$app"
    ;;
  *.deb)
    # CI owns installation and removal. This check only runs the installed app.
    app=/opt/ssh-guard
    version="$(dpkg-deb -f "$package" Version)"
    test "${package##*/}" = "ssh-guard_${version}_${arch}.deb"
    test "$(dpkg-deb -f "$package" Package)" = ssh-guard
    test "$(dpkg-deb -f "$package" Architecture)" = "$arch"
    test "$(dpkg-query -W -f='${Status} ${Version} ${Architecture}' ssh-guard)" = "install ok installed $version $arch"
    depends="$(dpkg-deb -f "$package" Depends)"
    grep -Fq 'libgtk-3-0t64' <<<"$depends"
    grep -Fq 'fonts-noto-cjk' <<<"$depends"
    desktop=/usr/share/applications/ssh-guard.desktop
    desktop-file-validate "$desktop"
    grep -Fxq "Exec=$app/ssh-guard" "$desktop"
    grep -Fxq 'Icon=ssh-guard' "$desktop"
    test -s /usr/share/icons/hicolor/256x256/apps/ssh-guard.png
    test /usr/bin/ssh-guard -ef "$app/ssh-guard"
    ;;
  *) exit 2 ;;
esac
for file in ssh-guard libghostty-vt.so; do
  readelf -h "$app/$file" | grep -F "$machine"
done
test -x "$app/ssh-guard"
go version -m "$app/ssh-guard" | grep -F 'CGO_ENABLED=0'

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
' smoke "$app/ssh-guard" "$work/launch.log" "$app/libghostty-vt.so" "$script_dir/verify-linux-ui.py"; then
  cat "$work/launch.log" >&2
  exit 1
fi
