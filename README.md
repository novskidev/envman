<div align="center">

# envman

**Catch `.env` drift before you deploy, not after the app crashes.**

[![CI](https://github.com/novskidev/envman/actions/workflows/ci.yml/badge.svg)](https://github.com/novskidev/envman/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/novskidev/envman)](https://github.com/novskidev/envman/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/novskidev/envman)](https://go.dev/dl/)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

<img src="docs/tui.svg" alt="envman tui: the Check tab lists missing, empty and extra variables, with a details panel explaining how to fix the selected one" width="860">

</div>

`envman` is a single-binary CLI that checks your environment variables. It compares your `.env` files
against `.env.example`, against each other, against `docker-compose.yml`, and against the `.env` on your
server over SSH. It flags what's **missing**, **empty**, **extra**, **malformed**, or a **real secret
committed by accident**. Use it from the terminal, in an interactive dashboard, or as a CI gate before every deploy.

```sh
envman    # in your project folder: opens the dashboard with every check at once
```

It's built for developers and small teams who self-host on a VPS and don't run Vault or Doppler.

## Contents

- [Why envman](#why-envman)
- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Commands](#commands)
- [Interactive dashboard (TUI)](#interactive-dashboard-tui)
- [Use it as a CI/CD gate](#use-it-as-a-cicd-gate)
- [Configuration (`.envman.yaml`)](#configuration-envmanyaml)
- [How `.env` files are read](#how-env-files-are-read)
- [Exit codes](#exit-codes)
- [Environment variables](#environment-variables)
- [Security](#security)
- [Troubleshooting](#troubleshooting)
- [Roadmap](#roadmap) · [Changelog](CHANGELOG.md) · [Development](#development) · [Contributing](#contributing) · [License](#license)

## Why envman

Most failed deploys caused by env vars look like this:

- A teammate adds `STRIPE_KEY` to `.env.example` and the code, but nobody sets it on the server. The app crashes on boot.
- Staging and production drift apart silently, and you only notice when one of them breaks.
- A real API key ends up in `.env.example` and gets committed.

`envman` turns these into a red line in your terminal or a failed CI step, before the deploy goes out.

## Features

| | Feature | Command |
|---|---|---|
| 🔍 | **Diff** `.env.example` against `.env`: missing, empty and extra variables | `envman check` |
| 🌐 | **Remote check over SSH:** compare against the `.env` on your server (read-only); honours `~/.ssh/config`, ProxyJump, IPv6 | `envman check --remote myvps:/srv/app/.env` |
| 📊 | **Multi-environment matrix:** local, staging and production side by side, local files or servers | `envman compare` |
| 🔐 | **Secret leak scanner:** real keys in files that should hold placeholders, and `.env` files committed to git | `envman scan` |
| ✅ | **Validation:** types (`url`, `port`, `boolean`…), regex patterns, required variables | `envman validate` |
| 🐳 | **docker-compose aware:** every `${VAR}` and passthrough variable is set and documented | `envman compose --check` |
| 🧾 | **Reports:** JSON for tooling, Markdown for PR comments and chat | `envman check --json` / `--markdown` |
| 🚦 | **CI/CD gate:** a meaningful exit code, minimal output, GitHub Actions annotations | `envman check --ci` |
| 🖥️ | **Interactive dashboard:** every check in tabs, edit values in place, live reload | `envman` (or `envman tui`) |

Plus:
- A single static binary with no runtime dependencies.
- Linux, macOS and Windows (amd64 and arm64).
- Release binaries come with SHA-256 checksums and signed build provenance.
- SSH host-key verification is on by default.

## Install

### Install script (Linux, macOS, Git Bash on Windows)

```sh
curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | sh
```

The script picks the right binary for your OS and CPU from the
[latest release](https://github.com/novskidev/envman/releases/latest), **checks its SHA-256 against the
release's `checksums.txt`**, and refuses to install on a mismatch. It installs to `/usr/local/bin`,
or to `~/.local/bin` if that directory isn't writable.

<details>
<summary>Pin a version or choose the install directory</summary>

```sh
# a specific version
curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | sh -s -- 0.7.0

# a custom directory (created if needed)
curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | ENVMAN_INSTALL_DIR="$HOME/bin" sh
```

</details>

### Homebrew (macOS and Linux)

```sh
brew tap novskidev/envman https://github.com/novskidev/envman
brew install novskidev/envman/envman
```

The formula installs the prebuilt release binary and is updated automatically on every release.
If your Homebrew asks you to trust the tap first, run `brew trust novskidev/envman`.

### With Go

Requires Go 1.26 or newer.

```sh
go install github.com/novskidev/envman@latest
```

### Manual download

Download the binary for your platform from the [Releases page](https://github.com/novskidev/envman/releases).
The files are named `envman-<os>-<arch>`: `linux`, `darwin` or `windows` (`.exe`), and `amd64` or `arm64`.
Then:

```sh
sha256sum -c checksums.txt --ignore-missing    # or: shasum -a 256 -c checksums.txt --ignore-missing
chmod +x envman-darwin-arm64 && sudo mv envman-darwin-arm64 /usr/local/bin/envman
```

On Windows, rename `envman-windows-amd64.exe` to `envman.exe` and put it in a folder on your `PATH`.

To check that a binary was built by this repository's release workflow:

```sh
gh attestation verify envman-linux-amd64 --repo novskidev/envman
```

### From source

```sh
git clone https://github.com/novskidev/envman && cd envman
go build -o envman .
```

Check that it works:

```sh
envman version   # envman 0.7.0
```

## Quick start

From your project root, where `.env.example` and `.env` live:

```sh
envman            # open the interactive dashboard (same as envman tui)
envman check      # or just ask: is .env in sync with .env.example?
```

Add a check against your server before deploying:

```sh
envman check --remote deploy@your-vps:/srv/app/.env --ci
```

## Commands

| Command | What it does |
|---|---|
| `envman` | open the interactive dashboard (in a terminal; prints help when piped) |
| `envman tui` | the dashboard, with options (`--remote`, `--no-motion`, files for Compare) |
| `envman check` | `.env.example` vs `.env`, or vs a server with `--remote` |
| `envman compare` | matrix across several env files or servers |
| `envman scan` | real secrets in example files, `.env` files committed to git |
| `envman validate` | types, patterns and required variables |
| `envman compose` | env vars in `docker-compose.yml`; `--check` verifies them |
| `envman version` · `envman help` | version · help text |

The examples below are real output from a sample project.

### `envman check`: `.env.example` vs `.env`

```console
$ envman check
ref:     .env.example (6 vars)
compare: .env (5 vars)

MISSING: LOG_LEVEL
MISSING: STRIPE_KEY
EMPTY:   JWT_SECRET
EXTRA:   DEBUG_TOOLBAR
OK: 3  MISSING: 2  EMPTY: 1  EXTRA: 1
```

| Status | Meaning |
|---|---|
| `MISSING` | in `.env.example`, not in `.env` |
| `EMPTY` | present but blank |
| `EXTRA` | in `.env`, not documented in `.env.example` |

| Flag | Default | Description |
|---|---|---|
| `--example PATH` | `.env.example` | reference file |
| `--env PATH` | `.env` | file to check |
| `--remote TARGET` | | fetch the file to check over SSH (see below) |
| `--ci` | | minimal output; the exit code is the signal |
| `--allow-extra` | | `EXTRA` variables don't fail the check (useful for dev-only vars) |
| `--json` / `--markdown` | | print a report instead (see [Reports](#reports-json--markdown)) |
| `--timeout DURATION` | `10s` | SSH timeout |
| `--insecure-ssh` | | skip host-key verification (not recommended) |

### `envman check --remote`: compare against your server

```sh
envman check --remote deploy@vps.example.com:/srv/app/.env
envman check --remote deploy@vps.example.com:2222:/srv/app/.env   # custom SSH port
envman check --remote myvps:/srv/app/.env                         # a Host alias from ~/.ssh/config
envman check --remote deploy@[2001:db8::1]:/srv/app/.env          # IPv6
```

envman connects with your SSH key, runs a single `cat` on the remote path, and compares the result
against your local `.env.example`. Nothing is written on the server. See [Security](#security) for details.

**`~/.ssh/config` works like it does for `ssh`.** If `ssh myvps` works, so does `myvps:/path`:

```sshconfig
Host myvps
    HostName 203.0.113.10
    User deploy
    Port 2222
    IdentityFile ~/.ssh/deploy_key

Host private-app
    HostName 10.0.0.5
    ProxyJump bastion          # reach servers behind a bastion host, multi-hop too
```

Supported: `Host` patterns (`*`, `?`, `!`), `HostName`, `User`, `Port`, `IdentityFile`, `ProxyJump` and `Include`.
`user@` and `:port` in the target override the config. `Match` blocks are skipped, and host-key
checking stays on whatever `StrictHostKeyChecking` says.

### `envman compare`: matrix across environments

```console
$ envman compare .env .env.staging .env.production
Variable       .env   .env.staging  .env.production
DATABASE_URL   OK     OK            OK
DEBUG_TOOLBAR  OK     MISSING       MISSING
JWT_SECRET     EMPTY  EMPTY         OK
PORT           OK     OK            OK
REDIS_URL      OK     OK            MISSING
5 problem(s) detected
```

It takes two or more files and exits with 1 if any cell is `MISSING` or `EMPTY`.

Any argument can be a server instead of a local file. Remote files are fetched in parallel:

```console
$ envman compare .env staging:/srv/app/.env prod:/srv/app/.env
Variable       .env   staging:.env  prod:.env
DATABASE_URL   OK     OK            OK
DEBUG_TOOLBAR  OK     MISSING       MISSING
JWT_SECRET     EMPTY  EMPTY         OK
PORT           OK     OK            OK
REDIS_URL      OK     OK            MISSING
5 problem(s) detected
```

A remote needs `user@` or an absolute path after the colon, and an existing local file always wins.
`--timeout` and `--insecure-ssh` work as for `check`.

### `envman scan`: find real secrets in example files

`.env.example` gets committed, so it should only hold placeholders. `scan` flags values that look like real credentials:

```console
$ envman scan --file .env.example
Found 3 possible real secret(s) in .env.example (should be placeholders):
  AWS_ACCESS_KEY_ID = AKIAIO…MPLE   [AWS access key]
  GITHUB_TOKEN = ghp_12…wxyz   [GitHub PAT]
  DB_PASSWORD = hunter…ter2   [key-name heuristic]
```

- **Detects:**
  - AWS access keys, GitHub tokens, Slack tokens, Stripe live keys, JWTs and long base64 tokens.
  - Any non-placeholder value under a secret-sounding name (`*_SECRET`, `*_PASSWORD`, `*_TOKEN`, `*_KEY`).
- **Ignores placeholders:** `your-api-key-here`, `<secret>`, `${VAR}`, `changeme`, `xxx` and similar.
  `MAX_TOKENS=4096` is not flagged either.
- **Never prints a full value:** findings are shortened (`AKIAIO…MPLE`).

**It also checks git.** Real env files in the current directory (`.env`, `.env.local`, `.env.production` …)
should never be committed:

```console
$ envman scan
OK: no secret-looking values in .env.example
COMMITTED: .env is tracked by git, so its secrets are in the repository history.
           Fix: git rm --cached .env && echo .env >> .gitignore, then rotate its secrets.
WARNING:   .env.production is not in .gitignore, so it could be committed by accident.
```

A committed env file fails the scan; a missing `.gitignore` entry is only a warning. Template files
(`.env.example`, `.sample`, `.template`, `.dist`) are skipped. Outside a git repository nothing is checked,
and `--no-git` turns the check off.

The default file is `.env.example`. It exits with 1 if anything is found, so you can use it as a pre-commit hook.

### `envman validate`: types, patterns, required variables

```console
$ envman validate
TYPE:     PORT: expected port 1-65535, got "abc"
REQUIRED: STRIPE_KEY: missing required variable
```

Rules come from two places:

1. An optional [`.envman.yaml`](#configuration-envmanyaml) file.
2. `# required` comments in `.env.example`, either on the line above a variable or inline:

```sh
# .env.example
# required
DATABASE_URL=postgres://localhost:5432/app
PORT=3000          # required
SENTRY_DSN=        # optional (comments with "not required" or "optional" don't count)
```

| Flag | Default |
|---|---|
| `--env PATH` | `.env` |
| `--config PATH` | `.envman.yaml` |
| `--example PATH` | `.env.example` |

### `envman compose`: env vars in `docker-compose.yml`

```console
$ envman compose
compose: docker-compose.yml
  web                      3 env var(s): DATABASE_URL, PORT, SENTRY_DSN
  worker                   1 env var(s): QUEUE
```

It reads both the map form (`KEY: value`) and the list form (`- KEY=value`). Use `--file` for another path.

**`--check`** goes further. It finds every variable the compose file needs from the environment and checks
that it is set in `.env` (which Docker Compose reads) and documented in `.env.example`:

```console
$ envman compose --check
compose: docker-compose.yml
  web                      4 env var(s): DATABASE_URL, LOG_LEVEL, PORT, SENTRY_DSN
  worker                   2 env var(s): QUEUE, REDIS_URL

MISSING:      SENTRY_DSN  (not set in .env; used in web: environment.SENTRY_DSN)
MISSING:      TAG  (not set in .env; used in cache: image)
UNDOCUMENTED: SENTRY_DSN  (not in .env.example; used in web: environment.SENTRY_DSN)
UNDOCUMENTED: TAG  (not in .env.example; used in cache: image)
```

- **Needed:** passthrough variables (`KEY:` with no value, `- KEY`), and `${KEY}`, `$KEY` or `${KEY:?msg}`
  anywhere in the file, including `image:` and `ports:`.
- **Optional:** `${KEY:-default}` has a fallback, so it is never missing and doesn't need documenting.
  `$$` is a literal dollar sign.
- It exits with 1 on any finding. `--allow-undocumented` only fails on MISSING and EMPTY.
- Flags: `--env` (default `.env`), `--example` (default `.env.example`; skipped if it doesn't exist).

### Reports (JSON / Markdown)

```console
$ envman check --json
{
  "ref": ".env.example",
  "actual": ".env",
  "ok": 3,
  "missing": 2,
  "empty": 1,
  "extra": 1,
  "allow_extra": false,
  "exit_code": 1,
  "issues": [
    {
      "key": "LOG_LEVEL",
      "status": "MISSING"
    },
    {
      "key": "STRIPE_KEY",
      "status": "MISSING"
    },
    {
      "key": "JWT_SECRET",
      "status": "EMPTY"
    },
    {
      "key": "DEBUG_TOOLBAR",
      "status": "EXTRA"
    }
  ]
}
```

- **`--markdown`** prints a summary table and an issue list. It's ready to paste into a PR comment, Slack or Telegram.
- **`--allow-extra`** keeps the counts honest: extras are still listed. It only changes `exit_code`, and the report records it in `allow_extra`.

<p align="center">
  <img src="docs/demo.svg" alt="envman check output in a terminal" width="720">
</p>

## Interactive dashboard (TUI)

Run `envman` with no command in a terminal and the dashboard opens. When it isn't a terminal (piped, scripts,
CI), plain `envman` prints the help text instead, so existing scripts keep working; `ENVMAN_NO_TUI=1` does the
same in a terminal.

> Opening the dashboard from plain `envman` needs v0.7.0 or newer. On older versions, run `envman tui`.

```sh
envman                                        # same as envman tui
envman tui                                    # .env.example vs .env; Compare uses every .env* file here
envman tui .env.staging .env.production       # choose the files for the Compare tab
envman tui --remote deploy@vps:/srv/app/.env  # the Check tab compares against your server
```

All five checks are in one screen: **Check**, **Compare**, **Scan**, **Validate** and **Compose**.
Each tab's badge shows its problem count (`✓` when clean, `–` when there's nothing to check).

**Fix values without leaving it**
- Press `e` (or `enter`) on a row to edit that variable right there. The editor opens in the footer with the
  current value; `enter` saves, `esc` cancels. Nothing is written before `enter`.
- Missing variables are added at the end of the file. Existing lines keep their comments, `export` and
  position, CRLF files stay CRLF, and the file is replaced atomically with its permissions kept.
- Values are checked against `.envman.yaml` and `# required` first, so `PORT=abc` is refused with the reason.
- Secret-sounding variables are masked while you type (`ctrl+r` shows them).
- Which file is edited: **Check**, **Validate** and **Compose** write to `.env` (`--env`); **Scan** and
  undocumented compose variables write to `.env.example`. With `--remote` the Check tab is read-only (envman
  never writes to servers), and **Compare** shows several files, so fix those from the Check tab.

**Works while you fix things**
- **Details panel:** the selected variable's value in every file, plus a concrete next step
  ("Add STRIPE_KEY=… to .env"). On wide terminals it sits on the right; on narrow ones it moves to the bottom.
- **Live reload:** save any watched file and the screen updates. Changed rows get a `•` for a few seconds,
  and the header sums it up: `↻ .env changed · ✓ 2 fixed · ✗ 1 new`.
- **Compose passthrough check:** variables passed through from the host (`KEY:` with no value) are flagged
  when your `.env` doesn't set them.

**Safe to screen-share**
- Values that look secret are masked as `•••••••• 28 chars`. That covers secret-sounding names,
  secret-shaped values, and URLs with a password. Press `v` to reveal them.
- Placeholders and harmless values like `PORT=3000` stay visible.

**Polished, not noisy**
- **Loading:** data loads in the background. If a wait takes longer than 120 ms (an SSH fetch, for example),
  a dither skeleton (`░▒▓█`) holds the layout and the status line shows a timer (`2.4s / 10s`).
  When the data lands, rows decode into place in under 0.7 s.
- **Errors explain the next step:** for example "File not found: run from your project root", or
  "Couldn't read the remote env: press `r` to retry".
- **Themes:** light and dark themes are picked from your terminal background.
- **Mouse:** wheel and click work. The layout adapts down to 30×10.

**Keys**

| Key | Action |
|---|---|
| `←` `→` · `tab` · `1`–`5` · click | switch tab |
| `↑` `↓` · `j` `k` · `pgup` `pgdn` · `g` `G` · wheel | move |
| `e` · `enter` | edit the selected variable (local files only; `enter` saves, `esc` cancels) |
| `/` | filter rows (`esc` clears) |
| `o` | hide / show OK rows |
| `v` | reveal / hide secret values |
| `c` | copy the variable name (OSC 52: iTerm2, kitty, WezTerm, Ghostty…) |
| `r` | reload now (and re-fetch the remote env) |
| `?` | help and legend |
| `q` · `ctrl+c` | quit |

**Accessibility and resources**
- Reduced motion: `--no-motion`, `ENVMAN_NO_MOTION=1` or `TERM=dumb` give a static skeleton and no animations.
- `NO_COLOR` is respected.
- Animations pause when the terminal loses focus and stop completely when idle (0% CPU).

The TUI is for people. For scripts and CI, use the commands above, which have stable output and exit codes.

## Use it as a CI/CD gate

Run envman before your deploy step, so the deploy only happens when the server's `.env` has everything the code expects:

```yaml
# .github/workflows/deploy.yml
- name: Check server env is in sync
  run: |
    curl -fsSL https://raw.githubusercontent.com/novskidev/envman/main/install.sh | sh
    envman check --remote "$SERVER:/srv/app/.env" --ci --allow-extra
  env:
    SERVER: ${{ secrets.DEPLOY_TARGET }}   # e.g. deploy@vps.example.com
```

The runner needs an SSH key with read access to the server (for example via `webfactory/ssh-agent`),
and the host in `known_hosts`:

```sh
ssh-keyscan -H vps.example.com >> ~/.ssh/known_hosts
```

**Annotations:** inside GitHub Actions, envman also prints workflow commands, so each problem shows up
on the run summary and on the pull request:

```text
::error file=.env.example,title=envman check::MISSING STRIPE_KEY (in deploy@vps:/srv/app/.env vs .env.example)
```

JSON and Markdown output never contain them. Set `ENVMAN_NO_ANNOTATIONS=1` to turn them off.

More gates:

```sh
envman scan                 # fail if a real secret is in .env.example, or .env is committed
envman validate             # fail on wrong types / missing required vars
envman compose --check      # fail if docker-compose.yml needs a variable .env doesn't set
envman check --json > envman-report.json   # keep a machine-readable artifact
```

## Configuration (`.envman.yaml`)

This file is optional and lives in your project root.

```yaml
rules:
  DATABASE_URL:
    required: true
    type: url
  PORT:
    required: true
    type: port
  DEBUG:
    type: boolean
  LOG_LEVEL:
    pattern: "^(debug|info|warn|error)$"
  APP_ID:
    pattern: "^app_[a-z0-9]{16}$"
```

| Key | Description |
|---|---|
| `required` | the variable must exist and be non-empty |
| `type` | one of the types below |
| `pattern` | a Go regular expression the value must match |

| `type` | Accepts |
|---|---|
| `url` | a URL with scheme and host (`https://…`, `postgres://…`) |
| `port` | an integer from 1 to 65535 |
| `boolean` | `true` `false` `1` `0` `yes` `no` `on` `off` |
| `integer` | a whole number |
| `float` | a decimal number |
| `string` | anything (the default) |

Rules in `.envman.yaml` take precedence over `# required` comments for the same variable.

## How `.env` files are read

| Input | Result |
|---|---|
| `KEY=value` | `value` |
| `export KEY=value` | `value` (the `export` is ignored) |
| `KEY="quoted value"` / `KEY='single'` | the value without the quotes |
| `KEY=value # comment` | `value` (`#` after whitespace starts a comment) |
| `URL=http://host/#anchor` | kept intact (no whitespace before `#`) |
| `KEY="a # b" # note` | `a # b` |
| `KEY=` | empty (reported as `EMPTY`) |
| `# comment`, blank lines, lines without `=` | skipped |
| duplicate keys | the last one wins |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | everything is OK |
| `1` | problems found (missing, empty or extra variables; secrets; rule violations) |
| `2` | usage error or a local file problem |
| `3` | remote (SSH) error |

## Environment variables

| Variable | Effect |
|---|---|
| `ENVMAN_NO_TUI=1` | plain `envman` prints help instead of opening the dashboard |
| `ENVMAN_NO_MOTION=1` | dashboard without animations (same as `--no-motion`; `TERM=dumb` too) |
| `NO_COLOR` | no colors in the dashboard |
| `ENVMAN_NO_ANNOTATIONS=1` | no `::error` / `::warning` lines inside GitHub Actions |
| `SSH_AUTH_SOCK` | ssh-agent used for `--remote` |

`install.sh` reads these:

| Variable | Effect |
|---|---|
| `ENVMAN_INSTALL_DIR` | install directory (default `/usr/local/bin`, else `~/.local/bin`) |
| `ENVMAN_REPO` | GitHub repository to download from (default `novskidev/envman`) |
| `ENVMAN_BASE_URL` | download from a mirror instead of GitHub Releases |
| `ENVMAN_INSECURE_SKIP_VERIFY=1` | install even if `checksums.txt` is missing (not recommended) |

## Security

- **Read-only on servers:** `--remote` only runs `cat <path>` (shell-quoted). envman never writes, syncs or deletes remote files.
- **Host keys are verified by default** against `~/.ssh/known_hosts`, for jump hosts too. Unknown hosts are
  rejected with the `ssh-keyscan` command that fixes it. A host whose key has **changed** gets a warning
  and is never suggested for `ssh-keyscan`. `--insecure-ssh` turns verification off; only use it if you
  understand the risk.
- **SSH authentication:** envman uses `IdentityFile` keys from `~/.ssh/config`, then `~/.ssh/id_ed25519`,
  `id_rsa`, `id_ecdsa` and `id_dsa`, then ssh-agent (`SSH_AUTH_SOCK`). Passphrase-protected keys work
  through ssh-agent.
- **Verified installs:** `install.sh` checks the binary's SHA-256 against the release's `checksums.txt`, and
  every release binary has a build provenance attestation (`gh attestation verify`).
- **No full secrets in output:** `scan` shortens every value it prints, and the TUI masks secret-looking values until you press `v`.
- **No telemetry:** envman makes no network calls except the SSH connections you ask for. `scan` runs the
  local `git` binary to check `.gitignore`.
- **Dependencies** are scanned with `govulncheck` on every CI run.

## Troubleshooting

<details>
<summary><code>knownhosts: key is unknown</code></summary>

The server isn't in your `known_hosts` yet. Check its fingerprint, then add it (use `-p PORT` for a non-standard port):

```sh
ssh-keyscan -H your-vps >> ~/.ssh/known_hosts
```

</details>

<details>
<summary><code>WARNING: host key for … has CHANGED</code></summary>

The server presented a different key than the one in `known_hosts`. This happens when a server is reinstalled,
but it can also mean someone is intercepting the connection. Confirm the new fingerprint with whoever runs
the server, then remove the old entry with the `ssh-keygen -R` command from the message and connect again.

</details>

<details>
<summary><code>no SSH auth method available</code> or <code>unable to authenticate</code></summary>

envman didn't find a usable key. If your key has a passphrase, load it into the agent with `ssh-add ~/.ssh/id_ed25519`
(the error names the locked keys). Also make sure that `ssh user@host cat /path/.env` works with the same user,
and that `IdentityFile` in `~/.ssh/config` points at the right key.

</details>

<details>
<summary>Plain <code>envman</code> prints help instead of opening the dashboard</summary>

The dashboard only opens when both input and output are a terminal, so `envman | less`, scripts and CI get the
help text. Also check that `ENVMAN_NO_TUI` isn't set, and that you're on v0.7.0 or newer
(`envman version`); on older versions, run `envman tui`.

</details>

<details>
<summary><code>envman tui: needs an interactive terminal</code></summary>

The TUI only runs in a real terminal, not when its output is piped or in CI. Use `check`, `compare`, `scan` or `validate` there.

</details>

<details>
<summary>Copy (<code>c</code>) does nothing</summary>

Copying uses OSC 52, which is supported by iTerm2, kitty, WezTerm, Ghostty, Windows Terminal and tmux
(with `set -g set-clipboard on`). macOS Terminal.app doesn't support it.

</details>

<details>
<summary><code>checksum mismatch</code> or <code>checksums.txt is missing</code> from install.sh</summary>

The download didn't match the published checksum, so nothing was installed. Try again; if it keeps
happening, [open an issue](https://github.com/novskidev/envman/issues). Releases before 0.6.0 have no
checksums and install with a warning when you pin them (`sh -s -- 0.5.0`).

</details>

## Roadmap

- [x] Diff, multi-environment compare, remote SSH check, CI gate
- [x] Secret scanner, type/pattern validation, `# required` flagging
- [x] docker-compose inspection, JSON/Markdown reports
- [x] Interactive TUI dashboard
- [ ] `envman push` / `envman pull`: sync variables to a server, with explicit confirmation
- [ ] Telegram notifications for reports
- [x] `~/.ssh/config`, ProxyJump and IPv6 for remote checks
- [x] `compose --check`, git checks in `scan`, remote `compare`, GitHub Actions annotations
- [x] Windows binaries, Homebrew tap, checksums and build provenance

envman checks and syncs. It is not a secret store and doesn't replace Vault or Doppler.
The full product spec is in [PRD.md](PRD.md) (in Indonesian).

## Development

```sh
go test ./...                                # unit, TUI, golden CLI and SSH end-to-end tests
go test -run TestGolden -update .            # after an intentional CLI output change
ENVMAN_BIN=./envman go test -run TestGoldenBinary .   # golden tests against a built binary
go test -race ./...
go vet ./...
go test -fuzz=FuzzParseEnv -fuzztime=30s .   # fuzz targets: FuzzParseEnv, FuzzSplitValue,
                                             # FuzzParseRemoteTarget, FuzzDecoder, FuzzWrap
go build -o envman .
```

## Contributing

1. Fork the repo and create a branch.
2. Keep it boring and stdlib-first. Add a dependency only when it clearly earns its place.
3. Every behavior change ships with a test.
4. Open a PR against `main`. CI must pass: gofmt, build, vet, race tests, staticcheck and govulncheck on Linux,
   plus the tests and an `install.sh` run on Windows and macOS.

Bug reports and feature ideas are welcome in [Issues](https://github.com/novskidev/envman/issues).

## Credits

- The TUI is built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and
  [Lip Gloss](https://github.com/charmbracelet/lipgloss).
- The loading skeleton and decode reveal are adapted from
  [ascii-reveal](https://github.com/quanhoangindex/ascii-reveal) by Quan Hoang (MIT).

## License

MIT. See [LICENSE](LICENSE).
