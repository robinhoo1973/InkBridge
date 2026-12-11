#!/usr/bin/env python3
"""Fail when a release archive carries non-shipped e2e artifacts.

Checks tar.gz/tgz/zip members:
- a member named like an e2e binary is always rejected;
- a non-source archive must not contain e2e command/snapshot sources;
- a shipped executable must not have been built with -tags=e2e (Go build info,
  which survives -s -w stripping).

Source archives intentionally contain the e2e test sources; they are tests,
not shipped code. Member-name and executable checks still apply to them.
"""
from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile
from pathlib import Path

E2E_BINARIES = {
    "inkbridge-e2e", "inkbridge-e2e.exe",
    "inkbridge-e2e-gui", "inkbridge-e2e-gui.exe",
}
BINARY_NAMES = {"inkbridge", "inkbridge.exe"}
E2E_MARKER_RE = re.compile(
    r"(?:^|/)cmd/inkbridge-e2e(?:-gui)?(?:/|$)|(?:^|/)e2e_snapshot[^/]*\.go$")
READ_LIMIT = 512 * 1024 * 1024
TAG_LINE = re.compile(r"^\s*build\s+-tags=(\S+)", re.MULTILINE)


def members(path: Path):
    if path.name.endswith((".tar.gz", ".tgz")):
        with tarfile.open(path, "r:gz") as archive:
            for item in archive.getmembers():
                if item.isfile():
                    yield item.name
    elif path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            for name in archive.namelist():
                if not name.endswith("/"):
                    yield name


def read_member(path: Path, name: str) -> bytes:
    if path.name.endswith((".tar.gz", ".tgz")):
        with tarfile.open(path, "r:gz") as archive:
            item = archive.getmember(name)
            handle = archive.extractfile(item)
            if handle is None:
                raise OSError("member is not a regular file: %s" % name)
            with handle:
                return handle.read(READ_LIMIT + 1)
    with zipfile.ZipFile(path) as archive:
        with archive.open(name) as handle:
            return handle.read(READ_LIMIT + 1)


def build_tags(binary: Path, go_cmd: str) -> set[str]:
    proc = subprocess.run(
        [go_cmd, "version", "-m", str(binary)],
        capture_output=True, text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError((proc.stderr or proc.stdout).strip() or "go version -m failed")
    tags = set()
    for match in TAG_LINE.finditer(proc.stdout):
        tags.update(part for part in match.group(1).split(",") if part)
    return tags


def check(path: Path, go_cmd: str = "go") -> list[str]:
    source = "_source." in path.name
    problems = []
    for name in members(path):
        normalized = name.replace("\\", "/")
        base = normalized.rsplit("/", 1)[-1]
        if base in E2E_BINARIES:
            problems.append("%s contains test binary %s" % (path.name, name))
            continue
        if not source and E2E_MARKER_RE.search(normalized):
            problems.append("%s contains test source %s" % (path.name, name))
            continue
        if base not in BINARY_NAMES:
            continue
        try:
            data = read_member(path, name)
        except (OSError, KeyError, tarfile.TarError, zipfile.BadZipFile) as exc:
            problems.append("%s cannot read executable %s: %s" % (path.name, name, exc))
            continue
        if len(data) > READ_LIMIT:
            problems.append("%s executable %s exceeds size limit" % (path.name, name))
            continue
        with tempfile.TemporaryDirectory() as tmp:
            candidate = Path(tmp) / base
            candidate.write_bytes(data)
            try:
                tags = build_tags(candidate, go_cmd)
            except (OSError, RuntimeError) as exc:
                problems.append("%s cannot verify build info of %s: %s" % (path.name, name, exc))
                continue
        if "e2e" in tags:
            problems.append("%s ships %s built with -tags=e2e" % (path.name, name))
    return problems


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--dist", default="dist")
    parser.add_argument("--go", default=os.environ.get("GO", "go"))
    args = parser.parse_args()
    if shutil.which(args.go) is None:
        print("go toolchain not found; cannot verify archive build info", file=sys.stderr)
        return 1
    dist = Path(args.dist)
    problems = []
    for path in sorted(dist.iterdir()):
        if path.is_file() and path.name.endswith((".tar.gz", ".tgz", ".zip")):
            problems.extend(check(path, args.go))
    if problems:
        print("\n".join(problems))
        return 1
    print("tar/zip release archives contain no e2e binaries, sources, or e2e-tagged builds")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
