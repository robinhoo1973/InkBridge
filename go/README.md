# InkBridge Go rewrite

This directory is the incremental Go implementation of InkBridge. Python
remains the source of truth and parity oracle until the Go rewrite reaches its
release gate.

## Current scope

Ported with tests:

- `internal/weread`: WeRead signing, URL-safe query encoding, MD5 helpers.
- `internal/clippings`: `My Clippings.txt` parser, note pairing, author-aware
  grouping, ledger-compatible SHA-1 keys.
- `internal/epub`: EPUB chapter index (OPF, NCX, EPUB3 nav), HTML text
  extraction, text location.
- `internal/state`: atomic JSON load/save compatible with Python state files.
- `internal/weread`: HTTP sessions, shard decode, shelf, asset fetch.
- `internal/epub`: EPUB builder and asset rewriting.
- `internal/convert`: Calibre AZW3 conversion and atomic Kindle copy.
- `internal/library`: cache/Kindle scan, state policy, catalog merge.
- `internal/notes` + `internal/omni`: local notes export and weread-omni upload.
- `internal/deps`: Calibre/Node/weread-omni checks and installers.
- `internal/kindle`: Linux/macOS/Windows partition and mount handling.
- `internal/service`: UI-independent mount/session/catalog/job workflows.
- `internal/tui`: termbox catalog, double-line frame, detail view, QR login,
  spinner, status colors and CJK-aware columns.
- `internal/gui`: Fyne cover grid, search, detail actions, QR login, USB
  polling, serial job queue, cancellation and dark/light InkBridge themes.
- `cmd/inkbridge`: CLI for list/download/convert/notes/doctor/login/install,
  plus `--tui` and `--gui`.

Still to finish:

- Full parity fixtures for all GUI/TUI/state behaviors and three-OS GUI smoke.
- Go installers, release/version/BUILD_STATE workflow and signed artifacts.
- Python retirement after the gates below pass.

## Libraries

Prefer maintained libraries over hand-written infrastructure:

- `archive/zip`, `archive/tar`, `compress/gzip`: EPUB and Node archives.
- `net/http`: WeRead HTTP, assets, redirects, content sniffing.
- `golang.org/x/net/html`: EPUB text extraction.
- `golang.org/x/text/unicode/norm`: exact NFKC matching Python's oracle.
- TUI: vendored `termbox-go` v1.0.0 + `go-runewidth` for cell-accurate CJK.
- GUI: `Fyne` v2.8 for a single Go binary with native windows and themes.

## Build and test

```bash
cd go
go test ./...
go build -o inkbridge ./cmd/inkbridge
go build -o inkbridge-gui ./cmd/inkbridge-gui
./inkbridge --version          # 1.2.0 locally; 1.2.0-rN from a release build
./inkbridge --tui --root /media/$USER/Kindle
./inkbridge --gui --root /media/$USER/Kindle
```

`inkbridge` with no arguments launches the GUI when a display is available and
detaches from the terminal; `--foreground` keeps it attached. `--tui` forces the
terminal UI, `--plain` prints the catalog instead.

`inkbridge` (CLI/TUI) does not link Fyne, so headless users need no GL/X11
libraries. `inkbridge-gui` is the separate Fyne window; the CLI launches it
automatically. Building the GUI needs `libgl1-mesa-dev xorg-dev
libwayland-dev libxkbcommon-dev` on Linux, MinGW on Windows, and Xcode
command line tools on macOS. The Python app remains runnable:

```bash
python3 inkbridge.py --version
python3 inkbridge.py --doctor
```

## Migration rule

Do not remove the Python implementation until all of these pass on Linux,
Windows, and macOS:

1. Golden fixtures for `wr_e`/`wr_sign`/`decode_shards`, clippings, ledger keys,
   EPUB text/目錄, state round-trip.
2. Three-OS install smoke and `--version`/`--doctor`.
3. Signed/notarized release artifacts with `MANIFEST.json` and `SHA256SUMS`.
4. A rollback path (`inkbridge` Python vs `inkbridge-next` Go) verified for one
   release cycle.

Release/version rules are documented in `../docs/RELEASE.md`.
