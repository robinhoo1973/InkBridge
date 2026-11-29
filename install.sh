#!/bin/sh
# InkBridge installer for Linux / macOS.
#
# Usage:
#   curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
#
# Environment overrides:
#   INKBRIDGE_REPO   GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_BRANCH branch or tag (default: main)
#   INKBRIDGE_HOME   install directory (default: ~/.local/share/InkBridge)
#   INKBRIDGE_BIN    command directory (default: ~/.local/bin)

set -u

REPO="${INKBRIDGE_REPO:-robinhoo1973/InkBridge}"
BRANCH="${INKBRIDGE_BRANCH:-main}"
APP_DIR="${INKBRIDGE_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/InkBridge}"
BIN_DIR="${INKBRIDGE_BIN:-$HOME/.local/bin}"
ARCHIVE_URL="${INKBRIDGE_ARCHIVE:-https://github.com/$REPO/archive/refs/heads/$BRANCH.tar.gz}"

say() { printf '%s\n' "$*"; }
die() { printf '错误: %s\n' "$*" >&2; exit 1; }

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

say "下载 InkBridge ($REPO@$BRANCH)…"
fetch "$ARCHIVE_URL" "$TMP/inkbridge.tar.gz" || die "下载失败: $ARCHIVE_URL"

mkdir -p "$TMP/src" || die "无法创建临时目录"
tar -xzf "$TMP/inkbridge.tar.gz" -C "$TMP/src" || die "解压失败"
SRC=""
for d in "$TMP"/src/*/; do
  if [ -d "$d" ]; then SRC="$d"; break; fi
done
[ -n "$SRC" ] || die "压缩包内容为空"

say "安装到 $APP_DIR"
mkdir -p "$APP_DIR" "$BIN_DIR" || die "无法创建安装目录"
# 清理旧版 kws.* 文件和命令，避免与 inkbridge 冲突。
rm -f "$APP_DIR/kws.py" "$APP_DIR/kws.sh" "$APP_DIR/kws.cmd" \
      "$BIN_DIR/kws" "$BIN_DIR/kws.cmd"
for f in inkbridge.py inkbridge.sh inkbridge.cmd install.sh install.ps1 install.cmd README.md CHANGELOG.md LICENSE; do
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
write_launcher() {
  target="$1"
  cat > "$target" <<EOF
#!/bin/sh
exec "$APP_DIR/inkbridge.sh" "\$@"
EOF
  chmod +x "$target"
}
write_launcher "$BIN_DIR/inkbridge"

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

if [ "${INKBRIDGE_SKIP_DEPS:-0}" != "1" ]; then
  say "安装/检查运行组件…"
  if [ -r /dev/tty ]; then
    # curl | bash 时 stdin 已被脚本占用，sudo 需要从终端读取密码。
    "$APP_DIR/inkbridge.sh" --install --yes < /dev/tty || say "组件安装未全部完成；首次运行 $BIN_DIR/inkbridge 时会再次尝试。"
  else
    "$APP_DIR/inkbridge.sh" --install --yes || say "组件安装未全部完成；首次运行 $BIN_DIR/inkbridge 时会再次尝试。"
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
