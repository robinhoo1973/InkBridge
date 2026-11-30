# InkBridge release process

`version.txt` is the single human version source. `BUILD_STATE` (repository
variable) is the next build number; `.github/release/build-state.json` is the
clone/local fallback.

## Numbering

- Local builds: `build=0`, `inkbridge --version` prints `1.2.0`.
- First release of a version: `v1.2.0-r1`.
- Reusing the same `version.txt` reuses `BUILD_STATE.build`.
- Changing `version.txt` resets to `r1`.
- Existing tags raise the floor: the next build is always `max(state, max(tag)+1, 1)`.
- Failed or draft releases never increment the build.

## Local check

```bash
python3 .github/actions/release/release-version.py --local
python3 .github/actions/release/release-version.py
```

## Publishing

1. Update `version.txt` (and `CHANGELOG.md`) and push.
2. Run the `release` workflow manually, or push a tag that matches the resolved
   `v<version>-r<build>`. A mismatched tag fails before building.
3. The workflow builds source archives and:
   - Linux amd64/arm64: static CLI/TUI + Fyne helper, `.tar.gz`, `.deb`, `.rpm`
   - Windows amd64/arm64: console CLI + hidden GUI helper, `.zip`
   - macOS arm64/intel: CLI/helper, `.tar.gz`, `InkBridge.app.zip`, `.dmg`
   It writes `MANIFEST.json` and `SHA256SUMS`, creates a draft release,
   downloads the draft assets and verifies them, then publishes.
4. After publication, `record-build` writes `build+1` to `BUILD_STATE` with
   `BUILD_STATE_PAT`. Missing PAT only warns; the tag floor still prevents reuse.

## Rollback

- Bad draft: delete it; no tag is created for manual runs, and build is not consumed.
- Bad published release: keep the tag, mark it prerelease, publish `rN+1`.
- Never delete a tag to lower the floor.
- Installers keep the `main` fallback while a release is withdrawn.

## Installer modes

- Installers auto-select the latest Go release when its Go assets exist; otherwise they fall back to the Python `main` archive.
- `INKBRIDGE_TAG=v1.2.0-r1` installs the tagged release and verifies SHA256SUMS.
- `INKBRIDGE_RUNTIME=go` installs the latest Go binary release (Linux/macOS shell,
  Windows PowerShell) and still verifies SHA256SUMS.

## Runtime notes

Linux GUI binaries need Mesa/X11/Wayland runtime libraries; the launcher
checks `ldconfig` and installs the distro packages when a terminal is
available, and `.deb`/`.rpm` declare them as dependencies. The CLI/TUI binary
is static and needs none of them. Windows arm64 is cross-built with llvm-mingw.
macOS ships an ad-hoc signed `.app` and `.dmg`; Developer ID signing and
notarization remain a follow-up gate.
