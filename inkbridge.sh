#!/bin/sh
# InkBridge launcher for Linux / macOS.
set -u
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PY=""

as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    echo "需要 root 权限: $*" >&2
    return 1
  fi
}

is_ok_python() {
  "$1" -c 'import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)' >/dev/null 2>&1
}

find_python() {
  PY=""
  for c in python3.13 python3.12 python3.11 python3.10 python3 python; do
    if command -v "$c" >/dev/null 2>&1 && is_ok_python "$c"; then
      PY="$c"
      return 0
    fi
  done
  return 1
}

install_python() {
  OS=$(uname -s)
  if [ "$OS" = "Darwin" ]; then
    if command -v brew >/dev/null 2>&1; then
      echo "Python 3.10+ not found. Installing via Homebrew..."
      brew install python@3.13 || brew install python@3.12 || true
    else
      return 1
    fi
  elif command -v apt-get >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via apt..."
    as_root apt-get update || true
    as_root apt-get install -y python3 python3-pip || true
    for v in 3.13 3.12 3.11 3.10; do
      as_root apt-get install -y "python$v" >/dev/null 2>&1 || true
    done
  elif command -v dnf >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via dnf..."
    as_root dnf install -y python3 python3-pip || true
    as_root dnf install -y python3.13 >/dev/null 2>&1 || true
  elif command -v yum >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via yum..."
    as_root yum install -y python3 python3-pip || true
  elif command -v pacman >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via pacman..."
    as_root pacman -S --needed --noconfirm python python-pip || true
  elif command -v zypper >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via zypper..."
    as_root zypper --non-interactive install python3 python3-pip || true
  elif command -v apk >/dev/null 2>&1; then
    echo "Python 3.10+ not found. Installing via apk..."
    as_root apk add python3 py3-pip || true
  else
    return 1
  fi

  for c in /opt/homebrew/bin/python3.13 /usr/local/bin/python3.13; do
    if [ -x "$c" ] && is_ok_python "$c"; then
      PY="$c"
      return 0
    fi
  done
  find_python
}

if ! find_python; then
  install_python || true
fi

if [ -z "$PY" ]; then
  echo "Python 3.10+ could not be installed automatically." >&2
  echo "macOS:         brew install python@3.13" >&2
  echo "Debian/Ubuntu: sudo apt install python3 python3-pip" >&2
  echo "Fedora:        sudo dnf install python3 python3-pip" >&2
  echo "Arch:          sudo pacman -S python python-pip" >&2
  echo "openSUSE:      sudo zypper install python3 python3-pip" >&2
  echo "Alpine:        sudo apk add python3 py3-pip" >&2
  exit 1
fi

if [ "${INKBRIDGE_SKIP_DEPS:-0}" != "1" ]; then
  "$PY" "$DIR/inkbridge.py" --check-deps >/dev/null 2>&1 || "$PY" "$DIR/inkbridge.py" --install --yes
fi
exec "$PY" "$DIR/inkbridge.py" "$@"
