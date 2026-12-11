# InkBridge test-only APIs

Status: implemented behind the `e2e` build tag. Never shipped.

## Decision

The production binary must contain no test API, test branch, test state writer,
or test-only environment flag. Test support lives in:

- a non-shipped, pure-Go service harness: `go/cmd/inkbridge-e2e`;
- test-only GUI observation: `go/internal/gui/e2e_snapshot.go`;
- a non-shipped GUI test command: `go/cmd/inkbridge-e2e-gui`;
- in-package Fyne tests under `go/internal/gui/*_test.go`.

The production `Run` path keeps a nil observer seam:
`Run(opts)` calls `run(opts, nil)`. The e2e build calls
`RunE2E(opts, snapshotPath)`, which reuses the same `run` startup path. No
production behavior depends on the e2e tag.

## Service harness

Build or run:

```bash
cd go
go run -tags e2e ./cmd/inkbridge-e2e --list
go run -tags e2e ./cmd/inkbridge-e2e --scenario notes-pull --json-out /tmp/e2e.json
```

The harness:

- imports only `internal/service`, `internal/weread`, `internal/model` and
  `internal/config`; it does not import `internal/gui`;
- stays CGO-free and cross-compilable;
- creates a temporary state dir, Kindle root, and fake WeRead HTTP server;
- passes a fake `weread.Session` (BaseURL + test HTTP client) to `Adopt`;
- never reads real credentials, mounts a real Kindle, or reaches live WeRead
  by default.

Scenarios:

| Scenario | Result |
|---|---|
| `smoke` | service opens, state saves |
| `notes-pull` | fake bookmarks/reviews become two cached annotations |
| `notes-idempotent` | pulling twice keeps stable keys |
| `notes-mutation` | updated review content is observed on the next pull |
| `notes-tombstone` | local tombstone survives the next pull |
| `download` | fake WeRead shards build an annotated EPUB |
| `convert-write` | minimal EPUB converts to AZW3 and reaches the Kindle shelf |
| `upload` | BLOCKED: upload/QR login has no injectable base URL yet |

Output:

```text
E2E_STEP <name> <PASS|FAIL|BLOCKED> <detail>
E2E_REASON <name> <reason>
```

`--json-out` writes the same observation as JSON. `--keep` preserves the
temporary state for diagnosis; default removes it.

Upload, note add/edit/delete to WeRead, and QR-login completion remain
BLOCKED/live-only until a separate non-shipped injection seam exists. Fake
results must never be reported as live.

## GUI test command

```bash
cd go
go build -tags e2e -o /tmp/inkbridge-e2e-gui ./cmd/inkbridge-e2e-gui
/tmp/inkbridge-e2e-gui -local-only \
  -state-dir /tmp/ib-state \
  -root /tmp/ib-kindle \
  -e2e-state /tmp/ib-snapshot.json
```

Flags are the existing `-root`, `-state-dir`, `-settings`, `-keep-mounted`,
`-local-only`, plus `-e2e-state`. The command uses the real Fyne startup path, appends `[e2e]` to the window
title so adapters cannot bind to an installed production window, and writes a
read-only snapshot every 250 ms.

Snapshot allowlist:

```json
{
  "version": "0.1.0",
  "phase": "catalog",
  "busy": false,
  "login_active": false,
  "detail_open": false,
  "detail_tab": "overview",
  "selected_book_fingerprint": "0123456789abcdef",
  "guide_active": false,
  "dialog_open": false,
  "window": {"width": 1180, "height": 760, "scale": 1},
  "widgets": {
    "login_chip": {"found": true, "visible": true, "x": 0, "y": 0, "width": 40, "height": 40}
  },
  "updated": "2026-12-11T00:00:00Z"
}
```

Allowed widget names include `login_chip`, `kindle_chip`, `cloud_chip`,
`search`, `refresh`, `notes`, `detail_button`, `progress`, `queue`,
`guide_button`, `avatar`, `first_card`, `last_card`, `first_download`, `login_overlay`, `login_qr`, `login_retry`,
`detail_panel`, `detail_sheet`, `detail_close`, `detail_download`, `detail_sync`,
`detail_delete`, `detail_cancel`, and `detail_tab_{overview,mine,public}`.

The snapshot never contains titles, authors, note text, ledger rows, tokens,
cookies, credentials, account VIDs, or file paths. The writer uses a temp file
in the target directory, mode 0600, and atomic rename; it rejects a symlink
snapshot path.

There is no action RPC. External adapters click the real widget bounds with OS
input, and confirmations must be clicked through the real dialog.

## Tests and release guard

```bash
cd go
go test ./...
go test -tags e2e ./internal/gui ./cmd/inkbridge-e2e
go list ./... | grep -q 'inkbridge-e2e' && exit 1 || true
go list -deps ./cmd/inkbridge | grep -q 'inkbridge-e2e' && exit 1 || true
go build -tags e2e ./cmd/inkbridge-e2e-gui
```

Release builds must remain:

```bash
go build ./cmd/inkbridge
```

The release gate must verify the release binary and archives contain no
`e2e` tag, `RunE2E`/snapshot symbols, `inkbridge-e2e*` binary, or fixture.
Test-build results are never release evidence. The exact downloaded draft
assets must still pass install/launch/window/Kindle/log/screenshot smoke,
including one non-destructive UI interaction.

## Non-goals

- No production `--test-mode`.
- No production local HTTP/socket action API.
- No production test state writer by default.
- No test hook that calls `service.Download`, `service.SyncBook`,
  `ui.downloadBook`, or `ui.deleteNow` directly.
- No `confirm`/`force` parameters that bypass a real dialog.
- No use of a test build as a substitute for the release artifact.
