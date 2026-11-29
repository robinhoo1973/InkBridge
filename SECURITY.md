# Security

InkBridge handles a WeRead account session and Kindle files.

- Never paste cookies, tokens, API keys, or QR login screenshots into issues.
- Login is delegated to `weread-omni`; credentials are stored outside this repo.
- The GUI clears WeRead login credentials on start and exit.
- Report vulnerabilities privately to the maintainer listed in README.

## Threat model

- This tool talks to unofficial WeRead endpoints. Use at your own risk.
- Deleting a Kindle book also deletes its `.sdr` sidecar, including reading
  progress and annotations.
- Untrusted EPUBs are not executed; Calibre is invoked as an external converter.
