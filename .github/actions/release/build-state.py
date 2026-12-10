#!/usr/bin/env python3
"""Record the published build state after a successful release.

The BUILD_STATE secret holds both the release/build/commit state and the token
used to update that same secret. The token is never printed.
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys

SECRET_NAME = "BUILD_STATE"


def load_token() -> str:
    raw = os.environ.get("BUILD_STATE_SECRET", "")
    if not raw.strip():
        raise SystemExit("release-build-state: BUILD_STATE secret is required")
    try:
        data = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise SystemExit(f"release-build-state: invalid BUILD_STATE secret: {exc}") from exc
    if not isinstance(data, dict):
        raise SystemExit("release-build-state: BUILD_STATE secret must be a JSON object")
    token = str(data.get("token") or "").strip()
    if not token:
        raise SystemExit("release-build-state: BUILD_STATE secret has no token")
    return token


def write_secret(repo: str, state: dict, token: str) -> None:
    payload = json.dumps(state, ensure_ascii=False, separators=(",", ":"))
    env = os.environ.copy()
    env["GH_TOKEN"] = token
    result = subprocess.run(
        ["gh", "secret", "set", SECRET_NAME, "--repo", repo],
        input=payload,
        capture_output=True,
        text=True,
        env=env,
    )
    if result.returncode != 0:
        print(result.stderr.strip(), file=sys.stderr)
        raise SystemExit("release-build-state: could not update BUILD_STATE secret")
    print(f"recorded BUILD_STATE secret for build {state['build']}", file=sys.stderr)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", required=True)
    parser.add_argument("--build", required=True, type=int, help="the build that was just published")
    parser.add_argument("--commit", default=os.environ.get("GITHUB_SHA", ""))
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--no-write", action="store_true", help="print state only")
    args = parser.parse_args()
    if args.build < 1:
        raise SystemExit("release-build-state: build must be >= 1")
    if not args.commit:
        raise SystemExit("release-build-state: commit is required")

    state = {
        "release": args.version,
        "build": args.build,
        "commitSHA256": args.commit,
    }
    if not args.no_write:
        if not args.repo:
            raise SystemExit("release-build-state: GITHUB_REPOSITORY is required")
        state["token"] = load_token()
        write_secret(args.repo, state, state["token"])

    public_state = {key: value for key, value in state.items() if key != "token"}
    print(json.dumps(public_state, ensure_ascii=False, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
