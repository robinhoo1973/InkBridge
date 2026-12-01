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

### Structural pre-check

Before device testing, an AZW3 can be generated and read back with Calibre only
as an independent validator (Calibre is not used by InkBridge at runtime):

```bash
ebook-meta book.azw3
ebook-convert book.azw3 /tmp/roundtrip.epub
```

Check title/author/language and that chapter text survives the round trip. This
does not replace the Kindle checks above.

## macOS GUI

Run on a Mac with a desktop session (not a headless CI runner):

```bash
sudo installer -pkg inkbridge_1.2.0-r2_macos_arm64_go.pkg -target /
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
