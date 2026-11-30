#!/bin/sh
# InkBridge installer for Linux / macOS.
#
# Usage:
#   curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
#
# Environment overrides:
#   INKBRIDGE_REPO    GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_BRANCH  branch or tag for the Python runtime (default: main)
#   INKBRIDGE_RUNTIME python|go|auto (default: auto: go when a tag is given)
#   INKBRIDGE_TAG     exact release tag, e.g. v1.2.0-r1
#   INKBRIDGE_HOME    install directory (default: ~/.local/share/InkBridge)
#   INKBRIDGE_BIN     command directory (default: ~/.local/bin)

set -u

REPO="${INKBRIDGE_REPO:-robinhoo1973/InkBridge}"
BRANCH="${INKBRIDGE_BRANCH:-main}"
TAG="${INKBRIDGE_TAG:-}"
RUNTIME="${INKBRIDGE_RUNTIME:-auto}"
APP_DIR="${INKBRIDGE_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/InkBridge}"
BIN_DIR="${INKBRIDGE_BIN:-$HOME/.local/bin}"
if [ -n "$TAG" ]; then
  ARCHIVE_URL="${INKBRIDGE_ARCHIVE:-https://github.com/$REPO/archive/refs/tags/$TAG.tar.gz}"
else
  ARCHIVE_URL="${INKBRIDGE_ARCHIVE:-https://github.com/$REPO/archive/refs/heads/$BRANCH.tar.gz}"
fi

say() { printf '%s\n' "$*"; }
die() { printf '错误: %s\n' "$*" >&2; exit 1; }

verify_asset() {
  file="$1"
  asset="$2"
  sums="$3"
  want=$(awk -v f="$asset" '$2 == f {print $1}' "$sums" | head -n1)
  [ -n "$want" ] || die "SHA256SUMS 中没有 $asset"
  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$file" | awk '{print $1}')
  elif command -v shasum >/dev/null 2>&1; then
    got=$(shasum -a 256 "$file" | awk '{print $1}')
  else
    die "缺少 sha256sum 或 shasum，拒绝未校验的安装"
  fi
  [ "$got" = "$want" ] || die "SHA-256 校验失败: $asset"
}

command -v tar >/dev/null 2>&1 || die "缺少 tar"
if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q -O "$2" "$1"; }
else
  die "缺少 curl 或 wget"
fi

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t inkbridge) || die "无法创建临时目录"
trap 'rm -rf "$TMP"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ "$RUNTIME" = "auto" ]; then
  if [ -n "$TAG" ]; then
    RUNTIME=go
  else
    API="${INKBRIDGE_API_BASE:-https://api.github.com}/repos/$REPO/releases/latest"
    if fetch "$API" "$TMP/latest.json" 2>/dev/null; then
      latest=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$TMP/latest.json" | head -n1)
      if [ -n "$latest" ] && grep -q '_go\.\(tar\.gz\|zip\)"' "$TMP/latest.json"; then
        TAG="$latest"
        RUNTIME=go
      else
        RUNTIME=python
      fi
    else
      RUNTIME=python
    fi
  fi
fi
say "安装到 $APP_DIR"
mkdir -p "$APP_DIR" "$BIN_DIR" || die "无法创建安装目录"
# 清理旧版 kws.* 文件和命令，避免与 inkbridge 冲突。
rm -f "$APP_DIR/kws.py" "$APP_DIR/kws.sh" "$APP_DIR/kws.cmd" \
      "$BIN_DIR/kws" "$BIN_DIR/kws.cmd"

if [ "$RUNTIME" = "go" ]; then
  # 迁移到 Go 后删除旧 Python 启动文件；状态目录与外部工具保留。
  rm -f "$APP_DIR/inkbridge.py" "$APP_DIR/inkbridge.sh" "$APP_DIR/inkbridge.cmd" \
        "$APP_DIR/kws.py" "$APP_DIR/kws.sh" "$APP_DIR/kws.cmd" \
        "$BIN_DIR/inkbridge" "$BIN_DIR/kws" "$BIN_DIR/kws.cmd"
  command -v tar >/dev/null 2>&1 || die "缺少 tar"
  case "$(uname -s)" in
    Linux) OS=linux ;;
    Darwin) OS=macos ;;
    *) die "Go 二进制暂不支持此系统: $(uname -s)" ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    arm64|aarch64) ARCH=arm64 ;;
    *) die "Go 二进制暂不支持此架构: $(uname -m)" ;;
  esac
  if [ -z "$TAG" ]; then
    API="${INKBRIDGE_API_BASE:-https://api.github.com}/repos/$REPO/releases/latest"
    fetch "$API" "$TMP/latest.json" || die "无法获取最新 release"
    TAG=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$TMP/latest.json" | head -n1)
  fi
  case "$TAG" in
    v[0-9]*-r[0-9]*) ;;
    *) die "无效 release tag: $TAG" ;;
  esac
  ASSET="inkbridge_${TAG#v}_${OS}_${ARCH}_go.tar.gz"
  BASE="${INKBRIDGE_RELEASE_BASE:-https://github.com/$REPO/releases/download/$TAG}"
  say "下载 InkBridge Go $TAG ($OS/$ARCH)…"
  fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "下载失败: $BASE/$ASSET"
  fetch "$BASE/SHA256SUMS" "$TMP/SHA256SUMS" || die "下载 SHA256SUMS 失败"
  verify_asset "$TMP/$ASSET" "$ASSET" "$TMP/SHA256SUMS"
  mkdir -p "$TMP/go"
  tar -xzf "$TMP/$ASSET" -C "$TMP/go" || die "解压 Go 二进制失败"
  BIN=$(find "$TMP/go" -type f -name inkbridge | head -n1)
  [ -n "$BIN" ] || die "压缩包中没有 inkbridge"
  cp -f "$BIN" "$APP_DIR/inkbridge" || die "复制 Go 二进制失败"
  chmod +x "$APP_DIR/inkbridge"
  GUI_BIN=$(find "$TMP/go" -type f -name inkbridge-gui | head -n1)
  if [ -n "$GUI_BIN" ]; then
    cp -f "$GUI_BIN" "$APP_DIR/inkbridge-gui" || die "复制 GUI 组件失败"
    chmod +x "$APP_DIR/inkbridge-gui"
  fi
  if [ -f "$TMP/go/build-info.json" ]; then
    cp -f "$TMP/go/build-info.json" "$APP_DIR/build-info.json" || true
  fi
  cat > "$BIN_DIR/inkbridge" <<EOF
