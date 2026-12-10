#!/bin/sh
# InkBridge GUI installer for Linux / macOS.
#
# Usage:
#   curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
#
# Environment overrides:
#   INKBRIDGE_REPO         GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_TAG          exact release tag, e.g. v0.1.0-r1
#   INKBRIDGE_HOME         install directory (default: ~/.local/share/InkBridge)
#   INKBRIDGE_BIN          command directory (default: ~/.local/bin)
#   INKBRIDGE_ARCHIVE      local/alternative GUI archive path or URL
#   INKBRIDGE_RELEASE_BASE override release download base URL

set -u

REPO="${INKBRIDGE_REPO:-robinhoo1973/InkBridge}"
TAG="${INKBRIDGE_TAG:-}"
APP_DIR="${INKBRIDGE_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/InkBridge}"
BIN_DIR="${INKBRIDGE_BIN:-$HOME/.local/bin}"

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

case "$(uname -s)" in
  Linux) OS=linux ;;
  Darwin) OS=macos ;;
  *) die "暂不支持此系统: $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) die "暂不支持此架构: $(uname -m)" ;;
esac

LOCAL_ARCHIVE=""
if [ -n "${INKBRIDGE_ARCHIVE:-}" ] && [ -f "$INKBRIDGE_ARCHIVE" ]; then
  LOCAL_ARCHIVE=1
fi
API="${INKBRIDGE_API_BASE:-https://api.github.com}/repos/$REPO/releases/latest"
if [ -z "$TAG" ] && [ -z "$LOCAL_ARCHIVE" ]; then
  fetch "$API" "$TMP/latest.json" || die "无法获取最新 release"
  TAG=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$TMP/latest.json" | head -n1)
fi
if [ -n "$TAG" ]; then
  case "$TAG" in
    v[0-9]*-r[0-9]*) ;;
    *) die "无效 release tag: $TAG" ;;
  esac
fi

if [ -n "$TAG" ]; then
  ASSET="inkbridge_${TAG#v}_${OS}_${ARCH}_go.tar.gz"
else
  ASSET=$(basename "$INKBRIDGE_ARCHIVE")
fi
BASE="${INKBRIDGE_RELEASE_BASE:-https://github.com/$REPO/releases/download/$TAG}"
ARCHIVE="${INKBRIDGE_ARCHIVE:-$BASE/$ASSET}"

say "安装 InkBridge GUI ${TAG:-本地安装包} ($OS/$ARCH) 到 $APP_DIR"
mkdir -p "$APP_DIR" "$BIN_DIR" || die "无法创建安装目录"
# Remove previous launchers from older installs. The bare inkbridge name is
# reused by the new GUI, so the old console binary at that path is replaced
# after the new archive has been verified. Only touch a PATH wrapper that
# points at InkBridge; a user's unrelated command with the same generic name
# must survive.
for wrapper in "$BIN_DIR/inkbridge-gui" "$BIN_DIR/inkbridge" "$BIN_DIR/kws"; do
  # The Go CLI wrapper expands $APP_DIR, so a custom INKBRIDGE_HOME leaves no
  # "InkBridge" marker in the file. Match its exact exec target as well.
  if [ -f "$wrapper" ] && { grep -Eq 'InkBridge|kindle-weread-sync' "$wrapper" 2>/dev/null || grep -qF "exec \"$APP_DIR/${wrapper##*/}\"" "$wrapper" 2>/dev/null; }; then
    rm -f "$wrapper"
  fi
done
if [ -e "$BIN_DIR/inkbridge" ]; then
  die "$BIN_DIR/inkbridge 已存在且不是 InkBridge 的启动器；请移走或改名后重试"
fi
find "$APP_DIR" -maxdepth 1 -type f \( -name 'inkbridge.*' -o -name 'kws.*' \) -delete 2>/dev/null || true

if [ -n "${INKBRIDGE_ARCHIVE:-}" ] && [ -f "$ARCHIVE" ]; then
  cp -f "$ARCHIVE" "$TMP/$ASSET" || die "复制安装包失败"
else
  fetch "$ARCHIVE" "$TMP/$ASSET" || die "下载失败: $ARCHIVE"
  fetch "$BASE/SHA256SUMS" "$TMP/SHA256SUMS" || die "下载 SHA256SUMS 失败"
  verify_asset "$TMP/$ASSET" "$ASSET" "$TMP/SHA256SUMS"
fi

mkdir -p "$TMP/go"
tar -xzf "$TMP/$ASSET" -C "$TMP/go" || die "解压 GUI 安装包失败"
GUI=$(find "$TMP/go" -type f -name inkbridge | head -n1)
[ -n "$GUI" ] || die "压缩包中没有 inkbridge"
# Rename the old binary instead of overwriting it: Linux returns ETXTBSY when
# copying over a running executable, and a failed copy must not lose the old
# GUI. The rename also retires the old console CLI that used this name.
if [ -f "$APP_DIR/inkbridge" ]; then
  mv -f "$APP_DIR/inkbridge" "$APP_DIR/inkbridge.old" || die "备份旧版本失败"
fi
if ! cp -f "$GUI" "$APP_DIR/inkbridge"; then
  [ -f "$APP_DIR/inkbridge.old" ] && mv -f "$APP_DIR/inkbridge.old" "$APP_DIR/inkbridge"
  die "复制 GUI 失败"
fi
rm -f "$APP_DIR/inkbridge.old" "$APP_DIR/inkbridge-gui"
chmod +x "$APP_DIR/inkbridge"
if [ -f "$TMP/go/build-info.json" ]; then
  cp -f "$TMP/go/build-info.json" "$APP_DIR/build-info.json" || true
fi

# User-level desktop integration for tar.gz installs; deb/rpm ship their own.
DATA_DIR="${XDG_DATA_HOME:-$HOME/.local/share}"
if [ -f "$TMP/go/inkbridge.png" ]; then
  ICON_DIR="$DATA_DIR/icons/hicolor/512x512/apps"
  mkdir -p "$ICON_DIR" &&
    cp -f "$TMP/go/inkbridge.png" "$ICON_DIR/inkbridge.png" 2>/dev/null || true
fi
if [ -f "$TMP/go/inkbridge.desktop" ]; then
  APPS_DIR="$DATA_DIR/applications"
  mkdir -p "$APPS_DIR" &&
    sed "s|^Exec=.*|Exec=\"$APP_DIR/inkbridge\"|" "$TMP/go/inkbridge.desktop" \
      > "$APPS_DIR/inkbridge.desktop" 2>/dev/null || true
  if command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database -q "$APPS_DIR" 2>/dev/null || true
  fi
fi

cat > "$BIN_DIR/inkbridge" <<EOF
#!/bin/sh
exec "$APP_DIR/inkbridge" "\$@"
EOF
chmod +x "$BIN_DIR/inkbridge"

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
  add_path_block "$HOME/.profile"
fi

say ""
say "InkBridge GUI 已安装。"
say "  程序目录: $APP_DIR"
say "  启动命令: inkbridge"
if [ "$IN_PATH" -eq 0 ]; then
  say "  当前终端生效: export PATH=\"$BIN_DIR:\$PATH\""
  say "  新开终端后会自动生效。"
fi
