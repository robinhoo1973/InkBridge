#!/bin/sh
set -eu
app="${1:-/Applications/InkBridge.app}"
bin="$app/Contents/MacOS/inkbridge-gui"
log=/tmp/inkbridge-macos-gui.log
shot=/tmp/inkbridge-macos-gui.png
[ -x "$bin" ] || { echo "missing $bin" >&2; exit 2; }
"$bin" >"$log" 2>&1 &
pid=$!
sleep 8
if ! kill -0 "$pid" 2>/dev/null; then
  cat "$log" >&2
  exit 1
fi
screencapture -x "$shot" 2>/dev/null || true
kill "$pid"
wait "$pid" 2>/dev/null || true
echo "GUI stayed alive; screenshot: $shot"
