# Device and distribution acceptance

## Kindle KF8/AZW3

Run on a machine with a mounted Kindle and a logged-in InkBridge account.

1. Download and convert one real book:
   ```bash
   inkbridge --download <book-id>
   inkbridge --convert <book-id>
   ```
2. Confirm `documents/<title>.azw3` exists and is non-zero.
3. Eject/unmount, open the book on the Kindle:
   - [ ] Kindle library shows the expected title and author.
   - [ ] Cover/thumbnail is rendered (not a generic document icon).
   - [ ] Chapter/TOC navigation works.
   - [ ] Inline images render; no blank images.
   - [ ] Chinese text, punctuation, and long titles render correctly.
   - [ ] Reopen and page navigation resume correctly.
4. On the Kindle, add a highlight and a note. Reconnect USB:
   - [ ] `documents/My Clippings.txt` contains the new entry.
   - [ ] `inkbridge --notes all` exports it.
   - [ ] If logged in, the highlight/private note appears in WeRead.
5. Repeat on at least two Kindle generations/firmware versions.
6. Delete the test book in InkBridge and confirm the `.azw3` and `.sdr`
   are removed.

Record: Kindle model, firmware, book ID, result, screenshot if rendering fails.

### 2026-12-03 Pi verification (partial)

- Device: Amazon Kindle Paperwhite class (`1949:0004`), firmware 5.12.2.2.
- [x] Mount `/dev/sda1` at `/media/pi/Kindle`; InkBridge catalog loads.
- [x] Local AZW3 detection on real device; zero-byte files excluded.
- [x] Long-press cover enters edit mode; delete badge opens confirmation; cancel leaves files intact.
- [x] Real `.sdr` progress mapping (dry-run, no write):
  - 《唐诗百话》 position 41135 -> chapter 8, offset 2897, ~2%.
  - 《隔花人远天涯近》 position 5183 -> chapter 3, offset 1042, ~1%.
- [ ] Open the AZW3 on the Kindle and verify cover/TOC/images/resume.
- [ ] Confirm an actual delete on the device (use a disposable book).

### Structural pre-check

Before device testing, an AZW3 can be generated and read back with Calibre only
as an independent validator (Calibre is not used by InkBridge at runtime):

```bash
ebook-meta book.azw3
ebook-convert book.azw3 /tmp/roundtrip.epub
```

Check title/author/language and that chapter text survives the round trip. This
does not replace the Kindle checks above.

## WeRead read-only detail page and notes

Run with a logged-in account that already has highlights/thoughts.

1. Open the GUI and double-click a book card (or click “查看详情”).
2. Check:
   - [ ] The detail page slides in from the right; the catalog stays behind the scrim.
   - [ ] Header shows cover, title, author, and static WeRead/Kindle status.
   - [ ] 概览 shows the WeRead introduction, recommendation score, publisher/word count when available.
   - [ ] 我的 shows my highlights/thoughts grouped by chapter.
   - [ ] 书友 shows 热门划线 / 想法 / 书评 with author, likes, and “N 人划线”; content is read-only.
   - [ ] No sync, upload, export, push, selection, checkbox, or delete control exists inside the page.
   - [ ] Esc, the close button, and a scrim click close the page without changing selection.
   - [ ] 友人/我 count badges open the detail page at 书友/我的 respectively.
3. Pull notes with the toolbar “笔记同步”; the original EPUB/AZW3 and `.sdr` remain unchanged.
4. Read-only API check:
   - [ ] `Bookmarks` and `Reviews` return no error for a book with notes.
   - [ ] A second pull produces the same local count (no duplicates).
5. Do not test remote update/delete: those APIs are not implemented or claimed.

Known limitation: pulls take a full snapshot; `synckey` delta and `removed`
semantics remain unverified. Uploads are still add-only and require confirmation.

## macOS GUI

Run on a Mac with a desktop session (not a headless CI runner):

```bash
sudo installer -pkg inkbridge_1.2.0-r3_macos_arm64_go.pkg -target /
open /Applications/InkBridge.app
```

Checklist:

- [ ] Window opens with the cover-grid UI.
- [ ] WeChat QR login renders; scan succeeds and the overlay closes.
- [ ] Catalog loads; search filters; a book can be selected.
- [ ] KOReader/Kindle/notes actions show expected confirmations.
- [ ] USB Kindle is detected and the device chip turns connected.
- [ ] Quit removes the process; relaunch works.
- [ ] Screenshot of the running window is attached to the acceptance record.

Automated helper:

```bash
tools/macos-gui-smoke.sh
```

Hosted macOS runners cannot create an NSGL pixel format; this is a device
acceptance item, not a CI substitute.

## Signing and notarization (optional)

No certificates are stored in the repository. If certificates are available:

### Windows Authenticode

```powershell
$env:WINDOWS_SIGN_CERT = "C:\secure\inkbridge.pfx"
$env:WINDOWS_SIGN_PASSWORD = "..."
tools/sign-windows.ps1 -Files dist\inkbridge.exe,dist\inkbridge-gui.exe,dist\InkBridge-setup.exe
```

Use a SHA-256 timestamp authority. Verify with `signtool verify /pa /v`.

### macOS Developer ID

```bash
export MACOS_SIGN_IDENTITY="Developer ID Application: ..."
export MACOS_KEYCHAIN="$HOME/Library/Keychains/inkbridge-signing.keychain-db"
tools/sign-macos.sh /Applications/InkBridge.app
```

Notarization requires an Apple ID/team API key or app-specific password:

```bash
xcrun notarytool submit InkBridge.dmg --keychain-profile inkbridge --wait
xcrun stapler staple InkBridge.dmg
```

Until certificates are configured, releases remain ad-hoc/unsigned and are
not a functional parity gate.

Status 2026-12-03: the repository, local environment, and GitHub Actions have
no `WINDOWS_SIGN_CERT`/`WINDOWS_SIGN_PASSWORD` or
`MACOS_SIGN_IDENTITY`/`MACOS_KEYCHAIN`/Apple notary credentials. macOS
artifacts are ad-hoc signed by the release workflow; Windows artifacts are
unsigned. Completing Developer ID/Authenticode signing requires the owner to
provide those certificates and secrets.
