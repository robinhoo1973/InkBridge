# InkBridge Go application

This directory is the shipped InkBridge implementation. The Fyne desktop GUI
is the only user interface.

## Current scope

- `internal/weread`: WeRead signing, URL-safe query encoding, MD5 helpers.
- `go-epub` (`github.com/robinhoo1973/go-epub`): local EPUB chapter index,
  HTML text extraction, notes appendix, notes books and atomic packaging.
- `go-weread-epub` (`github.com/robinhoo1973/go-weread-epub`): WeRead
  chapter/asset fetching and EPUB assembly through a narrow `Source`
  interface; local packaging comes from `go-epub`.
- `internal/convert`: app wrapper for model/state bookkeeping around
  `go-kindle/convert` (AZW3/KF8 conversion and atomic shelf copy).
- `internal/library`: cache/Kindle scan, state policy, catalog merge.
- `internal/notes` + `internal/omni`: local notes export and native `go-weread` upload.
- `internal/annotations`: read-only WeRead bookmark/review cache, dedupe, Markdown/JSON export.
- `go-kindle` (`github.com/robinhoo1973/go-kindle`): local Kindle USB
  partition/mount, KRDS/AZW3 position mapping, `My Clippings.txt` parsing
  and generic EPUB-to-AZW3 conversion. No WeRead, Amazon or app-model
  dependencies; book matching stays in `internal/library`.
- `go-state` (`github.com/robinhoo1973/go-state`): atomic JSON load/save.
- `internal/service`: UI-independent mount/session/catalog/job workflows,
  including the SQLite transport ledger and USB/cloud delivery gates.
- `internal/cloud`: Amazon Send to Kindle with a one-time browser
  authorization. Sends use `NoArchive`, so the Kindle download is the only
  copy and a later USB merge is final.
- `internal/gui`: Fyne cover grid, search, detail actions, QR login, USB
  polling, serial job queue, cancellation, dark/light themes, notes panel,
  sync-center overview, cloud authorization, duplicate-copy merge prompt, and
  the onboarding tour.
- `cmd/inkbridge`: the Fyne desktop entry point; `-local-only` skips WeRead
  session/network at startup.

## Libraries

Prefer maintained libraries over hand-written infrastructure:

- `archive/zip`, `archive/tar`, `compress/gzip`: EPUB and release archives.
- `net/http`: WeRead HTTP, assets, redirects, content sniffing.
- `golang.org/x/net/html`: EPUB text extraction.
- `golang.org/x/text/unicode/norm`: exact NFKC matching.
- GUI: `Fyne` v2.8 for a single Go binary with native windows and themes.
- Conversion: `go-kindle/convert` over `github.com/robinhoo1973/go-azw3`
  (pure Go KF8 writer).
- WeRead: `github.com/robinhoo1973/go-weread` (native QR login, notes).

## Build and test

```bash
cd go
go test ./...
go vet ./...
go build -o inkbridge ./cmd/inkbridge
./inkbridge
```

Non-shipped E2E APIs are documented in [`../docs/TEST-API.md`](../docs/TEST-API.md):
`go test -tags e2e ./internal/gui ./cmd/inkbridge-e2e` and
`go build -tags e2e ./cmd/inkbridge-e2e-gui`.

Cloud delivery is configured in the GUI account menu / tray ("Kindle 云端").
It refuses to run while a Kindle is mounted or after the same book was
delivered by USB. Amazon has no public document-delete API; `NoArchive`
avoids creating a cloud library copy, and the duplicate-merge step deletes the
downloaded SKU-named file. The SQLite `deliveries` table records the active
path (`usb`/`cloud`), SKU, target, paths, and state.

### Connection-status windows

The three titlebar icons are also the entry points for connection details:

- **微信读书 avatar** — account name, login state, local library size, re-login
  and logout. The avatar is bright while connected and gray-masked when not;
  clicking it opens this account panel.
- **Kindle 云端** — one-time Amazon authorization, account/region/device
  credential summary, target-device picker, NoArchive notice, and reauthorization.
  Clicking it opens the auth or device panel.
- **Kindle USB** — mount point, total/used/free space, document count split into
  WeRead vs other documents (by matching catalog shelf paths), `.sdr` reading
  positions, and `My Clippings.txt`. The panel reads stats asynchronously; it is
  a snapshot, not a live filesystem monitor.

USB document counts are top-level file counts under `documents/`; `.sdr`
directories, zero-byte files, hidden files, symlinks, and `My Clippings.txt`
are excluded. "Other documents" includes purchased or manually copied books,
so it is not a claim about DRM or provenance.

Release/version rules are documented in `../docs/RELEASE.md`.
