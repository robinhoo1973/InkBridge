#!/usr/bin/env python3
"""Resolve InkBridge's release version and build number.

Local/clone builds use build 0 (displayed as the bare version). CI releases
start at r1 and never reuse a number below an existing tag floor.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path

SEMVER = re.compile(r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")


def fail(message: str) -> None:
    print(f"release-version: {message}", file=sys.stderr)
    raise SystemExit(2)


def read_version(path: Path) -> str:
    try:
        text = path.read_text(encoding="utf-8").strip()
    except OSError as exc:
        fail(f"cannot read {path}: {exc}")
    if not SEMVER.fullmatch(text):
        fail(f"{path} must contain a strict X.Y.Z version, got {text!r}")
    return text


def parse_state(raw: str | None) -> dict | None:
    if not raw or not raw.strip():
        return None
    try:
        data = json.loads(raw)
    except json.JSONDecodeError as exc:
        print(f"release-version: ignoring malformed BUILD_STATE: {exc}", file=sys.stderr)
        return None
    if not isinstance(data, dict):
        print("release-version: ignoring BUILD_STATE (not an object)", file=sys.stderr)
        return None
    return data


def load_state(path: Path | None) -> dict | None:
    state = parse_state(os.environ.get("BUILD_STATE"))
    if state is None and path is not None and path.is_file():
        try:
            state = parse_state(path.read_text(encoding="utf-8"))
        except OSError as exc:
            print(f"release-version: cannot read {path}: {exc}", file=sys.stderr)
    return state


def tag_floor(version: str, git_dir: Path, ignore: str = "") -> int:
    prefix = f"v{version}-r"
    try:
        out = subprocess.run(
            ["git", "-C", str(git_dir), "tag", "--list", prefix + "*"],
            check=True,
            capture_output=True,
            text=True,
        ).stdout
    except (OSError, subprocess.CalledProcessError) as exc:
        print(f"release-version: git tag lookup failed: {exc}", file=sys.stderr)
        return 1
    floor = 1
    for line in out.splitlines():
        value = line.strip()
        if not value.startswith(prefix) or value == ignore:
            continue
        number = value[len(prefix) :]
        if re.fullmatch(r"[1-9]\d*", number):
            floor = max(floor, int(number) + 1)
    return floor


def compute(args: argparse.Namespace) -> dict:
    version_path = Path(args.version_file)
    version = read_version(version_path)
    if args.local:
        return {"version": version, "build": 0, "state_reset": False}

    current = ""
    if os.environ.get("GITHUB_REF_TYPE") == "tag":
        current = os.environ.get("GITHUB_REF_NAME", "")
    if args.current_tag:
        current = args.current_tag
    current_build = 0
    prefix = f"v{version}-r"
    if current.startswith(prefix) and re.fullmatch(r"[1-9]\d*", current[len(prefix) :]):
        current_build = int(current[len(prefix) :])

    state = load_state(Path(args.fallback_state) if args.fallback_state else None)
    base = None
    reset = False
    if state is not None:
        release = str(state.get("release") or "").strip()
        try:
            build = int(state.get("build") or 0)
        except (TypeError, ValueError):
            build = 0
        if release == version:
            base = max(build, 1)
        elif release:
            base = 1
            reset = True
    if base is None:
        try:
            base = max(int(os.environ.get("GITHUB_RUN_NUMBER") or 1), 1)
        except ValueError:
            base = 1

    floor = tag_floor(version, Path(args.git_dir), current)
    build = max(base, floor, current_build, 1)
    return {"version": version, "build": build, "state_reset": reset}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--version-file", default="version.txt")
    parser.add_argument("--fallback-state", default=".github/release/build-state.json")
    parser.add_argument("--git-dir", default=".")
    parser.add_argument("--local", action="store_true", help="local clone: build 0")
    parser.add_argument("--github-output", help="append version/build GITHUB_OUTPUT lines")
    parser.add_argument("--current-tag", default="", help="tag that triggered the release")
    args = parser.parse_args()

    result = compute(args)
    text = json.dumps(result, ensure_ascii=False, separators=(",", ":"))
    print(text)
    if args.github_output:
        with open(args.github_output, "a", encoding="utf-8") as handle:
            handle.write(f"version={result['version']}\n")
            handle.write(f"build={result['build']}\n")
            handle.write(f"state_reset={'true' if result['state_reset'] else 'false'}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
