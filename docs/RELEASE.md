# InkBridge release process

`version.txt` is the single human version source. `BUILD_STATE` is a repository
Actions secret holding both the last published state and the token used to
update that same secret:

```json
{"release":"0.1.0","build":1,"commitSHA256":"...","token":"github_pat_..."}
```

Set it once with `gh secret set BUILD_STATE`. The workflow reads the state and
uses the embedded token to write the updated secret after publication. No
separate variable or PAT secret is used.

## Numbering

- Local builds use `build=0`; the GUI is the only runtime entry point.
- First release of a version: `v0.1.0-r1`.
- If `commitSHA256` equals the current commit, the workflow exits without a release.
- If `release` differs from `version.txt`, build resets to `1` and release becomes `version.txt`.
- If `release` matches, build becomes `BUILD_STATE.build + 1`.
- Existing tags raise the floor: the next build is always `max(state, max(tag)+1, 1)`.
- The workflow updates the same `BUILD_STATE` secret only after publication.
- Failed or draft releases do not change build state.

## Local check

```bash
python3 .github/actions/release/release-version.py --local
BUILD_STATE='{"release":"","build":0,"commitSHA256":""}' \
  python3 .github/actions/release/release-version.py
```

## Publishing

1. Update `version.txt` (and `CHANGELOG.md`) and push.
2. Run the `release` workflow manually, or push a tag that matches the resolved
   `v<version>-r<build>`. A mismatched tag fails before building.
3. The workflow builds source archives and GUI-only release assets:
   - Linux amd64/arm64: `inkbridge`, `.tar.gz`, `.deb`, `.rpm`
   - Windows amd64/arm64: `inkbridge.exe`, `.zip` and
     per-user/global Inno Setup `.exe`
   - macOS arm64/intel: `inkbridge`, `.tar.gz`, `InkBridge.app.zip`,
     `.dmg`, and a `.pkg` installer
   It writes `MANIFEST.json` and `SHA256SUMS`, creates a draft release,
   downloads the draft assets and verifies them, then publishes.
4. After publication, `record-build` rewrites the `BUILD_STATE` secret with
   `{release, build, commitSHA256, token}` for the next release.

## Rollback

- Bad draft: delete it; no tag is created for manual runs, and build is not consumed.
- Bad published release: keep the tag, mark it prerelease, publish `rN+1`.
- Never delete a tag to lower the floor.
- Installers always select a published GUI release; there is no source/runtime fallback.

## Installer modes

- Installers auto-select the latest GUI release and verify `SHA256SUMS`.
- `INKBRIDGE_TAG=v0.1.0-r1` installs the tagged release.
- The installed command is `inkbridge`; no command-line runtime is shipped.

## Runtime notes

Linux GUI binaries need Mesa/X11/Wayland runtime libraries; `.deb`/`.rpm`
declare them as dependencies. Windows setup offers per-user or all-users
installation. The Go build uses the pure-Go go-azw3 and go-weread modules. Windows arm64 is
cross-built with llvm-mingw.

macOS ships an ad-hoc signed `.app` and `.dmg`; Developer ID signing and
notarization remain an optional follow-up. See
`tools/sign-windows.ps1` / `tools/sign-macos.sh` for the certificate-gated
steps.
