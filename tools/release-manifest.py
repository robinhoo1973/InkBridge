#!/usr/bin/env python3
"""Create or verify the release MANIFEST.json and SHA256SUMS."""

from __future__ import annotations

import argparse
import hashlib
import json
import sys
from datetime import datetime, timezone
from pathlib import Path

MANIFEST = "MANIFEST.json"
SUMS = "SHA256SUMS"


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def collect(dist: Path) -> list[dict]:
    files = []
    for path in sorted(dist.iterdir()):
        if not path.is_file() or path.name in (MANIFEST, SUMS):
            continue
        if path.stat().st_size == 0:
            raise SystemExit(f"empty release asset: {path.name}")
        files.append({"name": path.name, "size": path.stat().st_size, "sha256": sha256(path)})
    if not files:
        raise SystemExit("no release assets found")
    names = [item["name"] for item in files]
    if len(names) != len(set(names)):
        raise SystemExit("duplicate release asset names")
    return files


def write(dist: Path, version: str, build: int, tag: str) -> None:
    files = collect(dist)
    manifest = {
        "schema": 1,
        "version": version,
        "build": build,
        "tag": tag,
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "files": files,
    }
    (dist / MANIFEST).write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    (dist / SUMS).write_text(
        "".join(f"{item['sha256']}  {item['name']}\n" for item in files),
        encoding="utf-8",
    )


def verify(dist: Path, version: str, build: int, tag: str) -> None:
    try:
        manifest = json.loads((dist / MANIFEST).read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise SystemExit(f"cannot read {MANIFEST}: {exc}")
    if manifest.get("version") != version or int(manifest.get("build") or 0) != build:
        raise SystemExit("manifest version/build mismatch")
    if manifest.get("tag") != tag:
        raise SystemExit("manifest tag mismatch")
    expected = {item["name"]: item for item in manifest.get("files", [])}
    actual = {item["name"]: item for item in collect(dist)}
    if set(expected) != set(actual):
        raise SystemExit(f"asset set mismatch: expected {sorted(expected)}, got {sorted(actual)}")
    for name, item in expected.items():
        if item.get("sha256") != actual[name]["sha256"]:
            raise SystemExit(f"checksum mismatch: {name}")
    sums = {}
    for line in (dist / SUMS).read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        digest, _, name = line.partition("  ")
        if not name:
            raise SystemExit(f"malformed {SUMS} line: {line!r}")
        sums[name] = digest
    if sums != {name: item["sha256"] for name, item in expected.items()}:
        raise SystemExit(f"{SUMS} does not match manifest")
    print(f"verified {len(expected)} assets for {tag}")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--dist", default="dist")
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--verify", action="store_true")
    args = parser.parse_args()
    dist = Path(args.dist)
    if not dist.is_dir():
        raise SystemExit(f"missing dist directory: {dist}")
    if args.verify:
        verify(dist, args.version, args.build, args.tag)
    else:
        write(dist, args.version, args.build, args.tag)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