#!/bin/sh
exec "$APP_DIR/inkbridge" "\$@"
EOF
  chmod +x "$BIN_DIR/inkbridge"
else
  if [ -n "$TAG" ] && [ -z "${INKBRIDGE_ARCHIVE:-}" ]; then
    ASSET="inkbridge_${TAG#v}_source.tar.gz"
    BASE="${INKBRIDGE_RELEASE_BASE:-https://github.com/$REPO/releases/download/$TAG}"
    say "下载 InkBridge 源码 $TAG…"
    fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "下载失败: $BASE/$ASSET"
    fetch "$BASE/SHA256SUMS" "$TMP/SHA256SUMS" || die "下载 SHA256SUMS 失败"
    verify_asset "$TMP/$ASSET" "$ASSET" "$TMP/SHA256SUMS"
    ARCHIVE_FILE="$TMP/$ASSET"
  else
    say "下载 InkBridge ($REPO@$BRANCH)…"
    fetch "$ARCHIVE_URL" "$TMP/inkbridge.tar.gz" || die "下载失败: $ARCHIVE_URL"
    ARCHIVE_FILE="$TMP/inkbridge.tar.gz"
  fi
  mkdir -p "$TMP/src" || die "无法创建临时目录"
  tar -xzf "$ARCHIVE_FILE" -C "$TMP/src" || die "解压失败"
  SRC=""
  for d in "$TMP"/src/*/; do
    if [ -d "$d" ]; then SRC="$d"; break; fi
  done
  [ -n "$SRC" ] || die "压缩包内容为空"
  for f in inkbridge.py inkbridge.sh inkbridge.cmd install.sh install.ps1 install.cmd README.md CHANGELOG.md LICENSE version.txt build-info.json; do
    if [ -f "$SRC/$f" ]; then
      cp -f "$SRC/$f" "$APP_DIR/$f" || die "复制 $f 失败"
    fi
  done
  if [ -d "$SRC/docs" ]; then
    mkdir -p "$APP_DIR/docs"
    cp -R "$SRC/docs/." "$APP_DIR/docs/" 2>/dev/null || true
  fi
  chmod +x "$APP_DIR/inkbridge.sh" "$APP_DIR/install.sh" 2>/dev/null || true
  # 用包装脚本而不是符号链接：inkbridge.sh 依赖自身所在目录定位 inkbridge.py。
  cat > "$BIN_DIR/inkbridge" <<EOF
#!/bin/sh
exec "$APP_DIR/inkbridge.sh" "\$@"
EOF
  chmod +x "$BIN_DIR/inkbridge"
fi

add_path_block() {
  rc="$1"
  grep -F "Added by InkBridge installer" "$rc" >/dev/null 2>&1 && return 0
  {
    printf '\n# Added by InkBridge installer\n'
    printf 'case ":$PATH:" in *":%s:"*) ;; *) export PATH="%s:$PATH" ;; esac\n' "$BIN_DIR" "$BIN_DIR"
  } >> "$rc" 2>/dev/null || true
}

case ":${PATH}:" in
  *":$BIN_DIR:"*) IN_PATH=1 ;;
  *) IN_PATH=0 ;;
esac

if [ "$IN_PATH" -eq 0 ]; then
  case "${SHELL:-}" in
    *zsh) add_path_block "$HOME/.zshrc" ;;
    *bash) add_path_block "$HOME/.bashrc" ;;
    *) add_path_block "$HOME/.profile" ;;
  esac
  # 登录 shell 不一定读取 .bashrc/.zshrc，.profile 兜底。
  add_path_block "$HOME/.profile"
fi

if [ "${INKBRIDGE_SKIP_DEPS:-0}" != "1" ] && [ "$RUNTIME" != "go" ]; then
  say "安装/检查运行组件…"
  if [ -r /dev/tty ]; then
    # curl | bash 时 stdin 已被脚本占用，sudo 需要从终端读取密码。
    "$BIN_DIR/inkbridge" --install --yes < /dev/tty || say "组件安装未全部完成；首次运行 $BIN_DIR/inkbridge 时会再次尝试。"
  else
    "$BIN_DIR/inkbridge" --install --yes || say "组件安装未全部完成；首次运行 $BIN_DIR/inkbridge 时会再次尝试。"
  fi
fi

say ""
say "InkBridge 已安装。"
say "  程序目录: $APP_DIR"
say "  启动命令: inkbridge"
if [ "$IN_PATH" -eq 0 ]; then
  say "  当前终端生效: export PATH=\"$BIN_DIR:\$PATH\""
  say "  新开终端后会自动生效。"
fi
