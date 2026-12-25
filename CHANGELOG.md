# Changelog

All notable changes to envman. Versions follow [semantic versioning](https://semver.org);
before 1.0, minor versions may change output formats, and those changes are called out below.

## [0.7.0] - 2026-12-25

### Added
- **Edit values in the TUI:** press `e` (or `enter`) on a row to set that variable in the local env file.
  Missing variables are appended; existing lines keep comments, `export`, order and line endings; values are
  checked against `.envman.yaml` before saving; secrets are masked while typing. Remote env files stay read-only.

### Changed
- `envman` with no command opens the interactive dashboard when run in a terminal. Piped or in scripts it
  still prints the help text (exit code 0). `ENVMAN_NO_TUI=1` keeps the old behaviour in a terminal.

## [0.6.0] - 2026-12-24

### Added
- **`~/.ssh/config` support** for `--remote`: host aliases (`envman check --remote myvps:/srv/app/.env`),
  `HostName`, `User`, `Port`, `IdentityFile`, `ProxyJump` (bastion hosts, multi-hop), `Include`, and
  `Host` patterns with `*`, `?` and `!`. Explicit `user@` and `:port` in the target still win.
- **IPv6 targets:** `user@[2001:db8::1]:/srv/.env` and `user@[::1]:2222:/srv/.env`.
- **`envman compose --check`:** every variable the compose file needs from the environment
  (passthrough `KEY:` or `- KEY`, and `${KEY}` / `$KEY` interpolation anywhere in the file) must be set
  in `.env` and documented in `.env.example`. Variables with a fallback (`${KEY:-default}`) are optional.
  `--allow-undocumented` keeps only MISSING/EMPTY in the exit code.
- **`envman compare` accepts remote targets**, e.g. `envman compare .env prod:/srv/app/.env staging:/srv/app/.env`.
  Remote files are fetched in parallel; remote columns are named `host:file`.
- **`envman scan` checks git:** a real env file (`.env`, `.env.local`, …) that is committed fails the scan;
  one that isn't in `.gitignore` gets a warning. Templates (`.env.example`, `.sample`, `.template`, `.dist`)
  are skipped. `--no-git` turns it off.
- **GitHub Actions annotations:** inside GitHub Actions, `check`, `scan`, `validate` and `compose --check`
  also print `::error` / `::warning` lines, so problems show up on the run summary and the PR.
  JSON and Markdown output never get them. `ENVMAN_NO_ANNOTATIONS=1` turns them off.
- **TUI:** the Compose tab uses the new compose check (`${VAR}` usage, UNDOC rows, image/ports
  interpolation), and the Compare tab accepts remote targets.
- **Release assets:** Windows binaries (amd64, arm64), `checksums.txt`, and signed build provenance
  (`gh attestation verify`).
- **Homebrew:** `brew tap novskidev/envman https://github.com/novskidev/envman && brew install envman`.

### Changed
- **`install.sh` verifies the SHA-256 checksum** of the binary before installing, and refuses to install
  when `checksums.txt` is missing (releases before 0.6.0 install with a warning).
  `ENVMAN_INSTALL_DIR` is created if it doesn't exist. Git Bash / MSYS on Windows is supported.
- **SSH error messages:** a host whose key has *changed* gets a clear warning and the `ssh-keygen -R`
  command, and is never suggested for `ssh-keyscan`. Unknown hosts on a non-standard port get the right
  `ssh-keyscan -p` command. Passphrase-protected keys point to `ssh-add`. Authentication failures
  say what to check.
- `envman compare` uses the full file name as the column header when two files share a short name.
- Help text lists the new options.

### Internal
- Golden tests pin the stdout, stderr and exit code of every CLI command (`testdata/golden`);
  `ENVMAN_BIN=… go test -run TestGoldenBinary` runs them against a built binary.
- `tui.go` split into `tui_data.go`, `tui_model.go`, `tui_view.go`.
- CI also checks `gofmt`, runs tests with `-race`, and runs `staticcheck`. Test coverage: 91%.

## [0.5.0] - 2026-12-24

### Added
- **`envman tui`:** interactive dashboard with Check, Compare, Scan, Validate and Compose tabs, a details
  panel with fix advice, masked secret values, live reload, loading skeleton, mouse support,
  light/dark themes, and `--no-motion`.
- End-to-end SSH tests against an in-process SSH server; fuzz targets.

## [0.4.1] - 2026-12-21

### Fixed
- Release binaries are built with the latest patched Go. **v0.4.0 binaries were built with Go 1.26.0,
  which has known standard-library vulnerabilities; don't use them.**

## [0.4.0] - 2026-12-21

### Fixed
- Inline comments (`PORT=3000 # required`) are no longer part of the value.
- `validate` no longer reports every rule violation twice; output is sorted.
- Secret scanner: `GITHUB_TOKEN`, `ACCESS_TOKEN` are detected by name; `MAX_TOKENS`, `KEYBOARD_LAYOUT` are not;
  placeholders are recognised by value; short values are redacted too.
- `# required` only counts in comments, and `# not required` / `optional` are honoured.

### Changed
- JSON `status` is a name (`"MISSING"`), not a number. `--allow-extra` keeps the `extra` count and adds
  `allow_extra` to the report.
- `golang.org/x/crypto` upgraded to v0.62.0 (11 known vulnerabilities fixed); Go 1.26+ is required.

## [0.3.0] - 2026-08-28

### Added
- `envman compose`: environment variables declared per service in `docker-compose.yml`.
- `check --json` and `check --markdown` reports.

## [0.2.0] - 2026-08-28

### Added
- `envman scan` (secret leak scanner), `envman validate` (`.envman.yaml` rules and `# required` comments).

Patch releases 0.2.1–0.2.3 fixed `# required` parsing and a `MAX_TOKENS` false positive.

## [0.1.0] - 2026-08-28

### Added
- `envman check` (missing / empty / extra), `envman compare`, `--remote` over SSH, `--ci` exit codes.

[0.7.0]: https://github.com/novskidev/envman/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/novskidev/envman/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/novskidev/envman/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/novskidev/envman/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/novskidev/envman/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/novskidev/envman/compare/v0.2.3...v0.3.0
[0.2.0]: https://github.com/novskidev/envman/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/novskidev/envman/releases/tag/v0.1.0
