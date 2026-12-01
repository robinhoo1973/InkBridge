# Security

InkBridge handles a WeRead account session and Kindle files.

- Never paste cookies, tokens, API keys, or QR login screenshots into issues.
- Login is implemented by the `go-weread` module; credentials are stored at
  `~/.config/weread/credentials.json` with mode 0600, outside this repo.
- Report vulnerabilities privately to the maintainer listed in README.

## Threat model

- This tool talks to unofficial WeRead endpoints. Use at your own risk.
- Deleting a Kindle book also deletes its `.sdr` sidecar, including reading
  progress and annotations.
- Untrusted EPUBs are parsed by the pure-Go `go-azw3` module; no external converter is executed.
