#!/usr/bin/env python3
"""kindle-weread-sync

KOReader WeRead 缓存 EPUB -> AZW3 -> Kindle 原生书架 (documents/) 同步工具，
并可从 My Clippings.txt 提取 Kindle 原生阅读器的高亮/笔记，导出合并文件，
可选通过 weread-omni (非官方微信读书 API) 回写到微信读书账号。

交互模式默认运行。非交互选项见 --help。
"""

from __future__ import annotations

import argparse
import base64
import contextlib
import io
import string
import hashlib
import html
import json
import os
import platform
import random
import re
import shlex
import shutil
import ssl
import subprocess
import sys
import threading
if os.name == "nt":
    import ctypes
try:
    import curses
except ImportError:  # Windows: pip install windows-curses
    curses = None
CURSES_OK = curses is not None
import tarfile
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
import zipfile
from dataclasses import dataclass, field
from difflib import SequenceMatcher
from html.parser import HTMLParser
from pathlib import Path
from typing import Any, Iterable

try:
    import truststore
    truststore.inject_into_ssl()
    TRUSTSTORE_ACTIVE = True
except Exception:
    TRUSTSTORE_ACTIVE = False

APP = "inkbridge"
IS_WINDOWS = os.name == "nt"
IS_MACOS = sys.platform == "darwin"
HOME = Path.home()
if IS_WINDOWS:
    _default_state = Path(os.environ.get("LOCALAPPDATA", HOME)) / "kindle-weread-sync"
elif IS_MACOS:
    _default_state = HOME / "Library/Application Support/kindle-weread-sync"
else:
    _default_state = HOME / ".local/share/kindle-weread-sync"
STATE_DIR = Path(os.environ.get("INKBRIDGE_STATE_DIR", _default_state))
STAGE_DIR = STATE_DIR / "azw3"
NOTES_DIR = STATE_DIR / "notes"
STATE_FILE = STATE_DIR / "state.json"
LEDGER_FILE = STATE_DIR / "ledger.json"
MOUNT_LABEL = "Kindle"

CACHE_SUBDIR = Path("koreader/weread/cache")
CLIPPINGS_NAME = "My Clippings.txt"

# ---------------------------------------------------------------- version

EMBEDDED_VERSION = "1.2.0"
__version__ = EMBEDDED_VERSION


def _read_release_info() -> tuple[str, int]:
    version, build = EMBEDDED_VERSION, 0
    here = Path(__file__).resolve().parent
    candidates = [here, Path.cwd()]
    for base in candidates:
        info = base / "build-info.json"
        if info.is_file():
            try:
                data = json.loads(info.read_text(encoding="utf-8"))
                if isinstance(data, dict):
                    version = str(data.get("version") or version)
                    build = int(data.get("build") or 0)
                    break
            except Exception:
                continue
    if build == 0:
        for base in candidates:
            vf = base / "version.txt"
            if vf.is_file():
                try:
                    text = vf.read_text(encoding="utf-8").strip()
                    if re.fullmatch(r"\d+\.\d+\.\d+", text):
                        version = text
                except Exception:
                    pass
                break
    env_version = os.environ.get("INKBRIDGE_VERSION", "").strip()
    if env_version:
        version = env_version
    try:
        env_build = int(os.environ.get("INKBRIDGE_BUILD", "0"))
    except ValueError:
        env_build = 0
    if env_build > 0:
        build = env_build
    return version, build


VERSION, BUILD = _read_release_info()


def format_version() -> str:
    return f"{VERSION}-r{BUILD}" if BUILD > 0 else VERSION


# ---------------------------------------------------------------- utilities


def enable_windows_console() -> None:
    if not IS_WINDOWS:
        return
    try:
        k32 = ctypes.windll.kernel32
        k32.SetConsoleOutputCP(65001)
        k32.SetConsoleCP(65001)
        handle = k32.GetStdHandle(-11)
        mode = ctypes.c_uint32()
        if k32.GetConsoleMode(handle, ctypes.byref(mode)):
            k32.SetConsoleMode(handle, mode.value | 0x0004)  # ENABLE_VIRTUAL_TERMINAL_PROCESSING
    except Exception:
        pass
    try:
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")
        sys.stderr.reconfigure(encoding="utf-8", errors="replace")
    except Exception:
        pass


def eprint(*a: Any) -> None:
    print(*a, file=sys.stderr)


