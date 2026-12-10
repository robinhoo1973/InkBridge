# Contributing to InkBridge

Thanks for helping improve InkBridge.

## Before you start

- Search existing issues first.
- Keep changes focused: one intent per pull request.
- Do not include account credentials, cookies, tokens, or copyrighted book files.
- Do not add code that bypasses paid access or DRM.

## Development

The shipped runtime and UI are Go/Fyne. Build the GUI from the Go module:

```bash
cd go
go test ./...
go vet ./...
go build ./cmd/inkbridge
```

Linux GUI builds need `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`;
Windows needs MinGW; macOS needs the Xcode command line tools.

Python is used only by release/packaging helper scripts, not by the application
runtime.

## Pull requests

- Describe the user-visible change.
- List platforms tested.
- Include logs or screenshots for UI changes.
- Note any new dependency and its license.

## Reporting security issues

See [SECURITY.md](SECURITY.md). Do not open public issues for credential or
account-risk problems.
