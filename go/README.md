# InkBridge Go rewrite

This directory is the shipped Go implementation of InkBridge. The Python
version is retained as the parity oracle and rollback path, not as the runtime.
See [`docs/GO_PARITY.md`](../docs/GO_PARITY.md) for the feature-by-feature
alignment record.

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
- `internal/convert`: pure-Go AZW3/KF8 conversion via `go-azw3`, atomic Kindle copy.
- `internal/library`: cache/Kindle scan, state policy, catalog merge.
- `internal/notes` + `internal/omni`: local notes export and native `go-weread` upload.
- `internal/annotations`: read-only WeRead bookmark/review cache, dedupe, Markdown/JSON export.
- `internal/epub` notes book: standalone “读书笔记” EPUB, converted to AZW3 separately.
- `internal/kindle`: Linux/macOS/Windows partition and mount handling.
- `internal/service`: UI-independent mount/session/catalog/job workflows.
- `internal/tui`: termbox catalog, double-line frame, detail view, QR login,
  spinner, status colors and CJK-aware columns.
- `internal/gui`: Fyne cover grid, search, detail actions, QR login, USB
  polling, serial job queue, cancellation, dark/light themes, notes panel and
  sync-center overview.
- `cmd/inkbridge`: CLI for list/download/convert/notes/doctor/login,
  plus `--tui` and `--gui`.

Release status:

- `v1.3.0-r2` adds read-only WeRead note pull, the GUI notes panel/sync
  center, and standalone “读书笔记” EPUB/AZW3 output. Linux deb/rpm/tar,
  Windows zip/setup (amd64/arm64), macOS app/dmg/pkg (arm64/amd64), source,
  MANIFEST and SHA256SUMS.
- Optional Windows Authenticode/macOS Developer ID notarization remains; it is
  distribution hardening, not a functional gap.
- The Python implementation is driveable for rollback, but no installer or Go
  entry point launches it.

## Libraries

Prefer maintained libraries over hand-written infrastructure:

- `archive/zip`, `archive/tar`, `compress/gzip`: EPUB and release archives.
- `net/http`: WeRead HTTP, assets, redirects, content sniffing.
- `golang.org/x/net/html`: EPUB text extraction.
- `golang.org/x/text/unicode/norm`: exact NFKC matching Python's oracle.
- TUI: vendored `termbox-go` v1.0.0 + `go-runewidth` for cell-accurate CJK.
- GUI: `Fyne` v2.8 for a single Go binary with native windows and themes.
- Conversion: `github.com/robinhoo1973/go-azw3` (pure Go KF8 writer).
- WeRead: `github.com/robinhoo1973/go-weread` (native QR login, notes).

## Build and test

```bash
cd go
go test ./...
go build -o inkbridge ./cmd/inkbridge
go build -o inkbridge-gui ./cmd/inkbridge-gui
./inkbridge --version          # 2.0.0 locally; 2.0.0-rN from a release build
./inkbridge --tui --root /media/$USER/Kindle
./inkbridge --gui --root /media/$USER/Kindle
```

`v2.0.0` removes KOReader output, adds four note counters, stale-file rebuilds, and the queued shortest-first sync; `v1.3.1` fixed short-row centering, two-line title overflow, and the Windows
DWM titlebar lookup.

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

## Rollback

Go is the primary implementation. The Python app remains in the repository
only as the installer fallback when no Go release assets exist, and as a
one-release-cycle rollback path. Remove it after the rollback window closes.

Release/version rules are documented in `../docs/RELEASE.md`.
