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
   - Windows amd64/arm64: console CLI + hidden GUI helper, `.zip` and
     per-user/global Inno Setup `.exe`
   - macOS arm64/intel: CLI/helper, `.tar.gz`, `InkBridge.app.zip`, `.dmg`,
     and a `.pkg` installer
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

Linux GUI binaries need Mesa/X11/Wayland runtime libraries; `.deb`/`.rpm`
declare them as dependencies. Linux/macOS packages remove the retired Python
program files and launcher during installation; Windows setup offers per-user
or all-users installation and removes legacy Python launchers in the install
directory. The Go build uses the pure-Go go-azw3 and go-weread modules, so
Calibre, Node, and weread-omni are no longer required or installed. The CLI/TUI
binary is static and needs no external converter. Windows arm64 is cross-built
with llvm-mingw.
macOS ships an ad-hoc signed `.app` and `.dmg`; Developer ID signing and
notarization remain an optional follow-up. See `docs/ACCEPTANCE.md` and
`tools/sign-windows.ps1` / `tools/sign-macos.sh` for the certificate-gated
steps.
