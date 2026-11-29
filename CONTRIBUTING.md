# Contributing to InkBridge

Thanks for helping improve InkBridge.

## Before you start

- Search existing issues first.
- Keep changes focused: one intent per pull request.
- Do not include account credentials, cookies, tokens, or copyrighted book files.
- Do not add code that bypasses paid access or DRM.

## Development

```bash
python3 -m py_compile inkbridge.py
python3 inkbridge.py --version
python3 inkbridge.py --doctor   # requires a connected Kindle for full checks
```

The project intentionally ships as a single Python program (`inkbridge.py`) plus
launchers.
Prefer standard library and keep optional dependencies optional at runtime.

## Pull requests

- Describe the user-visible change.
- List platforms tested.
- Include logs or screenshots for UI changes.
- Note any new dependency and its license.

## Reporting security issues

See [SECURITY.md](SECURITY.md). Do not open public issues for credential or
account-risk problems.