def run(
    cmd: list[str],
    *,
    check: bool = True,
    capture: bool = True,
    timeout: int | None = None,
    encoding: str | None = None,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess:
    try:
        r = subprocess.run(
            cmd,
            text=True,
            capture_output=capture,
            timeout=timeout,
            encoding=encoding,
            errors="replace" if encoding else None,
            env=env,
        )
    except FileNotFoundError:
        # Must be an Exception subclass: callers catch Exception, and a
        # SystemExit raised inside a worker thread silently kills the thread.
        raise RuntimeError(f"缺少命令: {cmd[0]}") from None
    if check and r.returncode != 0:
        out = (r.stdout or "") + (r.stderr or "")
        raise RuntimeError(f"命令失败 ({r.returncode}): {' '.join(cmd)}\n{out.strip()[-2000:]}")
    return r


def sudo(cmd: list[str]) -> subprocess.CompletedProcess:
    """尽量免密 sudo；失败时允许交互输入密码。"""
    if not IS_WINDOWS and hasattr(os, "geteuid") and os.geteuid() == 0:
        # Already root (e.g. Alpine/BusyBox, which usually has no sudo).
        return subprocess.run(cmd, text=True, capture_output=True)
    try:
        r = subprocess.run(["sudo", "-n", *cmd], text=True, capture_output=True)
    except FileNotFoundError:
        return subprocess.CompletedProcess(cmd, 127, "", "未找到 sudo 命令")
    if r.returncode != 0 and sys.stdin.isatty():
        r = subprocess.run(["sudo", *cmd], text=True, capture_output=True)
    return r


class OperationCancelled(Exception):
    """用户取消了正在进行的下载或转换。"""


def check_cancel(cancel: threading.Event | None) -> None:
    if cancel is not None and cancel.is_set():
        raise OperationCancelled("已取消")


def load_json(path: Path, default: Any) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        # OSError covers missing/unreadable files; ValueError covers both
        # JSONDecodeError and UnicodeDecodeError from a corrupted file.
        return default


def save_json(path: Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(value, ensure_ascii=False, indent=2), encoding="utf-8")
    tmp.replace(path)


def norm_title(s: str) -> str:
    s = unicodedata.normalize("NFKC", s or "").lower()
    s = re.sub(r"\s+", "", s)
    return s


def fat_name(title: str) -> str:
    name = re.sub(r'[<>:"/\\|?*\x00-\x1f]', "_", title).strip().rstrip(". ")
    return name or "untitled"


def human_size(n: int | None) -> str:
    if not n:
        return "-"
    size = float(n)
    for unit in ("B", "KB", "MB", "GB"):
        if size < 1024 or unit == "GB":
            return f"{size:.0f}{unit}" if unit == "B" else f"{size:.1f}{unit}".replace(".0", "")
        size /= 1024
    return str(size)


def disp_width(text: str) -> int:
    """终端显示宽度：CJK 全角按 2 列计。"""
    width = 0
    for ch in str(text):
        if unicodedata.combining(ch):
            continue
        width += 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1
    return width


def disp_truncate(text: str, width: int) -> str:
    text = str(text)
    if width <= 0:
        return ""
    if disp_width(text) <= width:
        return text
    out: list[str] = []
    used = 0
    for ch in text:
        cw = 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1
        if used + cw > max(0, width - 1):
            out.append("…")
            break
        out.append(ch)
        used += cw
    return "".join(out)


def wrap_disp(text: str, width: int) -> list[str]:
    out: list[str] = []
    cur = ""
    used = 0
    for ch in str(text):
        cw = 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1
        if used + cw > width and cur:
            out.append(cur)
            cur, used = "", 0
        cur += ch
        used += cw
    out.append(cur)
    return out


def pad(text: str, width: int, align: str = "<") -> str:
    text = disp_truncate(text, width)
    gap = max(0, width - disp_width(text))
    if align == ">":
        return " " * gap + text
    if align == "^":
        left = gap // 2
        return " " * left + text + " " * (gap - left)
    return text + " " * gap


# ---------------------------------------------------------------- Kindle mount


def _windows_volume_label(root: str) -> str:
    try:
        buf = ctypes.create_unicode_buffer(261)
        ok = ctypes.windll.kernel32.GetVolumeInformationW(
            ctypes.c_wchar_p(root), buf, 261, None, None, None, None, 0
        )
        return buf.value if ok else ""
    except Exception:
        return ""


def windows_volumes() -> list[tuple[str, str]]:
    out: list[tuple[str, str]] = []
    if not IS_WINDOWS:
        return out
    for letter in string.ascii_uppercase:
        root = f"{letter}:\\"
        if not os.path.exists(root):
            continue
        out.append((root, _windows_volume_label(root).strip()))
    return out


def find_kindle_partition() -> tuple[str, str] | None:
    if IS_MACOS:
        base = Path("/Volumes")
        try:
            for entry in base.iterdir():
                if "kindle" not in entry.name.lower():
                    continue
                if (entry / "documents").is_dir():
                    return str(entry), str(entry)
        except OSError:
            pass
        return None
    if IS_WINDOWS:
        for root, label in windows_volumes():
            if "kindle" in label.lower():
                return root, root
        return None
    try:
        r = run(["lsblk", "-J", "-o", "NAME,LABEL,TYPE,MOUNTPOINT"])
    except Exception:
        return None
    try:
        data = json.loads(r.stdout)
    except json.JSONDecodeError:
        return None

    found: list[tuple[str, str]] = []

    def walk(devs: list[dict]) -> None:
        for d in devs:
            if (d.get("label") or "") == MOUNT_LABEL:
                mp = d.get("mountpoint") or d.get("mountpoints") or ""
                if isinstance(mp, list):
                    mp = next((m for m in mp if m), "")
                found.append((f'/dev/{d.get("name")}', str(mp or "")))
            walk(d.get("children") or [])

    walk(data.get("blockdevices") or [])
    return found[0] if found else None


def ensure_mounted() -> tuple[Path, bool]:
    """返回 (documents 的上级挂载点, 是否由本进程挂载)。"""
    part = find_kindle_partition()
    if not part:
        msg = f"未找到标签为 {MOUNT_LABEL} 的分区。请连接 Kindle 并解锁/退出 USB 模式。"
        if IS_WINDOWS:
            vols = windows_volumes()
            listing = "；".join(f"{root} [{label or '无卷标'}]" for root, label in vols) or "无可用盘符"
            msg += f"\n当前盘符: {listing}"
            msg += "\n若资源管理器只把 Kindle 显示为便携设备(MTP)、没有盘符，本工具无法直接写入 USB 存储。"
        raise SystemExit(msg)
    dev, mp = part
    if mp:
        root = Path(mp)
        if IS_WINDOWS:
            probe = root / "documents"
            if not probe.is_dir():
                raise SystemExit(f"未找到 Kindle documents 目录: {probe}")
            return root, False
        probe = root / "documents"
        try:
            writable = os.access(probe if probe.is_dir() else root, os.W_OK)
        except OSError:
            writable = False
        if not writable:
            if IS_MACOS:
                raise SystemExit(f"无法写入 {root}。请在 Finder 中确认 Kindle 以读写方式挂载。")
            # vfat 的 remount 会忽略 uid/dmask 变化，需卸载后按用户可写重挂
            sudo(["umount", str(root)])
            opts = f"uid={os.getuid()},gid={os.getgid()},iocharset=utf8"
            r = sudo(["mount", "-o", opts, dev, str(root)])
            if r.returncode != 0:
                raise SystemExit(f"挂载点不可写且重挂载失败: {root}\n{r.stderr.strip()}")
            # We umounted and remounted it ourselves, so cleanup must unmount.
            return root, True
        return root, False

    user = os.environ.get("USER") or HOME.name
    target = Path(f"/media/{user}/{MOUNT_LABEL}")
    try:
        target.parent.mkdir(parents=True, exist_ok=True)
    except OSError:
        # /media may be root-owned; sudo mkdir -p below creates the parent.
        pass
    if not target.exists():
        r = sudo(["mkdir", "-p", str(target)])
        if r.returncode != 0:
            raise SystemExit(f"创建挂载点失败: {target}\n{r.stderr.strip()}")
    opts = f"uid={os.getuid()},gid={os.getgid()},iocharset=utf8"
    r = sudo(["mount", "-o", opts, dev, str(target)])
    if r.returncode != 0:
        raise SystemExit(f"挂载 {dev} 失败:\n{r.stderr.strip()}")
    return target, True


def unmount(root: Path) -> None:
    if IS_WINDOWS:
        print("Windows 请使用「安全删除硬件」弹出 Kindle。")
        return
    if IS_MACOS:
        r = run(["diskutil", "unmount", str(root)], check=False)
        if r.returncode == 0:
            print(f"已卸载 {root}，可安全拔线。")
        else:
            eprint(f"卸载失败: {(r.stderr or r.stdout).strip()}")
        return
    try:
        run(["sync"])
    except Exception:
        pass
    r = sudo(["umount", str(root)])
    if r.returncode == 0:
        print(f"已卸载 {root}，可安全拔线。")
    else:
        eprint(f"卸载失败，请手动 umount: {r.stderr.strip()}")


# ---------------------------------------------------------------- My Clippings


@dataclass
class Clipping:
    clip_title: str
    clip_author: str
    kind: str  # highlight | note | bookmark
    location: int | None
    location_end: int | None
    text: str
    added: str
    note: str = ""

    def stable_key(self) -> str:
        payload = json.dumps(
            [self.clip_title, self.kind, self.text, self.note, self.location, self.location_end, self.added],
            ensure_ascii=False,
        )
        return hashlib.sha1(payload.encode("utf-8")).hexdigest()


TYPE_PATTERNS = (
    ("highlight", re.compile(r"(your highlight|的?标注|标注)", re.I)),
    ("note", re.compile(r"(your note|的?笔记|笔记)", re.I)),
    ("bookmark", re.compile(r"(your bookmark|的?书签|书签)", re.I)),
)
LOC_PATTERNS = (
    re.compile(r"Location\s+(\d+)(?:\s*-\s*(\d+))?", re.I),
    re.compile(r"位置\s*#?\s*(\d+)(?:\s*-\s*(\d+))?"),
    re.compile(r"\bon page\s+#?(\d+)(?:\s*-\s*(\d+))?", re.I),
    re.compile(r"第\s*(\d+)(?:\s*-\s*(\d+))?\s*页"),
)
ADDED_RE = re.compile(r"(Added on .+|添加于 .+|添加时间[:：].+)$", re.I)


def parse_meta(meta: str) -> tuple[str, int | None, int | None, str]:
    kind = "highlight"
    for name, pat in TYPE_PATTERNS:
        if pat.search(meta):
            kind = name
            break
    loc = loc_end = None
    for pat in LOC_PATTERNS:
        m = pat.search(meta)
        if m:
            loc = int(m.group(1))
            loc_end = int(m.group(2)) if m.group(2) else loc
            break
    added_m = ADDED_RE.search(meta)
    added = added_m.group(1).strip() if added_m else ""
    return kind, loc, loc_end, added


def read_clippings(path: Path) -> list[Clipping]:
    raw = path.read_bytes().decode("utf-8-sig", errors="replace")
    text = raw.replace("\r\n", "\n").replace("\r", "\n")
    chunks = re.split(r"(?m)^={10,}[ \t]*$", text)
    out: list[Clipping] = []
    for chunk in chunks:
        lines = chunk.strip("\n").split("\n")
        if len(lines) < 2:
            continue
        header = lines[0].strip()
        if not header:
            continue
        meta_idx = next((i for i, ln in enumerate(lines) if ln.startswith("- ")), None)
        if meta_idx is None:
            continue
        clip_title, clip_author = header, ""
        m = re.match(r"^(.*)\(([^()]*)\)\s*$", header)
        if m:
            clip_title, clip_author = m.group(1).strip(), m.group(2).strip()
        kind, loc, loc_end, added = parse_meta(lines[meta_idx])
        body = "\n".join(lines[meta_idx + 1 :]).strip("\n")
        body = body.strip()
        if not body:
            continue
        out.append(Clipping(clip_title, clip_author, kind, loc, loc_end, body, added))
    return out


def group_and_pair(clippings: Iterable[Clipping]) -> dict[tuple[str, str], list[Clipping]]:
    """按 Kindle 书名+作者分组；笔记条目并入对应高亮（规则同 Kindle Mate）。"""
    groups: dict[tuple[str, str], list[Clipping]] = {}
    for c in clippings:
        groups.setdefault((c.clip_title, c.clip_author), []).append(c)
    for items in groups.values():
        last_highlight: Clipping | None = None
        highlights: list[Clipping] = []
        for c in items:
            if c.kind == "highlight":
                last_highlight = c
                highlights.append(c)
            elif c.kind == "note" and last_highlight is not None:
                # A note written later for an older highlight appears after
                # newer highlights in My Clippings.txt, so prefer the
                # highlight whose location range contains the note.
                target = None
                if c.location is not None:
                    for h in reversed(highlights):
                        start = h.location
                        end = h.location_end if h.location_end is not None else start
                        if start is not None and end is not None and start <= c.location <= end:
                            target = h
                            break
                target = target or last_highlight
                target.note = (target.note + "\n" + c.text).strip()
                c.kind = "consumed-note"
    for items in groups.values():
        items[:] = [c for c in items if c.kind != "consumed-note"]
    return groups


def match_group_to_book(books: list["Book"], clip_title: str, clip_author: str = "") -> "Book | None":
    ct = norm_title(clip_title)
    ca = norm_title(clip_author)
    exact: list["Book"] = []
    prefixed: list["Book"] = []
    best: tuple[float, "Book"] | None = None
    for b in books:
        bt = norm_title(b.title)
        if not bt:
            continue
        if ct == bt:
            exact.append(b)
        elif ct.startswith(bt):
            prefixed.append(b)
        score = SequenceMatcher(None, ct, bt).ratio()
        if best is None or score > best[0]:
            best = (score, b)
    # Exact titles win: a prefix match such as "三体" must not swallow
    # "三体II" when both books exist.
    for pool in (exact, prefixed):
        if not pool:
            continue
        if ca:
            for b in pool:
                if norm_title(b.author) == ca:
                    return b
        return max(pool, key=lambda b: len(norm_title(b.title)))
    if best and best[0] >= 0.92:
        return best[1]
    return None


# ---------------------------------------------------------------- EPUB chapter index


class _TextCollector(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.parts: list[str] = []
        self._skip = 0

    def handle_starttag(self, tag: str, attrs: Any) -> None:
        if tag in ("script", "style", "head"):
            self._skip += 1

    def handle_endtag(self, tag: str) -> None:
        if tag in ("script", "style", "head") and self._skip:
            self._skip -= 1

    def handle_data(self, data: str) -> None:
        if not self._skip:
            self.parts.append(data)


def norm_text(s: str) -> str:
    s = s.replace("﻿", "").replace("​", "")
    return re.sub(r"\s+", "", s)


def strip_html(html_bytes: bytes) -> str:
    try:
        src = html_bytes.decode("utf-8", errors="replace")
    except Exception:
        src = html_bytes.decode("latin-1", errors="replace")
    p = _TextCollector()
    p.feed(src)
    return "".join(p.parts)


@dataclass
class Chapter:
    title: str
    href: str
    text: str


class EpubIndex:
    def __init__(self, path: Path) -> None:
        self.path = path
        self.chapters: list[Chapter] = []
        self._load()

    def _load(self) -> None:
        with zipfile.ZipFile(self.path) as z:
            names = set(z.namelist())
            opf_path = self._find_opf(z, names)
            opf_dir = str(Path(opf_path).parent).replace("\\", "/")
            if opf_dir == ".":
                opf_dir = ""
            opf = z.read(opf_path).decode("utf-8", errors="replace")
            manifest: dict[str, tuple[str, str]] = {}
            spine_ids: list[str] = []
            m = re.search(r"<manifest[^>]*>(.*?)</manifest>", opf, re.S | re.I)
            if m:
                for item in re.finditer(r"<item\b([^>]*)/?>", m.group(1), re.I):
                    attrs = dict(re.findall(r'([\w:-]+)\s*=\s*"([^"]*)"', item.group(1)))
                    iid = attrs.get("id")
                    href = attrs.get("href")
                    if iid and href:
                        mtype = attrs.get("media-type", "")
                        # EPUB3 marks its navigation document via
                        # properties="nav"; keep a marker in the media-type
                        # so _parse_toc can find toc.xhtml as well as nav.xhtml.
                        if "nav" in attrs.get("properties", "").split():
                            mtype += "+nav"
                        manifest[iid] = (href, mtype)
            m = re.search(r"<spine[^>]*>(.*?)</spine>", opf, re.S | re.I)
            if m:
                spine_ids = [x.group(1) for x in re.finditer(r'<itemref\b[^>]*idref\s*=\s*"([^"]+)"', m.group(1), re.I)]
            nav_titles = self._parse_toc(z, names, opf_dir, manifest)
            for iid in spine_ids:
                if iid not in manifest:
                    continue
                href, mtype = manifest[iid]
                if "html" not in mtype and not re.search(r"\.x?html?$", href, re.I):
                    continue
                full = self._join(opf_dir, href)
                if full not in names:
                    continue
                text = strip_html(z.read(full))
                title = self._chapter_title(nav_titles, href, full, text)
                self.chapters.append(Chapter(title or Path(href).stem, full, text))

    @staticmethod
    def _join(base: str, href: str) -> str:
        href = urllib.parse.unquote(href.split("#", 1)[0])
        return str(Path(base, href)).replace("\\", "/") if base else href

    def _find_opf(self, z: zipfile.ZipFile, names: set[str]) -> str:
        try:
            cont = z.read("META-INF/container.xml").decode("utf-8", errors="replace")
            m = re.search(r'full-path\s*=\s*"([^"]+)"', cont)
            if m and m.group(1) in names:
                return m.group(1)
        except KeyError:
            pass
        for n in names:
            if n.lower().endswith(".opf"):
                return n
        raise ValueError(f"EPUB 无 OPF: {self.path}")

    def _parse_toc(self, z: zipfile.ZipFile, names: set[str], opf_dir: str, manifest: dict[str, tuple[str, str]]) -> list[tuple[str, str]]:
        """返回 [(href, title)]，href 为相对 OPF 目录的路径。"""
        toc: list[tuple[str, str]] = []
        ncx = next((href for href, mt in manifest.values() if "dtbncx" in mt), None)
        if ncx:
            full = self._join(opf_dir, ncx)
            if full in names:
                try:
                    x = z.read(full).decode("utf-8", errors="replace")
                    map_m = re.search(r"<navMap\b[^>]*>(.*?)</navMap>", x, re.S | re.I)
                    block = map_m.group(1) if map_m else x
                    # Pair each <text> with the next <content> instead of
                    # matching <navPoint> blocks: the non-greedy block regex
                    # stops at the first nested </navPoint> and loses children.
                    last_text = ""
                    for tag in re.finditer(
                        r"<text\b[^>]*>(.*?)</text>|<content\b[^>]*src\s*=\s*\"([^\"]+)\"",
                        block,
                        re.S | re.I,
                    ):
                        if tag.group(2) is None:
                            last_text = html.unescape(re.sub(r"<[^>]+>", "", tag.group(1))).strip()
                        elif last_text:
                            href = self._join(str(Path(full).parent).replace("\\", "/"), tag.group(2))
                            toc.append((href, last_text))
                            last_text = ""
                except Exception:
                    pass
        if not toc:
            nav_href = next((href for href, mt in manifest.values() if "nav" in mt), None)
            nav_items = [href for href, _ in manifest.values() if href.lower().endswith("nav.xhtml")]
            for cand in dict.fromkeys(([nav_href] if nav_href else []) + nav_items):
                if not cand:
                    continue
                full = self._join(opf_dir, cand)
                if full not in names:
                    continue
                try:
                    x = z.read(full).decode("utf-8", errors="replace")
                    for a in re.finditer(r"<a\b[^>]*href\s*=\s*\"([^\"]+)\"[^>]*>(.*?)</a>", x, re.S | re.I):
                        href = self._join(str(Path(full).parent).replace("\\", "/"), a.group(1))
                        toc.append((href, html.unescape(re.sub(r"<[^>]+>", "", a.group(2))).strip()))
                    if toc:
                        break
                except Exception:
                    continue
        return toc

    @staticmethod
    def _chapter_title(toc: list[tuple[str, str]], href: str, full: str, text: str) -> str:
        href_norm = urllib.parse.unquote(href.split("#", 1)[0])
        for src, title in toc:
            if src == full:
                return title
        for src, title in toc:
            if src.endswith("/" + href_norm):
                return title
        # Only trust a basename match when it is unambiguous: different
        # directories can legally contain the same chapter filename.
        base = Path(href_norm).name
        base_titles = [title for src, title in toc if Path(src).name == base]
        if len(set(base_titles)) == 1:
            return base_titles[0]
        return ""

    def find_text(self, needle: str) -> tuple[Chapter | None, bool]:
        n = norm_text(needle)
        if len(n) < 4:
            return None, False
        # Normalizing every chapter on every lookup is O(notes × book size);
        # cache it once per EpubIndex so large clipping sets stay responsive.
        if not hasattr(self, "_norm_texts"):
            self._norm_texts = [norm_text(ch.text) for ch in self.chapters]
        texts: list[str] = self._norm_texts
        hits = [ch for ch, text in zip(self.chapters, texts) if n in text]
        if len(hits) == 1:
            return hits[0], True
        if len(hits) > 1:
            return hits[0], False
        # 退化：首尾片段同时出现
        head, tail = n[:20], n[-20:]
        candidates = [ch for ch, text in zip(self.chapters, texts) if head in text and tail in text]
        if len(candidates) == 1:
            return candidates[0], True
        return (candidates[0], False) if candidates else (None, False)


# ---------------------------------------------------------------- Book model


@dataclass
class Book:
    book_id: str
    title: str
    author: str
    epub: Path | None
    cache_dir: Path
    staged: Path
    shelf: Path | None = None
    notes_count: int = 0
    new_notes: list[Clipping] = field(default_factory=list)
    status: str = "待转换"
    stale: bool = False
    source: str = "local"
    fmt: str = "epub"
    in_weread: bool = False
    on_koreader: bool = False
    cover_url: str = ""
    state: dict[str, Any] = field(default_factory=dict)


def scan_books(root: Path, state: dict[str, Any]) -> list[Book]:
    cache = root / CACHE_SUBDIR
    docs = root / "documents"
    book_state = state.get("books") or {}
    if not isinstance(book_state, dict):
        book_state = {}
    books: list[Book] = []
    cache_dirs = sorted(cache.iterdir()) if cache.is_dir() else []
    for d in cache_dirs:
        if not d.is_dir():
            continue
        epubs = sorted(d.glob("*- full.epub"))
        if not epubs:
            continue
        epub = epubs[0]
        meta = load_json(d / "metadata.json", {})
        title = str(meta.get("title") or epub.name.replace(" - full.epub", ""))
        author = str(meta.get("author") or "")
        bid = str(meta.get("book_id") or d.name)
        shelf = docs / f"{fat_name(title)}.azw3"
        b = Book(
            book_id=bid,
            title=title,
            author=author,
            epub=epub,
            cache_dir=d,
            staged=STAGE_DIR / f"{bid}.azw3",
            shelf=shelf if shelf.exists() else None,
            on_koreader=True,
            cover_url=str(meta.get("cover") or meta.get("coverUrl") or ""),
            state=book_state.get(bid, {}) if isinstance(book_state.get(bid, {}), dict) else {},
        )
        epub_size = epub.stat().st_size
        try:
            recorded = int(b.state.get("epub_size")) if b.state.get("epub_size") else None
        except (TypeError, ValueError):
            recorded = None
        try:
            recorded_shelf = int(b.state.get("shelf_size")) if b.state.get("shelf_size") else None
        except (TypeError, ValueError):
            recorded_shelf = None
        try:
            recorded_mtime = int(b.state.get("epub_mtime")) if b.state.get("epub_mtime") else None
        except (TypeError, ValueError):
            recorded_mtime = None
        shelf_size = b.shelf.stat().st_size if b.shelf else None
        epub_changed = (recorded is not None and recorded != epub_size) or (
            recorded_mtime is not None and recorded_mtime != int(epub.stat().st_mtime)
        )
        shelf_changed = recorded_shelf is not None and shelf_size is not None and recorded_shelf != shelf_size
        # Only fall back to comparing filesystem timestamps when no state was
        # recorded (cross-filesystem vfat clocks can be skewed).
        staged_outdated = (
            recorded is None and recorded_mtime is None
            and b.staged.exists() and b.staged.stat().st_mtime < epub.stat().st_mtime
        )
        b.stale = epub_changed or shelf_changed or staged_outdated
        if b.shelf and not b.stale:
            b.status = "已入书架"
        elif b.staged.exists():
            b.status = "已转换待复制"
        else:
            b.status = "待转换"
        if b.stale:
            b.status = "有更新"
        books.append(b)
    # 非越狱 Kindle 或 Pi 端下载的 EPUB（不在 Kindle 存储里）
    pi_root = STATE_DIR / "epub"
    known = {b.book_id for b in books}
    if pi_root.is_dir():
        for d in sorted(pi_root.iterdir()):
            if not d.is_dir() or d.name in known:
                continue
            epubs = sorted(d.glob("*.epub"))
            if not epubs:
                continue
            epub = epubs[0]
            title = epub.name.replace(" - full.epub", "").replace(".epub", "")
            shelf = docs / f"{fat_name(title)}.azw3"
            b = Book(
                book_id=d.name,
                title=title,
                author="",
                epub=epub,
                cache_dir=d,
                staged=STAGE_DIR / f"{d.name}.azw3",
                shelf=shelf if shelf.exists() else None,
                on_koreader=False,
                state=book_state.get(d.name, {}) if isinstance(book_state.get(d.name, {}), dict) else {},
            )
            epub_size = epub.stat().st_size
            try:
                recorded = int(b.state.get("epub_size")) if b.state.get("epub_size") else None
            except (TypeError, ValueError):
                recorded = None
            try:
                recorded_shelf = int(b.state.get("shelf_size")) if b.state.get("shelf_size") else None
            except (TypeError, ValueError):
                recorded_shelf = None
            try:
                recorded_mtime = int(b.state.get("epub_mtime")) if b.state.get("epub_mtime") else None
            except (TypeError, ValueError):
                recorded_mtime = None
            shelf_size = b.shelf.stat().st_size if b.shelf else None
            epub_changed = (recorded is not None and recorded != epub_size) or (
                recorded_mtime is not None and recorded_mtime != int(epub.stat().st_mtime)
            )
            shelf_changed = recorded_shelf is not None and shelf_size is not None and recorded_shelf != shelf_size
            staged_outdated = (
                recorded is None and recorded_mtime is None
                and b.staged.exists() and b.staged.stat().st_mtime < epub.stat().st_mtime
            )
            b.stale = epub_changed or shelf_changed or staged_outdated
            if b.shelf and not b.stale:
                b.status = "已入书架"
            elif b.staged.exists():
                b.status = "已转换待复制"
            else:
                b.status = "待转换"
            if b.stale:
                b.status = "有更新"
            books.append(b)
    return books


def attach_notes(books: list[Book], clippings: list[Clipping], ledger: dict[str, Any]) -> None:
    groups = group_and_pair(clippings)
    matched: dict[str, list[Clipping]] = {}
    for (clip_title, author), items in groups.items():
        b = match_group_to_book(books, clip_title, author)
        if b:
            # Different author groups may still resolve to one local book
            # (e.g. the author string is missing in one source); merge instead
            # of overwriting the previous group's notes.
            matched.setdefault(b.book_id, []).extend(items)
    seen = ledger.get("annotations") or {}
    if not isinstance(seen, dict):
        seen = {}
    for b in books:
        items = matched.get(b.book_id)
        if not items:
            continue
        b.notes_count = len(items)
        # New ledger entries are namespaced by book id; keep accepting the
        # legacy un-namespaced key so already-uploaded notes stay hidden.
        b.new_notes = [
            c for c in items
            if c.stable_key() not in seen and f"{b.book_id}:{c.stable_key()}" not in seen
        ]


# ---------------------------------------------------------------- WeRead network source
#
# 复用 Kindle 上 weread.koplugin 的登录态 (koreader/settings/weread.lua 中的
# cookies)，按插件同款协议拉取章节并本地组装 EPUB。仅访问当前账号已授权的书。

UA = (
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "
    "(KHTML, like Gecko) Chrome/135.0.0.0 Safari/537.36 Edg/135.0.0.0"
)
ORIGIN = "https://weread.qq.com"


def _md5_hex(text: str) -> str:
    return hashlib.md5(text.encode("utf-8")).hexdigest()


def wr_e(value: Any) -> str:
    s = str(value)
    h = _md5_hex(s)
    if re.fullmatch(r"\d+", s):
        chunks = [format(int(s[i : i + 9]), "x") for i in range(0, len(s), 9)]
        flag = "3"
    else:
        chunks = [s.encode("utf-8").hex()]
        flag = "4"
    out = h[:3] + flag + "2" + h[-2:]
    out += "g".join(format(len(c), "02x") + c for c in chunks)
    if len(out) < 20:
        out += h[: 20 - len(out)]
    return out + _md5_hex(out)[:3]


def wr_sign(query: str) -> str:
    a = b = 0x15051505
    n = len(query)
    i = n
    while i > 1:
        a = (a ^ ((ord(query[i - 1]) << ((n - i + 1) % 30)) & 0xFFFFFFFF)) & 0x7FFFFFFF
        b = (b ^ ((ord(query[i - 2]) << ((i - 1) % 30)) & 0xFFFFFFFF)) & 0x7FFFFFFF
        i -= 2
    return format(a + b, "x").lower()


def _js_value(v: Any) -> str:
    if v is True:
        return "true"
    if v is False:
        return "false"
    if v is None:
        return "null"
    return str(v)


def wr_sorted_query(params: dict[str, Any]) -> str:
    return "&".join(
        f"{k}={urllib.parse.quote(_js_value(params[k]), safe='-_.~')}"
        for k in sorted(params)
        if k != "s"
    )


def parse_plugin_settings(path: Path) -> dict[str, Any]:
    text = path.read_text(encoding="utf-8", errors="replace")
    result: dict[str, Any] = {"cookies": {}, "api_key": ""}
    m = re.search(r'\["cookies"\] = \{(.*?)\n\s*\},', text, re.S)
    if m:
        result["cookies"] = dict(re.findall(r'\["(\w+)"\] = "([^"]*)"', m.group(1)))
    m = re.search(r'\["api_key"\] = "([^"]*)"', text)
    if m:
        result["api_key"] = m.group(1)
    return result


def _ssl_contexts() -> list[Any]:
    """依次返回可尝试的 SSL 上下文；truststore 已注入时默认即可。"""
    contexts: list[Any] = []
    try:
        import certifi
        contexts.append(ssl.create_default_context(cafile=certifi.where()))
    except Exception:
        pass
    if os.environ.get("INKBRIDGE_INSECURE_SSL") == "1":
        contexts.append(ssl._create_unverified_context())
    return contexts


def omni_eink_tokens(account: str = "default") -> dict[str, str] | None:
    accounts = [account]
    env_account = os.environ.get("WEREAD_ACCOUNT")
    if env_account and env_account not in accounts:
        accounts.insert(0, env_account)
    roots: list[Path] = []
    env_root = os.environ.get("WEREAD_CONFIG_DIR")
    if env_root:
        base = Path(env_root)
        roots.extend([base / "accounts", base])
    roots.append(HOME / ".config/weread/accounts")
    seen: set[str] = set()
    for root in roots:
        for acct in accounts:
            path = root / acct / "clients/eink.json"
            if str(path) in seen:
                continue
            seen.add(str(path))
            data = load_json(path, {})
            tok = data.get("eink") if isinstance(data, dict) else None
            if isinstance(tok, dict) and tok.get("vid") and tok.get("accessToken") and tok.get("refreshToken"):
                return {k: str(tok[k]) for k in ("vid", "accessToken", "refreshToken")}
    return None


class WeReadSession:
    def __init__(self, settings_path: Path | None = None) -> None:
        self.cookies: dict[str, str] = {}
        self.settings_path = settings_path
        if settings_path is not None and settings_path.exists():
            cfg = parse_plugin_settings(settings_path)
            self.cookies = cfg["cookies"]
        self.tokens = omni_eink_tokens()
        self._web_inited = False
        if not self.cookies.get("wr_skey") and not self.tokens:
            raise RuntimeError("未登录微信读书：请先在 inkbridge 中扫码登录 weread-omni")

    def ensure_auth(self) -> None:
        if self.tokens and not self._web_inited:
            try:
                self.init_web_cookies()
            except Exception:
                pass

    def init_web_cookies(self) -> None:
        """用 weread-omni 的 E-Ink 令牌建立网页会话，获得新的 wr_skey。"""
        if self._web_inited or not self.tokens:
            raise RuntimeError("无可用微信读书登录令牌")
        payload = {
            "vid": self.tokens["vid"],
            "skey": self.tokens["accessToken"],
            "rt": self.tokens["refreshToken"],
            "pf": 2,
            "ql": False,
        }
        req = urllib.request.Request(
            ORIGIN + "/web/login/session/init",
            data=json.dumps(payload).encode("utf-8"),
            headers={
                "User-Agent": UA,
                "Content-Type": "application/json;charset=UTF-8",
                "Origin": ORIGIN,
                "Referer": ORIGIN + "/",
            },
        )
        def attempt(ctx: Any = None) -> tuple[dict[str, Any], list[str]]:
            kwargs: dict[str, Any] = {"timeout": 40}
            if ctx is not None:
                kwargs["context"] = ctx
            with urllib.request.urlopen(req, **kwargs) as r:
                return (
                    json.loads(r.read().decode("utf-8", errors="replace")),
                    r.headers.get_all("Set-Cookie") or [],
                )

        try:
            body, set_cookies = attempt()
        except Exception as exc:
            # Same certifi / INKBRIDGE_INSECURE_SSL fallback as _raw().
            if "CERTIFICATE_VERIFY_FAILED" not in str(exc) and "SSL" not in str(exc):
                raise
            body, set_cookies = None, []
            for ctx in _ssl_contexts():
                try:
                    body, set_cookies = attempt(ctx)
                    break
                except Exception:
                    continue
            if body is None:
                raise
        if not (body.get("success") == 1 or str(body.get("success")) == "1"):
            raise RuntimeError("微信读书网页会话建立失败")
        allowed = {"wr_vid", "wr_skey", "wr_rt", "wr_pf", "wr_ql"}
        for header in set_cookies:
            pair = header.split(";", 1)[0]
            if "=" in pair:
                k, v = pair.split("=", 1)
                if k in allowed:
                    self.cookies[k] = v
        if not self.cookies.get("wr_skey"):
            raise RuntimeError("微信读书网页会话未返回 wr_skey")
        # Only mark the session initialized after a wr_skey was obtained;
        # otherwise a transient failure could never be retried.
        self._web_inited = True

    def cookie_header(self) -> str:
        return "; ".join(f"{k}={v}" for k, v in self.cookies.items())

    def _raw(self, url: str, data: Any = None, referer: str = ORIGIN + "/") -> tuple[bytes, dict[str, str]]:
        headers = {
            "User-Agent": UA,
            "Accept": "application/json, text/plain, */*",
            "Cookie": self.cookie_header(),
            "Referer": referer,
        }
        body = None
        if data is not None:
            body = json.dumps(data).encode("utf-8")
            headers["Content-Type"] = "application/json;charset=UTF-8"
            headers["Origin"] = "https://weread.qq.com"
        def attempt(ctx: Any = None):
            req = urllib.request.Request(url, data=body, headers=headers)
            kwargs = {"timeout": 45}
            if ctx is not None:
                kwargs["context"] = ctx
            return urllib.request.urlopen(req, **kwargs)

        try:
            with attempt() as r:
                return r.read(), dict(r.headers.items())
        except urllib.error.HTTPError as exc:
            raise RuntimeError(f"HTTP {exc.code}: {url}") from exc
        except Exception as exc:
            text = str(exc)
            if "CERTIFICATE_VERIFY_FAILED" in text or "SSL" in text:
                for ctx in _ssl_contexts():
                    try:
                        with attempt(ctx) as r:
                            return r.read(), dict(r.headers.items())
                    except Exception:
                        continue
                raise RuntimeError(
                    "SSL 证书校验失败。请执行: python -m pip install --user truststore certifi，"
                    "重开程序后再试；若在公司代理/抓包环境，可临时设 INKBRIDGE_INSECURE_SSL=1（不安全）。"
                ) from exc
            raise

    def renew(self) -> None:
        body = self._raw(
            ORIGIN + "/web/login/renewal",
            {"rq": "%2Fweb%2Fbook%2Fread", "ql": False},
        )[0]
        try:
            data = json.loads(body)
        except json.JSONDecodeError:
            data = {}
        if not (data.get("succ") is True or str(data.get("succ")) == "1"):
            raise RuntimeError("微信读书登录态续期失败，请在 Kindle 上打开 weread 插件并重新扫码登录")

    def request_json(
        self,
        url: str,
        data: Any = None,
        referer: str = ORIGIN + "/",
        *,
        retry: bool = True,
    ) -> Any:
        try:
            raw, _ = self._raw(url, data, referer)
            obj = json.loads(raw)
        except Exception:
            if retry:
                try:
                    self.renew()
                    return self.request_json(url, data, referer, retry=False)
                except Exception:
                    pass
            raise
        code = obj.get("errCode", obj.get("errcode")) if isinstance(obj, dict) else None
        if code in (-2010, -2012, -2013):
            if not retry:
                raise RuntimeError(f"微信读书登录态已失效（错误码 {code}），请重新扫码登录")
            try:
                if self.tokens and not self._web_inited:
                    self.init_web_cookies()
                else:
                    self.renew()
            except Exception:
                self.renew()
            rebuilt = self.request_json(url, data, referer, retry=False)
            rcode = rebuilt.get("errCode", rebuilt.get("errcode")) if isinstance(rebuilt, dict) else None
            if rcode in (-2010, -2012, -2013):
                raise RuntimeError(f"微信读书登录态已失效（错误码 {rcode}），请重新扫码登录")
            return rebuilt
        return obj

    def request_text(self, url: str, referer: str = ORIGIN + "/", *, retry: bool = True) -> str:
        try:
            raw, _ = self._raw(url, None, referer)
            return raw.decode("utf-8", errors="replace")
        except Exception:
            if retry:
                self.renew()
                return self.request_text(url, referer, retry=False)
            raise

    def reader_url(self, book_id: str, chapter_uid: Any | None = None) -> str:
        url = ORIGIN + "/web/reader/" + wr_e(book_id)
        if chapter_uid is not None:
            url += "k" + wr_e(chapter_uid)
        return url

    def reader_state(self, book_id: str, chapter_uid: Any | None = None) -> str:
        page = self.request_text(self.reader_url(book_id, chapter_uid), self.reader_url(book_id, chapter_uid))
        m = re.search(r'"psvts"\s*:\s*"([^"]+)"', page)
        if not m:
            raise RuntimeError(f"无法获取阅读会话 psvts: {book_id}")
        return m.group(1)

    def chapters(self, book_id: str) -> list[dict[str, Any]]:
        data = self.request_json(
            ORIGIN + "/web/book/chapterInfos",
            {"bookIds": [str(book_id)]},
            self.reader_url(book_id),
        )
        payload = (data.get("data") or [{}])[0] if isinstance(data, dict) else {}
        updated = payload.get("updated") or []
        return [c for c in updated if c.get("chapterUid") and (c.get("wordCount") or 0) >= 0]

    def shard(self, book_id: str, chapter_uid: Any, psvts: str, endpoint: str, style: bool = False) -> str:
        ct = int(time.time())
        if wr_e(ct) == psvts:
            ct += 1
        params: dict[str, Any] = {
            "b": wr_e(book_id),
            "c": wr_e(chapter_uid),
            "r": str(random.randint(0, 9999) ** 2),
            "ct": str(ct),
            "ps": psvts,
            "pc": wr_e(ct),
            "sc": 1,
            "prevChapter": False,
            "st": 1 if style else 0,
        }
        params["s"] = wr_sign(wr_sorted_query(params))
        raw, _ = self._raw(ORIGIN + "/web/book/chapter/" + endpoint, params, self.reader_url(book_id, chapter_uid))
        text = raw.decode("utf-8", errors="replace")
        if text.startswith('"'):
            try:
                text = json.loads(text)
            except json.JSONDecodeError:
                pass
        if not isinstance(text, str) or text == "{}":
            raise RuntimeError(f"{endpoint} 返回空内容: {book_id}/{chapter_uid}")
        return text

    @staticmethod
    def _checked_body(text: str) -> str:
        if len(text) <= 32:
            return ""
        body = text[32:]
        if text[:32].upper() != _md5_hex(body).upper():
            raise RuntimeError("章节分片 MD5 校验失败")
        return body

    @staticmethod
    def _swap_positions(encoded: str) -> list[int]:
        length = len(encoded)
        if length < 4:
            return []
        if length < 11:
            return [0, 2]
        n = min(4, (length + 9) // 10)
        tmp = ""
        for i in range(length, length - n, -1):
            byte = ord(encoded[i - 1])
            bits = ""
            while byte:
                bits = str(byte % 2) + bits
                byte //= 2
            tmp += str(int(bits or "0", 4))
        m = length - n - 2
        if m <= 0:
            return []
        step = len(str(m))
        result: list[int] = []
        j = 1
        while len(result) < 10 and j + step - 1 <= len(tmp):
            result.append(int(tmp[j - 1 : j + step - 1] or 0) % m)
            end2 = min(j + step, len(tmp))
            if j < len(tmp):
                result.append(int(tmp[j:end2] or 0) % m)
            j += step
        return result

    @classmethod
    def _decode_encoded(cls, body: str) -> str:
        if not body:
            return ""
        encoded = body[1:]
        chars = list(encoded)
        positions = cls._swap_positions(encoded)
        for i in range(len(positions) - 1, 0, -2):
            for k in (1, 0):
                left = positions[i] + k
                right = positions[i - 1] + k
                if 0 <= left < len(chars) and 0 <= right < len(chars):
                    chars[left], chars[right] = chars[right], chars[left]
        s = "".join(chars).replace("-", "+").replace("_", "/")
        pad = len(s) % 4
        if pad:
            s += "=" * (4 - pad)
        s = re.sub(r"[^A-Za-z0-9+/=]", "", s)
        return base64.b64decode(s).decode("utf-8", errors="replace")

    @classmethod
    def decode_shards(cls, *shards: str) -> str:
        return cls._decode_encoded("".join(cls._checked_body(s) for s in shards))

    def shelf(self) -> list[dict[str, Any]]:
        data = self.request_json(
            ORIGIN + "/web/shelf/sync?synckey=0&lectureSynckey=0",
            None,
            ORIGIN + "/",
        )
        books = data.get("books") or []
        return [b for b in books if b.get("bookId")]


def fetch_shelf_books(session: WeReadSession) -> list[Book]:
    out: list[Book] = []
    for b in session.shelf():
        bid = str(b.get("bookId"))
        title = str(b.get("title") or bid)
        out.append(
            Book(
                book_id=bid,
                title=title,
                author=str(b.get("author") or ""),
                epub=None,
                cache_dir=Path(),  # 下载后设置
                staged=STAGE_DIR / f"{bid}.azw3",
                source="remote",
                fmt=str(b.get("format") or ""),
                cover_url=str(b.get("cover") or ""),
                status="未下载",
            )
        )
    return out


# ---------------------------------------------------------------- EPUB builder


def _xml_escape(s: str) -> str:
    return (
        s.replace("&", "&amp;")
        .replace("<", "&lt;")
        .replace(">", "&gt;")
        .replace('"', "&quot;")
    )


def _image_kind(data: bytes) -> tuple[str, str] | None:
    if data.startswith(b"\xff\xd8"):
        return ".jpg", "image/jpeg"
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return ".png", "image/png"
    if data.startswith(b"GIF8"):
        return ".gif", "image/gif"
    if data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        return ".webp", "image/webp"
    if data.startswith(b"BM"):
        return ".bmp", "image/bmp"
    return None


def _tar_images(data: bytes) -> dict[str, tuple[str, bytes]]:
    """解析插件使用的 512 字节 TAR，返回 {basename: (ext, bytes)}。"""
    out: dict[str, tuple[str, bytes]] = {}
    offset = 0
    while offset + 512 <= len(data):
        header = data[offset : offset + 512]
        if header.strip(b"\x00") == b"":
            break
        name = header[:100].split(b"\x00", 1)[0].decode("utf-8", errors="replace")
        try:
            size = int(header[124:136].split(b"\x00", 1)[0].strip() or b"0", 8)
        except ValueError:
            break
        typeflag = header[156:157]
        body_start = offset + 512
        body = data[body_start : body_start + size]
        if name and size > 0 and typeflag in (b"0", b"\x00", b""):
            kind = _image_kind(body)
            if kind:
                out[Path(name).name] = (kind[0], body)
        offset = body_start + ((size + 511) // 512) * 512
    return out


def _download_asset(session: WeReadSession, url: str, referer: str) -> bytes:
    # Book content may point at third-party image hosts. Never forward the
    # WeRead cookie jar (wr_skey etc.) to a host we do not control; only
    # weread.qq.com receives the authenticated request.
    parsed = urllib.parse.urlparse(url)
    if parsed.scheme not in ("http", "https"):
        raise ValueError(f"不支持的资源地址: {url}")
    host = (parsed.hostname or "").lower()
    if host == "weread.qq.com" or host.endswith(".weread.qq.com"):
        raw, _ = session._raw(url, None, referer)
        return raw
    req = urllib.request.Request(
        url,
        headers={"User-Agent": UA, "Referer": referer, "Accept": "image/*,*/*;q=0.8"},
    )

    def attempt(ctx: Any = None) -> bytes:
        kwargs: dict[str, Any] = {"timeout": 45}
        if ctx is not None:
            kwargs["context"] = ctx
        with urllib.request.urlopen(req, **kwargs) as r:
            return r.read()

    try:
        return attempt()
    except Exception as exc:
        text = str(exc)
        if "CERTIFICATE_VERIFY_FAILED" not in text and "SSL" not in text:
            raise
        for ctx in _ssl_contexts():
            try:
                return attempt(ctx)
            except Exception:
                continue
        raise


class _ChapterBuilder:
    def __init__(self) -> None:
        self.files: list[tuple[str, bytes, str]] = []  # (href, data, media-type)
        self.images: dict[str, str] = {}  # basename -> href
        self.used: set[str] = set()

    def add_image(self, name: str, data: bytes) -> str | None:
        kind = _image_kind(data)
        if not kind:
            return None
        stem = Path(name).stem or "img"
        ext, mt = kind
        filename = re.sub(r'[<>:"/\\|?*\x00-\x1f]', "_", stem) + ext
        base = filename
        i = 2
        while filename in self.used:
            filename = f"{Path(base).stem}-{i}{ext}"
            i += 1
        self.used.add(filename)
        href = f"images/{filename}"
        self.files.append((href, data, mt))
        self.images[Path(name).name] = href
        return href


def _rewrite_assets(session: WeReadSession, text: str, url: str, referer: str, builder: _ChapterBuilder) -> str:
    tar_map: dict[str, str] = {}
    if url:
        try:
            tar_data = _download_asset(session, url, referer)
            for name, (_ext, data) in _tar_images(tar_data).items():
                href = builder.add_image(name, data)
                if href:
                    tar_map[name] = href
        except Exception as exc:
            eprint(f"  资源包下载失败: {exc}")

    def repl(m: re.Match) -> str:
        attr, quote, src = m.group(1), m.group(2), m.group(3)
        if src.startswith("data:"):
            return m.group(0)
        if src.startswith(("http://", "https://")):
            try:
                data = _download_asset(session, src, referer)
            except Exception:
                return m.group(0)
            name = Path(urllib.parse.urlparse(src).path).name or "remote"
            href = builder.add_image(name, data)
            return f'{attr}={quote}../{href}{quote}' if href else m.group(0)
        base = Path(urllib.parse.urlparse(src).path).name
        href = tar_map.get(base) or builder.images.get(base)
        return f'{attr}={quote}../{href}{quote}' if href else m.group(0)

    return re.sub(r'(src|href)=(["\'])([^"\']+)\2', repl, text)


def build_epub_from_weread(
    session: WeReadSession,
    book_id: str,
    title: str,
    author: str,
    out_path: Path,
    progress: Any = None,
    cancel: threading.Event | None = None,
) -> Path:
    check_cancel(cancel)
    chapters = session.chapters(book_id)
    if not chapters:
        raise RuntimeError(f"没有可下载章节: {title}")
    total_chapters = len(chapters)
    if progress:
        progress(0, total_chapters, title)
    builder = _ChapterBuilder()
    rendered: list[tuple[str, str]] = []
    css_text = ""
    css_attempts = 0
    referer_book = session.reader_url(book_id)

    psvts = session.reader_state(book_id, chapters[0]["chapterUid"])
    for idx, ch in enumerate(chapters, 1):
        check_cancel(cancel)
        uid = ch["chapterUid"]
        ch_title = str(ch.get("title") or f"第 {idx} 章")
        xhtml = None
        last_error: Exception | None = None
        for attempt in range(3):
            try:
                e0 = session.shard(book_id, uid, psvts, "e_0")
                if e0.startswith("{") and '"bookId"' in e0:
                    t0 = session.shard(book_id, uid, psvts, "t_0")
                    try:
                        t1 = session.shard(book_id, uid, psvts, "t_1")
                    except Exception:
                        t1 = ""
                    plain = session.decode_shards(t0, t1)
                    lines = [ln.strip() for ln in plain.replace("\r", "\n").split("\n") if ln.strip()]
                    body = "\n".join(f"<p>{_xml_escape(ln)}</p>" for ln in lines)
                    xhtml = (
                        '<?xml version="1.0" encoding="utf-8"?>\n'
                        '<html xmlns="http://www.w3.org/1999/xhtml"><head><title>'
                        + _xml_escape(ch_title)
                        + "</title></head><body>\n"
                        + body
                        + "\n</body></html>"
                    )
                else:
                    e1 = session.shard(book_id, uid, psvts, "e_1")
                    e3 = session.shard(book_id, uid, psvts, "e_3")
                    xhtml = session.decode_shards(e0, e1, e3)
                break
            except Exception as exc:
                last_error = exc
                time.sleep(0.5 * (attempt + 1))
                try:
                    psvts = session.reader_state(book_id, uid)
                except Exception:
                    pass
        if xhtml is None:
            eprint(f"  章节失败（{ch_title}）: {last_error}")
            continue
        try:
            xhtml = _rewrite_assets(session, xhtml, str(ch.get("tar") or ""), session.reader_url(book_id, uid), builder)
            if not css_text and css_attempts < 3:
                # Retry on a few later chapters too: if chapter 1 failed,
                # keeping idx == 1 would drop the book's stylesheet for good.
                css_attempts += 1
                try:
                    css_text = session.decode_shards(session.shard(book_id, uid, psvts, "e_2", style=True))
                except Exception:
                    css_text = ""
            rendered.append((ch_title, xhtml))
        except Exception as exc:
            eprint(f"  章节处理失败（{ch_title}）: {exc}")
        if progress:
            progress(idx, total_chapters, ch_title)
        time.sleep(0.08)
    if not rendered:
        raise RuntimeError(f"全部章节下载失败: {title}")
    check_cancel(cancel)

    # 清理样式链接：统一指向 Styles/styles.css
    for i, (t, x) in enumerate(rendered, 1):
        x = re.sub(r"<link\b[^>]*rel=[\"']?stylesheet[\"']?[^>]*>", "", x, flags=re.I)
        x = re.sub(r"<link\b[^>]*href=[\"'][^\"']*\.css[\"'][^>]*>", "", x, flags=re.I)
        if css_text and "<style" not in x:
            x = x.replace("</head>", '<link rel="stylesheet" type="text/css" href="../Styles/styles.css"/></head>', 1) if "</head>" in x else x
        rendered[i - 1] = (t, x)

    epub_dir = out_path.parent
    tmp_dir = STATE_DIR / "tmp" / book_id
    if tmp_dir.exists():
        shutil.rmtree(tmp_dir)
    (tmp_dir / "OEBPS" / "Text").mkdir(parents=True, exist_ok=True)
    (tmp_dir / "OEBPS" / "Styles").mkdir(parents=True, exist_ok=True)
    (tmp_dir / "OEBPS" / "images").mkdir(parents=True, exist_ok=True)
    (tmp_dir / "META-INF").mkdir(parents=True, exist_ok=True)

    manifest: list[str] = []
    spine: list[str] = []
    navpoints: list[str] = []
    for i, (ch_title, xhtml) in enumerate(rendered, 1):
        name = f"chapter-{i:04d}.xhtml"
        (tmp_dir / "OEBPS" / "Text" / name).write_bytes(xhtml.encode("utf-8"))
        manifest.append(
            f'<item id="ch{i}" href="Text/{name}" media-type="application/xhtml+xml"/>'
        )
        spine.append(f'<itemref idref="ch{i}"/>')
        navpoints.append(f'<li><a href="Text/{name}">{_xml_escape(ch_title)}</a></li>')

    for href, data, mt in builder.files:
        path = tmp_dir / "OEBPS" / href
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        manifest.append(f'<item id="a{len(manifest)}" href="{href}" media-type="{mt}"/>')

    if css_text:
        (tmp_dir / "OEBPS" / "Styles" / "styles.css").write_bytes(css_text.encode("utf-8"))
        manifest.append('<item id="css" href="Styles/styles.css" media-type="text/css"/>')

    (tmp_dir / "mimetype").write_text("application/epub+zip", encoding="utf-8")
    (tmp_dir / "META-INF" / "container.xml").write_text(
        '<?xml version="1.0"?><container version="1.0" '
        'xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
        '<rootfiles><rootfile full-path="OEBPS/content.opf" '
        'media-type="application/oebps-package+xml"/></rootfiles></container>',
        encoding="utf-8",
    )
    (tmp_dir / "OEBPS" / "nav.xhtml").write_text(
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">'
        "<head><title>目录</title></head><body><nav epub:type=\"toc\"><h1>目录</h1><ol>"
        + "".join(navpoints)
        + "</ol></nav></body></html>",
        encoding="utf-8",
    )
    manifest.append('<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>')
    book_uid = "urn:wrsync:" + hashlib.md5(f"{book_id}:{time.time()}".encode()).hexdigest()
    (tmp_dir / "OEBPS" / "content.opf").write_text(
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">'
        '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">'
        f'<dc:identifier id="id">{book_uid}</dc:identifier>'
        f"<dc:title>{_xml_escape(title)}</dc:title>"
        f"<dc:creator>{_xml_escape(author)}</dc:creator>"
        "<dc:language>zh-CN</dc:language>"
        '<meta property="dcterms:modified">'
        + time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        + "</meta></metadata><manifest>"
        + "".join(manifest)
        + "</manifest><spine>"
        + "".join(spine)
        + "</spine></package>",
        encoding="utf-8",
    )

    out_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_out = out_path.with_suffix(".tmp.epub")
    with zipfile.ZipFile(tmp_out, "w") as z:
        z.write(tmp_dir / "mimetype", "mimetype", compress_type=zipfile.ZIP_STORED)
        for path in tmp_dir.rglob("*"):
            if path.is_file() and path.name != "mimetype":
                z.write(path, path.relative_to(tmp_dir).as_posix(), compress_type=zipfile.ZIP_DEFLATED)
    tmp_out.replace(out_path)
    shutil.rmtree(tmp_dir, ignore_errors=True)
    return out_path


def koreader_installed(root: Path) -> bool:
    return (root / "koreader").is_dir()


def download_remote_book(
    session: WeReadSession,
    b: Book,
    root: Path | None,
    *,
    dest: str = "auto",
    progress: Any = None,
    cancel: threading.Event | None = None,
) -> Book:
    """dest: koreader=cache 目录；pi=Pi 本地；auto=有 KoReader 则 cache，否则 Pi。"""
    check_cancel(cancel)
    if b.fmt and b.fmt.lower() not in ("epub", "txt"):
        raise RuntimeError(f"暂不支持 {b.fmt} 格式（仅 EPUB/TXT）: {b.title}")
    has_koreader = koreader_installed(root) if root is not None else False
    if dest == "koreader" and not has_koreader:
        raise RuntimeError("Kindle 未安装或未连接 KoReader，无法下载到 KoReader")
    to_cache = root is not None and (dest == "koreader" or (dest == "auto" and has_koreader))
    target_dir = (root / CACHE_SUBDIR / b.book_id) if to_cache else (STATE_DIR / "epub" / b.book_id)
    target_dir.mkdir(parents=True, exist_ok=True)
    out = target_dir / (fat_name(b.title) + " - full.epub")
    print(f"下载微信读书 EPUB: {b.title} ...", flush=True)
    try:
        build_epub_from_weread(session, b.book_id, b.title, b.author, out, progress=progress, cancel=cancel)
        check_cancel(cancel)
    except OperationCancelled:
        for path in (out, out.with_suffix(".tmp.epub")):
            try:
                path.unlink()
            except OSError:
                pass
        raise
    if to_cache:
        meta = {
            "book_id": b.book_id,
            "title": b.title,
            "author": b.author,
            "format": "epub",
            "cached_full_book": str(out),
            "cached_file": str(out),
            "cached_chapters": {},
            "source": "weread-network",
            "downloaded_at": int(time.time()),
        }
        save_json(target_dir / "metadata.json", meta)
    b.epub = out
    b.cache_dir = target_dir
    b.on_koreader = to_cache
    b.status = "待转换"
    b.source = "remote"
    print(f"EPUB 完成: {out}")
    return b


# ---------------------------------------------------------------- conversion / copy


def find_ebook_convert() -> str | None:
    for name in ("ebook-convert", "ebook-convert.exe"):
        found = shutil.which(name)
        if found:
            return found
    if IS_MACOS:
        for cand in (
            Path("/Applications/calibre.app/Contents/MacOS/ebook-convert"),
            HOME / "Applications/calibre.app/Contents/MacOS/ebook-convert",
        ):
            if cand.exists():
                return str(cand)
    if IS_WINDOWS:
        for env in ("ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"):
            base = os.environ.get(env)
            if not base:
                continue
            cand = Path(base) / "Calibre2" / "ebook-convert.exe"
            if cand.exists():
                return str(cand)
    return None


def convert_book(b: Book, *, cancel: threading.Event | None = None) -> None:
    STAGE_DIR.mkdir(parents=True, exist_ok=True)
    check_cancel(cancel)
    tmp = b.staged.with_suffix(".tmp.azw3")
    log_path = tmp.with_suffix(".log")
    print(f"转换: {b.title} ...", flush=True)
    converter = find_ebook_convert()
    if not converter:
        raise RuntimeError("未找到 ebook-convert（请安装 Calibre 并加入 PATH）")
    args = [converter, str(b.epub), str(tmp), "--output-profile", "kindle_pw3"]
    cancelled = False
    if cancel is None:
        try:
            r = run(args, check=False, timeout=1800)
        except subprocess.TimeoutExpired:
            if tmp.exists():
                tmp.unlink()
            raise RuntimeError(f"转换超时（30 分钟）: {b.title}") from None
        rc = r.returncode
        out = ((r.stdout or "") + (r.stderr or "")).strip()
    else:
        started = time.monotonic()
        with open(log_path, "w", encoding="utf-8", errors="replace") as log:
            proc = subprocess.Popen(
                args,
                stdout=log,
                stderr=subprocess.STDOUT,
                text=True,
                encoding="utf-8",
                errors="replace",
            )
            while proc.poll() is None:
                if cancel.is_set():
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
                    cancelled = True
                    break
                if time.monotonic() - started > 1800:
                    proc.kill()
                    proc.wait()
                    break
                time.sleep(0.2)
        rc = proc.returncode
        try:
            out = log_path.read_text(encoding="utf-8", errors="replace").strip()
        except OSError:
            out = ""
        try:
            log_path.unlink()
        except OSError:
            pass
        if cancelled:
            if tmp.exists():
                tmp.unlink()
            raise OperationCancelled(f"已取消转换: {b.title}")
    if rc != 0 or not tmp.exists() or tmp.stat().st_size == 0:
        out = out[-2000:]
        if tmp.exists():
            tmp.unlink()
        raise RuntimeError(f"转换失败: {b.title}\n{out}")
    tmp.replace(b.staged)


def copy_book_to_shelf(b: Book, root: Path) -> None:
    docs = root / "documents"
    target = docs / f"{fat_name(b.title)}.azw3"
    if not target.parent.is_dir():
        raise RuntimeError(f"Kindle documents 目录不存在: {docs}")
    # Copy to a sibling temp name first so an interrupted copy can never
    # leave a truncated .azw3 that later looks like a finished book.
    tmp = target.with_name(target.name + ".part")
    try:
        shutil.copyfile(b.staged, tmp)
        if tmp.stat().st_size != b.staged.stat().st_size:
            raise RuntimeError(f"复制校验失败: {target}")
        tmp.replace(target)
    except BaseException:
        try:
            tmp.unlink()
        except OSError:
            pass
        raise
    b.shelf = target


def record_state(b: Book, state: dict[str, Any]) -> None:
    books = state.get("books")
    if not isinstance(books, dict):
        books = state["books"] = {}
    epub_size = epub_mtime = None
    if b.epub is not None:
        stat = b.epub.stat()
        epub_size = stat.st_size
        epub_mtime = int(stat.st_mtime)
    books[b.book_id] = {
        "title": b.title,
        "author": b.author,
        "epub_size": epub_size,
        "epub_mtime": epub_mtime,
        "azw3_size": b.staged.stat().st_size if b.staged.exists() else None,
        "shelf_size": b.shelf.stat().st_size if b.shelf and b.shelf.exists() else None,
        "copied_at": int(time.time()),
    }
    save_json(STATE_FILE, state)


def convert_and_copy(
    b: Book, root: Path, state: dict[str, Any], *, cancel: threading.Event | None = None
) -> None:
    check_cancel(cancel)
    if b.status == "已入书架" and not b.stale:
        print(f"跳过（已在书架）: {b.title}")
        return
    # A staged AZW3 built from an older EPUB must not be pushed. Prefer the
    # recorded size/mtime (stable across vfat mounts) and only compare the
    # staging mtime when no record exists.
    staged_outdated = False
    if b.staged.exists() and b.epub is not None:
        try:
            rec_size = int(b.state["epub_size"]) if b.state.get("epub_size") else None
        except (KeyError, TypeError, ValueError):
            rec_size = None
        try:
            rec_mtime = int(b.state["epub_mtime"]) if b.state.get("epub_mtime") else None
        except (KeyError, TypeError, ValueError):
            rec_mtime = None
        current = b.epub.stat()
        epub_changed = (rec_size is not None and rec_size != current.st_size) or (
            rec_mtime is not None and rec_mtime != int(current.st_mtime)
        )
        staged_outdated = epub_changed or (
            rec_size is None
            and rec_mtime is None
            and b.staged.stat().st_mtime < current.st_mtime
        )
    if not b.staged.exists() or b.stale or staged_outdated:
        convert_book(b, cancel=cancel)
    check_cancel(cancel)
    copy_book_to_shelf(b, root)
    record_state(b, state)
    print(f"已入书架: {b.title} -> documents/{b.shelf.name}")


# ---------------------------------------------------------------- notes extraction / merge


def extract_notes_for(b: Book, ledger: dict[str, Any]) -> list[dict[str, Any]]:
    try:
        idx = EpubIndex(b.epub)
    except Exception as exc:
        eprint(f"EPUB 解析失败 {b.title}: {exc}")
        idx = None
    records: list[dict[str, Any]] = []
    for c in b.new_notes:
        chapter, unique = (None, False)
        if idx:
            chapter, unique = idx.find_text(c.text)
        records.append(
            {
                "kind": c.kind,
                "text": c.text,
                "note": c.note,
                "location": c.location,
                "location_end": c.location_end,
                "added": c.added,
                "chapter_title": chapter.title if chapter else "",
                "chapter_href": chapter.href if chapter else "",
                "matched": bool(chapter and unique),
                # Namespace the ledger key so identical clipping text in two
                # books cannot suppress one upload as already synced.
                "key": f"{b.book_id}:{c.stable_key()}",
            }
        )
    return records


def write_notes_files(b: Book, records: list[dict[str, Any]]) -> Path:
    out_dir = NOTES_DIR / b.book_id
    out_dir.mkdir(parents=True, exist_ok=True)
    save_json(out_dir / "kindle-notes.json", {"book_id": b.book_id, "title": b.title, "author": b.author, "annotations": records})
    lines = [f"# {b.title}", "", f"作者：{b.author}", f"来源：Kindle 原生阅读器 My Clippings", ""]
    for i, r in enumerate(records, 1):
        lines.append(f"## {i}. {r['chapter_title'] or '未知章节'}{'（未定位）' if not r['matched'] else ''}")
        if r.get("location"):
            lines.append(f"- 位置：{r['location']}{'-' + str(r['location_end']) if r.get('location_end') and r['location_end'] != r['location'] else ''}")
        if r.get("added"):
            lines.append(f"- 时间：{r['added']}")
        lines += ["", "> " + r["text"].replace("\n", "\n> "), ""]
        if r.get("note"):
            lines += ["笔记：", "", r["note"], ""]
    md = out_dir / "kindle-notes.md"
    md.write_text("\n".join(lines), encoding="utf-8")
    # 备份到书本缓存目录，便于跟书一起管理（插件会忽略该文件）
    try:
        save_json(b.cache_dir / "kindle-annotations.json", {"annotations": records})
    except OSError:
        pass
    return out_dir


def omni_path() -> str | None:
    candidates = [
        os.environ.get("WEREAD_OMNI"),
        # Prefer the copies this app manages/repairs over a possibly broken
        # global install earlier on PATH.
        str(HOME / ".local/bin/weread-omni"),
        str(HOME / ".local/bin/weread-omni.cmd"),
        str(STATE_DIR / "node22" / "weread-omni.cmd"),
        str(STATE_DIR / "node22" / "bin" / "weread-omni"),
        str(STATE_DIR / "node22" / "node_modules" / ".bin" / "weread-omni.cmd"),
        str(STATE_DIR / "node22" / "node_modules" / ".bin" / "weread-omni"),
        shutil.which("weread-omni"),
    ]
    appdata = os.environ.get("APPDATA")
    if appdata:
        candidates.append(str(Path(appdata) / "npm" / "weread-omni.cmd"))
    for cand in candidates:
        if not cand:
            continue
        path = Path(cand)
        if not path.exists():
            continue
        if IS_WINDOWS and path.suffix.lower() not in (".cmd", ".bat", ".exe"):
            continue
        return cand
    return None


_NODE_SYSTEM_CA: bool | None = None


def node_supports_system_ca() -> bool:
    global _NODE_SYSTEM_CA
    if _NODE_SYSTEM_CA is not None:
        return _NODE_SYSTEM_CA
    node, ver = find_node()
    _NODE_SYSTEM_CA = bool(node and ver and (ver >= (22, 15, 0)))
    return _NODE_SYSTEM_CA


def omni_env() -> dict[str, str]:
    env = dict(os.environ)
    if node_supports_system_ca():
        opts = env.get("NODE_OPTIONS", "")
        if "--use-system-ca" not in opts:
            env["NODE_OPTIONS"] = (opts + " --use-system-ca").strip()
    has_proxy = any(env.get(k) for k in ("HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"))
    if not has_proxy and IS_WINDOWS:
        # Node fetch 不读 Windows 系统代理；从注册表代理设置补上
        try:
            proxies = urllib.request.getproxies()
            candidate = proxies.get("https") or proxies.get("http")
            if candidate:
                if not candidate.startswith("http"):
                    candidate = "http://" + candidate
                env["HTTPS_PROXY"] = candidate
                env["HTTP_PROXY"] = candidate
                has_proxy = True
        except Exception:
            pass
    if has_proxy:
        env.setdefault("NODE_USE_ENV_PROXY", "1")
    return env


def omni_argv(omni: str) -> list[str]:
    if IS_WINDOWS and omni.lower().endswith((".cmd", ".bat")):
        # Avoid cmd.exe: list2cmdline quoting is not cmd-safe and note text
        # would be parsed for &|^ metacharacters. Run the JS entry directly.
        root = Path(omni).parent
        cli = root / "node_modules" / "weread-omni" / "dist" / "cli.js"
        node = root / "node.exe"
        node_path = str(node) if node.exists() else shutil.which("node")
        if cli.is_file() and node_path:
            return [node_path, str(cli)]
        return ["cmd", "/c", omni]
    return [omni]


def omni_works(omni: str | None) -> bool:
    """确认 weread-omni 不只是存在，还能被 Node 正常加载。"""
    if not omni:
        return False
    try:
        r = run(omni_argv(omni) + ["--version"], check=False, timeout=30, encoding="utf-8", env=omni_env())
    except (Exception, SystemExit):
        return False
    return r.returncode == 0


def omni_json(omni: str, args: list[str], timeout: int = 180) -> Any:
    r = run(omni_argv(omni) + [*args, "--json"], check=False, timeout=timeout, encoding="utf-8", env=omni_env())
    if r.returncode != 0:
        raise RuntimeError(((r.stdout or "") + (r.stderr or "")).strip()[-1500:])
    txt = (r.stdout or "").strip()
    start = txt.find("{")
    if start < 0:
        raise RuntimeError(f"weread-omni 未返回 JSON: {txt[:300]}")
    # The CLI may print log lines after the JSON payload; decode one value
    # instead of requiring the whole remaining output to be JSON.
    try:
        return json.JSONDecoder().raw_decode(txt[start:])[0]
    except json.JSONDecodeError as exc:
        raise RuntimeError(f"weread-omni 返回的 JSON 无法解析: {txt[:300]}") from exc


def dig_matches(obj: Any) -> list[dict[str, Any]]:
    if isinstance(obj, dict):
        for k in ("matches", "items", "results"):
            v = obj.get(k)
            if isinstance(v, list):
                return [x for x in v if isinstance(x, dict)]
        for v in obj.values():
            found = dig_matches(v)
            if found:
                return found
    elif isinstance(obj, list):
        return [x for x in obj if isinstance(x, dict)]
    return []


def dig_chapters(obj: Any) -> list[dict[str, Any]]:
    """递归找含 chapterUid/title 的列表。"""
    if isinstance(obj, dict):
        for k in ("chapters", "chapterInfos", "items"):
            v = obj.get(k)
            if isinstance(v, list):
                res = [x for x in v if isinstance(x, dict)]
                if res:
                    return res
        for v in obj.values():
            res = dig_chapters(v)
            if res:
                return res
    elif isinstance(obj, list):
        res = [x for x in obj if isinstance(x, dict) and any(k in x for k in ("chapterUid", "chapter_uid", "uid"))]
        if res:
            return res
    return []


def chapter_uid(ch: dict[str, Any]) -> int | None:
    for k in ("chapterUid", "chapter_uid", "uid", "chapterId"):
        if k in ch:
            try:
                return int(ch[k])
            except (TypeError, ValueError):
                return None
    return None


def chapter_title(ch: dict[str, Any]) -> str:
    for k in ("title", "chapterTitle", "name"):
        if ch.get(k):
            return str(ch[k])
    return ""


def best_chapter(local_title: str, chapters: list[dict[str, Any]]) -> dict[str, Any] | None:
    lt = norm_title(local_title)
    if not lt:
        return None
    best: tuple[float, dict[str, Any]] | None = None
    for ch in chapters:
        ct = norm_title(chapter_title(ch))
        if not ct:
            continue
        if ct == lt:
            return ch
        score = SequenceMatcher(None, ct, lt).ratio()
        if best is None or score > best[0]:
            best = (score, ch)
    for ch in chapters:
        ct = norm_title(chapter_title(ch))
        if ct and (ct in lt or lt in ct):
            return ch
    if best and best[0] >= 0.7:
        return best[1]
    return None


def omni_supports_private(omni: str) -> bool:
    try:
        r = run(omni_argv(omni) + ["review", "add", "--help"], check=False, timeout=30, encoding="utf-8", env=omni_env())
    except Exception:
        # Assume no --private on failure: never post a thought publicly by
        # accident just because the help probe could not run.
        return False
    return "--private" in ((r.stdout or "") + (r.stderr or ""))


def wr_search(session: WeReadSession, book_id: str, chapter_uid: int, keyword: str) -> list[dict[str, Any]]:
    """用网页登录态调用 search_v2，返回 {range, markText, context} 列表。"""
    kw = re.sub(r"\s+", " ", keyword).strip()
    if not kw:
        return []
    url = ORIGIN + "/web/book/search_v2?" + urllib.parse.urlencode(
        {
            "bookId": str(book_id),
            "chapterUid": str(chapter_uid),
            "keyword": kw,
            "posBegin": 0,
            "posEnd": 0,
            "mode": "scrollDown",
            "count": 50,
        }
    )
    try:
        data = session.request_json(url, None, session.reader_url(book_id, chapter_uid))
    except Exception:
        return []
    out: list[dict[str, Any]] = []
    for row in (data.get("results") or []) if isinstance(data, dict) else []:
        if not isinstance(row, dict) or row.get("chapterUid") != chapter_uid:
            continue
        for item in row.get("matchWords") or []:
            if not isinstance(item, dict):
                continue
            start, end = item.get("posBegin"), item.get("posEnd")
            word = item.get("word")
            if isinstance(start, int) and isinstance(end, int) and end > start and isinstance(word, str):
                out.append(
                    {
                        "range": f"{start}-{end}",
                        "markText": word,
                        "context": row.get("text") or "",
                    }
                )
    return out


UI_PLAIN = False


def tui_ok() -> bool:
    return (
        not UI_PLAIN
        and curses is not None
        and bool(shutil.which("dialog"))
        and sys.stdin.isatty()
        and sys.stdout.isatty()
    )


def clear_login_cache() -> None:
    roots = [HOME / ".config/weread/accounts"]
    env_root = os.environ.get("WEREAD_CONFIG_DIR")
    if env_root:
        base = Path(env_root)
        for cand in (base / "accounts", base):
            if not cand.is_dir():
                continue
            # Only delete directories that actually contain weread-omni
            # account stores; never trust the env var path alone.
            try:
                looks_right = any(
                    (d / "clients" / "eink.json").is_file()
                    for d in cand.iterdir()
                    if d.is_dir()
                )
            except OSError:
                looks_right = False
            if looks_right and cand not in roots:
                roots.append(cand)
    for root in roots:
        shutil.rmtree(root, ignore_errors=True)


def clear_terminal() -> None:
    if sys.stdout.isatty():
        sys.stdout.write("\033[2J\033[H")
        sys.stdout.flush()


WEREAD_API_HELP = """微信读书 API 未开启。请先在手机端开通，再回来重新扫码：

1. 打开微信读书 App。
2. 进入「我 → 设置 → 微信读书 Skill」。
3. 点击「获取 API Key」，确认已生成（以 wrk 开头）。
4. 也可在浏览器打开 https://weread.qq.com/r/weread-skills 查看说明。
5. 若仍失败，先退出电脑版微信，再重新扫码。

提示：API Key 属于个人凭证，不要发给他人。"""


def weread_api_disabled(text: str) -> bool:
    """识别登录失败信息中「微信读书 API 未开启」一类错误。"""
    t = (text or "").lower()
    if any(
        k in t
        for k in (
            "api未开启", "api 未开启", "api未开通", "api 未开通",
            "api没有打开", "api 没有打开", "api未启用", "api 未启用",
            "接口未开启", "接口未开通", "未返回官方 api key",
        )
    ):
        return True
    if "api key" in t and any(
        k in t for k in ("no api key", "missing", "not set", "not found", "not configured", "未")
    ):
        return True
    return ("api" in t or "skill" in t) and any(
        k in t for k in ("未开启", "未开通", "未启用", "未激活", "not enabled", "disabled")
    )


def login_failure_help(detail: str) -> str:
    text = (detail or "").strip()
    if weread_api_disabled(text):
        return (text + "\n\n" if text else "") + WEREAD_API_HELP
    return text


def omni_logged_in(omni: str) -> bool:
    try:
        r = run(omni_argv(omni) + ["doctor", "--json"], check=False, timeout=90, encoding="utf-8", env=omni_env())
    except Exception:
        return omni_eink_tokens() is not None
    if r.returncode == 0:
        return True
    out = ((r.stdout or "") + (r.stderr or "")).lower()
    if any(k in out for k in ("no weread accounts", "no accounts", "login required", "unauthenticated")):
        return False
    # doctor performs a live network call; a temporary outage must not be
    # mistaken for "not logged in" and trigger a QR re-login. A present token
    # file alone is not proof of a valid login, but it is the best fallback.
    return omni_eink_tokens() is not None


def qrcode_login(*, clear_after: bool = True) -> bool:
    """终端内显示微信读书登录二维码，等待扫码/确认；成功后清屏。"""
    if sys.stdin is None or sys.stdout is None or not (sys.stdin.isatty() and sys.stdout.isatty()):
        # Detached GUI jobs have their stdio redirected to a log file; a QR
        # printed there can never be scanned and the job would hang forever.
        eprint("扫码登录需要交互式终端；请重新启动 inkbridge 并在登录页扫码。")
        return False
    omni = omni_path()
    if not omni:
        eprint("未找到 weread-omni。请先安装（Node >= 22.13）: npm install -g weread-omni")
        return False
    print("正在获取微信读书登录二维码，请用微信扫码…", flush=True)
    p = subprocess.Popen(
        omni_argv(omni) + ["login"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        errors="replace",
        bufsize=1,
        env=omni_env(),
    )
    assert p.stderr is not None
    err_lines: list[str] = []
    for line in p.stderr:
        sys.stdout.write(line)
        sys.stdout.flush()
        err_lines.append(line)
        err_lines = err_lines[-20:]
    rc = p.wait()
    out = (p.stdout.read() if p.stdout else "").strip()
    if rc == 0:
        if clear_after:
            clear_terminal()
        print(f"微信读书登录成功。{out}")
        return True
    detail = "".join(err_lines).strip()
    if weread_api_disabled(detail):
        eprint(WEREAD_API_HELP)
    eprint("登录未完成（超时或已取消）。可重试。")
    return False


def ensure_omni_ready() -> str | None:
    """返回可运行的 weread-omni；损坏或缺失时自动重装。"""
    omni = omni_path()
    if omni_works(omni):
        return omni
    if omni:
        eprint("weread-omni 无法运行，尝试重装…")
    try:
        return install_omni()
    except Exception as exc:
        eprint(f"安装 weread-omni 失败: {exc}")
        return None


def ensure_omni_login() -> bool:
    omni = ensure_omni_ready()
    if not omni:
        eprint("未找到可运行的 weread-omni。安装: npm install -g weread-omni（Node >= 22.13）。")
        return False
    if omni_logged_in(omni):
        return True
    return qrcode_login()


def upload_records(
    b: Book, records: list[dict[str, Any]], ledger: dict[str, Any], dry_run: bool, root: Path
) -> tuple[int, int, int]:
    """返回 (成功, 跳过, 失败)。只写成功后才记账。"""
    if not records:
        return 0, 0, 0
    omni = ensure_omni_ready()
    if not omni:
        eprint("未找到可运行的 weread-omni。安装: npm install -g weread-omni（Node >= 22.13），然后 weread-omni login。")
        return 0, 0, len(records)
    if not omni_logged_in(omni):
        if dry_run:
            # A preview must not pop an interactive QR login.
            eprint("未登录微信读书，dry-run 无法预览上传；请先执行 --login。")
            return 0, len(records), 0
        if not qrcode_login():
            return 0, 0, len(records)
    supports_private = omni_supports_private(omni)
    try:
        session = WeReadSession(root / "koreader/settings/weread.lua")
        chapters = session.chapters(b.book_id)
    except Exception as exc:
        eprint(f"获取微信读书章节失败 {b.title}: {exc}")
        return 0, 0, len(records)
    if not chapters:
        eprint(f"微信读书无章节数据: {b.title}")
        return 0, 0, len(records)

    ok = skipped = failed = 0
    ann_ledger = ledger.get("annotations")
    if not isinstance(ann_ledger, dict):
        ann_ledger = ledger["annotations"] = {}
    for r in records:
        key = r["key"]
        if not r.get("matched"):
            print(f"  - 跳过（EPUB 中无法唯一定位）: {r['text'][:30]}...")
            skipped += 1
            continue
        ch = best_chapter(r.get("chapter_title", ""), chapters)
        if not ch:
            print(f"  - 跳过（章节标题匹配失败: {r.get('chapter_title')}）")
            skipped += 1
            continue
        uid = chapter_uid(ch)
        if uid is None:
            skipped += 1
            continue
        try:
            matches = wr_search(session, b.book_id, uid, r["text"])
            if not matches:
                probe = re.sub(r"\s+", " ", r["text"]).strip()[:24]
                if len(probe) >= 8:
                    matches = wr_search(session, b.book_id, uid, probe)
            if len(matches) != 1:
                print(f"  - 跳过（定位不唯一或未命中，候选 {len(matches)}）: {r['text'][:30]}...")
                skipped += 1
                continue
            m = matches[0]
            rng = str(m["range"])
            mark_text = str(m.get("markText") or r["text"])
            if dry_run:
                print(f"  - [dry-run] 将划线 {rng}: {mark_text[:30]}...")
                skipped += 1
                continue
            omni_json(omni, ["notes", "add-bookmark", b.book_id, str(uid), rng, mark_text])
            if r.get("note"):
                if supports_private:
                    omni_json(
                        omni,
                        [
                            "review",
                            "add",
                            b.book_id,
                            r["note"],
                            "--range",
                            rng,
                            "--abstract",
                            mark_text,
                            "--chapter-uid",
                            str(uid),
                            "--private",
                        ],
                    )
                else:
                    eprint(
                        "  跳过想法上传：当前 weread-omni 不支持 --private，"
                        "为避免想法公开，仅上传划线。升级 weread-omni 后重试。"
                    )
            ann_ledger[key] = {"book_id": b.book_id, "text": r["text"], "range": rng, "uploaded_at": int(time.time())}
            save_json(LEDGER_FILE, ledger)
            ok += 1
            print(f"  + 已上传: {r['chapter_title']} {rng}")
            time.sleep(0.4)
        except Exception as exc:
            failed += 1
            eprint(f"  ! 上传失败: {r['text'][:30]}... -> {exc}")
    return ok, skipped, failed


# ---------------------------------------------------------------- UI


def build_catalog(root: Path, local: list[Book], remote: list[Book]) -> list[Book]:
    """合并三处视图：weread 网络书架、KoReader 缓存、Kindle 原生书架。"""
    by_id = {b.book_id: b for b in local}
    out: list[Book] = []
    for r in remote:
        b = by_id.pop(r.book_id, None)
        if b is not None:
            b.in_weread = True
            if not b.cover_url and r.cover_url:
                b.cover_url = r.cover_url
            out.append(b)
            continue
        r.in_weread = True
        shelf = root / "documents" / f"{fat_name(r.title)}.azw3"
        if shelf.exists():
            r.shelf = shelf
            r.status = "已入书架"
        elif r.staged.exists():
            r.status = "已转换待复制"
        out.append(r)
    for b in local:
        if by_id.get(b.book_id) is b:
            out.append(b)
    return out


def notes_sync_label(b: Book) -> str:
    if not b.notes_count:
        return "—"
    pending = len(b.new_notes)
    if pending == 0:
        return "已同步"
    return f"未同步 {pending}"


def print_catalog(catalog: list[Book], ledger: dict[str, Any]) -> None:
    cols = shutil.get_terminal_size((100, 24)).columns
    author_w = 10
    title_w = max(16, cols - (author_w + 8 + 6 + 4 + 8 + 10))
    print("列表内=微信读书有书 | KoReader=已上架 | Kindle=原生书架已上架 | 笔记=Kindle划线/笔记数")
    print(
        "  ".join(
            [
                pad("书名", title_w),
                pad("作者", author_w),
                pad("KoReader", 8, "^"),
                pad("Kindle", 6, "^"),
                pad("笔记", 4, "^"),
                pad("同步", 8, "^"),
            ]
        )
    )
    print("-" * sum([title_w, author_w, 8, 6, 4, 8]) + "-" * 10)
    for b in catalog:
        notes = str(b.notes_count) if b.notes_count else "—"
        o_mark, k_mark = shelf_marks(b)
        print(
            "  ".join(
                [
                    pad(b.title, title_w),
                    pad(b.author, author_w),
                    pad(o_mark, 8, "^"),
                    pad(k_mark, 6, "^"),
                    pad(notes, 4, "^"),
                    pad(notes_sync_label(b), 8, "^"),
                ]
            )
        )
    total = len(catalog)
    in_wr = sum(1 for b in catalog if b.in_weread)
    koreader_n = sum(1 for b in catalog if b.on_koreader)
    kindle_n = sum(1 for b in catalog if b.shelf and b.shelf.exists())
    pending_notes = sum(len(b.new_notes) for b in catalog)
    print(
        f"\nW 微信读书 {in_wr} 本（总计列出 {total}）| O KoReader 已下载 {koreader_n} | "
        f"K Kindle 书架 {kindle_n} | 待同步笔记 {pending_notes} 条"
    )
    uploaded = sum(1 for v in (ledger.get("annotations") or {}).values() if isinstance(v, dict))
    if uploaded:
        print(f"累计已上传微信读书笔记/划线 {uploaded} 条")


def dialog_checklist(title: str, text: str, items: list[tuple[str, str, bool]], height: int = 26) -> list[str] | None:
    if not tui_ok():
        return None
    width = 110
    rows = max(8, min(len(items) + 7, height))
    cmd = ["dialog", "--stdout", "--title", title, "--checklist", text, str(rows), str(width), str(min(len(items), 16))]
    for tag, label, on in items:
        cmd += [tag, label, "on" if on else "off"]
    r = subprocess.run(cmd, text=True, capture_output=True)
    if r.returncode != 0:
        print("已取消。")
        return None
    return shlex.split(r.stdout.strip())


def dialog_yesno(title: str, text: str) -> bool:
    if not tui_ok():
        try:
            ans = input(f"{text} [y/N] ").strip().lower()
        except EOFError:
            return False
        return ans in ("y", "yes", "是")
    r = subprocess.run(["dialog", "--yesno", text, "14", "84"], text=True)
    return r.returncode == 0


def resolve_books(books: list[Book], selectors: list[str], *, pending_only: bool) -> list[Book]:
    chosen: list[Book] = []
    for b in books:
        if pending_only and b.status == "已入书架":
            continue
        if not selectors:
            chosen.append(b)
            continue
        for s in selectors:
            if s in (b.book_id, b.title) or s.lower() in b.title.lower() or s.lower() in b.book_id:
                chosen.append(b)
                break
    return chosen


def dialog_menu(title: str, text: str, items: list[tuple[str, str]]) -> str | None:
    if not tui_ok():
        print(f"\n== {title} ==\n{text}\n")
        for i, (_tag, label) in enumerate(items, 1):
            print(f"  {i}. {label}")
        try:
            ans = input("选择编号（回车取消）: ").strip()
        except EOFError:
            return None
        if not ans:
            return None
        try:
            choice = int(ans)
        except ValueError:
            return None
        if 1 <= choice <= len(items):
            return items[choice - 1][0]
        return None
    cmd = ["dialog", "--stdout", "--title", title, "--menu", text, "22", "100", str(len(items))]
    for tag, label in items:
        cmd += [tag, label]
    r = subprocess.run(cmd, text=True, capture_output=True)
    if r.returncode != 0:
        return None
    return r.stdout.strip()


def dialog_msgbox(title: str, text: str) -> None:
    if tui_ok():
        subprocess.run(["dialog", "--title", title, "--msgbox", text, "18", "90"], text=True)
    else:
        print(f"\n[{title}]\n{text}")


def open_session(root: Path) -> WeReadSession | None:
    path = root / "koreader/settings/weread.lua"
    try:
        session = WeReadSession(path if path.exists() else None)
        session.ensure_auth()
        return session
    except Exception as exc:
        eprint(f"微信读书登录态不可用: {exc}")
        return None


def refresh_library(
    root: Path,
    state: dict[str, Any],
    ledger: dict[str, Any],
    session: WeReadSession | None,
    *,
    with_remote: bool = True,
) -> tuple[list[Book], list[Book], list[Clipping]]:
    books = scan_books(root, state)
    clippings_path = root / "documents" / CLIPPINGS_NAME
    clippings = read_clippings(clippings_path) if clippings_path.exists() else []
    attach_notes(books, clippings, ledger)
    remote: list[Book] = []
    if session and with_remote:
        try:
            shelf_all = fetch_shelf_books(session)
            shelf_ids = {b.book_id for b in shelf_all}
            shelf_covers = {b.book_id: b.cover_url for b in shelf_all}
            local_ids = {b.book_id for b in books}
            for b in books:
                b.in_weread = b.book_id in shelf_ids
                if not b.cover_url and shelf_covers.get(b.book_id):
                    b.cover_url = shelf_covers[b.book_id]
            remote = [b for b in shelf_all if b.book_id not in local_ids]
        except Exception as exc:
            eprint(f"读取微信读书网络书架失败: {exc}")
    return books, remote, clippings


def uploaded_notes_count(b: Book, ledger: dict[str, Any]) -> int:
    entries = ledger.get("annotations") or {}
    return sum(1 for v in entries.values() if isinstance(v, dict) and str(v.get("book_id")) == b.book_id)


def koreader_has_annotations(b: Book) -> bool:
    if b.epub is None or not b.on_koreader:
        return False
    sidecar = b.epub.with_suffix(".sdr") / "metadata.epub.lua"
    try:
        text = sidecar.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return False
    m = re.search(r'\["annotations"\]\s*=\s*\{', text)
    if not m:
        return False
    i = m.end() - 1
    depth = 0
    for j in range(i, min(len(text), i + 200000)):
        ch = text[j]
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return text[i + 1 : j].strip() != ""
    return False


def shelf_marks(b: Book) -> tuple[str, str]:
    return ("✓" if b.on_koreader else "·", "✓" if (b.shelf and b.shelf.exists()) else "·")


def wok_code(b: Book, ledger: dict[str, Any]) -> str:
    """O/K 在哪些本地书架；大写=有书且有注释，小写=只有书，缺失=没有书。
    书名能出现在列表里即表示微信读书有此书，故不再显示 W。"""
    out: list[str] = []
    if b.on_koreader:
        out.append("O" if koreader_has_annotations(b) else "o")
    if b.shelf and b.shelf.exists():
        out.append("K" if b.notes_count > 0 else "k")
    return "".join(out) or "—"


def kindle_state(b: Book) -> str:
    if b.shelf and b.shelf.exists():
        return "有更新" if b.stale else "书架"
    if b.staged.exists():
        return "待复制"
    if b.epub is not None:
        return "待转换"
    return "未下载"


def short_sync(b: Book) -> str:
    if not b.notes_count:
        return "—"
    return "已同步" if not b.new_notes else f"未同步{len(b.new_notes)}"


def book_detail(b: Book, ledger: dict[str, Any]) -> str:
    lines = [
        f"书名: {b.title}",
        f"作者: {b.author or '—'}",
        f"bookId: {b.book_id}",
        f"格式: {b.fmt or '?'}    来源: {b.source}",
        "",
        f"W 微信读书 : {'✓ 在书架' if b.in_weread else '· 不在网络书架'}",
        f"O KoReader : {'已缓存' if b.on_koreader else '未下载'}",
        (f"KoReader 路径: {b.epub}" if b.on_koreader and b.epub else f"Pi 本地 EPUB: {b.epub}" if b.epub else ""),
        f"K Kindle   : {kindle_state(b)}" + (f"  {b.shelf}" if b.shelf else ""),
        f"转换暂存   : {b.staged}" + ("（存在）" if b.staged.exists() else "（无）"),
        "",
        f"Kindle 笔记: {b.notes_count} 条",
        f"同步状态   : {short_sync(b)}",
    ]
    if b.notes_count and b.new_notes:
        lines += ["", "待同步条目:"] + [f"  - {c.text[:36]}" for c in b.new_notes[:6]]
        if len(b.new_notes) > 6:
            lines.append(f"  … 另有 {len(b.new_notes)-6} 条")
    return "\n".join(lines)


def dialog_catalog(catalog: list[Book], ledger: dict[str, Any]) -> Book | None:
    """TUI 图书列表：宽字符对齐，选择条目查看详情。"""
    if not tui_ok():
        return None
    cols, rows = shutil.get_terminal_size((110, 32))
    width = max(70, min(cols - 8, 170))
    height = max(12, min(rows - 3, 34))
    inner = width - 4
    fixed = 8 + 1 + 6 + 3 + 2 + 3 + 9 + 3  # KoReader Kindle │ 笔 │ 同步 │
    title_w = min(26, max(12, inner - fixed))
    header = (
        pad("KoReader", 8, "^")
        + " "
        + pad("Kindle", 6, "^")
        + " │ "
        + pad("笔", 2, ">")
        + " │ "
        + pad("同步", 9)
        + " │ "
        + pad("书名", title_w)
    )
    prompt = (
        "列表中的书即微信读书有书 │ KoReader/Kindle=已上架\n"
        "选择一行查看详情，退出返回主菜单。\n"
        + header
    )
    items: list[tuple[str, str]] = []
    for i, b in enumerate(catalog):
        o_mark, k_mark = shelf_marks(b)
        label = (
            pad(o_mark, 8, "^")
            + " "
            + pad(k_mark, 6, "^")
            + " │ "
            + pad(str(b.notes_count) if b.notes_count else "—", 2, ">")
            + " │ "
            + pad(short_sync(b), 9)
            + " │ "
            + pad(b.title, title_w)
        )
        items.append((str(i), label))
    cmd = [
        "dialog",
        "--stdout",
        "--no-tags",
        "--title",
        f"Kindle × weread · 图书列表（{len(catalog)} 本）",
        "--menu",
        prompt,
        str(height),
        str(width),
        str(min(len(items), height - 5)),
    ]
    for tag, label in items:
        cmd += [tag, label]
    r = subprocess.run(cmd, text=True, capture_output=True)
    if r.returncode != 0:
        return None
    try:
        return catalog[int(r.stdout.strip())]
    except (ValueError, IndexError):
        return None


def action_download(root: Path, remote: list[Book], session: WeReadSession | None, state: dict[str, Any]) -> list[Book]:
    if not session:
        dialog_msgbox("未登录", "未找到可用的微信读书登录态。\n请先在 Kindle 上打开 weread 插件登录。")
        return []
    if not remote:
        dialog_msgbox("无需下载", "微信读书书架上的书都已在本地缓存。")
        return []
    items = [
        (b.book_id, f"{b.title} | {b.author} | {b.fmt or '?'} | {b.status}")
        for b in remote
    ]
    sel = dialog_checklist("从微信读书下载 EPUB", "空格=选择/取消，回车=确认；下载后可立即转换推送", items)
    if not sel:
        return []
    downloaded: list[Book] = []
    for b in remote:
        if b.book_id not in sel:
            continue
        try:
            download_remote_book(session, b, root)
            downloaded.append(b)
        except Exception as exc:
            eprint(f"下载失败 {b.title}: {exc}")
            dialog_msgbox("下载失败", f"{b.title}\n\n{exc}")
    if downloaded and dialog_yesno("转换", f"已下载 {len(downloaded)} 本。立即转换为 AZW3 并推送到 Kindle 原生书架？"):
        for b in downloaded:
            try:
                convert_and_copy(b, root, state)
            except Exception as exc:
                eprint(f"转换/推送失败 {b.title}: {exc}")
    return downloaded


def action_push(root: Path, books: list[Book], state: dict[str, Any], *, select: bool = True) -> None:
    pending = [b for b in books if b.status in ("待转换", "已转换待复制", "有更新")]
    if not pending:
        dialog_msgbox("无需处理", "所有本地 EPUB 都已转换并进入 Kindle 原生书架。")
        return
    if select:
        items = [
            (b.book_id, f"{b.title} | {b.author} | {b.status}")
            for b in pending
        ]
        sel = dialog_checklist("转换并推送到 Kindle 原生书架", "空格=选择/取消，回车=确认", items, )
        if not sel:
            return
        chosen = [b for b in pending if b.book_id in sel]
    else:
        chosen = pending
    for b in chosen:
        try:
            convert_and_copy(b, root, state)
        except Exception as exc:
            eprint(f"处理失败 {b.title}: {exc}")
            dialog_msgbox("处理失败", f"{b.title}\n\n{exc}")


def action_notes(books: list[Book], ledger: dict[str, Any], args: argparse.Namespace, root: Path) -> None:
    shelf_books = [b for b in books if b.shelf and b.shelf.exists()]
    with_notes = [b for b in shelf_books if b.new_notes]
    if not with_notes:
        dialog_msgbox(
            "没有笔记",
            "没有可同步的 Kindle 笔记。\n\n"
            "条件：AZW3 已入原生书架，且已在 Kindle 原生阅读器里划过高亮或写笔记。",
        )
        return
    items = [
        (b.book_id, f"{b.title} | 新笔记 {len(b.new_notes)}")
        for b in with_notes
    ]
    sel = dialog_checklist("同步 Kindle 笔记", "仅列出已入书架的书；空格=选择/取消，回车=确认", items)
    if not sel:
        return
    chosen = [b for b in with_notes if b.book_id in sel]

    omni = omni_path()
    upload = args.upload
    if not args.dry_run:
        if omni:
            mode = dialog_menu(
                "笔记输出方式",
                "导出为本地 Markdown/JSON，或同时写入微信读书账号。\n"
                "上传使用非官方接口 (weread-omni)，可能违反服务条款并有账号风控风险。",
                [("export", "仅导出本地文件（Markdown + JSON）"), ("upload", "导出并上传到微信读书（非官方 API）")],
            )
            if mode is None:
                return
            upload = mode == "upload"
        else:
            dialog_msgbox(
                "未安装 weread-omni",
                "仅导出本地文件。\n\n回写微信读书需要：Node >= 22.13，npm install -g weread-omni，"
                "然后 weread-omni login 扫码登录。",
            )
            upload = False
    if upload and not args.dry_run:
        if not args.yes and not dialog_yesno(
            "确认上传",
            "即将把 Kindle 高亮/笔记写入微信读书账号。\n\n"
            "非官方 API，有账号风控风险；每条会先精确定位再以 --private 写入。\n\n继续？",
        ):
            return
    ok, skipped, failed = process_notes(chosen, ledger, upload=upload, dry_run=args.dry_run, root=root)
    detail = f"已处理 {len(chosen)} 本书的笔记。\n输出目录：{NOTES_DIR}"
    if upload and not args.dry_run:
        detail += f"\n上传结果：成功 {ok}，跳过 {skipped}，失败 {failed}"
    dialog_msgbox("完成", detail)


# ---------------------------------------------------------------- dependencies

NODE_MIN = (22, 13, 0)
NODE_TARGET = "22.23.5"
NODE_DIR = STATE_DIR / "node22"


def _parse_version(text: str) -> tuple[int, int, int] | None:
    m = re.search(r"(\d+)\.(\d+)\.(\d+)", text or "")
    return (int(m.group(1)), int(m.group(2)), int(m.group(3))) if m else None


def _node_candidates() -> list[Path]:
    out: list[Path] = []
    for name in ("node", "node.exe"):
        found = shutil.which(name)
        if found:
            out.append(Path(found))
    out += [
        NODE_DIR / "node.exe",
        NODE_DIR / "bin/node",
        HOME / ".local/opt/node22/bin/node",
        HOME / ".local/opt/node22/node.exe",
    ]
    if IS_WINDOWS:
        for env in ("ProgramFiles", "ProgramFiles(x86)"):
            base = os.environ.get(env)
            if base:
                out.append(Path(base) / "nodejs/node.exe")
    else:
        out += [Path("/opt/homebrew/bin/node"), Path("/usr/local/bin/node"), HOME / ".local/bin/node"]
    return out


def find_node() -> tuple[str | None, tuple[int, int, int] | None]:
    seen: set[str] = set()
    best: tuple[str, tuple[int, int, int]] | None = None
    for cand in _node_candidates():
        key = str(cand)
        if key in seen or not cand.exists():
            continue
        seen.add(key)
        try:
            r = run([str(cand), "-v"], check=False, encoding="utf-8", timeout=15)
        except Exception:
            # Non-executable file, wrong architecture, or a hung binary:
            # skip this candidate and keep looking.
            continue
        ver = _parse_version((r.stdout or "") + (r.stderr or ""))
        if not ver:
            continue
        if ver >= NODE_MIN:
            return str(cand), ver
        if best is None or ver > best[1]:
            best = (str(cand), ver)
    return best if best else (None, None)


def find_npm(node: str | None) -> str | None:
    if node:
        p = Path(node)
        names = ("npm.cmd", "npm.bat", "npm.exe", "npm-cli.js", "npm") if IS_WINDOWS else ("npm", "npm-cli.js")
        for name in names:
            cand = p.parent / name
            if cand.exists():
                return str(cand)
    names = ("npm.cmd", "npm.bat", "npm.exe", "npm") if IS_WINDOWS else ("npm",)
    for name in names:
        found = shutil.which(name)
        if found:
            return found
    return None


def _npm_argv(npm: str, args: list[str]) -> list[str]:
    if IS_WINDOWS and npm.lower().endswith((".cmd", ".bat")):
        root = Path(npm).parent
        cli = root / "node_modules" / "npm" / "bin" / "npm-cli.js"
        node = root / "node.exe"
        node_path = str(node) if node.exists() else shutil.which("node")
        if cli.is_file() and node_path:
            return [node_path, str(cli), *args]
        return ["cmd", "/c", npm, *args]
    if npm.lower().endswith("npm-cli.js"):
        node = shutil.which("node")
        return [node, npm, *args] if node else [npm, *args]
    return [npm, *args]


def _module_installed(name: str) -> bool:
    import importlib.util
    return importlib.util.find_spec(name) is not None


def dependency_status() -> list[dict[str, Any]]:
    node, ver = find_node()
    calibre = find_ebook_convert()
    omni = omni_path()
    omni_ok = omni_works(omni)
    return [
        {"key": "python", "label": "Python >= 3.10", "ok": sys.version_info >= (3, 10),
         "detail": platform.python_version(), "required": True},
        {"key": "curses", "label": "curses (TUI)", "ok": CURSES_OK,
         "detail": "可用" if CURSES_OK else ("pip install windows-curses" if IS_WINDOWS else "缺失"), "required": False},
        {"key": "tkinter", "label": "tkinter (GUI)", "ok": tkinter_installed(),
         "detail": "可用" if tkinter_installed() else "缺失", "required": True},
        {"key": "truststore", "label": "truststore (SSL)", "ok": _module_installed("truststore"),
         "detail": "可用" if _module_installed("truststore") else "缺失", "required": IS_WINDOWS},
        {"key": "pillow", "label": "Pillow (封面)", "ok": _module_installed("PIL"),
         "detail": "可用" if _module_installed("PIL") else "缺失", "required": True},
        {"key": "calibre", "label": "Calibre ebook-convert", "ok": bool(calibre),
         "detail": calibre or "缺失", "required": True},
        {"key": "node", "label": "Node >= 22.13", "ok": bool(ver and ver >= NODE_MIN),
         "detail": f"v{'.'.join(map(str, ver))}" if ver else "缺失", "required": True},
        {"key": "omni", "label": "weread-omni", "ok": omni_ok,
         "detail": (omni or "缺失") + ("" if omni_ok or not omni else "（无法运行，需重装）"),
         "required": True},
    ]


LINUX_PACKAGE_NAMES: dict[str, dict[str, str]] = {
    "python": {
        "apt-get": "python3", "dnf": "python3", "yum": "python3",
        "pacman": "python", "zypper": "python3", "apk": "python3",
    },
    "pip": {
        "apt-get": "python3-pip", "dnf": "python3-pip", "yum": "python3-pip",
        "pacman": "python-pip", "zypper": "python3-pip", "apk": "py3-pip",
    },
    "calibre": {
        "apt-get": "calibre", "dnf": "calibre", "yum": "calibre",
        "pacman": "calibre", "zypper": "calibre", "apk": "calibre",
    },
    "tkinter": {
        "apt-get": "python3-tk", "dnf": "python3-tkinter", "yum": "python3-tkinter",
        "pacman": "tk", "zypper": "python3-tk", "apk": "py3-tkinter",
    },
    "pillow": {
        "apt-get": "python3-pil", "dnf": "python3-pillow", "yum": "python3-pillow",
        "pacman": "python-pillow", "zypper": "python3-Pillow", "apk": "py3-pillow",
    },
}


def linux_package_manager() -> str | None:
    for name in ("apt-get", "dnf", "yum", "pacman", "zypper", "apk"):
        if shutil.which(name):
            return name
    return None


def linux_install_packages(names: list[str]) -> None:
    """按发行版自动选择包管理器安装系统组件。"""
    mgr = linux_package_manager()
    if not mgr:
        raise RuntimeError("未识别 Linux 包管理器（支持 apt/dnf/yum/pacman/zypper/apk）；请手动安装")
    pkgs: list[str] = []
    for name in names:
        pkg = LINUX_PACKAGE_NAMES.get(name, {}).get(mgr)
        if pkg and pkg not in pkgs:
            pkgs.append(pkg)
    if not pkgs:
        return
    if mgr == "apt-get":
        sudo(["apt-get", "update"])
        r = sudo(["apt-get", "install", "-y", *pkgs])
    elif mgr in ("dnf", "yum"):
        r = sudo([mgr, "install", "-y", *pkgs])
    elif mgr == "pacman":
        r = sudo(["pacman", "-S", "--needed", "--noconfirm", *pkgs])
    elif mgr == "zypper":
        r = sudo(["zypper", "--non-interactive", "install", *pkgs])
    else:
        r = sudo(["apk", "add", *pkgs])
    if r.returncode != 0:
        out = ((r.stdout or "") + (r.stderr or "")).strip()[-600:]
        raise RuntimeError(f"{mgr} 安装 {', '.join(pkgs)} 失败\n{out}")


def install_calibre() -> None:
    if IS_WINDOWS:
        r = run(["winget", "install", "-e", "--id", "calibre.calibre", "--accept-package-agreements", "--accept-source-agreements"],
                check=False, timeout=1800, encoding="utf-8")
        if r.returncode != 0:
            raise RuntimeError("winget 安装 Calibre 失败；请从 https://calibre-ebook.com 安装")
        return
    if IS_MACOS:
        brew = shutil.which("brew")
        if not brew:
            raise RuntimeError("未找到 Homebrew；请安装 brew 或从 calibre-ebook.com 安装")
        r = run([brew, "install", "--cask", "calibre"], check=False, timeout=1800, encoding="utf-8")
        if r.returncode != 0:
            raise RuntimeError("brew 安装 Calibre 失败")
        return
    linux_install_packages(["calibre"])


def download_node_userland() -> Path:
    NODE_DIR.parent.mkdir(parents=True, exist_ok=True)
    downloads = STATE_DIR / "downloads"
    downloads.mkdir(parents=True, exist_ok=True)
    system = platform.system().lower()
    machine = platform.machine().lower()
    arch = "arm64" if machine in ("aarch64", "arm64") else "x64"
    if IS_WINDOWS:
        plat, ext = "win", "zip"
    elif IS_MACOS:
        plat, ext = "darwin", "tar.gz"
    else:
        plat, ext = "linux", "tar.xz"
    url = f"https://cdn.npmmirror.com/binaries/node/v{NODE_TARGET}/node-v{NODE_TARGET}-{plat}-{arch}.{ext}"
    archive = downloads / f"node-v{NODE_TARGET}-{plat}-{arch}.{ext}"
    print(f"下载 Node v{NODE_TARGET} ({plat}-{arch})…")
    with urllib.request.urlopen(url, timeout=120) as resp, open(archive, "wb") as fh:
        shutil.copyfileobj(resp, fh)
    tmp = STATE_DIR / "node22-extract"
    if tmp.exists():
        shutil.rmtree(tmp)
    tmp.mkdir(parents=True)
    base = tmp.resolve()
    if ext == "zip":
        with zipfile.ZipFile(archive) as z:
            for info in z.infolist():
                target = (tmp / info.filename).resolve()
                if target != base and base not in target.parents:
                    raise RuntimeError(f"Node 压缩包包含非法路径: {info.filename}")
            z.extractall(tmp)
    else:
        with tarfile.open(archive, "r:gz" if ext == "tar.gz" else "r:xz") as t:
            if hasattr(tarfile, "data_filter"):
                t.extractall(tmp, filter="data")
            else:
                for member in t.getmembers():
                    target = (tmp / member.name).resolve()
                    if target != base and base not in target.parents:
                        raise RuntimeError(f"Node 压缩包包含非法路径: {member.name}")
                    if member.isdev():
                        raise RuntimeError(f"Node 压缩包含有设备文件: {member.name}")
                    # Official Node tarballs contain relative symlinks such as
                    # bin/npm -> ../lib/node_modules/npm/bin/npm-cli.js; allow
                    # those, but reject links that leave the extract dir.
                    if member.issym():
                        link = (target.parent / member.linkname).resolve()
                    elif member.islnk():
                        link = (tmp / member.linkname).resolve()
                    else:
                        continue
                    if link != base and base not in link.parents:
                        raise RuntimeError(f"Node 压缩包含有越界链接: {member.name}")
                t.extractall(tmp)
    roots = [p for p in tmp.iterdir() if p.is_dir()]
    root = roots[0] if roots else tmp
    if NODE_DIR.exists():
        shutil.rmtree(NODE_DIR)
    shutil.move(str(root), str(NODE_DIR))
    shutil.rmtree(tmp, ignore_errors=True)
    node, ver = find_node()
    if not node or not ver or ver < NODE_MIN:
        raise RuntimeError("Node 安装后校验失败")
    return Path(node)


def install_node() -> Path:
    return download_node_userland()


def install_omni() -> str:
    node, ver = find_node()
    if not node or not ver or ver < NODE_MIN:
        node = str(install_node())
        ver = find_node()[1]
    npm = find_npm(node)
    if not npm:
        raise RuntimeError("找不到 npm；Node 安装不完整")
    env = dict(os.environ)
    env["PATH"] = str(Path(node).parent) + os.pathsep + env.get("PATH", "")
    if npm.lower().endswith(".js"):
        npm_argv = [node, npm]
    else:
        npm_argv = _npm_argv(npm, [])
    args = ["install", "-g", "--registry=https://registry.npmmirror.com", "weread-omni"]
    if IS_WINDOWS:
        prefix = NODE_DIR
        pkg_dir = prefix / "node_modules/weread-omni"
        if pkg_dir.exists():
            shutil.rmtree(pkg_dir, ignore_errors=True)
        args = ["install", "-g", "--prefix", str(prefix), "--registry=https://registry.npmmirror.com", "weread-omni"]
        r = run(npm_argv + args, check=False, timeout=1800, encoding="utf-8", env=env)
        if r.returncode != 0:
            raise RuntimeError(((r.stdout or "") + (r.stderr or "")).strip()[-800:])
    else:
        prefix = HOME / ".local"
        pkg_dir = prefix / "lib/node_modules/weread-omni"
        # 旧安装可能已被损坏；先清掉再装，确保 dist/cli.js 完整。
        if pkg_dir.exists():
            shutil.rmtree(pkg_dir, ignore_errors=True)
        args = ["install", "-g", "--prefix", str(prefix), "--registry=https://registry.npmmirror.com", "weread-omni"]
        r = run(npm_argv + args, check=False, timeout=1800, encoding="utf-8", env=env)
        if r.returncode != 0:
            raise RuntimeError(((r.stdout or "") + (r.stderr or "")).strip()[-800:])
        wrapper = HOME / ".local/bin/weread-omni"
        wrapper.parent.mkdir(parents=True, exist_ok=True)
        # npm 会把 bin 做成指向 dist/cli.js 的符号链接；必须先删除链接，
        # 否则 write_text 会顺着链接覆盖 cli.js。
        if wrapper.is_symlink() or wrapper.exists():
            try:
                wrapper.unlink()
            except OSError:
                shutil.rmtree(wrapper, ignore_errors=True)
        wrapper.write_text(
            '#!/bin/sh\nexec "' + node + '" "' + str(pkg_dir / "dist/cli.js") + '" "$@"\n',
            encoding="utf-8",
        )
        wrapper.chmod(0o755)
    found = omni_path()
    if not found:
        raise RuntimeError("weread-omni 安装后未找到命令")
    if not omni_works(found):
        raise RuntimeError("weread-omni 安装后无法运行；请重新执行 --install")
    return found


def install_curses_if_needed() -> None:
    if CURSES_OK:
        return
    if not IS_WINDOWS:
        raise RuntimeError("当前 Python 缺少 curses，请安装对应系统的 python3-curses")
    r = run([sys.executable, "-m", "pip", "install", "--user", "windows-curses"], check=False, timeout=600, encoding="utf-8")
    if r.returncode != 0:
        raise RuntimeError(((r.stdout or "") + (r.stderr or "")).strip()[-600:])


def cmd_install(args: argparse.Namespace) -> int:
    print("组件检查")
    deps = dependency_status()
    for d in deps:
        print(f"  [{'OK' if d['ok'] else 'MISS'}] {d['label']}: {d['detail']}")
    missing = [d for d in deps if not d["ok"] and d["required"]]
    if not any(not d["ok"] for d in deps if d["key"] == "curses"):
        pass
    if not missing and (CURSES_OK or not IS_WINDOWS):
        print("依赖齐全。")
        return 0
    if not args.yes:
        try:
            ans = input("安装缺失组件？[y/N] ").strip().lower()
        except EOFError:
            ans = ""
        if ans not in ("y", "yes"):
            return 1
    failed = False
    for d in deps:
        if d["ok"]:
            continue
        if d["key"] == "curses":
            if IS_WINDOWS:
                try:
                    install_curses_if_needed()
                    eprint("windows-curses 已安装，请重新启动 inkbridge 使 TUI 生效。")
                except Exception as exc:
                    eprint(f"安装 curses 失败: {exc}")
                    failed = True
            continue
        if d["key"] == "pillow":
            ok_install = False
            if not IS_WINDOWS and not IS_MACOS and linux_package_manager():
                try:
                    linux_install_packages(["pillow"])
                    ok_install = _module_installed("PIL")
                    if not ok_install:
                        eprint("系统包安装后仍未找到 Pillow，改用 pip")
                except Exception as exc:
                    eprint(f"系统包管理器安装 Pillow 失败: {exc}，改用 pip")
            if not ok_install:
                r = run([sys.executable, "-m", "pip", "install", "--user", "pillow"],
                        check=False, timeout=600, encoding="utf-8")
                ok_install = r.returncode == 0
                if not ok_install:
                    r = run([sys.executable, "-m", "pip", "install", "--user", "--break-system-packages", "pillow"],
                            check=False, timeout=600, encoding="utf-8")
                    ok_install = r.returncode == 0
            if not ok_install:
                eprint("安装 Pillow 失败；封面将使用占位图")
                failed = True
            continue
        if d["key"] == "truststore":
            if not IS_WINDOWS:
                continue
            r = run([sys.executable, "-m", "pip", "install", "--user", "truststore", "certifi"],
                    check=False, timeout=600, encoding="utf-8")
            if r.returncode != 0:
                eprint("安装 truststore/certifi 失败；SSL 错误时请手动执行 pip 安装")
                failed = True
            else:
                eprint("truststore 已安装，请重新启动程序使 SSL 修复生效。")
            continue
        if d["key"] == "tkinter":
            if not IS_WINDOWS and not IS_MACOS and linux_package_manager():
                try:
                    linux_install_packages(["tkinter"])
                    if not tkinter_installed():
                        eprint("安装后仍无法导入 tkinter；请确认它对应当前 Python 版本")
                        failed = True
                except Exception as exc:
                    eprint(f"安装 tkinter 失败: {exc}")
                    failed = True
            elif IS_MACOS:
                eprint("tkinter 缺失；请执行: brew install python-tk")
                failed = True
            else:
                eprint("tkinter 通常随官方 Python 安装；请重装 Python 并勾选 Tcl/Tk。")
            continue
        if d["key"] == "python":
            eprint("Python 无法由脚本自装；请先安装 Python >= 3.10 并重新运行。")
            failed = True
            continue
        if d["key"] == "calibre":
            try:
                print("安装 Calibre…")
                install_calibre()
            except Exception as exc:
                eprint(f"安装 Calibre 失败: {exc}")
                failed = True
        elif d["key"] == "node":
            try:
                print("安装 Node…")
                install_node()
            except Exception as exc:
                eprint(f"安装 Node 失败: {exc}")
                failed = True
        elif d["key"] == "omni":
            try:
                print("安装 weread-omni…")
                install_omni()
            except Exception as exc:
                eprint(f"安装 weread-omni 失败: {exc}")
                failed = True
    print("重新检查")
    ok = True
    for d in dependency_status():
        print(f"  [{'OK' if d['ok'] else 'MISS'}] {d['label']}: {d['detail']}")
        ok = ok and (d["ok"] or not d["required"])
    return 0 if ok and not failed else 1


COVERS_DIR = STATE_DIR / "covers"


def cover_cache_file(b: Book) -> Path:
    return COVERS_DIR / f"{b.book_id}.png"


def fetch_image_bytes(url: str) -> bytes | None:
    import urllib.request
    headers = {
        "User-Agent": UA,
        "Referer": "https://weread.qq.com/",
        "Accept": "image/avif,image/webp,image/apng,image/*,*/*;q=0.8",
    }

    def attempt(ctx=None):
        req = urllib.request.Request(url, headers=headers)
        kwargs = {"timeout": 45}
        if ctx is not None:
            kwargs["context"] = ctx
        with urllib.request.urlopen(req, **kwargs) as r:
            return r.read()

    try:
        return attempt()
    except Exception:
        for ctx in _ssl_contexts():
            try:
                return attempt(ctx)
            except Exception:
                continue
    return None


def convert_cover_to_png(raw: bytes, dest: Path) -> bool:
    try:
        from PIL import Image
        from io import BytesIO
        img = Image.open(BytesIO(raw)).convert("RGB")
        img.thumbnail((224, 300))
        dest.parent.mkdir(parents=True, exist_ok=True)
        tmp = dest.with_suffix(".tmp.png")
        img.save(tmp, format="PNG")
        tmp.replace(dest)
        return True
    except Exception:
        pass
    # ImageMagick 后备
    convert = shutil.which("convert")
    if convert:
        try:
            dest.parent.mkdir(parents=True, exist_ok=True)
            raw_path = dest.with_suffix(".raw")
            raw_path.write_bytes(raw)
            tmp = dest.with_suffix(".tmp.png")
            r = run([convert, str(raw_path), "-thumbnail", "224x300", str(tmp)], check=False, timeout=60)
            raw_path.unlink(missing_ok=True)
            if r.returncode == 0 and tmp.exists() and tmp.stat().st_size > 0:
                tmp.replace(dest)
                return True
        except Exception:
            pass
    return False


def download_cover(_session: WeReadSession, b: Book) -> Path | None:
    path = cover_cache_file(b)
    if path.exists() and path.stat().st_size > 0:
        return path
    old = COVERS_DIR / f"{b.book_id}.img"
    if old.exists() and old.stat().st_size > 0:
        try:
            if convert_cover_to_png(old.read_bytes(), path):
                return path
        except Exception:
            pass
    if not b.cover_url:
        return None
    raw = fetch_image_bytes(b.cover_url)
    if not raw:
        return None
    if convert_cover_to_png(raw, path):
        return path
    return None


def detect_system_theme() -> str:
    env = os.environ.get("INKBRIDGE_THEME", "").strip().lower()
    if env in ("dark", "light"):
        return env
    try:
        import darkdetect
        value = darkdetect.theme()
        if value:
            return "dark" if value.lower() == "dark" else "light"
    except Exception:
        pass
    if IS_WINDOWS:
        try:
            import winreg
            key = winreg.OpenKey(
                winreg.HKEY_CURRENT_USER,
                r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize",
            )
            value, _ = winreg.QueryValueEx(key, "AppsUseLightTheme")
            winreg.CloseKey(key)
            return "light" if int(value) else "dark"
        except Exception:
            pass
    elif IS_MACOS:
        try:
            r = run(["defaults", "read", "-g", "AppleInterfaceStyle"], check=False, timeout=10)
            if "dark" in ((r.stdout or "") + (r.stderr or "")).lower():
                return "dark"
        except Exception:
            pass
    else:
        try:
            r = run(["gsettings", "get", "org.gnome.desktop.interface", "color-scheme"], check=False, timeout=10)
            if "dark" in (r.stdout or "").lower():
                return "dark"
        except Exception:
            pass
    return "light"


def gui_palette(dark: bool) -> dict[str, str]:
    if dark:
        return {
            "bg": "#0f172a", "panel": "#1e293b", "card": "#1e293b", "canvas": "#0b1220",
            "text": "#e5e7eb", "muted": "#94a3b8", "border": "#334155",
            "field": "#0f172a", "cover_bg": "#334155", "accent": "#60a5fa",
        }
    return {
        "bg": "#f1f5f9", "panel": "#ffffff", "card": "#ffffff", "canvas": "#f8fafc",
        "text": "#1f2937", "muted": "#64748b", "border": "#e5e7eb",
        "field": "#ffffff", "cover_bg": "#e5e7eb", "accent": "#2563eb",
    }


def setup_windows_appid() -> None:
    if not IS_WINDOWS:
        return
    try:
        ctypes.windll.shell32.SetCurrentProcessExplicitAppUserModelID("Kindle.WeRead.Sync.1")
    except Exception:
        pass


def ensure_app_icon() -> Path | None:
    path = STATE_DIR / "app.ico"
    if path.exists():
        return path
    try:
        from PIL import Image, ImageDraw
        size = 256
        img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
        d = ImageDraw.Draw(img)
        d.rounded_rectangle([8, 8, size - 8, size - 8], radius=54, fill=(37, 99, 235, 255))
        white = (255, 255, 255, 255)
        d.polygon([(48, 78), (116, 100), (116, 198), (48, 178)], fill=white)
        d.polygon([(208, 78), (140, 100), (140, 198), (208, 178)], fill=white)
        d.rectangle([120, 40, 136, 170], fill=(37, 99, 235, 255))
        d.ellipse([104, 30, 152, 62], fill=white)
        STATE_DIR.mkdir(parents=True, exist_ok=True)
        img.save(path, format="ICO", sizes=[(16, 16), (32, 32), (48, 48), (64, 64), (256, 256)])
        return path
    except Exception:
        return None


def ensure_app_icon_png() -> Path | None:
    png = STATE_DIR / "app.png"
    if png.exists():
        return png
    ico = ensure_app_icon()
    if ico is None:
        return None
    try:
        from PIL import Image
        Image.open(ico).save(png, format="PNG")
        return png
    except Exception:
        return None


def apply_windows_chrome(root) -> None:
    """让 overrideredirect 窗口进入任务栏并启用圆角。"""
    if not IS_WINDOWS:
        return
    try:
        hwnd = root.winfo_id()
        GWL_EXSTYLE = -20
        WS_EX_APPWINDOW = 0x00040000
        WS_EX_TOOLWINDOW = 0x00000080
        user32 = ctypes.windll.user32
        style = user32.GetWindowLongW(hwnd, GWL_EXSTYLE)
        style = (style | WS_EX_APPWINDOW) & ~WS_EX_TOOLWINDOW
        user32.SetWindowLongW(hwnd, GWL_EXSTYLE, style)
        user32.SetWindowPos(hwnd, 0, 0, 0, 0, 0, 0x0027)  # NOMOVE|NOSIZE|NOZORDER|FRAMECHANGED
        try:
            DWMWA_WINDOW_CORNER_PREFERENCE = 33
            preference = ctypes.c_int(2)
            ctypes.windll.dwmapi.DwmSetWindowAttribute(
                hwnd, DWMWA_WINDOW_CORNER_PREFERENCE, ctypes.byref(preference), ctypes.sizeof(preference)
            )
        except Exception:
            pass
    except Exception:
        pass


# ---------------------------------------------------------------- GUI (tkinter)


def tkinter_installed() -> bool:
    import importlib.util
    return importlib.util.find_spec("tkinter") is not None


def ssh_session() -> bool:
    if any(os.environ.get(k) for k in ("SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY")):
        return True
    if not IS_WINDOWS:
        # 环境变量被 sudo/服务清理时，向上检查父进程是否为 sshd
        try:
            pid = os.getppid()
            for _ in range(4):
                if pid <= 1:
                    break
                comm = Path(f"/proc/{pid}/comm").read_text(encoding="utf-8", errors="replace").strip()
                if "sshd" in comm or comm.startswith("ssh"):
                    return True
                stat = Path(f"/proc/{pid}/stat").read_text(encoding="utf-8", errors="replace")
                pid = int(stat.rsplit(")", 1)[1].split()[1])
        except Exception:
            pass
    return False


def gui_available() -> bool:
    if os.environ.get("INKBRIDGE_NO_GUI") == "1":
        return False
    if ssh_session():
        # SSH 下只有 X11 转发可用时才尝试 GUI
        if IS_WINDOWS or not os.environ.get("DISPLAY"):
            return False
    try:
        import tkinter
        probe = tkinter.Tk()
        probe.withdraw()
        probe.update_idletasks()
        probe.destroy()
        return True
    except Exception:
        return False


def qr_lines_to_matrix(lines: list[str]) -> list[list[bool]]:
    """把 ▀▄█ 字符二维码转成模块矩阵（上/下两行）。"""
    if not lines:
        return []
    width = max(disp_width(line) for line in lines)
    matrix: list[list[bool]] = []
    for line in lines:
        top: list[bool] = []
        bottom: list[bool] = []
        for ch in line:
            if ch == "█":
                top.append(True); bottom.append(True)
            elif ch == "▀":
                top.append(True); bottom.append(False)
            elif ch == "▄":
                top.append(False); bottom.append(True)
            else:
                top.append(False); bottom.append(False)
        top += [False] * (width - len(top))
        bottom += [False] * (width - len(bottom))
        matrix.append(top)
        matrix.append(bottom)
    return matrix


def run_gui(args: argparse.Namespace) -> int:
    import tkinter as tk
    from tkinter import ttk, messagebox

    if not _module_installed("PIL"):
        try:
            run([sys.executable, "-m", "pip", "install", "--user", "pillow"],
                check=False, timeout=600, encoding="utf-8")
        except Exception:
            pass

    missing = [d for d in dependency_status() if d["required"] and not d["ok"]]
    if missing:
        try:
            cmd_install(argparse.Namespace(yes=True))
        except Exception as exc:
            eprint(f"自动安装失败: {exc}")
        missing = [d for d in dependency_status() if d["required"] and not d["ok"]]
        if missing:
            root = tk.Tk(); root.withdraw()
            messagebox.showerror("缺少组件", "\n".join(f"{d['label']}: {d['detail']}" for d in missing))
            root.destroy()
            return 2

    clear_login_cache()
    setup_windows_appid()
    state = load_json(STATE_FILE, {"books": {}})
    ledger = load_json(LEDGER_FILE, {"annotations": {}})
    root = None
    app = None
    try:
        root = tk.Tk()
        if IS_WINDOWS:
            ico = ensure_app_icon()
            if ico is not None:
                try:
                    root.iconbitmap(default=str(ico))
                    root.iconbitmap(str(ico))
                except Exception:
                    pass
        else:
            png = ensure_app_icon_png()
            if png is not None:
                try:
                    root._app_icon_img = tk.PhotoImage(file=str(png))
                    root.iconphoto(True, root._app_icon_img)
                except Exception:
                    pass
        root.title(f"Kindle × 微信读书 同步工具  v{format_version()}")
        root.geometry("1100x620")
        root.minsize(760, 420)

        app = _GuiApp(root, args, state, ledger)
        root.protocol("WM_DELETE_WINDOW", app.quit)
        if IS_WINDOWS:
            root.after(120, lambda: apply_windows_chrome(root))
        app.start()
        root.update_idletasks()
        try:
            root.deiconify()
            root.lift()
            root.focus_force()
            root.attributes("-topmost", True)
            root.after(800, lambda: root.attributes("-topmost", False))
        except Exception:
            pass
        root.mainloop()
    finally:
        clear_login_cache()
        shutil.rmtree(STATE_DIR / "tmp", ignore_errors=True)
        if (
            app is not None
            and app.mounted_here
            and app.root_path is not None
            and not getattr(args, "keep_mounted", False)
        ):
            try:
                unmount(app.root_path)
            except Exception:
                pass
    return 0


def delete_koreader_copy(root: Path, b: Book) -> None:
    if b.epub is None or not b.on_koreader:
        return
    epub = b.epub
    # A second with_suffix() would re-interpret any dot inside the title
    # ("iOS 17.2 - full" -> suffix ".2 - full"), deleting the wrong sidecar.
    sidecar = epub.with_suffix(".sdr")
    try:
        epub.unlink()
    except FileNotFoundError:
        pass
    if sidecar.is_dir():
        shutil.rmtree(sidecar, ignore_errors=True)
    b.epub = None
    b.on_koreader = False


def delete_kindle_copy(root: Path, b: Book) -> None:
    if not b.shelf:
        return
    shelf = b.shelf
    try:
        shelf.unlink()
    except FileNotFoundError:
        pass
    sdr = shelf.parent / (shelf.stem + ".sdr")
    if sdr.is_dir():
        shutil.rmtree(sdr, ignore_errors=True)
    b.shelf = None
    state = load_json(STATE_FILE, {"books": {}})
    if b.book_id in state.get("books", {}):
        state["books"][b.book_id]["shelf_size"] = None
        save_json(STATE_FILE, state)


class _GuiApp:
    COVER_W, COVER_H, CARD_W = 112, 150, 140

    def __init__(self, root, args, state, ledger):
        import tkinter as tk
        from tkinter import ttk, messagebox
        self.tk = tk
        self.ttk = ttk
        self.messagebox = messagebox
        self.root = root
        self.args = args
        self.state = state
        self.ledger = ledger
        self.session = None
        self.catalog: list[Book] = []
        self.filtered: list[Book] = []
        self.selected_book: Book | None = None
        self.cover_images: dict[str, Any] = {}
        self.icon_images: dict[tuple[str, bool], Any] = {}
        self.cards: list[Any] = []
        self.dark_theme = detect_system_theme() == "dark"
        self.pal = gui_palette(self.dark_theme)
        self.grid_cols = 0
        self.root_path: Path | None = None
        self.mounted_here = False
        self.usb_connected = False
        self.mounting = False
        self.usb_warned = False
        self.login = None
        self.qr_drawn = -1
        self.busy = False
        self.pending_jobs: list[dict[str, Any]] = []
        self.active_job: dict[str, Any] | None = None
        self.completed_jobs = 0
        self.filter_var = tk.StringVar()
        self.filter_var.trace_add("write", lambda *_: self.refill_grid())

        root.title(f"Kindle × 微信读书 同步工具  v{format_version()}")
        root.geometry("1180x760")
        root.minsize(820, 560)
        root.configure(bg=self.pal["bg"])
        self.custom_chrome = IS_WINDOWS or sys.platform.startswith("linux")
        if self.custom_chrome:
            root.overrideredirect(True)
            root.bind("<Map>", self._on_map, add="+")
            self._chrome_suspended = False

        style = ttk.Style()
        try:
            style.theme_use("clam")
        except Exception:
            pass
        pal = self.pal
        style.configure("TFrame", background=pal["bg"])
        style.configure("TLabel", background=pal["bg"], foreground=pal["text"])
        style.configure("TSeparator", background=pal["border"])
        style.configure("Tool.TButton", padding=(8, 6), background=pal["panel"], foreground=pal["text"])
        style.map("Tool.TButton", background=[("active", pal["canvas"])])
        style.configure("TEntry", fieldbackground=pal["field"], foreground=pal["text"], insertcolor=pal["text"])

        if self.custom_chrome:
            bar = tk.Frame(root, bg=pal["panel"], height=36)
            bar.pack(fill="x")
            bar.pack_propagate(False)
            app_img = self.app_icon("app", True)
            if app_img is not None:
                icon_lbl = tk.Label(bar, image=app_img, bg=pal["panel"])
                icon_lbl.image = app_img
                icon_lbl.pack(side="left", padx=(10, 6))
            title_lbl = tk.Label(bar, text="Kindle × 微信读书 同步工具", bg=pal["panel"], fg=pal["text"], font=("", 10, "bold"))
            title_lbl.pack(side="left")
            self._chrome_controls(bar)
            self.chip_we = tk.Label(bar, text="微信读书 未登录", fg="white", bg="#b45309", padx=8, pady=1)
            self.chip_we.pack(side="right", padx=4)
            self.chip_usb = tk.Label(bar, text="Kindle 未连接", fg="white", bg="#b91c1c", padx=8, pady=1)
            self.chip_usb.pack(side="right", padx=4)
            for w in (bar, title_lbl):
                w.bind("<ButtonPress-1>", self._drag_start)
                w.bind("<B1-Motion>", self._drag_move)
                w.bind("<Double-Button-1>", lambda _e: self._toggle_max())
            if app_img is not None:
                icon_lbl.bind("<ButtonPress-1>", self._drag_start)
                icon_lbl.bind("<B1-Motion>", self._drag_move)
        else:
            header = ttk.Frame(root, padding=(10, 8))
            header.pack(fill="x")
            ttk.Label(header, text="Kindle × 微信读书 同步工具", font=("", 14, "bold")).pack(side="left")
            self.chip_we = tk.Label(header, text="微信读书 未登录", fg="white", bg="#b45309", padx=8, pady=2)
            self.chip_we.pack(side="right", padx=4)
            self.chip_usb = tk.Label(header, text="Kindle 未连接", fg="white", bg="#b91c1c", padx=8, pady=2)
            self.chip_usb.pack(side="right", padx=4)

        toolbar = ttk.Frame(root, padding=(10, 4))
        toolbar.pack(fill="x")
        self.btn_notes = ttk.Button(toolbar, text="📝 同步所有笔记", style="Tool.TButton", command=self.action_sync_all)
        self.btn_refresh = ttk.Button(toolbar, text="🔄 刷新", style="Tool.TButton", command=self.reload_catalog)
        for b in (self.btn_notes, self.btn_refresh):
            b.pack(side="left", padx=(0, 6))
        ttk.Label(toolbar, text="搜索:").pack(side="left", padx=(12, 2))
        ttk.Entry(toolbar, textvariable=self.filter_var, width=24).pack(side="left")

        ttk.Separator(root, orient="horizontal").pack(fill="x", padx=10)

        body = ttk.Frame(root, padding=(6, 6))
        body.pack(fill="both", expand=True)
        self.canvas = tk.Canvas(body, highlightthickness=0, bg=self.pal["canvas"])
        vsb = ttk.Scrollbar(body, orient="vertical", command=self.canvas.yview)
        self.canvas.configure(yscrollcommand=vsb.set)
        self.canvas.pack(side="left", fill="both", expand=True)
        vsb.pack(side="right", fill="y")
        self.grid_frame = tk.Frame(self.canvas, bg=self.pal["canvas"])
        self.grid_window = self.canvas.create_window((0, 0), window=self.grid_frame, anchor="nw")
        self.grid_frame.bind("<Configure>", lambda _e: self.canvas.configure(scrollregion=self.canvas.bbox("all")))
        self.canvas.bind("<Configure>", self.on_canvas_resize)
        self.canvas.bind_all("<MouseWheel>", self.on_mousewheel)
        self.canvas.bind_all("<Button-4>", lambda _e: self.canvas.yview_scroll(-3, "units"))
        self.canvas.bind_all("<Button-5>", lambda _e: self.canvas.yview_scroll(3, "units"))

        self.detail_var = tk.StringVar(value="选择一本书查看详情")
        ttk.Label(root, textvariable=self.detail_var, anchor="w", padding=(10, 4)).pack(fill="x")

        statusbar = ttk.Frame(root, padding=(10, 6))
        statusbar.pack(fill="x")
        self.status_var = tk.StringVar(value="准备中…")
        ttk.Label(statusbar, textvariable=self.status_var).pack(side="left")
        if not self.custom_chrome:
            self.exit_btn = ttk.Button(statusbar, text="退出", command=self.quit)
            self.exit_btn.pack(side="right")
        else:
            self.exit_btn = None
        self.progress = ttk.Progressbar(statusbar, mode="indeterminate", length=190)
        self._progress_active = False

        self.login_frame = ttk.Frame(body, padding=10)
        self.login_frame.place(relx=0, rely=0, relwidth=1, relheight=1)
        self.login_status = tk.StringVar(value="正在获取微信读书登录二维码…")
        ttk.Label(self.login_frame, textvariable=self.login_status, font=("", 12, "bold")).pack(pady=(4, 8))
        self.qr_canvas = tk.Canvas(self.login_frame, bg=self.pal["canvas"], highlightthickness=0)
        self.qr_canvas.pack(expand=True, fill="both", padx=40, pady=10)
        ttk.Label(self.login_frame, text="用微信扫码；成功后自动进入书架。").pack(pady=4)
        if self.custom_chrome:
            cursor = "size_nw_se" if IS_WINDOWS else "bottom_right_corner"
            try:
                self.grip = tk.Label(root, text="◢", bg=self.pal["bg"], fg=self.pal["muted"], cursor=cursor)
            except Exception:
                self.grip = tk.Label(root, text="◢", bg=self.pal["bg"], fg=self.pal["muted"], cursor="crosshair")
            self.grip.place(relx=1.0, rely=1.0, anchor="se")
            self.grip.bind("<ButtonPress-1>", self._resize_start)
            self.grip.bind("<B1-Motion>", self._resize_move)

    # ---------------- custom window chrome ----------------

    def _chrome_controls(self, bar) -> None:
        tk = self.tk
        pal = self.pal
        def button(text, command, danger=False):
            lab = tk.Label(bar, text=text, width=4, bg=pal["panel"], fg=pal["text"], cursor="hand2", font=("Segoe UI", 9))
            lab.pack(side="right", fill="y")
            lab.bind("<Button-1>", lambda _e: command())
            lab.bind("<Enter>", lambda _e: lab.configure(bg="#b91c1c" if danger else pal["canvas"], fg="white" if danger else pal["text"]))
            lab.bind("<Leave>", lambda _e: lab.configure(bg=pal["panel"], fg=pal["text"]))
            return lab
        button("✕", self.quit, danger=True)
        button("□", self._toggle_max)
        button("—", self._minimize)

    def _minimize(self) -> None:
        if IS_WINDOWS:
            try:
                ctypes.windll.user32.ShowWindow(self.root.winfo_id(), 6)
                return
            except Exception:
                pass
        try:
            # override-redirect 窗口不能直接 iconify；
            # 临时交回窗口管理器，恢复时再切回无边框
            self._chrome_suspended = True
            self.root.overrideredirect(False)
            self.root.iconify()
        except Exception as exc:
            self._chrome_suspended = False
            try:
                self.root.overrideredirect(True)
            except Exception:
                pass
            self.status_var.set(f"当前窗口管理器不支持最小化: {exc}")

    def _on_map(self, _event=None) -> None:
        if not getattr(self, "_chrome_suspended", False):
            return
        self.root.after(20, self._restore_chrome)

    def _restore_chrome(self) -> None:
        if self.root.state() == "iconic":
            self.root.after(200, self._restore_chrome)
            return
        self._chrome_suspended = False
        try:
            self.root.overrideredirect(True)
            if IS_WINDOWS:
                apply_windows_chrome(self.root)
        except Exception:
            pass

    def _toggle_max(self) -> None:
        if getattr(self, "_maxed", False):
            if self._normal_geo:
                self.root.geometry(self._normal_geo)
            self._maxed = False
            try:
                self.root.attributes("-fullscreen", False)
            except Exception:
                pass
            return
        self._normal_geo = self.root.geometry()
        self._maxed = True
        if IS_WINDOWS:
            try:
                import ctypes as _ct
                class RECT(_ct.Structure):
                    _fields_ = [("left", _ct.c_long), ("top", _ct.c_long), ("right", _ct.c_long), ("bottom", _ct.c_long)]
                rect = RECT()
                _ct.windll.user32.SystemParametersInfoW(48, 0, _ct.byref(rect), 0)
                w = rect.right - rect.left
                h = rect.bottom - rect.top
                self.root.geometry(f"{w}x{h}+{rect.left}+{rect.top}")
                return
            except Exception:
                pass
        # X11/Wayland: overrideredirect windows cannot rely on the window
        # manager, and -fullscreen cannot be undone by restoring geometry.
        try:
            self.root.geometry(f"{self.root.winfo_screenwidth()}x{self.root.winfo_screenheight()}+0+0")
        except Exception:
            self.root.attributes("-fullscreen", True)

    def _drag_start(self, event) -> None:
        self._drag_off = (event.x_root - self.root.winfo_x(), event.y_root - self.root.winfo_y())

    def _drag_move(self, event) -> None:
        if getattr(self, "_maxed", False):
            return
        if not hasattr(self, "_drag_off"):
            return
        x = event.x_root - self._drag_off[0]
        y = event.y_root - self._drag_off[1]
        self.root.geometry(f"+{x}+{y}")

    def _resize_start(self, event) -> None:
        self._resize_off = (event.x_root, event.y_root, self.root.winfo_width(), self.root.winfo_height())

    def _resize_move(self, event) -> None:
        if not hasattr(self, "_resize_off"):
            return
        x0, y0, w0, h0 = self._resize_off
        w = max(820, w0 + event.x_root - x0)
        h = max(560, h0 + event.y_root - y0)
        self.root.geometry(f"{w}x{h}")

    # ---------------- startup / login ----------------

    def start(self) -> None:
        self.start_login()

    def start_login(self) -> None:
        # The retry text stays clickable while a QR is being shown; ignore
        # extra clicks instead of spawning parallel login processes/chains.
        if self.login is not None and not self.login.finished:
            return
        if self.login is not None:
            try:
                self.login.stop()
            except Exception:
                pass
            self.login = None
        self.chip_we.configure(text="微信读书 未登录", bg="#b45309")
        self.login_status.set("正在获取微信读书登录二维码…")
        self.login_frame.lift()
        try:
            self.login = OmniLogin()
        except Exception as exc:
            self.show_login_error(str(exc))
            return
        self.qr_drawn = -1
        self.root.after(150, self.poll_login)

    def show_api_help(self, detail: str) -> None:
        self.status_var.set(f"微信读书 API 未开启: {detail}")
        self.messagebox.showwarning("微信读书 API 未开启", WEREAD_API_HELP, parent=self.root)

    def show_login_error(self, detail: str) -> None:
        api_disabled = weread_api_disabled(detail)
        help_text = login_failure_help(detail) or "weread-omni 返回非零退出码"
        self.login_status.set(
            "微信读书 API 未开启；请按提示开通后重试" if api_disabled else "登录失败；可重试"
        )
        if self.qr_canvas is None:
            return
        self.qr_canvas.delete("all")
        self.qr_canvas.create_text(
            14, 14, anchor="nw",
            fill="#b45309" if api_disabled else "#b91c1c",
            width=max(200, self.root.winfo_width() - 160),
            text="登录失败\n\n" + help_text + "\n\n点击此处重新扫码",
            font=("", 10),
        )
        self.qr_canvas.bind("<Button-1>", lambda _e: self.start_login())

    def poll_login(self) -> None:
        if self.login is None:
            return
        if self.login.finished:
            if self.login.rc == 0:
                self.chip_we.configure(text="微信读书 已登录", bg="#15803d")
                self.login_frame.place_forget()
                self.after_login()
            else:
                detail = self.login.error_text() if self.login else ""
                self.show_login_error(detail)
                self.login = None
            return
        qr = self.login.qr()
        if len(qr) != self.qr_drawn:
            self.qr_drawn = len(qr)
            self.draw_qr(qr)
            self.login_status.set("微信扫码登录，成功后自动继续")
        self.root.after(150, self.poll_login)

    def draw_qr(self, lines: list[str]) -> None:
        matrix = qr_lines_to_matrix(lines)
        canvas = self.qr_canvas
        if canvas is None or not matrix:
            return
        canvas.delete("all")
        rows, cols = len(matrix), len(matrix[0])
        margin = 4
        max_w = max(220, self.root.winfo_width() - 120)
        max_h = max(220, self.root.winfo_height() - 220)
        px = max(2, min(max_w // (cols + margin * 2), max_h // (rows + margin * 2)))
        qr_w = (cols + margin * 2) * px
        qr_h = (rows + margin * 2) * px
        canvas.configure(width=qr_w, height=qr_h)
        canvas.update_idletasks()
        cw = max(qr_w, canvas.winfo_width())
        ch = max(qr_h, canvas.winfo_height())
        ox = max(0, (cw - qr_w) // 2)
        oy = max(0, (ch - qr_h) // 2)
        canvas.delete("all")
        canvas.create_rectangle(ox, oy, ox + qr_w, oy + qr_h, fill="white", outline="")
        for r, row in enumerate(matrix):
            for c, on in enumerate(row):
                if on:
                    x = ox + (margin + c) * px
                    y = oy + (margin + r) * px
                    canvas.create_rectangle(x, y, x + px, y + px, fill="black", outline="")

    def after_login(self) -> None:
        try:
            self.session = WeReadSession(None)
            self.session.ensure_auth()
        except Exception as exc:
            # poll_login() already hid the QR overlay; restore it with a
            # click-to-retry message instead of leaving an empty catalog.
            self.login_frame.place(relx=0, rely=0, relwidth=1, relheight=1)
            self.show_login_error(str(exc))
            return
        self.status_var.set("正在读取微信读书书架…")
        self.load_catalog(None)
        self.root.after(500, self.poll_usb)

    # ---------------- USB ----------------

    def poll_usb(self) -> None:
        if self.root_path is not None:
            return
        part = find_kindle_partition()
        if not part:
            self.chip_usb.configure(text="Kindle 未连接", bg="#b91c1c")
            if not self.usb_warned:
                self.usb_warned = True
                self.show_usb_notice()
            self.root.after(2000, self.poll_usb)
            return
        if self.mounting:
            # The mount worker owns completion; keep the poll alive in case
            # it stalls, otherwise USB detection stops permanently.
            self.root.after(1000, self.poll_usb)
            return
        self.mounting = True
        self.chip_usb.configure(text="Kindle 连接中…", bg="#b45309")
        self.status_var.set("正在挂载 Kindle…")
        def worker():
            try:
                root_path, mounted = ensure_mounted()
                self.root.after(0, lambda: self.after_mount(root_path, mounted))
            except (Exception, SystemExit) as exc:
                # ensure_mounted() reports expected failures via SystemExit,
                # which except Exception would let kill the worker thread.
                self.root.after(0, lambda e=exc: self.mount_failed(str(e)))
        threading.Thread(target=worker, daemon=True).start()

    def show_usb_notice(self) -> None:
        tk = self.tk
        top = tk.Toplevel(self.root)
        top.configure(bg=self.pal["bg"])
        top.title("Kindle 未连接")
        top.transient(self.root)
        top.attributes("-topmost", True)
        top.resizable(False, False)
        ttk = self.ttk
        ttk.Label(
            top,
            text="未检测到 Kindle USB。\n\n可以先浏览微信读书书架；连接 Kindle 后会自动刷新\nKoReader / Kindle 状态。",
            padding=16,
            justify="left",
        ).pack()
        ttk.Button(top, text="继续浏览", command=top.destroy).pack(pady=(0, 12))

    def mount_failed(self, message: str) -> None:
        self.mounting = False
        self.chip_usb.configure(text="Kindle 挂载失败", bg="#b91c1c")
        self.status_var.set(f"挂载失败: {message}")
        self.root.after(3000, self.poll_usb)

    def after_mount(self, root_path: Path, mounted: bool) -> None:
        self.mounting = False
        self.usb_connected = True
        self.root_path = root_path
        self.mounted_here = mounted
        self.chip_usb.configure(text="Kindle 已连接", bg="#15803d")
        self.status_var.set("Kindle 已连接，正在刷新状态…")

        # load_catalog() drops the request while a catalog load or job is
        # running; retry until the UI is idle so books don't stay 未上架.
        def refresh_when_idle() -> None:
            if self.session is None:
                return
            if self.busy or self.active_job is not None:
                self.root.after(500, refresh_when_idle)
                return
            self.load_catalog(root_path)

        refresh_when_idle()

    # ---------------- catalog / cover grid ----------------

    def load_catalog(self, root_path: Path | None) -> None:
        if self.busy or self.session is None:
            return
        self.set_busy(True)
        def worker():
            try:
                clippings = []
                if root_path is not None:
                    books, remote, clippings = refresh_library(root_path, self.state, self.ledger, self.session)
                    cat = build_catalog(root_path, books, remote)
                else:
                    local = scan_books(Path("__no_kindle__"), self.state)
                    remote = fetch_shelf_books(self.session)
                    cat = build_catalog(Path("__no_kindle__"), local, remote)
                attach_notes(cat, clippings, self.ledger)
                self.root.after(0, lambda c=cat: self.fill_all(c))
            except Exception as exc:
                if weread_api_disabled(str(exc)):
                    self.root.after(0, lambda e=exc: self.show_api_help(str(e)))
                else:
                    self.root.after(0, lambda e=exc: self.status_var.set(f"读取失败: {e}"))
            finally:
                # 目录刷新期间可能已排队任务；不能把 busy 提前清掉，
                # 但刷新结束后必须把队列真正启动，否则任务会一直挂着。
                def finish_refresh() -> None:
                    if self.active_job is not None:
                        return
                    self.set_busy(False)
                    if self.pending_jobs:
                        job = self.pending_jobs.pop(0)
                        self.active_job = job
                        self.set_busy(True)
                        self.root.after(400, lambda j=job: self._start_job(j))
                self.root.after(0, finish_refresh)
        threading.Thread(target=worker, daemon=True).start()

    def fill_all(self, catalog: list[Book]) -> None:
        keep = self.selected_book.book_id if self.selected_book else None
        self.catalog = catalog
        self.selected_book = None
        if keep:
            for b in catalog:
                if b.book_id == keep:
                    self.selected_book = b
                    break
        self.refill_grid()
        self.status_var.set(
            f"微信读书 {sum(1 for b in catalog if b.in_weread)} 本；"
            + ("Kindle 已连接" if self.root_path else "Kindle 未连接，本地状态暂不可用")
        )

    def on_canvas_resize(self, event) -> None:
        width = max(1, event.width)
        self.canvas.itemconfigure(self.grid_window, width=width)
        cols = max(1, width // (self.CARD_W + 16))
        if cols != self.grid_cols:
            self.grid_cols = cols
            self.refill_grid()
        else:
            self.grid_frame.update_idletasks()
            self.canvas.configure(scrollregion=self.canvas.bbox("all"))

    def on_mousewheel(self, event) -> None:
        try:
            delta = -1 if event.delta > 0 else 1
        except Exception:
            delta = 0
        if delta:
            self.canvas.yview_scroll(delta * 3, "units")

    def refill_grid(self) -> None:
        text = self.filter_var.get().strip().lower()
        self.filtered = [
            b for b in self.catalog
            if not text or text in b.title.lower() or text in b.author.lower()
        ]
        for child in self.grid_frame.winfo_children():
            child.destroy()
        self.cards = []
        width = max(1, self.canvas.winfo_width())
        cols = max(1, width // (self.CARD_W + 16))
        self.grid_cols = cols
        # 重置旧列权重，再让所有卡片列等宽铺满窗口
        for c in range(0, max(cols, getattr(self, "_grid_cols_prev", 0)) + 1):
            try:
                self.grid_frame.grid_columnconfigure(c, weight=0, uniform="")
            except Exception:
                pass
        self._grid_cols_prev = cols
        for c in range(cols):
            self.grid_frame.grid_columnconfigure(c, weight=1, uniform="card")
        for i, b in enumerate(self.filtered):
            card = self.make_card(b)
            card.grid(row=i // cols, column=i % cols, padx=6, pady=6, sticky="nsew")
            self.cards.append((card, b))
        self.grid_frame.update_idletasks()
        self.canvas.configure(scrollregion=self.canvas.bbox("all"))
        if self.selected_book is not None:
            self.highlight_selected()
        elif self.filtered:
            self.select_book(self.filtered[0])
        else:
            self.detail_var.set("没有匹配的书")

    def make_card(self, b: Book):
        tk = self.tk
        card = tk.Frame(self.grid_frame, bd=1, relief="solid", bg=self.pal["card"], cursor="hand2")
        cover = tk.Canvas(card, width=self.COVER_W, height=self.COVER_H, bg=self.pal["cover_bg"], highlightthickness=0)
        cover.pack(pady=(6, 4), padx=6)
        title = tk.Label(
            card, text=b.title, wraplength=self.COVER_W, justify="center",
            font=("", 9), height=2, bg=self.pal["card"], fg=self.pal["text"], cursor="hand2",
        )
        title.pack(padx=4)
        icons = tk.Frame(card, bg=self.pal["card"])
        icons.pack(pady=(2, 6))
        marks = shelf_marks(b)
        notes_text = f"📝{b.notes_count}" if b.notes_count else "—"
        sync_text = "✔" if b.notes_count and not b.new_notes else (f"⏳{len(b.new_notes)}" if b.new_notes else "—")
        ko_img = self.app_icon("koreader", marks[0] == "✓")
        kd_img = self.app_icon("kindle", marks[1] == "✓")
        if ko_img is not None:
            lab = tk.Label(icons, image=ko_img, bg=self.pal["card"], cursor="hand2", padx=4, pady=2)
            lab.image = ko_img
        else:
            lab = tk.Label(icons, text="KO", bg="#0ea5e9" if marks[0] == "✓" else "#cbd5e1",
                           fg="white", cursor="hand2", font=("", 7, "bold"), padx=3)
        lab.pack(side="left", padx=2)
        lab.bind("<Button-1>", lambda e, bb=b: self.toggle_koreader_for(bb))
        if kd_img is not None:
            lab = tk.Label(icons, image=kd_img, bg=self.pal["card"], cursor="hand2", padx=4, pady=2)
            lab.image = kd_img
        else:
            lab = tk.Label(icons, text="K", bg="#f59e0b" if marks[1] == "✓" else "#cbd5e1",
                           fg="white", cursor="hand2", font=("", 8, "bold"), padx=3)
        lab.pack(side="left", padx=2)
        lab.bind("<Button-1>", lambda e, bb=b: self.toggle_kindle_for(bb))
        for txt, handler in (
            (notes_text, lambda e, bb=b: self.select_and_notes(bb)),
            (sync_text, lambda e, bb=b: self.select_and_notes(bb)),
        ):
            lab = tk.Label(icons, text=txt, bg=self.pal["card"], fg=self.pal["text"], cursor="hand2", font=("", 10))
            lab.pack(side="left", padx=2)
            lab.bind("<Button-1>", handler)
        for w in (card, cover, title):
            w.bind("<Button-1>", lambda e, bb=b: self.select_book(bb))
        self.load_cover(b, cover)
        return card

    def app_icon(self, kind: str, active: bool):
        key = (kind, active)
        if key in self.icon_images:
            return self.icon_images[key]
        try:
            cache_dir = STATE_DIR / "icons"
            cache_dir.mkdir(parents=True, exist_ok=True)
            path = cache_dir / f"{kind}-{'on' if active else 'off'}.png"
            if not path.exists():
                from PIL import Image, ImageDraw
                size = 52
                img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
                d = ImageDraw.Draw(img)
                scale = size / 26
                if kind == "koreader":
                    bg = (14, 165, 233, 255) if active else (203, 213, 225, 255)
                    d.rounded_rectangle([0, 0, size - 1, size - 1], radius=12, fill=bg)
                    white = (255, 255, 255, 255)
                    d.polygon([(5 * scale, 7 * scale), (11 * scale, 9 * scale),
                               (11 * scale, 20 * scale), (5 * scale, 18 * scale)], fill=white)
                    d.polygon([(21 * scale, 7 * scale), (15 * scale, 9 * scale),
                               (15 * scale, 20 * scale), (21 * scale, 18 * scale)], fill=white)
                elif kind == "app":
                    d.rounded_rectangle([0, 0, size - 1, size - 1], radius=12, fill=(37, 99, 235, 255))
                    white = (255, 255, 255, 255)
                    d.polygon([(5 * scale, 8 * scale), (11 * scale, 10 * scale),
                               (11 * scale, 20 * scale), (5 * scale, 18 * scale)], fill=white)
                    d.polygon([(21 * scale, 8 * scale), (15 * scale, 10 * scale),
                               (15 * scale, 20 * scale), (21 * scale, 18 * scale)], fill=white)
                else:
                    bg = (245, 158, 11, 255) if active else (203, 213, 225, 255)
                    d.rounded_rectangle([0, 0, size - 1, size - 1], radius=12, fill=bg)
                    white = (255, 255, 255, 255)
                    d.rectangle([7 * scale, 5 * scale, 19 * scale, 20 * scale], outline=white, width=max(2, int(2 * scale)))
                    for y in (8, 11, 14):
                        d.line([(10 * scale, y * scale), ((16 if y != 14 else 14) * scale, y * scale)],
                               fill=white, width=max(1, int(scale)))
                img.save(path, format="PNG")
            photo = self.tk.PhotoImage(file=str(path))
            if photo.width() > 26:
                photo = photo.subsample(max(1, photo.width() // 26), max(1, photo.height() // 26))
            self.icon_images[key] = photo
            return photo
        except Exception:
            return None

    def load_cover(self, b: Book, canvas) -> None:
        path = cover_cache_file(b)
        if path.exists():
            self.show_cover_image(b, canvas, path)
            return
        self.draw_placeholder(b, canvas)
        if self.session is None:
            return
        def worker():
            got = download_cover(self.session, b)
            if got:
                self.root.after(0, lambda: self.show_cover_image(b, canvas, got))
        threading.Thread(target=worker, daemon=True).start()

    def draw_placeholder(self, b: Book, canvas) -> None:
        try:
            canvas.delete("all")
            color = "#1e3a8a" if self.dark_theme else ("#dbeafe" if b.in_weread else "#f3f4f6")
            canvas.configure(bg=color)
            canvas.create_text(self.COVER_W // 2, 40, text="📕", font=("", 26))
            canvas.create_text(self.COVER_W // 2, 100, text=b.title[:18], width=self.COVER_W - 8,
                               font=("", 8), fill=self.pal["muted"])
        except Exception:
            pass

    def show_cover_image(self, b: Book, canvas, path: Path) -> None:
        try:
            if not canvas.winfo_exists():
                return
            photo = self.tk.PhotoImage(file=str(path))
            if photo.width() > self.COVER_W or photo.height() > self.COVER_H:
                sx = max(1, (photo.width() + self.COVER_W - 1) // self.COVER_W)
                sy = max(1, (photo.height() + self.COVER_H - 1) // self.COVER_H)
                photo = photo.subsample(sx, sy)
            self.cover_images[b.book_id] = photo
            canvas.delete("all")
            canvas.configure(width=self.COVER_W, height=self.COVER_H, bg=self.pal["card"])
            canvas.create_image(self.COVER_W // 2, self.COVER_H // 2, image=photo)
        except Exception:
            self.draw_placeholder(b, canvas)

    def select_book(self, b: Book) -> None:
        self.selected_book = b
        self.highlight_selected()
        self.update_detail()

    def highlight_selected(self) -> None:
        for card, b in self.cards:
            if self.selected_book and b.book_id == self.selected_book.book_id:
                card.configure(relief="solid", bd=2, highlightbackground="#2563eb", highlightthickness=1)
            else:
                card.configure(relief="solid", bd=1, highlightthickness=0)

    def select_and_notes(self, b: Book) -> None:
        self.select_book(b)
        self.action_s_for(b)

    def update_detail(self) -> None:
        b = self.selected_book
        if not b:
            self.detail_var.set("选择一本书查看详情")
            return
        o = "已缓存" if b.on_koreader else "未下载"
        k = kindle_state(b) if self.root_path else "Kindle 未连接"
        self.detail_var.set(
            f"{b.title}  |  {b.author or '—'}  |  KoReader: {o}  |  Kindle: {k}  |  "
            f"笔记 {b.notes_count} 条  |  {short_sync(b)}"
        )

    # ---------------- actions ----------------

    def toggle_koreader(self) -> None:
        if self.selected_book:
            self.toggle_koreader_for(self.selected_book)

    def toggle_kindle(self) -> None:
        if self.selected_book:
            self.toggle_kindle_for(self.selected_book)

    def _toggle_download_job(self, b: Book, target: str, action: str) -> bool:
        """再次点击灰色下载图标：移出队列或取消进行中的任务。

        返回 True 表示本次点击已被消费，无需再新增任务。
        """
        remaining = [
            job for job in self.pending_jobs
            if not (job["book_id"] == b.book_id and job["target"] == target)
        ]
        if len(remaining) != len(self.pending_jobs):
            self.pending_jobs = remaining
            self.status_var.set(f"已从下载列表移除：{b.title}（队列剩 {len(remaining)} 项）")
            return True
        active = self.active_job
        if active and active["book_id"] == b.book_id and active["target"] == target:
            if not self.messagebox.askyesno(
                "取消任务",
                f"《{b.title}》正在{action}，确定取消？",
                parent=self.root,
            ):
                return True
            active["cancel"].set()
            self.status_var.set(f"正在取消：{b.title}…")
            return True
        return False

    def toggle_koreader_for(self, b: Book) -> None:
        self.select_book(b)
        if not b.on_koreader and self._toggle_download_job(b, "koreader", "下载到 KoReader"):
            return
        if self.root_path is None:
            if b.epub is not None:
                self.status_var.set("EPUB 已下载到本地；连接 Kindle 后点击 KoReader 图标推送")
                return
            cancel = threading.Event()
            def job():
                try:
                    download_remote_book(
                        self.session, b, None, dest="pi", progress=self.progress_update, cancel=cancel
                    )
                    self.root.after(0, lambda: self.status_var.set("EPUB 已下载到本地；连接 Kindle 后点击 KoReader 图标推送"))
                except OperationCancelled:
                    self.root.after(0, lambda: self.status_var.set(f"已取消下载: {b.title}"))
                except Exception as exc:
                    self.root.after(0, lambda e=exc: self.show_error("下载失败", e))
                finally:
                    self.root.after(0, self.reload_catalog_after)
            self._run_job(
                job, "Kindle 未连接，先下载 EPUB 到本地…",
                book_id=b.book_id, target="koreader", cancel=cancel,
            )
            return
        if b.on_koreader:
            if not self.messagebox.askyesno("删除 KoReader 缓存", f"删除《{b.title}》的 KoReader EPUB？", parent=self.root):
                return
            def job():
                try:
                    delete_koreader_copy(self.root_path, b)
                    self.root.after(0, lambda: self.status_var.set("已删除 KoReader 缓存"))
                except Exception as exc:
                    self.root.after(0, lambda e=exc: self.status_var.set(f"删除失败: {e}"))
                finally:
                    self.root.after(0, self.reload_catalog_after)
            self._run_job(job, "正在删除 KoReader 缓存…")
            return
        if not koreader_installed(self.root_path):
            if b.epub is not None:
                self.status_var.set("EPUB 已在本地；Kindle 未安装 KoReader，可按 Kindle 推送")
                return
            cancel = threading.Event()
            def job_pi():
                try:
                    download_remote_book(
                        self.session, b, None, dest="pi", progress=self.progress_update, cancel=cancel
                    )
                    self.root.after(0, lambda: self.status_var.set("KoReader 未安装：EPUB 已下载到本地；可用 Kindle 推送"))
                except OperationCancelled:
                    self.root.after(0, lambda: self.status_var.set(f"已取消下载: {b.title}"))
                except Exception as exc:
                    self.root.after(0, lambda e=exc: self.show_error("下载失败", e))
                finally:
                    self.root.after(0, self.reload_catalog_after)
            self._run_job(
                job_pi, "KoReader 未安装，先下载 EPUB 到本地…",
                book_id=b.book_id, target="koreader", cancel=cancel,
            )
            return
        cancel = threading.Event()
        def job():
            try:
                check_cancel(cancel)
                if b.epub is not None:
                    install_epub_to_koreader(self.root_path, b)
                else:
                    download_remote_book(
                        self.session, b, self.root_path, dest="koreader",
                        progress=self.progress_update, cancel=cancel,
                    )
                self.root.after(0, lambda: self.status_var.set(f"已下载到 KoReader: {b.title}"))
            except OperationCancelled:
                self.root.after(0, lambda: self.status_var.set(f"已取消下载: {b.title}"))
            except Exception as exc:
                self.root.after(0, lambda e=exc: self.show_error("下载到 KoReader 失败", e))
            finally:
                self.root.after(0, self.reload_catalog_after)
        self._run_job(
            job, "正在下载到 KoReader…",
            book_id=b.book_id, target="koreader", cancel=cancel,
        )

    def toggle_kindle_for(self, b: Book) -> None:
        self.select_book(b)
        if not (b.shelf and b.shelf.exists()) and self._toggle_download_job(
            b, "kindle", "下载/转换并推送到 Kindle"
        ):
            return
        if self.root_path is None:
            cancel = threading.Event()
            def job():
                try:
                    if b.epub is None:
                        download_remote_book(
                            self.session, b, None, dest="pi",
                            progress=self.progress_update, cancel=cancel,
                        )
                    staged_outdated = (
                        b.staged.exists() and b.epub is not None
                        and b.staged.stat().st_mtime < b.epub.stat().st_mtime
                    )
                    if not b.staged.exists() or b.stale or staged_outdated:
                        check_cancel(cancel)
                        self.root.after(0, self._conversion_progress)
                        convert_book(b, cancel=cancel)
                    check_cancel(cancel)
                    self.root.after(0, lambda: self.status_var.set("AZW3 已生成并暂存；连接 Kindle 后点击 Kindle 图标推送"))
                except OperationCancelled:
                    self.root.after(0, lambda: self.status_var.set(f"已取消: {b.title}"))
                except Exception as exc:
                    self.root.after(0, lambda e=exc: self.show_error("下载/转换失败", e))
                finally:
                    self.root.after(0, self.reload_catalog_after)
            self._run_job(
                job, "Kindle 未连接，先下载并转换为 AZW3…",
                book_id=b.book_id, target="kindle", cancel=cancel,
            )
            return
        if b.shelf and b.shelf.exists() and not b.stale:
            if not self.messagebox.askyesno(
                "删除 Kindle 文件",
                f"删除《{b.title}》的 Kindle AZW3 及阅读进度/笔记？\n此操作会删除 .sdr 目录。",
                parent=self.root,
            ):
                return
            def job():
                try:
                    delete_kindle_copy(self.root_path, b)
                    self.root.after(0, lambda: self.status_var.set("已删除 Kindle 文件"))
                except Exception as exc:
                    self.root.after(0, lambda e=exc: self.status_var.set(f"删除失败: {e}"))
                finally:
                    self.root.after(0, self.reload_catalog_after)
            self._run_job(job, "正在删除 Kindle 文件…")
            return
        cancel = threading.Event()
        def job():
            try:
                if b.epub is None:
                    download_remote_book(
                        self.session, b, self.root_path, dest="auto",
                        progress=self.progress_update, cancel=cancel,
                    )
                check_cancel(cancel)
                self.root.after(0, self._conversion_progress)
                convert_and_copy(b, self.root_path, self.state, cancel=cancel)
                self.root.after(0, lambda: self.status_var.set(f"已推送到 Kindle: {b.title}"))
            except OperationCancelled:
                self.root.after(0, lambda: self.status_var.set(f"已取消: {b.title}"))
            except Exception as exc:
                self.root.after(0, lambda e=exc: self.status_var.set(f"失败: {e}"))
            finally:
                self.root.after(0, self.reload_catalog_after)
        self._run_job(
            job, "正在转换并推送到 Kindle…",
            book_id=b.book_id, target="kindle", cancel=cancel,
        )

    def action_sync_all(self) -> None:
        if self.root_path is None:
            self.messagebox.showwarning("Kindle 未连接", "请先连接 Kindle USB。", parent=self.root)
            return
        candidates = [b for b in self.catalog if b.shelf and b.shelf.exists() and b.new_notes]
        if not candidates:
            self.messagebox.showinfo("没有待同步笔记", "所有 Kindle 笔记都已同步，或还没有划线。", parent=self.root)
            return
        total = sum(len(b.new_notes) for b in candidates)
        if not self.messagebox.askyesno(
            "同步所有笔记",
            f"共 {len(candidates)} 本书、{total} 条新笔记。\n上传到微信读书？",
            parent=self.root,
        ):
            return
        def job():
            try:
                ok, skipped, failed = process_notes(
                    candidates, self.ledger, upload=True, dry_run=False, root=self.root_path
                )
                msg = f"笔记同步完成：成功 {ok}，跳过 {skipped}，失败 {failed}"
                self.root.after(0, lambda m=msg: self.status_var.set(m))
            except Exception as exc:
                self.root.after(0, lambda e=exc: self.status_var.set(f"同步失败: {e}"))
            finally:
                self.root.after(0, self.reload_catalog_after)
        self._run_job(job, "正在同步所有笔记…")

    def action_s(self) -> None:
        if self.selected_book:
            self.action_s_for(self.selected_book)

    def action_s_for(self, b: Book) -> None:
        self.select_book(b)
        if self.root_path is None:
            self.messagebox.showwarning("Kindle 未连接", "请先连接 Kindle USB。", parent=self.root)
            return
        if not (b.shelf and b.shelf.exists()):
            self.messagebox.showinfo("没有 Kindle 文件", "Kindle 原生书架没有该书；先推送到 Kindle。", parent=self.root)
            return
        if b.notes_count == 0:
            self.messagebox.showinfo("没有笔记", "没有 Kindle 笔记；需先在原生阅读器划线或写笔记。", parent=self.root)
            return
        if not b.new_notes:
            self.messagebox.showinfo("没有新笔记", "这本书的笔记都已同步。", parent=self.root)
            return
        if b.epub is None:
            self.messagebox.showerror("缺少 EPUB", "无法定位笔记章节。", parent=self.root)
            return
        if not self.messagebox.askyesno("同步笔记", f"上传 {len(b.new_notes)} 条新笔记到微信读书？", parent=self.root):
            return
        def job():
            try:
                ok, skipped, failed = process_notes(
                    [b], self.ledger, upload=True, dry_run=False, root=self.root_path
                )
                msg = f"笔记同步完成：成功 {ok}，跳过 {skipped}，失败 {failed}"
                self.root.after(0, lambda m=msg: self.status_var.set(m))
            except Exception as exc:
                self.root.after(0, lambda e=exc: self.status_var.set(f"同步失败: {e}"))
            finally:
                self.root.after(0, self.reload_catalog_after)
        self._run_job(job, "正在同步笔记…")

    def reload_catalog(self) -> None:
        if self.busy:
            return
        self.load_catalog(self.root_path)

    def progress_begin(self) -> None:
        if self._progress_active:
            return
        self._progress_active = True
        try:
            self.progress.configure(mode="indeterminate", value=0)
            self.progress.pack(side="right", padx=(0, 10))
            self.progress.start(12)
        except Exception:
            pass

    def _conversion_progress(self) -> None:
        try:
            self.progress.stop()
            self.progress.configure(mode="indeterminate")
            self.progress.start(12)
            self.status_var.set("正在转换为 AZW3 并复制…")
        except Exception:
            pass

    def progress_update(self, done: int, total: int, label: str = "") -> None:
        def ui():
            try:
                if not self._progress_active:
                    self.progress_begin()
                self.progress.stop()
                self.progress.configure(mode="determinate", maximum=max(1, total), value=done)
                if total:
                    q = f"  · 队列 {len(self.pending_jobs)}" if self.pending_jobs else ""
                    self.status_var.set(f"下载 EPUB {done}/{total} 章  {label}{q}".strip())
            except Exception:
                pass
        try:
            self.root.after(0, ui)
        except Exception:
            pass

    def progress_end(self) -> None:
        if not self._progress_active:
            return
        self._progress_active = False
        try:
            self.progress.stop()
            self.progress.pack_forget()
        except Exception:
            pass

    def _run_job(
        self,
        fn,
        text: str,
        *,
        book_id: str = "",
        target: str = "",
        cancel: threading.Event | None = None,
    ) -> None:
        job = {
            "fn": fn,
            "text": text,
            "book_id": book_id,
            "target": target,
            "cancel": cancel or threading.Event(),
        }
        if self.busy:
            self.pending_jobs.append(job)
            self.status_var.set(f"已加入队列（{len(self.pending_jobs)} 项）：{text}")
            return
        self._start_job(job)

    def _start_job(self, job: dict[str, Any]) -> None:
        self.set_busy(True)
        self.status_var.set(job["text"])
        self.progress_begin()
        self.active_job = job
        threading.Thread(target=job["fn"], daemon=True).start()

    def reload_catalog_after(self) -> None:
        self.progress_end()
        self.active_job = None
        self.set_busy(False)
        self.completed_jobs += 1
        self.load_catalog(self.root_path)
        if self.pending_jobs:
            job = self.pending_jobs.pop(0)
            # 在 400ms 启动窗口内也按“进行中”处理，避免重复入队或无法取消。
            self.active_job = job
            self.root.after(400, lambda j=job: self._start_job(j))

    def set_busy(self, busy: bool) -> None:
        self.busy = busy
        state = "disabled" if busy else "normal"
        for b in (self.btn_notes, self.btn_refresh):
            b.configure(state=state)

    def show_error(self, prefix: str, exc: Exception) -> None:
        import traceback
        text = f"{prefix}: {exc}"
        self.status_var.set(text)
        try:
            # Called from a Tk after() callback, so format_exc() would only
            # log "NoneType: None"; rebuild the traceback from the exception.
            tb = "".join(traceback.format_exception(type(exc), exc, exc.__traceback__))
            with open(STATE_DIR / "inkbridge.log", "a", encoding="utf-8") as fh:
                fh.write("\n" + time.strftime("%Y-%m-%d %H:%M:%S") + " " + prefix + "\n")
                fh.write(tb)
                fh.write("\n")
        except Exception:
            pass
        try:
            self.messagebox.showerror("操作失败", text[-800:], parent=self.root)
        except Exception:
            pass

    def quit(self) -> None:
        if self.login is not None:
            login, self.login = self.login, None
            try:
                login.stop()
            except Exception:
                pass
        self.pending_jobs.clear()
        job = self.active_job
        if job is None:
            self.root.destroy()
            return
        # Cancelling the job (and briefly waiting for it) prevents a copy or
        # conversion from being killed mid-write when the window closes.
        try:
            job["cancel"].set()
        except Exception:
            pass
        self.status_var.set("正在取消进行中的任务…")
        deadline = time.monotonic() + 5

        def finish() -> None:
            if self.active_job is not None and time.monotonic() < deadline:
                self.root.after(100, finish)
                return
            try:
                self.root.destroy()
            except Exception:
                pass

        self.root.after(100, finish)


# ---------------------------------------------------------------- curses TUI


def install_epub_to_koreader(root: Path, b: Book) -> Path:
    if not koreader_installed(root):
        raise RuntimeError("Kindle 未安装 KoReader")
    cache = root / CACHE_SUBDIR / b.book_id
    cache.mkdir(parents=True, exist_ok=True)
    target = cache / (fat_name(b.title) + " - full.epub")
    if b.epub is None:
        raise RuntimeError("没有可复制的 EPUB")
    if b.epub.resolve() != target.resolve():
        tmp = target.with_name(target.name + ".part")
        try:
            shutil.copyfile(b.epub, tmp)
            if tmp.stat().st_size != b.epub.stat().st_size:
                raise RuntimeError(f"复制校验失败: {target}")
            tmp.replace(target)
        except BaseException:
            try:
                tmp.unlink()
            except OSError:
                pass
            raise
    save_json(
        cache / "metadata.json",
        {"book_id": b.book_id, "title": b.title, "author": b.author, "format": "epub",
         "cached_full_book": str(target), "cached_file": str(target), "cached_chapters": {},
         "source": "inkbridge", "downloaded_at": int(time.time())},
    )
    b.epub = target
    b.cache_dir = cache
    b.on_koreader = True
    b.status = "待转换"
    return target


class OmniLogin:
    """启动 weread-omni login，后台读取二维码字符，供 curses 居中显示。"""

    def __init__(self) -> None:
        omni = omni_path()
        if not omni:
            raise RuntimeError("未找到 weread-omni")
        self.proc = subprocess.Popen(
            omni_argv(omni) + ["login"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            errors="replace",
            bufsize=1,
            env=omni_env(),
        )
        self.lines: list[str] = []
        self.log_lines: list[str] = []
        self.lock = threading.Lock()
        self.finished = False
        self.rc: int | None = None
        threading.Thread(target=self._read, daemon=True).start()
        threading.Thread(target=self._wait, daemon=True).start()

    def _read(self) -> None:
        assert self.proc.stderr is not None
        for raw in self.proc.stderr:
            line = raw.rstrip("\n")
            with self.lock:
                self.log_lines.append(line)
                if any(ch in line for ch in "▀▄█"):
                    self.lines.append(line)
        if self.proc.stdout is not None:
            out = self.proc.stdout.read()
            if out:
                with self.lock:
                    self.log_lines.extend(out.splitlines())

    def _wait(self) -> None:
        self.rc = self.proc.wait()
        self.finished = True

    def qr(self) -> list[str]:
        with self.lock:
            return list(self.lines)

    def error_text(self) -> str:
        with self.lock:
            lines = [l for l in self.log_lines if l.strip() and not any(ch in l for ch in "▀▄█")]
        return "\n".join(lines[-12:])

    def stop(self) -> None:
        if self.proc.poll() is None:
            self.proc.terminate()


def curses_setup(stdscr) -> None:
    for fn in (lambda: curses.curs_set(0), lambda: stdscr.keypad(True), lambda: curses.noecho()):
        try:
            fn()
        except Exception:
            pass


def curses_chrome(stdscr, h: int, w: int, footer_left: str, footer_right: str) -> None:
    title = f"Kindle × 微信读书 同步工具   v{format_version()}"
    inner_w = w - 2
    try:
        stdscr.addnstr(1, max(1, (w - disp_width(title)) // 2), disp_truncate(title, w - 2), w - 2, curses.A_BOLD)
    except curses.error:
        pass
    try:
        left_w = max(10, inner_w - disp_width(footer_right) - 2)
        stdscr.addnstr(h - 3, 1, disp_truncate(footer_left, left_w), left_w)
        rx = inner_w - disp_width(footer_right)
        stdscr.addnstr(h - 3, 1 + rx, disp_truncate(footer_right, inner_w - rx), inner_w - rx)
    except curses.error:
        pass
    curses_frame(stdscr, h, w)
    curses_hsep(stdscr, 2, w)
    curses_hsep(stdscr, h - 4, w)


def curses_frame(stdscr, h: int, w: int) -> None:
    bottom = h - 2
    try:
        stdscr.addstr(0, 0, "╔" + "═" * max(0, w - 2) + "╗")
        stdscr.addstr(bottom, 0, "╚" + "═" * max(0, w - 2) + "╝")
        for y in range(1, bottom):
            stdscr.addstr(y, 0, "║")
            stdscr.addstr(y, w - 1, "║")
    except curses.error:
        pass


def curses_hsep(stdscr, y: int, w: int) -> None:
    try:
        stdscr.addstr(y, 0, "╟" + "─" * max(0, w - 2) + "╢")
    except curses.error:
        pass


def curses_wait_kindle() -> bool:
    if not sys.stdin.isatty():
        return bool(find_kindle_partition())

    def _inner(stdscr) -> bool:
        curses_setup(stdscr)
        stdscr.timeout(1000)
        while True:
            if find_kindle_partition():
                return True
            stdscr.erase()
            h, w = stdscr.getmaxyx()
            lines = [
                "未检测到 Kindle",
                "",
                "请用 USB 连接 Kindle，保持屏幕解锁并选择「连接电脑」。",
                "连接成功后自动继续。",
            ]
            if IS_WINDOWS:
                lines += ["", "Windows 需要出现盘符且卷标包含 Kindle。", "仅显示为 MTP 便携设备时本工具无法写入。"]
            lines += ["", "Q 退出"]
            y = max(3, h // 2 - len(lines) // 2)
            for i, line in enumerate(lines):
                x = max(1, (w - disp_width(line)) // 2)
                if 3 <= y + i < h - 4:
                    try:
                        stdscr.addstr(y + i, x, disp_truncate(line, max(1, w - x - 1)))
                    except curses.error:
                        pass
            curses_chrome(stdscr, h, w, "等待 Kindle USB 连接", "微信读书已登录  ·  USB未连接")
            stdscr.refresh()
            ch = stdscr.getch()
            if ch in (ord("q"), ord("Q")):
                return False

    return bool(curses.wrapper(_inner))


def curses_qr_login() -> bool:
    if not sys.stdin.isatty():
        return ensure_omni_login()

    def _inner(stdscr) -> bool:
        curses_setup(stdscr)
        stdscr.timeout(200)
        login: OmniLogin | None = None
        error = ""
        while True:
            if login is None and not error:
                try:
                    login = OmniLogin()
                except Exception as exc:
                    error = login_failure_help(str(exc)) or str(exc)
            stdscr.erase()
            h, w = stdscr.getmaxyx()
            qr = login.qr() if login else []
            if login and login.finished:
                if login.rc == 0:
                    return True
                detail = login_failure_help(login.error_text())
                error = "登录失败或已取消，按 R 重试，Q 退出"
                if detail:
                    error += "\n\n" + detail
                login = None
            if qr:
                content_top, content_bottom = 3, h - 5
                start_y = content_top + max(0, (content_bottom - content_top + 1 - len(qr)) // 2)
                for i, line in enumerate(qr):
                    x = max(1, (w - disp_width(line)) // 2)
                    if start_y + i < content_bottom + 1:
                        try:
                            stdscr.addstr(start_y + i, x, disp_truncate(line, max(1, w - x - 1)))
                        except curses.error:
                            pass
            else:
                msg = error or "正在获取微信读书登录二维码…"
                lines: list[str] = []
                for part in msg.splitlines():
                    lines.extend(wrap_disp(part, max(20, w - 4)) or [""])
                start_y = max(3, h // 2 - len(lines) // 2)
                for i, line in enumerate(lines):
                    if start_y + i >= h - 5:
                        break
                    x = max(1, (w - disp_width(line)) // 2)
                    try:
                        stdscr.addnstr(start_y + i, x, line, max(1, w - x - 1), curses.A_BOLD if i == 0 else 0)
                    except curses.error:
                        pass
            foot = "微信扫码登录，成功后自动继续   Q 退出"
            curses_chrome(stdscr, h, w, foot, "微信读书未登录")
            stdscr.refresh()
            ch = stdscr.getch()
            if ch in (ord("q"), ord("Q")):
                if login:
                    login.stop()
                return False
            if ch in (ord("r"), ord("R")) and error:
                error = ""
                login = None

    return bool(curses.wrapper(_inner))


def curses_app(stdscr, root: Path, state: dict[str, Any], ledger: dict[str, Any], args: argparse.Namespace) -> None:
    curses_setup(stdscr)
    if hasattr(curses, "set_escdelay"):
        curses.set_escdelay(25)
    session = open_session(root)
    catalog: list[Book] = []
    cursor = 0
    offset = 0
    message = ""
    account = "微信读书已登录" if session is not None else "微信读书未登录"

    def reload() -> None:
        nonlocal catalog, cursor
        books, remote, clippings = refresh_library(root, state, ledger, session)
        cat = build_catalog(root, books, remote)
        attach_notes(cat, clippings, ledger)
        keep = catalog[cursor].book_id if catalog and cursor < len(catalog) else None
        catalog = cat
        if keep:
            for i, b in enumerate(catalog):
                if b.book_id == keep:
                    cursor = i
                    break
            else:
                cursor = min(cursor, max(0, len(catalog) - 1))
        else:
            cursor = min(cursor, max(0, len(catalog) - 1))

    def current() -> Book | None:
        return catalog[cursor] if catalog and 0 <= cursor < len(catalog) else None

    def captured(fn) -> str:
        out, err = io.StringIO(), io.StringIO()
        try:
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                fn()
        except Exception as exc:
            return f"失败: {exc}"
        text = (err.getvalue() + out.getvalue()).strip()
        last = text.splitlines()[-1] if text else "完成"
        return last[:200]

    def draw() -> None:
        nonlocal offset
        stdscr.erase()
        h, w = stdscr.getmaxyx()
        if h < 10 or w < 50:
            try:
                stdscr.addstr(0, 0, "终端过小，请放大窗口")
            except curses.error:
                pass
            stdscr.refresh()
            return
        inner_w = w - 2
        title = f"Kindle × 微信读书 同步工具   v{format_version()}"
        try:
            stdscr.addnstr(1, max(1, (w - disp_width(title)) // 2), disp_truncate(title, w - 2), w - 2, curses.A_BOLD)
        except curses.error:
            pass

        notes_w, sync_w, o_w, k_w = 4, 9, 8, 6
        fixed = o_w + k_w + notes_w + sync_w + 10
        avail = max(30, inner_w - fixed)
        title_w = max(20, int(avail * 0.70))
        author_w = max(8, avail - title_w)
        head = "  ".join(
            [
                pad("书名", title_w),
                pad("作者", author_w),
                pad("KoReader", o_w, "^"),
                pad("Kindle", k_w, "^"),
                pad("笔记", notes_w, "^"),
                pad("同步", sync_w, "^"),
            ]
        )
        try:
            stdscr.addnstr(3, 1, disp_truncate(head, inner_w), inner_w, curses.A_UNDERLINE)
        except curses.error:
            pass
        visible = max(1, h - 8)
        if cursor < offset:
            offset = cursor
        elif cursor >= offset + visible:
            offset = cursor - visible + 1
        for row, idx in enumerate(range(offset, min(len(catalog), offset + visible)), start=4):
            b = catalog[idx]
            line = "  ".join(
                [
                    pad(b.title, title_w),
                    pad(b.author, author_w),
                    pad(shelf_marks(b)[0], o_w, "^"),
                    pad(shelf_marks(b)[1], k_w, "^"),
                    pad(str(b.notes_count) if b.notes_count else "—", notes_w, "^"),
                    pad(short_sync(b), sync_w, "^"),
                ]
            )
            attr = curses.A_REVERSE if idx == cursor else 0
            try:
                stdscr.addnstr(row, 1, disp_truncate(line, inner_w), inner_w, attr)
            except curses.error:
                pass
        right = f"{account}  ·  USB已连接"
        foot = "↑↓选择  回车详情  W→KoReader  K→Kindle  S同步笔记  R刷新  Q退出"
        left_text = message if message else foot
        left_w = max(10, inner_w - disp_width(right) - 2)
        try:
            stdscr.addnstr(h - 3, 1, disp_truncate(left_text, left_w), left_w, curses.A_BOLD if message else 0)
            rx = inner_w - disp_width(right)
            stdscr.addnstr(h - 3, 1 + rx, disp_truncate(right, inner_w - rx), inner_w - rx)
        except curses.error:
            pass
        curses_frame(stdscr, h, w)
        curses_hsep(stdscr, 2, w)
        curses_hsep(stdscr, h - 4, w)
        stdscr.refresh()

    def show_detail(b: Book) -> None:
        text = book_detail(b, ledger)
        width = max(20, stdscr.getmaxyx()[1] - 4)
        lines: list[str] = []
        for raw in text.splitlines():
            lines.extend(wrap_disp(raw, width) or [""])
        scroll = 0
        while True:
            stdscr.erase()
            h, w = stdscr.getmaxyx()
            try:
                title = f"图书详情 · {b.title}"
                stdscr.addnstr(1, 1, disp_truncate(title, w - 3), w - 3, curses.A_BOLD)
            except curses.error:
                pass
            view_h = max(1, h - 7)
            if scroll > max(0, len(lines) - view_h):
                scroll = max(0, len(lines) - view_h)
            for i, line in enumerate(lines[scroll : scroll + view_h]):
                try:
                    stdscr.addnstr(3 + i, 1, disp_truncate(line, w - 3), w - 3)
                except curses.error:
                    pass
            footer = "↑↓ 滚动   Enter/Esc 返回"
            try:
                stdscr.addnstr(h - 3, 1, disp_truncate(footer, w - 3), w - 3)
            except curses.error:
                pass
            curses_frame(stdscr, h, w)
            curses_hsep(stdscr, 2, w)
            curses_hsep(stdscr, h - 4, w)
            stdscr.refresh()
            ch = stdscr.getch()
            if ch == curses.KEY_RESIZE:
                width = max(20, stdscr.getmaxyx()[1] - 4)
                lines = []
                for raw in text.splitlines():
                    lines.extend(wrap_disp(raw, width) or [""])
            elif ch == curses.KEY_UP:
                scroll = max(0, scroll - 1)
            elif ch == curses.KEY_DOWN:
                scroll += 1
            elif ch == curses.KEY_PPAGE:
                scroll = max(0, scroll - view_h)
            elif ch == curses.KEY_NPAGE:
                scroll += view_h
            elif ch in (curses.KEY_ENTER, 10, 13, 27, ord("q"), ord("Q")):
                return

    reload()
    while True:
        draw()
        ch = stdscr.getch()
        if ch in (ord("q"), ord("Q")):
            return
        if ch in (curses.KEY_ENTER, 10, 13):
            b = current()
            if b is not None:
                show_detail(b)
                message = ""
            continue
        if ch == curses.KEY_RESIZE:
            continue
        if ch == curses.KEY_UP:
            cursor = max(0, cursor - 1)
        elif ch == curses.KEY_DOWN:
            cursor = min(max(0, len(catalog) - 1), cursor + 1)
        elif ch == curses.KEY_PPAGE:
            cursor = max(0, cursor - max(1, stdscr.getmaxyx()[0] - 6))
        elif ch == curses.KEY_NPAGE:
            cursor = min(max(0, len(catalog) - 1), cursor + max(1, stdscr.getmaxyx()[0] - 6))
        elif ch in (ord("r"), ord("R")):
            message = "刷新中…"
            draw()
            reload()
            message = "已刷新"
        elif ch in (ord("w"), ord("W")):
            b = current()
            if b is None:
                continue
            if not koreader_installed(root):
                message = "Kindle 未安装 KoReader；请按 K 推送到原生书架"
                continue
            if b.on_koreader:
                message = f"已在 KoReader：{b.title}"
                continue
            message = f"正在下载到 KoReader：{b.title} …"
            draw()

            def job_w(b=b) -> None:
                if b.epub is not None:
                    install_epub_to_koreader(root, b)
                else:
                    if session is None:
                        raise RuntimeError("微信读书未登录")
                    download_remote_book(session, b, root, dest="koreader")

            message = captured(job_w)
            reload()
        elif ch in (ord("k"), ord("K")):
            b = current()
            if b is None:
                continue
            if b.shelf and b.shelf.exists() and not b.stale:
                message = f"已在 Kindle 原生书架：{b.title}"
                continue
            message = f"正在转换并推送到 Kindle：{b.title} …"
            draw()

            def job_k(b=b) -> None:
                if b.epub is None:
                    if session is None:
                        raise RuntimeError("微信读书未登录")
                    download_remote_book(session, b, root, dest="auto")
                convert_and_copy(b, root, state)

            message = captured(job_k)
            reload()
        elif ch in (ord("s"), ord("S")):
            b = current()
            if b is None:
                continue
            if not (b.shelf and b.shelf.exists()):
                message = "Kindle 原生书架没有该书；先按 K 推送"
                continue
            if b.notes_count == 0:
                message = "没有 Kindle 笔记；需先在原生阅读器划线"
                continue
            if b.epub is None:
                message = "缺少 EPUB，无法定位笔记章节"
                continue
            try:
                stdscr.addnstr(stdscr.getmaxyx()[0] - 4, 0, disp_truncate(
                    f"确认上传 {b.notes_count} 条笔记到微信读书？Y/N", stdscr.getmaxyx()[1] - 1),
                    stdscr.getmaxyx()[1] - 1, curses.A_BOLD)
                stdscr.refresh()
            except curses.error:
                pass
            ans = stdscr.getch()
            if ans not in (ord("y"), ord("Y")):
                message = "已取消"
                continue
            message = f"正在同步笔记：{b.title} …"
            draw()
            message = captured(lambda b=b: process_notes([b], ledger, upload=True, dry_run=False, root=root))
            reload()
        else:
            continue


def run_tui(args: argparse.Namespace) -> int:
    # tkinter/Pillow only matter to the GUI; a headless curses user must not
    # be blocked by (or forced to sudo-install) the GUI stack.
    gui_only = {"tkinter", "pillow"}
    missing = [d for d in dependency_status() if d["required"] and not d["ok"]]
    blocking = [d for d in missing if d["key"] not in gui_only]
    if blocking or not CURSES_OK:
        print("缺少必要组件，开始自动安装：")
        for d in missing:
            print(f"  - {d['label']}: {d['detail']}")
        if not CURSES_OK and IS_WINDOWS:
            print("  - curses (TUI): 需要 windows-curses")
        try:
            cmd_install(argparse.Namespace(yes=True))
        except Exception as exc:
            eprint(f"自动安装失败: {exc}")
        remaining = [
            d for d in dependency_status()
            if d["required"] and not d["ok"] and d["key"] not in gui_only
        ]
        if remaining or not CURSES_OK:
            print("组件仍不完整。" + ("curses 刚安装，请重新启动 inkbridge。" if not CURSES_OK else ""))
            return 2
    # 每次进入都强制重新扫码：先清除本地登录凭证
    clear_login_cache()
    try:
        if not curses_qr_login():
            return 1
        if not curses_wait_kindle():
            return 0
        root, mounted_here = ensure_mounted()
        state = load_json(STATE_FILE, {"books": {}})
        ledger = load_json(LEDGER_FILE, {"annotations": {}})
        session = WeReadSession(None)
        session.ensure_auth()
        try:
            curses.wrapper(curses_app, root, state, ledger, args)
        finally:
            if mounted_here and not args.keep_mounted:
                unmount(root)
        return 0
    finally:
        clear_login_cache()
        shutil.rmtree(STATE_DIR / "tmp", ignore_errors=True)
        clear_terminal()


def interactive(root: Path, state: dict[str, Any], ledger: dict[str, Any], args: argparse.Namespace) -> None:
    if not sys.stdin.isatty() and not UI_PLAIN:
        eprint("交互界面需要终端（tty）。请在终端运行 inkbridge；脚本调用请用 --list/--download/--convert 等参数。")
        return
    session = open_session(root)
    while True:
        books, remote, clippings = refresh_library(root, state, ledger, session)
        catalog = build_catalog(root, books, remote)
        attach_notes(catalog, clippings, ledger)
        pending = sum(1 for b in books if b.status in ("待转换", "已转换待复制", "有更新"))
        shelf_notes = sum(len(b.new_notes) for b in catalog if b.shelf and b.shelf.exists())
        summary = (
            f"W {sum(1 for b in catalog if b.in_weread)} 本 | "
            f"O 已下载 {sum(1 for b in catalog if b.on_koreader)} 本 | "
            f"K 书架 {sum(1 for b in catalog if b.shelf and b.shelf.exists())} 本 | "
            f"待同步笔记 {shelf_notes} 条 | 待推送 {pending} 本\n"
            f"Kindle 挂载: {root}   状态目录: {STATE_DIR}"
        )
        if tui_ok():
            clear_terminal()
            print(f"{APP}  v{format_version()}   {time.strftime('%Y-%m-%d %H:%M:%S')}")
            chosen = dialog_catalog(catalog, ledger)
            if chosen is not None:
                dialog_msgbox(f"图书详情 · {chosen.title}", book_detail(chosen, ledger))
                continue
        else:
            print(f"{APP}  v{format_version()}   {time.strftime('%Y-%m-%d %H:%M:%S')}")
            print_catalog(catalog, ledger)
        tag = dialog_menu(
            "Kindle × 微信读书",
            summary,
            [
                ("catalog", "0. 图书列表（W / O / K 状态总览）"),
                ("download", "1. 从微信读书下载 EPUB 到 KoReader"),
                ("push", "2. 转换并推送到 Kindle 原生书架"),
                ("notes", "3. 同步 Kindle 笔记到微信读书"),
                ("pushall", "4. 一键：转换全部待处理并推送"),
                ("login", "5. 登录微信读书（扫码）"),
                ("doctor", "6. 检查环境/登录状态"),
                ("quit", "q. 退出"),
            ],
        )
        if tag in (None, "quit"):
            return
        if tag == "catalog":
            while True:
                chosen = dialog_catalog(catalog, ledger)
                if chosen is None:
                    break
                dialog_msgbox(f"图书详情 · {chosen.title}", book_detail(chosen, ledger))
        elif tag == "login":
            if ensure_omni_login():
                # Without rebuilding the session the rest of this menu run
                # still believes WeRead is unavailable until a restart.
                session = open_session(root)
                dialog_msgbox("登录成功", "微信读书账号已登录，可以下载与上传笔记。")
        elif tag == "download":
            action_download(root, remote, session, state)
        elif tag == "push":
            action_push(root, books, state, select=True)
        elif tag == "pushall":
            action_push(root, books, state, select=False)
        elif tag == "notes":
            action_notes(books, ledger, args, root)
        elif tag == "doctor":
            doctor(root)
            dialog_msgbox("检查完成", "详见终端输出。")


def process_notes(
    books: list[Book], ledger: dict[str, Any], *, upload: bool, dry_run: bool, root: Path
) -> tuple[int, int, int]:
    total_ok = total_skipped = total_failed = 0
    for b in books:
        records = extract_notes_for(b, ledger)
        out = write_notes_files(b, records)
        matched = sum(1 for r in records if r["matched"])
        print(f"{b.title}: 新笔记 {len(records)} 条，EPUB 唯一定位 {matched} 条 -> {out}")
        if upload and not dry_run:
            ok, skipped, failed = upload_records(b, records, ledger, dry_run=False, root=root)
            print(f"  上传结果: 成功 {ok}，跳过 {skipped}，失败 {failed}")
            total_ok += ok
            total_skipped += skipped
            total_failed += failed
        elif upload and dry_run:
            upload_records(b, records, ledger, dry_run=True, root=root)
    return total_ok, total_skipped, total_failed


# ---------------------------------------------------------------- doctor


def doctor(root: Path | None) -> int:
    print(f"{APP} 环境检查")
    ok = True
    checks: list[tuple[str, bool, str]] = []

    def add(name: str, good: bool, detail: str = "") -> None:
        nonlocal ok
        checks.append((name, good, detail))
        ok = ok and good

    add("python3", sys.version_info >= (3, 10), sys.version.split()[0])
    add("ebook-convert", bool(find_ebook_convert()), find_ebook_convert() or "缺失")
    add("curses TUI", CURSES_OK, "可用" if CURSES_OK else "缺失：Windows 执行 pip install windows-curses")
    add("SSH 会话", not ssh_session(), "是（仅字符模式）" if ssh_session() else "否")
    add("GUI (tkinter 实测)", gui_available(), "可用" if gui_available() else "不可用/无显示")
    add("系统主题", True, detect_system_theme())
    if not (IS_WINDOWS or IS_MACOS):
        add("dialog", bool(shutil.which("dialog")), shutil.which("dialog") or "缺失（可退化纯文本）")
    part = find_kindle_partition()
    if IS_WINDOWS:
        add("Windows 盘符", True, "；".join(f"{r}[{l or '无卷标'}]" for r, l in windows_volumes()) or "无")
    add("Kindle 分区", bool(part), part[0] if part else "未发现")
    if part:
        r, _ = ensure_mounted()
        add("缓存目录", (r / CACHE_SUBDIR).is_dir(), str(r / CACHE_SUBDIR))
        add("My Clippings.txt", (r / "documents" / CLIPPINGS_NAME).exists(), str(r / "documents" / CLIPPINGS_NAME))
    omni = omni_path()
    add("weread-omni", bool(omni), omni or "未安装")
    if omni:
        try:
            r = run(omni_argv(omni) + ["doctor", "--json"], check=False, timeout=60, encoding="utf-8", env=omni_env())
            add("weread-omni 登录", r.returncode == 0, ((r.stdout or "") + (r.stderr or "")).strip()[:200])
        except Exception as exc:
            add("weread-omni 登录", False, f"无法运行: {exc}")
    for name, good, detail in checks:
        print(f"  [{'OK' if good else 'FAIL'}] {name}: {detail}")
    return 0 if ok else 1


# ---------------------------------------------------------------- main


def detach_gui(args: argparse.Namespace) -> bool:
    """GUI 模式自动脱离当前终端；子进程用 INKBRIDGE_DETACHED=1 防止递归。"""
    if os.environ.get("INKBRIDGE_DETACHED") == "1" or args.foreground or args.tui or UI_PLAIN:
        return False
    if not (sys.stdin.isatty() or sys.stdout.isatty()):
        return False
    if not gui_available():
        return False
    # 先在当前终端补齐必需组件，避免后台安装卡住
    missing = [d for d in dependency_status() if d["required"] and not d["ok"]]
    if missing:
        print("启动前安装缺失组件…")
        try:
            cmd_install(argparse.Namespace(yes=True))
        except Exception as exc:
            eprint(f"组件安装失败: {exc}")
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    log_path = STATE_DIR / "inkbridge-gui.log"
    try:
        log = open(log_path, "ab", buffering=0)
    except Exception:
        return False
    env = dict(os.environ)
    env["INKBRIDGE_DETACHED"] = "1"
    cmd = [sys.executable, str(Path(__file__).resolve()), *sys.argv[1:]]
    if IS_WINDOWS:
        pyw = Path(sys.executable).with_name("pythonw.exe")
        if pyw.exists():
            cmd[0] = str(pyw)
        flags = 0x00000008 | 0x00000200  # DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
        try:
            subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=log, env=env, cwd=os.getcwd(), creationflags=flags)
        except Exception:
            log.close()
            return False
    else:
        try:
            subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=log, env=env, cwd=os.getcwd(), start_new_session=True)
        except Exception:
            log.close()
            return False
    print(f"GUI 已在后台启动。日志: {log_path}")
    return True


def main() -> int:
    p = argparse.ArgumentParser(
        prog=APP,
        description="KOReader 微信读书 EPUB -> Kindle 原生书架 AZW3，并同步 Kindle 笔记回微信读书。",
        epilog=(
            "示例: inkbridge（交互菜单）| inkbridge --list | inkbridge --download all | "
            "inkbridge --convert all | inkbridge --notes all --upload | inkbridge --doctor"
        ),
    )
    p.add_argument("--list", action="store_true", help="列出书与状态")
    p.add_argument("--download", nargs="*", metavar="ID|书名", help="从微信读书网络书架下载 EPUB；all/missing 表示全部未下载")
    p.add_argument("--convert", nargs="*", metavar="ID|书名", help="转换并复制到书架；all/pending 表示全部待处理")
    p.add_argument("--notes", nargs="*", metavar="ID|书名", help="提取 Kindle 笔记（仅已入书架的书）；all 表示全部")
    p.add_argument("--upload", action="store_true", help="用 weread-omni 回写微信读书（非官方，需登录）")
    p.add_argument("--dry-run", action="store_true", help="只显示将执行的动作")
    p.add_argument("--keep-mounted", action="store_true", help="退出时不卸载 Kindle")
    p.add_argument("--doctor", action="store_true", help="检查环境")
    p.add_argument("--install", action="store_true", help="检查并安装缺失的基础组件/库")
    p.add_argument("--check-deps", action="store_true", help="仅检查组件，缺失返回非零")
    p.add_argument("--login", action="store_true", help="显示微信读书登录二维码并等待扫码")
    p.add_argument("--plain", action="store_true", help="禁用 dialog/清屏，使用纯文本界面")
    p.add_argument("--gui", action="store_true", help="强制使用图形界面（tkinter）")
    p.add_argument("--tui", action="store_true", help="强制使用终端界面（curses）")
    p.add_argument("--foreground", action="store_true", help="GUI 不转入后台，占用当前终端")
    p.add_argument("--yes", action="store_true", help="非交互确认")
    p.add_argument("--version", action="version", version=format_version())
    args = p.parse_args()
    enable_windows_console()
    global UI_PLAIN
    UI_PLAIN = bool(args.plain)

    if args.check_deps:
        deps = dependency_status()
        for d in deps:
            print(f"  [{'OK' if d['ok'] else 'MISS'}] {d['label']}: {d['detail']}")
        ok = all(d["ok"] for d in deps if d["required"]) and (CURSES_OK or not IS_WINDOWS)
        return 0 if ok else 1

    if args.install:
        return cmd_install(args)

    if args.login:
        return 0 if ensure_omni_login() else 1

    if args.doctor:
        part = find_kindle_partition()
        root = None
        mounted_here = False
        if part:
            root, mounted_here = ensure_mounted()
        try:
            return doctor(root)
        finally:
            # --doctor used to leave a mount it created behind.
            if mounted_here and not args.keep_mounted:
                unmount(root)

    want_interactive = (
        args.list is False and args.convert is None and args.notes is None and args.download is None
    )
    if want_interactive and not UI_PLAIN:
        if args.gui or (not args.tui and gui_available()):
            if detach_gui(args):
                return 0
            try:
                return run_gui(args)
            except Exception as exc:
                import traceback
                try:
                    (STATE_DIR / "inkbridge.log").write_text(traceback.format_exc(), encoding="utf-8")
                except Exception:
                    pass
                eprint(f"GUI 启动失败，回退字符模式: {exc}")
                eprint(f"详细错误已写入: {STATE_DIR / 'inkbridge.log'}")
        if not CURSES_OK:
            eprint("未安装 curses，无法启动 TUI。")
            eprint("建议安装 tkinter 使用 GUI；或执行: python inkbridge.py --install")
            return 2
        if not (sys.stdin.isatty() and sys.stdout.isatty()):
            eprint("当前没有终端，无法启动 TUI；请在图形桌面运行或用 --list。")
            return 2
        return run_tui(args)

    state = load_json(STATE_FILE, {"books": {}})
    ledger = load_json(LEDGER_FILE, {"annotations": {}})

    root, mounted_here = ensure_mounted()
    failed_any = False
    try:
        want_interactive = args.list is False and args.convert is None and args.notes is None and args.download is None
        need_remote = args.list or args.download is not None or want_interactive
        session = open_session(root) if need_remote else None
        if session is None and args.download is not None:
            eprint("微信读书登录态不可用，无法下载。请先在 Kindle 上打开 weread 插件登录。")
        books, remote, clippings = refresh_library(
            root, state, ledger, session, with_remote=need_remote
        )

        if args.list:
            catalog = build_catalog(root, books, remote)
            attach_notes(catalog, clippings, ledger)
            print_catalog(catalog, ledger)

        if args.download is not None:
            if not session:
                return 2
            if not args.download:
                eprint("--download 需要参数: all/missing 或 ID/书名。")
                return 2
            if remote:
                if len(args.download) == 1 and args.download[0] in ("all", "missing"):
                    chosen_remote = remote
                else:
                    chosen_remote = resolve_books(remote, args.download, pending_only=False)
                for b in chosen_remote:
                    if args.dry_run:
                        print(f"[dry-run] 将下载: {b.title} ({b.fmt})")
                        continue
                    try:
                        download_remote_book(session, b, root)
                    except Exception as exc:
                        failed_any = True
                        eprint(f"下载失败 {b.title}: {exc}")
            else:
                print("网络书架没有未下载的书。")
            books, remote, _clippings = refresh_library(root, state, ledger, session, with_remote=False)

        if args.convert is not None:
            sel = args.convert
            if not sel:
                eprint("--convert 需要参数: all 或 ID/书名。")
                return 2
            if len(sel) == 1 and sel[0] in ("all", "pending"):
                chosen = resolve_books(books, [], pending_only=True)
            else:
                chosen = resolve_books(books, sel, pending_only=True)
            if not chosen:
                print("没有需要转换的书。")
            for b in chosen:
                if args.dry_run:
                    print(f"[dry-run] 将转换并复制: {b.title}")
                    continue
                try:
                    convert_and_copy(b, root, state)
                except Exception as exc:
                    failed_any = True
                    eprint(f"处理失败 {b.title}: {exc}")

        if args.notes is not None:
            sel = args.notes
            if not sel:
                eprint("--notes 需要参数: all 或 ID/书名。")
                return 2
            shelf_books = [b for b in books if b.shelf and b.shelf.exists()]
            if len(sel) == 1 and sel[0] in ("all", "pending"):
                chosen = [b for b in shelf_books if b.new_notes]
            else:
                chosen = resolve_books(shelf_books, sel, pending_only=False)
                chosen = [b for b in chosen if b.new_notes]
            if not chosen:
                print("没有可同步的 Kindle 笔记（仅已入书架的书，且需在原生阅读器里划过高亮）。")
            _ok, _skipped, notes_failed = process_notes(
                chosen, ledger, upload=args.upload, dry_run=args.dry_run, root=root
            )
            if notes_failed:
                failed_any = True

        if args.list is False and args.convert is None and args.notes is None and args.download is None:
            interactive(root, state, ledger, args)
    finally:
        if mounted_here and not args.keep_mounted:
            unmount(root)
    return 1 if failed_any else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        eprint("\n中断")
        sys.exit(130)
