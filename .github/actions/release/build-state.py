#!/usr/bin/env python3
"""Record the next build number after a successful release.

The repository variable BUILD_STATE is the source of truth. The checked-in
.github/release/build-state.json remains a clone/local fallback and is updated
by a separate, reviewed commit when maintainers want to raise the fallback.
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys

def write_variable(repo: str, state: dict) -> None:
    payload = json.dumps(state, ensure_ascii=False, separators=(",", ":"))
    base = f"repos/{repo}/actions/variables"
    for method in ("PATCH", "POST"):
        cmd = ["gh", "api", "-X", method, base if method == "POST" else f"{base}/BUILD_STATE"]
        if method == "POST":
            cmd += ["-f", "name=BUILD_STATE"]
        cmd += ["-f", f"value={payload}"]
        result = subprocess.run(cmd, capture_output=True, text=True)
        if result.returncode == 0:
            print(f"recorded BUILD_STATE via {method}", file=sys.stderr)
            return
        if method == "PATCH":
            print(f"release-build-state: PATCH failed, trying POST: {result.stderr.strip()}", file=sys.stderr)
    raise SystemExit("release-build-state: could not update BUILD_STATE")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int, help="the build that was just published")
    parser.add_argument("--commit", default=os.environ.get("GITHUB_SHA", ""))
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--no-write", action="store_true", help="print next state only")
    args = parser.parse_args()
    if args.build < 1:
        raise SystemExit("release-build-state: build must be >= 1")

    next_state = {
        "release": args.version,
        "build": args.build + 1,
        "commitSHA256": args.commit,
    }
    if not args.no_write:
        if not args.repo:
            raise SystemExit("release-build-state: GITHUB_REPOSITORY is required")
        if not os.environ.get("GH_TOKEN") and not os.environ.get("GITHUB_TOKEN"):
            raise SystemExit("release-build-state: GH_TOKEN/GITHUB_TOKEN is required")
        write_variable(args.repo, next_state)
    print(json.dumps(next_state, ensure_ascii=False, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
