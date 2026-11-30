#!/usr/bin/env python3
"""Build the InkBridge source release archives and build-info.json."""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
import tarfile
import zipfile
from pathlib import Path

EXCLUDES = {
    ".git",
    "dist",
    "node_modules",
    "__pycache__",
    ".venv",
    "venv",
}


def tracked_files(root: Path) -> list[Path]:
    try:
        out = subprocess.run(
            ["git", "-C", str(root), "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
            check=True,
            capture_output=True,
        ).stdout
    except (OSError, subprocess.CalledProcessError) as exc:
        raise SystemExit(f"git ls-files failed: {exc}")
    files = []
    for raw in out.split(b"\0"):
        if not raw:
            continue
        rel = raw.decode("utf-8", "replace")
        path = root / rel
        if not path.is_file():
            continue
        if any(part in EXCLUDES for part in Path(rel).parts):
            continue
        files.append(path)
    return sorted(set(files))


def add_tar(tar: tarfile.TarFile, root: Path, files: list[Path], prefix: str) -> None:
    for path in files:
        rel = path.relative_to(root).as_posix()
        info = tar.gettarinfo(str(path), arcname=f"{prefix}/{rel}")
        info.uid = info.gid = 0
        info.uname = info.gname = ""
        with path.open("rb") as handle:
            tar.addfile(info, handle)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int)
    parser.add_argument("--dist", default="dist")
    parser.add_argument("--root", default=".")
    args = parser.parse_args()
    root = Path(args.root).resolve()
    dist = Path(args.dist).resolve()
    dist.mkdir(parents=True, exist_ok=True)
    tag = f"v{args.version}-r{args.build}"
    info = {
        "version": args.version,
        "build": args.build,
        "tag": tag,
        "source": "go",
    }
    build_info = dist / "build-info.json"
    build_info.write_text(
        json.dumps(info, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )

    files = tracked_files(root)
    if not any(p.name == "inkbridge.py" for p in files):
        raise SystemExit("inkbridge.py missing from source file list")
    prefix = f"inkbridge_{args.version}-r{args.build}"
    tar_path = dist / f"{prefix}_source.tar.gz"
    with tarfile.open(tar_path, "w:gz") as tar:
        add_tar(tar, root, files, prefix)
        tar.add(build_info, arcname=f"{prefix}/build-info.json")
    zip_path = dist / f"{prefix}_source.zip"
    with zipfile.ZipFile(zip_path, "w", zipfile.ZIP_DEFLATED) as archive:
        for path in files:
            rel = path.relative_to(root).as_posix()
            archive.write(path, f"{prefix}/{rel}")
        archive.write(build_info, f"{prefix}/build-info.json")
    print(tar_path.name)
    print(zip_path.name)
    print("build-info.json")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
