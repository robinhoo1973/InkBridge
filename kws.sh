#!/bin/sh
set -u
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PY=""

is_ok_python() {
  "$1" -c 'import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)' >/dev/null 2>&1
}

for c in python3.13 python3.12 python3.11 python3.10 python3 python; do
  if command -v "$c" >/dev/null 2>&1 && is_ok_python "$c"; then
    PY="$c"
    break
  fi
done

if [ -z "$PY" ]; then
  OS=$(uname -s)
  if [ "$OS" = "Darwin" ] && command -v brew >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via Homebrew..."
    brew install python@3.13 || true
    for c in /opt/homebrew/bin/python3.13 /usr/local/bin/python3.13 python3.13; do
      if command -v "$c" >/dev/null 2>&1 && is_ok_python "$c"; then PY="$c"; break; fi
    done
  elif command -v apt-get >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via apt..."
    sudo apt-get update
    sudo apt-get install -y python3 python3-pip || true
    for v in 3.13 3.12 3.11 3.10 ""; do
      if [ -n "$v" ]; then c="python$v"; else c="python3"; fi
      if command -v "$c" >/dev/null 2>&1 && is_ok_python "$c"; then PY="$c"; break; fi
      if [ -n "$v" ]; then sudo apt-get install -y "python$v" >/dev/null 2>&1 || true; fi
    done
  fi
fi

if [ -z "$PY" ]; then
  echo "Python 3.10+ could not be installed automatically."
  echo "macOS: brew install python@3.13"
  echo "Debian/Ubuntu: sudo apt install python3 python3-pip"
  exit 1
fi

"$PY" "$DIR/kws.py" --check-deps >/dev/null 2>&1 || "$PY" "$DIR/kws.py" --install --yes
exec "$PY" "$DIR/kws.py" "$@"
