# ostra — Ostrakon CLI

Terminal client for Ostrakon. Binary `ostra`, code in `cmd/ostra/`, HTTP client in `internal/`.

This is the reference: the code is the source of truth. For a task-oriented walkthrough (curl and ostra side by side), see the [CLI guide](https://docs.ostrakon.dev/guides/cli/).

## Install

> Transition: the CLI was renamed from `bctl` to `ostra`. The release archives ship `ostra` only; a copy still named `bctl` prints a deprecation notice. The config moved from `~/.config/bctl/` to `~/.config/ostra/` (the old files are still read).

### Install script

```bash
curl -fsSL https://raw.githubusercontent.com/ostrakon-app/ostra/main/install.sh | sh
```

Installs the latest release of [ostrakon-app/ostra](https://github.com/ostrakon-app/ostra/releases) into `~/.local/bin` (no sudo) after checking the archive against `SHA256SUMS`. Needs `curl` or `wget`, and `sha256sum` or `shasum`. Linux and macOS, amd64 and arm64.

| Variable | Default | Role |
|----------|---------|------|
| `OSTRA_VERSION` | the latest release | Tag to install, e.g. `v0.7.0` |
| `OSTRA_INSTALL_DIR` | `$HOME/.local/bin` | Target directory |
| `OSTRA_BASE_URL` | `https://github.com/ostrakon-app/ostra/releases` | Root of the releases: `<root>/download/<version>/` holds the archive and `SHA256SUMS`, `<root>/latest/download/VERSION` names the latest tag (mirrors, tests) |

`BCTL_VERSION`, `BCTL_INSTALL_DIR` and `BCTL_BASE_URL` are still read when the `OSTRA_*` one is unset. `ostra update` reads `OSTRA_BASE_URL` too (see below).

The whole script runs inside one function called on its last line: a download cut short never installs anything.

### Manual download and checksum

Archives are `ostra_<version>_<os>_<arch>.tar.gz` (`linux` or `darwin`, `amd64` or `arm64`), next to `SHA256SUMS` and `VERSION`, in each [GitHub release](https://github.com/ostrakon-app/ostra/releases).

```bash
repo=https://github.com/ostrakon-app/ostra/releases
v=$(curl -fsSL "$repo/latest/download/VERSION") os=linux arch=amd64
curl -fsSLO "$repo/download/$v/ostra_${v}_${os}_${arch}.tar.gz"
curl -fsSLO "$repo/download/$v/SHA256SUMS"
f="ostra_${v}_${os}_${arch}.tar.gz"
grep " $f\$" SHA256SUMS | sha256sum -c -         # macOS: ... | shasum -a 256 -c -
tar -xzf "ostra_${v}_${os}_${arch}.tar.gz" ostra
install -m 755 ostra ~/.local/bin/ostra
```

The `grep` keeps only the line of the archive you downloaded: `SHA256SUMS` lists all four, and `shasum` (macOS) has no `--ignore-missing`. `SHA256SUMS` comes from the same release as the archives: it catches a corrupted download, not a compromised release.

### `go install`

```bash
go install github.com/ostrakon-app/ostra/cmd/ostra@latest      # or @vX.Y.Z
```

Produces `ostra` without version injection (`ostra version` falls back to the Go build info).

### Build from source

```bash
make build-cli    # -> bin/ostra
# manual equivalent
go build -o bin/ostra ./cmd/ostra
```

`build-cli` injects `main.Version` (`git describe --tags --always --dirty`), `main.Commit` and `main.BuildDate` through `-ldflags`. Without ldflags, `ostra version` falls back to the Go build info.

### Shell completion

`ostra completion` is the cobra built-in. Each subcommand prints its own loading instructions with `--help`.

```bash
# bash (needs the bash-completion package)
source <(ostra completion bash)                                  # current session
ostra completion bash > /etc/bash_completion.d/ostra              # Linux, every session
ostra completion bash > "$(brew --prefix)/etc/bash_completion.d/ostra"   # macOS

# zsh
echo "autoload -U compinit; compinit" >> ~/.zshrc               # once, if completion is not enabled yet
source <(ostra completion zsh)                                   # current session
ostra completion zsh > "${fpath[1]}/_ostra"                       # every session

# fish
ostra completion fish | source                                   # current session
ostra completion fish > ~/.config/fish/completions/ostra.fish     # every session
```

`--no-descriptions` drops the descriptions from the generated script. `ostra completion powershell` also exists.

## Updating

```bash
ostra update            # install the latest release, prints vOLD -> vNEW
ostra update --check    # only report; exit 10 when an update exists
```

`update` reads `<base>/latest/download/VERSION`, compares it with the running version (numerically: `v0.10.0` is newer than `v0.9.0`) and, when the latest release is newer, downloads the archive for the current OS and architecture plus `SHA256SUMS`. The archive is checked against `SHA256SUMS` before anything is extracted, then only the `ostra` entry is written to a temporary file next to the binary and renamed over it (atomic). The downloaded binary is never run. Already up to date, or the latest release being older than yours: it says so, exits 0 and changes nothing (no downgrade). Nothing runs in the background and no other command checks for updates.

| Flag | Default | Description |
|------|---------|-------------|
| `--check` | `false` | Report only. Exit 0 up to date, 10 update available, 1 or 7 error |
| `--version` | n/a | Install this version. It must be the latest release, anything else is refused (another version: `install.sh` with `OSTRA_VERSION`, or `go install`) |
| `--force` | `false` | Update a dev build; reinstall the served version even when it is not newer |

- **Base URL.** `OSTRA_BASE_URL` (default `https://github.com/ostrakon-app/ostra/releases`, same as `install.sh`): the root of the downloads, a trailing slash is fine. It does not depend on `--endpoint` or `OSTRA_ENDPOINT`, and there is no config key. `--timeout` and `--connect-timeout` apply (the archive gets at least two minutes). No API key or token is read or sent: `update` works with no config at all.
- **Dev builds.** A release build is exactly `vMAJOR.MINOR.PATCH`. A build with version `dev`, empty, `git describe` output (`v0.7.0-3-gabcdef-dirty`) or a Go pseudo-version refuses to update unless `--force`.
- **What is replaced.** The real file behind `os.Executable()` (symlinks resolved), keeping its mode.
- **Unwritable location.** When the directory of the binary refuses a new file (system path, package manager), nothing is downloaded or modified and the error says to re-run the install script (`curl -fsSL https://raw.githubusercontent.com/ostrakon-app/ostra/main/install.sh | sh`) or to use `sudo` / your package manager.
- **Safety.** A checksum mismatch, a missing `SHA256SUMS` entry, a truncated download or a corrupt archive leaves the current binary as it was. Every download is size-capped.
- `-o json` prints `current`, `latest`, `update_available` and `updated`; `--quiet` prints nothing (use the exit code).

[`install.sh`](#install-script) is the alternative: it installs into any directory and works without an existing `ostra`.

## Endpoint

`ostra` has no default API endpoint: set it once with `ostra config set endpoint https://host/api/v1`, or pass `--endpoint` / `OSTRA_ENDPOINT` per call. A command that sends a request fails with exit 1 and `no_endpoint` when none is set. `version`, `help`, `completion`, `config`, `update` and `logout` (without `--all`) work without one, and `events send --hook` stays silent (exit 0, the failure goes to the failure log).

## Auth

Accounts authenticate with a username or email and a password (JWT sessions). Scripts and agents use an API key.

### Human flow (password to JWT)

```bash
ostra register                                   # POST /auth/register -> creates account and stores tokens
ostra login [--identifier <user-or-email>]       # POST /auth/login -> stores the tokens
ostra logout                                     # removes the local tokens
ostra logout --all                               # POST /auth/logout-all, then removes the local tokens
```

- `ostra logout --all` needs a login session (JWT): with an API key it fails locally, run `ostra login` first.
- `ostra register` prompts for username, email and a masked password (with confirmation on a TTY), and stores the returned tokens immediately. For scripts, pass `--username`, `--email` and `--password-stdin`.
- `ostra login` prompts for username or email (unless `--identifier` is passed) and a masked password. For scripts, pass `--identifier` and `--password-stdin`. Passwords are never accepted as CLI flags.
- Tokens are written to `~/.config/ostra/auth.json` (`0600`): `access_token`, `refresh_token`, `expires_in`, `saved_at`.
- **Automatic refresh.** When the stored access token is expired (30 s margin) and a refresh token is stored, the next command first calls `POST /auth/refresh`, saves the new tokens to `auth.json`, then runs. If the refresh fails, the original request goes out as is and the server answers 401 (exit 2): run `ostra login` again. API-key auth is never refreshed.
- **JWT-only commands are checked locally.** `ostra auth password`, `ostra hook setup`, every `ostra api-keys` command and every `ostra panes` command fail before any request when the resolved auth is an API key (exit 3). The message starts with `this command requires JWT auth` and tells you to run `ostra login`, except for `panes` (`panes require a login session (ostra auth login), API keys are not accepted`) and `hook setup`. `hook setup` also fails before any request with no session at all (exit 2), with the same message in both cases: `hook setup needs a login session to create the hook's API key: run `ostra login`, ...`.

### SSO flow (accounts without a password)

```bash
ostra login --sso                      # loopback: opens the browser, the API relays the result to 127.0.0.1
ostra login --sso --provider keycloak  # pick the provider (needed when the server has several)
ostra login --sso --no-browser         # print the URL, do not try to open a browser
ostra login --sso --device             # device grant: approve from any browser, no local browser needed
```

Both flows end with the same session as the password login (stored in `auth.json`). They need an API v0.11.0 or newer; on an older one `ostra` exits 1 with `api_too_old`.

- **Loopback** (`--sso`). `ostra` lists the providers (`GET /auth/oidc/providers`): one provider is used as is, with several you pass `--provider` or, on a terminal, choose from a list. It listens on `127.0.0.1` (or `[::1]`) on a free port, prints the sign-in URL (always) and opens it in the browser, with PKCE (S256) and a random `state` that is checked on return. After the provider login the browser shows a confirmation page, then returns to `ostra`, which trades the one-time code for the session (`POST /auth/cli/token`). Only one valid callback is accepted, and `ostra` gives up after 5 minutes (exit 7).
- **Device** (`--sso --device`). `ostra` asks for a code (`POST /auth/device/code`) and prints a page and a code such as `WDJB-MJHT`. Open the page in any browser, sign in, paste the code and approve. `ostra` polls `POST /auth/device/token` at the interval the API gives and slows down by 5 s when asked. The page link carries no code: approve only a request you started yourself. `--provider` is not used here, the provider is chosen in the web app.
- `--device`, `--provider` and `--no-browser` need `--sso`, and `--sso` cannot be combined with `--identifier` or `--password-stdin`.
- Exit codes: 0 logged in, 3 the login was cancelled or denied (`access_denied`), 7 timeout of the loopback wait, 1 any other failure (`expired_token`, `invalid_grant`, `no_provider`, `provider_required`, `api_too_old`), 4 `device_flow_disabled` (the server has no public base URL for the device flow).
- The sign-in URL, the device page and the user code go to stderr and are always printed, even with `-q`: they are the interaction. The progress lines go to stderr too and `-q` silences them, as it does `Logged in successfully.` (stdout). Control characters in text the server sends are stripped before printing.

Every request carries `User-Agent: ostra/<version> (<OS>; <arch>)`; the web app shows such sessions as "ostra CLI".

### Agent flow (API key)

```bash
export OSTRA_API_KEY=sk_...
ostra triggers list
```

Key resolution, first match wins:

1. `--api-key <key>`
2. `--api-key-file <path>`
3. env `OSTRA_API_KEY`
4. `api_key_file` of the config file (or env `OSTRA_API_KEY_FILE`, which overrides it)
5. `api_key` written by hand in the config file
6. JWT tokens from `~/.config/ostra/auth.json`

Header sent: `X-API-Key: <key>` for an API key, `Authorization: Bearer <token>` for a JWT. Prefer `--api-key-file` or the env over `--api-key`: argv is visible to other users of the machine. Key files may end with whitespace; an empty file is an error.

### `ostra auth status`

Prints account ID, username and email (when set), plan, auth method (`jwt`, `api-key` or `none`), its source, token expiry and plan limits (RPM, max triggers, retention). JSON with `--output json` (`method` and `source` fields).

The method and source come from the same resolution as the requests (see the order above). Source for an API key: `flag` (`--api-key`), `file` (`--api-key-file`), `env` (`OSTRA_API_KEY` or `OSTRA_API_KEY_FILE`) or `config` (`api_key_file` or `api_key` in the config file). For JWT it is `login` (stored tokens); `none` has an empty source.

### `ostra auth password`

```bash
ostra auth password            # POST /auth/password -> changes password (prompts masked)
```

Prompts for the current password and the new password (with confirmation on a TTY), or reads two lines from stdin with `--password-stdin`. Revokes all refresh tokens and signs out other sessions. JWT auth required.

## Global flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--output` | `-o` | auto | `json`, `table` or `csv` |
| `--api-key` | — | — | API key (wins over everything else) |
| `--api-key-file` | — | — | File holding the key |
| `--endpoint` | none | none (required) | API base URL, e.g. `https://host/api/v1` |
| `--timeout` | — | `10s` | Total request timeout (`0` = none). Timeout gives exit 7 |
| `--connect-timeout` | — | `5s` | TCP dial + TLS handshake timeout (`0` = none) |
| `--quiet` | `-q` | `false` | Minimal output (see below) |

Durations use Go syntax (`500ms`, `3s`, `1m`). A negative value is rejected.

## Output

### Format resolution

Order: `--output`, then `output` from the config file or `OSTRA_OUTPUT`, then TTY detection.

- stdout is a terminal: `table`
- stdout is a pipe or a file: `json`

An unknown `--output` value is not rejected: commands that render tables print the table, the others print their usual text. `csv` is different: see below.

### CSV

CSV exists for tabular commands only: `triggers list`, `triggers metadata`, `events list`, `events stats`, `groups list`, `groups triggers`, `groups stats`, `tenants list`, `tenants members list`, `tenants invitations list`, `panes list`, `api-keys list`, `account usage`, `config list`.

Any other command fails with `csv output is not supported for this command` (exit 1) instead of silently printing a table. This applies whether csv comes from `--output`, the config file or `OSTRA_OUTPUT`.

### JSON envelope

Object:

```json
{ "data": { "...": "..." } }
```

Paginated list:

```json
{
  "data": [ "..." ],
  "cursor": { "next": "2024-01-15T10:29:00Z", "has_more": true }
}
```

Error (stderr, when stdout is not a terminal or `-o json`):

```json
{ "error": { "code": "forbidden", "message": "trigger not found" } }
```

On a terminal the error is `Error: <message>`.

With `--quiet` the `data` envelope is dropped: objects and lists are written bare.

### Effect of `--quiet`

| Command | Output |
|---------|--------|
| `register` | the account ID only |
| `triggers create`, `groups create`, `tenants create`, `panes create` | the created ID only |
| `tenants invitations create` | the invitation token only |
| `api-keys create` | the key only |
| `version` | the version only |
| `login`, `logout`, `auth password`, `events send`, `delete`, `revoke`, `leave`, `remove`, `accept`, `set-role` | nothing |
| list commands (json) | bare JSON array, no envelope |

### Exit codes

| Code | Meaning |
|------|---------|
| 0 | Success (HTTP 2xx) |
| 1 | General error: HTTP 400 or 5xx, local error (bad flag, unreadable file, network, csv unsupported) |
| 2 | Authentication (HTTP 401) |
| 3 | Forbidden (HTTP 403, or a JWT-only command run with an API key) |
| 4 | Not found (HTTP 404) |
| 5 | Conflict (HTTP 409) |
| 6 | Rate limited (HTTP 429) |
| 7 | Timeout (`--timeout` or `--connect-timeout` exceeded) |
| 10 | `update --check` only: an update is available (not an error) |

`events send --hook` exits 0 whatever happens, unless `--strict` is also set (see below).

## Commands

`triggers create`, `groups create` and `tenants create` take the name as an optional positional argument (`ostra groups create Work --color ... --icon ...`). `--name` still works. Giving both with different values fails locally before any request; giving neither keeps the usual `required flag(s) "name" not set` error.

### Accounts

| Command | Route | Description |
|---------|-------|-------------|
| `ostra register [--username <u>] [--email <e>] [--password-stdin]` | `POST /auth/register` | Creates an account and stores tokens |
| `ostra login [--identifier <user-or-email>] [--password-stdin]` | `POST /auth/login` | Password login, stores the tokens |
| `ostra login --sso [--provider <id>] [--no-browser]` | `GET /auth/oidc/providers`, `POST /auth/cli/token` | SSO login through the browser (loopback), stores the tokens |
| `ostra login --sso --device [--no-browser]` | `POST /auth/device/code`, `POST /auth/device/token` | SSO login approved from any browser with a code |
| `ostra logout [--all]` | `POST /auth/logout-all` (with `--all`) | Removes the local tokens |
| `ostra auth status` | `GET /auth/me` | Account, username, email, plan, auth method and source, expiry, limits |
| `ostra auth password [--password-stdin]` | `POST /auth/password` | Changes account password (JWT only) |
| `ostra account me` | `GET /auth/me` | ID, username, email, name (when set), plan, RPM, max triggers, retention, creation date |
| `ostra account usage` | `GET /account/usage` | Triggers, events, RPM (current / max) |
| `ostra account set-name <name>` / `--clear` | `PATCH /auth/me` | Sets or clears the display name shown to tenant members (JWT only) |

### Triggers

| Command | Route | Flags |
|---------|-------|-------|
| `ostra triggers list` | `GET /triggers` | — |
| `ostra triggers get <trigger-or-alias>` | `GET /triggers/:id` | — |
| `ostra triggers create [name]` | `POST /triggers` | the name, as the argument or `--name` (required), `--color`, `--description`, `--tags a,b` |
| `ostra triggers update <trigger-or-alias>` | `PATCH /triggers/:id` | `--name`, `--color`, `--description`, `--tags`, `--group <id>` |
| `ostra triggers delete <trigger-or-alias>` | `DELETE /triggers/:id` | `--force` (skip confirmation) |
| `ostra triggers metadata <trigger-or-alias>` | `GET /triggers/:id/metadata` | — |

- `list` (table): ID truncated to 8 characters, Name, Events, Group.
- A trigger joins a group with `triggers update --group <id>` (sent as `group_id`), not at create time.
- `delete` asks for confirmation only when stdout is a terminal; `--force` skips it.
- `update` needs at least one flag.
- **Someone else's public trigger.** On an ostrakon 0.13.0 or later server, a caller who reads a trigger only because it is public (not its owner, a tenant member or a grantee) gets no `account_id`, `owner_id`, `group_id` nor `public_quota` from `get`, and no `field_stats` from `metadata`: the JSON output leaves those keys out. An older server still sends them. `field_stats` is also absent for a grantee without the `stats` right (the owner fields stay visible to any grantee).

### Events

| Command | Route | Flags |
|---------|-------|-------|
| `ostra events send <trigger-or-alias>` | `POST /triggers/:id/events` | `--meta k=v`, `--meta-str k=v`, `--meta-json <json\|->`, `--aliases-file`, `--hook` and its flags |
| `ostra events send <trigger-or-alias> --batch <file\|->` | `POST /triggers/:id/events/batch` | `--batch <file>` (`-` = stdin) |
| `ostra events list <trigger-or-alias>` | `GET /triggers/:id/events` | `--from`, `--to`, `--filter <json>`, `--sort asc\|desc`, `--limit <n>`, `--cursor <ts>` |
| `ostra events stats <trigger-or-alias>` | `GET /triggers/:id/stats` | `--from`, `--to`, `--interval <dur>`, `--filter <json>`, `--measure count\|sum:<key>` |
| `ostra events stream [trigger-or-alias]` | `GET /events/stream[/:id]` | `--json`, `--events` |

The key used to send events needs the `trigger:hit:<id>` scope (or `trigger:hit:*`); reading events (and streaming one trigger) needs `trigger:stats:<id>`; streaming all triggers needs `trigger:stats:*`.

#### Metadata

- `--meta k=v` is repeatable (commas stay in the value). A value that is valid JSON (number, `true`, `null`, object, array) is sent typed; anything else is a string. `--meta duration_ms=1840` sends the number 1840, `--meta ok=true` the boolean.
- `--meta-str k=v` forces a string: `--meta-str version=1.0` sends `"1.0"`, where `--meta version=1.0` would send the number 1.
- `--meta-json '{...}'` supplies a whole object; `--meta-json -` reads it from stdin. The input must be a JSON object. Keys from `--meta` and `--meta-str` win over `--meta-json`.
- `--meta-json -` and `--batch -` cannot both read stdin.
- With no metadata at all the body is `{}`.

```bash
ostra events send "$TRIGGER" --meta source=deploy --meta duration_ms=1840 --meta ok=true
echo '{"source":"cron","n":3}' | ostra events send "$TRIGGER" --meta-json - --meta-str host=box
```

#### Aliases

The trigger argument of `events send`, `events stream`, `events list`, `events stats` and `triggers get|update|delete|metadata` is a UUID (used as is) or a slug resolved from:

1. `--aliases-file <path>` (or `aliases_file` in the config): an object `{slug: uuid}`, JSON or YAML. It wins over the config file aliases. The flag exists on `events send` only; the other commands read `aliases_file` and the config aliases.
2. the `aliases` map of the config file, managed with `ostra config set alias.<slug> <uuid>` and `ostra config unset alias.<slug>`.

An unknown slug fails before any network call. A slug cannot look like a UUID, and its target must be a UUID.

#### Hook mode (`--hook`)

For fire-and-forget senders (a git hook, a shell function, a cron job): silent, always exit 0, sent in the background so the calling program is never slowed down.

- Failures (non-2xx, timeout, unknown alias, bad input, even an unknown flag) are appended to `$XDG_STATE_HOME/ostra/failed.log` (default `~/.local/state/ostra/failed.log`, `0600`) and the log is capped to its last 200 lines. One line per failure: `<RFC3339 UTC> trigger=<id-or-alias> error=<message>`.
- Flags: `--fail-log <path>`, `--fail-log-max-lines <n>` (`0` = no cap). Config keys `fail_log`, `fail_log_max_lines`.
- Metadata `host` (hostname) and `ts` (RFC3339 UTC) are added unless you provide them.
- A body above 4096 bytes (`--max-body <n>`, config `max_body_bytes`; `0` = no cap) is replaced by `{"truncated": true, "original_bytes": <n>, "host": ..., "ts": ...}`.
- `--sync`: same semantics, in the foreground. `--strict`: foreground with real exit codes (failures are still logged). `--sync` and `--strict` require `--hook`. `--hook` does not accept `--batch`.
- Mechanism: the parent validates, resolves the alias and builds the body, then starts `ostra` again (hidden `--payload-stdin` flag) in a new session with the body on a pipe, and returns right away (a few milliseconds). `--api-key` reaches the child through its environment, never through argv. `--endpoint`, `--api-key-file`, `--timeout`, `--connect-timeout` and the log flags are forwarded.

```bash
ostra events send pc-hit --hook --meta-str cmd="$cmd" --meta exit=$?
echo '{"k":"v"}' | ostra events send pc-hit --meta-json - --hook --strict
```

#### Streaming (`events stream`)

`ostra events stream [trigger-or-alias]` follows events live over SSE.

- No argument: `GET /events/stream`, every trigger the key can read stats on (needs `trigger:stats:*`). With an argument: `GET /events/stream/:id` (needs `trigger:stats:<id>`). Aliases resolve as in `events send`.
- Auth: the same JWT or API key as the other commands, sent as headers (`Authorization` / `X-API-Key`), never in the URL. An expired JWT is refreshed before each connection.
- Human output: `<time>  <trigger name>  <k=v ...>`, metadata sorted and cut at 100 characters; a batch ingest is one `batch of <n> events` line. The trigger name comes from `GET /triggers/:id`, once per trigger (falls back to the argument or the first 8 characters of the ID).
- `--json` or `--output json` (the default when stdout is piped): one JSON object per line (NDJSON), the SSE `data` of the `event` frames as sent (`type` is `event` or `batch_event`). `--output csv` is refused.
- `--events`: per-event stream (`?mode=events`) for debugging hooks and integrations, like `tail -f`. One line per event (`<time>  <trigger>  <k=v ...>`); with `--json`, the full event (`id`, `trigger_id`, `event_time`, `metadata`, `source`) as NDJSON. The server caps it per connection (`sse.event_stream_max_rate`, 100 events/s by default): above the cap events are dropped and `server dropped <n> events` goes to stderr (`-q` silences it); a connection that stays over the cap is closed and the client reconnects. Events sent in the instant you connect can be missed. Without `--events` the stream stays aggregated.
- `connected` and `dropped` frames, heartbeats and comments are never printed as lines.
- Reconnect: on a network drop, a server restart, HTTP 429 or 5xx, the delay doubles from 1 s to 30 s (reset after a connection that held 10 s). Notices go to stderr (`-q` silences them).
- Last-Event-ID: the client sends it when the server has sent an `id:` (per-event streams do), but the Ostrakon SSE handler ignores the header. Events emitted while disconnected are lost, not replayed.
- Exit codes: Ctrl+C or SIGTERM exits 0; 401 exits 2 and 403 exits 3 with the server message, without retrying; other 4xx are not retried either. `--timeout` does not bound the stream (`--connect-timeout` still applies to each connection).
- Limit: the connection cap per user is enforced server-side (503, retried).

```bash
ostra events stream pc-hit
ostra events stream --json | jq -r 'select(.type == "event") | .metadata'
ostra events stream pc-hit --events --json | jq -c '{id, metadata}'
```

#### Reading

- Times: relative (`now-1h`, `now-7d`) or absolute (RFC3339).
- `list` (table): Time, Metadata (cut at 60 characters); when `has_more`, prints `--cursor <next>`.
- **Someone else's public trigger: last 30 days only.** On an ostrakon 0.13.0 or later server, a caller who reads a trigger only because it is public gets, from `events list`, the events of the 30 days before now: an older `--from` (and an older `--cursor` with `--sort asc`) is moved to that bound without an error, and a window that ends before it is an empty list. The same limit applies to the API's exports, facets and breakdowns (ostra has no command for them). Your own triggers, those of your tenants and those shared with you with the `stats` right are not affected.
- `stats` (table): Trigger, Period, Total, then Time / Count buckets.

Batch file:

```json
{
  "events": [
    { "metadata": { "source": "cli", "user_id": "abc" } },
    { "metadata": { "source": "cli", "user_id": "def" } }
  ]
}
```

Batch output: `Accepted <n>/<total> events` (or JSON with `--output json`).

### Groups

| Command | Route | Flags |
|---------|-------|-------|
| `ostra groups list` | `GET /groups` | — |
| `ostra groups get <id>` | `GET /groups/:id` | — |
| `ostra groups create [name]` | `POST /groups` | the name (argument or `--name`), `--color`, `--icon` (all required) |
| `ostra groups update <id>` | `PATCH /groups/:id` | `--name`, `--color`, `--icon` |
| `ostra groups delete <id>` | `DELETE /groups/:id` | `--force` |
| `ostra groups triggers <id>` | `GET /groups/:id/triggers` | — |
| `ostra groups stats <id>` | `GET /groups/:id/stats` | `--from`, `--to`, `--interval <dur>` |

- `list` (table): ID (8 chars), Name, Color, Icon, Triggers, Events.
- `groups update` needs at least one flag.

### Tenants

Routes under `/tenants`, JWT or API key (each route checks its scope or the role in the tenant). Tenant, member and invitation IDs are printed in full, so they can be pasted into the next command.

| Command | Route | Flags |
|---------|-------|-------|
| `ostra tenants list` | `GET /tenants` | — |
| `ostra tenants get <id>` | `GET /tenants/:id` | — |
| `ostra tenants create [name]` | `POST /tenants` | the name, as the argument or `--name` (required), `--slug`, `--description`, `--color` |
| `ostra tenants update <id>` | `PATCH /tenants/:id` | `--name`, `--description`, `--color` |
| `ostra tenants delete <id>` | `DELETE /tenants/:id` | `--yes` / `-y` (skip confirmation), `--transfer-triggers` |
| `ostra tenants leave <tenant>` | `POST /tenants/:id/leave` | — |
| `ostra tenants members list <tenant>` | `GET /tenants/:id/members` | — |
| `ostra tenants members set-role <tenant> <member> <role>` | `PATCH /tenants/:id/members/:mid` | — |
| `ostra tenants members remove <tenant> <member>` | `DELETE /tenants/:id/members/:mid` | — |
| `ostra tenants invitations list <tenant>` | `GET /tenants/:id/invitations` | — |
| `ostra tenants invitations create <tenant>` | `POST /tenants/:id/invitations` | `--role` (admin, member, viewer; default member), `--expires-in <hours>` (default 168) |
| `ostra tenants invitations revoke <tenant> <invitation>` | `DELETE /tenants/:id/invitations/:iid` | — |
| `ostra tenants invitations show <token>` | `GET /tenants/invitations/:token` | — |
| `ostra tenants invitations accept <token>` | `POST /tenants/invitations/:token/accept` | — |

- `<member>` is the **member ID** (first column of `members list`), not the account ID. Roles are `admin`, `member`, `viewer`; the owner cannot be changed, removed or leave.
- `delete` is owner-only and always asks `[y/N]` on stdin unless `--yes` is given (an unanswered prompt cancels, exit 0, nothing is sent). Without `--transfer-triggers` the tenant's triggers are deleted with their events; with it they move to your personal account (409 `trigger_name_conflict` if a name is already taken there).
- Flag naming: `tenants delete` skips its confirmation with `--yes` / `-y`, while `triggers delete` and `groups delete` use `--force`. The two names are not interchangeable, mind it in scripts.
- `update` needs at least one flag. `--description ""` and `--color ""` clear the value (sent as an empty string, the API cannot tell a JSON `null` from an absent field there). An empty `--name` fails locally.
- `invitations create` prints the token, the in-app link path (`/#/invitations/<token>`) and the accept command. The token is only shown at creation; `list` shows a preview, the expiry and a status (`pending`, `used`, `expired`).
- `invitations show` previews the tenant, the role and the expiry before accepting.
- A token can start with `-`: pass it to `show` and `accept` as is. It has to be complete: a truncated one is read as a flag.
- A 403 (missing scope, insufficient role) prints the API message and exits 3.

### Panes

Explore panes (saved charts of a trigger or a group). The routes are **JWT-only**: with an API key every `panes` command fails locally before any request, exit 3, `panes require a login session (ostra auth login), API keys are not accepted`.

| Command | Route | Flags |
|---------|-------|-------|
| `ostra panes list` | `GET /panes` | — |
| `ostra panes list --trigger <id>` | `GET /triggers/:id/panes` | — |
| `ostra panes list --group <id>` | `GET /groups/:id/panes` | — |
| `ostra panes create` | `POST /panes` | `--trigger <id>` or `--group <id>` (exactly one), `--name`, `--viz`, `--dimension`, `--interval` (required), `--cross`, `--range`, `--filters '<json>'` |
| `ostra panes update <id>` | `PATCH /panes/:id` | `--name`, `--width half\|full`, `--public[=true\|false]`, `--viz`, `--dimension`, `--cross`, `--range`, `--interval`, `--filters` |
| `ostra panes delete <id>` | `DELETE /panes/:id` | — |

- `list` (table) ends with a `<n> pane(s)` line; `--trigger` and `--group` are mutually exclusive.
- Config flags map onto the pane `config` (`viz`, `dimension`, `cross`, `range`, `interval`, `filters`); `--filters` takes a JSON object; `{}` and `null` both clear the filters (the API reads `"filters":null` as no filters). `viz`: `heatmap`, `punchcard`, `map`, `bars`, `donut`, `cols`, `line`, `table`, `stack`. `interval`: `1m`, `5m`, `30m`, `1h`, `6h`, `1d`. `range`: `1h`, `6h`, `24h`, `7d`, `30d`, or empty to follow the page.
- The API replaces the whole config on update: when a config flag is passed, `update` first reads the pane (`GET /panes`) and sends its config back with your changes, so unchanged fields stay. `--cross ""` clears the cross dimension.
- `--public` is sent only when passed (`--public` and `--public=true` send `true`, `--public=false` sends `false`). **Making a pane public publishes its name and its whole config, filter values included, to anyone, without login.** Check the filters before you do it. It needs the manage right on the trigger (otherwise exit 3, `changing a pane's public flag needs the manage right on its trigger`) and a pane of a trigger (a group pane is refused, exit 1). A config that reads a server-generated key (a `_` key, or `@country`) is refused (exit 1) when it is the axis, the cross axis, the measure or any filter key; the one exception is a map pane, which may use `@country` as its axis or cross axis. `--public=false` always works for the pane's owner. On an ostrakon 0.13.0 or later server, an account that does not own the pane but can manage its trigger may also take it down with `--public=false` and no other flag (anything else on another account's pane is not found, exit 4); a public pane whose owner lost the manage right is no longer shown to visitors; and the default panes of a trigger or group are only created for an account with the manage right, so `panes list --trigger` or `--group` can be empty for other readers. Once a pane is public, any update of it (name, width, config) rechecks the manage right. A 403 on any `panes update` that does not set `--public` (or sets it to `false`) keeps the server message and appends a hint: if the pane is public, changing it needs the manage right on its trigger, and `--public=false` always works (exit 3).
- `list` shows a `Public` column (table and CSV) and a `public` field (JSON); the update response in JSON carries it too.
- Reordering panes (`PUT .../panes/order`) is not in ostra.

### API keys

All three commands need JWT auth (`ostra login`).

| Command | Route | Flags |
|---------|-------|-------|
| `ostra api-keys list` | `GET /keys` | — |
| `ostra api-keys create` | `POST /keys` | `--name`, `--scopes` (both required) |
| `ostra api-keys revoke <id>` | `DELETE /keys/:id` | — |

- Scopes are comma-separated, API format (`trigger:hit:*,trigger:stats:*`).
- `create` prints the key once; `--quiet` prints only the key.

### Config

| Command | Description |
|---------|-------------|
| `ostra config set <key> <value>` | Writes a value (see keys below) |
| `ostra config unset <key>` | Removes an alias, or resets a key to its default |
| `ostra config get <key>` | Reads a value (raw output, ignores `--output`) |
| `ostra config list` | Prints the whole config (table, JSON or CSV) |

`set` and `unset` edit the file only: env vars and flags do not leak into it. `get` and `list` show the effective values (env and flags applied).

### Hooks

| Command | Description |
|---------|-------------|
| `ostra hook setup <agent>` | Create what the hook needs (JWT only): `--group`, `--dry-run`, see [Setup](#setup) |
| `ostra hook <agent> <event>` | Telemetry hook of a coding agent, see [Hooks for coding agents](#hooks-for-coding-agents) |

### Version

```bash
ostra version                  # version only (terminal)
ostra version --output json    # {"data": {"version": "...", "commit": "...", "build_date": "..."}}
ostra version --quiet          # version only
```

The version comes from `main.Version` (set at build with `-ldflags`, `dev` otherwise). When it is `dev`, the module version and `vcs.revision` / `vcs.time` of the Go build info fill in; `unknown` if nothing is available.

### Completion

`ostra completion bash|zsh|fish|powershell`, see [Shell completion](#shell-completion).

## Hooks for coding agents

`ostra hook <agent> <event>` is the telemetry command a coding agent calls from its hooks. It reads the hook JSON on stdin and sends one Ostrakon event. The agent supported today is `codex` (payloads checked against Codex CLI 0.179.0).

```bash
ostra hook codex Stop < payload.json
```

`ostra hook <agent> <event>` always exits 0, whatever it gets (unknown agent or event, bad flag, empty or malformed JSON), and prints nothing, except one `{"systemMessage": "..."}` at `SessionStart` when something is wrong with the setup. Sends run in a detached process. The hook reads the first JSON value of stdin, without waiting for the pipe to close; a payload over 8 MiB is ignored. The global flags (`--endpoint`, `--api-key`, ...) do not apply.

The hook never holds its agent back. It waits at most 0.9 s for stdin, 0.9 s for the lock of its token counters and 0.1 s for the lock of the failure log, then gives up: a payload that is not complete in time is ignored, a failure that cannot be written is lost, and an event that finds the counter file locked is counted later (see below). The one network request of the hook process, at `SessionStart`, only gets what is left of 2.2 s since the hook started, connection included, so that every hook call ends under 2.5 s. With less than 0.5 s left it is skipped without a warning, and a later session checks.

Each hook writes what its event means to the counters (ids, token counts and the metadata to send) to a spool file before it waits for the lock, and whoever gets the lock counts the spooled events of that session, oldest first. A hook that does not get it starts a detached process that waits up to 30 s in its place; one such process runs per agent. The events that need no counter are sent at once, the turn and subagent ends once counted, so later. What is still spooled when that process gives up (it says so in the failure log) is counted by the next event of its session or by the process a later session start runs, and is dropped, also logged, after a day.

### Setup

```bash
ostra login
ostra hook setup codex
```

This does everything `ostra hook codex <event>` needs, except installing the hooks in Codex:

- finds the triggers of the agent (by slug, then name) and creates the missing ones;
- finds or creates the group (`Codex` by default) and attaches the triggers that have no group. A trigger in another group is reported, never moved;
- keeps the configured API key when it works and has the scopes; else creates one named `ostra hook codex (<host>)` with `trigger:read:*`, `trigger:create:*` and `trigger:hit:*`, stored in `~/.config/ostra/hook-codex-<server>.key` (`0600`, one file per server, `<server>` being 8 hex digits of its URL). The key is never printed. A replaced key is not revoked: setup prints the command that does it;
- sets `agents.codex` in `hooks.json` (`api_url` and `api_key_file` together, `group` with `--group`) and keeps everything else. The file is rewritten with sorted keys;
- fills the trigger cache of the hook.

| Flag | Effect |
|------|--------|
| `--group <name>` | Group of the triggers, `""` for none. Remembered in `hooks.json` |
| `--dry-run` | Only reads, and says what would be done |

Running it again changes nothing. One setup runs at a time: a second one stops before any request and says that another is running (not on Windows). It needs a login session: with none, or with an API key in use, it fails before any request. The endpoint must end with `/api/v1`. Nothing is created when a list cannot be read in full, or when the current key cannot be tested (network or server error). Only `hook-codex.key` and `hook-codex-<server>.key` of the ostra config directory are written: a key in another file, a symlink or a directory that does not work is reported. A key file named for a server that links to the key file of another server is not read, so its key is not sent: remove the link. If a new key cannot be stored, or `hooks.json` cannot be written, the new key is revoked, except when `hooks.json` already names its file: the hook reads it there, so it is kept. When the creation of the key times out or a gateway fails (502, 504), the key may exist: check `ostra api-keys list`. The `ostra` commands setup advises carry `--endpoint` when its server is not the one your config and environment name.

#### The key and its server

A hook key is bound to the server it was made for. Setup records that server as `api_url`, so changing ostra's own `endpoint` (`config set`, `OSTRA_ENDPOINT`) does not redirect the hook, and setup never sends the key to another server, `--dry-run` included.

To move the hook to another server, log in there and name it:

```bash
ostra login --endpoint https://other.example/api/v1
ostra hook setup codex --endpoint https://other.example/api/v1
```

`hooks.json` changes URL and key file in one write, once the new key is stored: when the move fails, or is interrupted, the hook keeps its previous server and key. The previous key file stays, and moving back uses it again. The previous key stays valid: setup prints the `ostra api-keys revoke` command for it.

Without an explicit `--endpoint`, setup refuses to run against another server than the one of the current key. In a `hooks.json` written by hand without `api_url`, that server is the `endpoint` of `config.yaml`, and `api_url` is recorded once the key has worked there. When neither names it, the key is not sent: add `api_url` yourself, or pass `--endpoint` to make a new key. A move is also refused while `OSTRA_HOOK_API_KEY` is set, since the hook would send that key to the new server.

`hooks.json` edited by hand can name one server while its key file is the one setup made for another. The hook then sends nothing, and the session start says so. Either restore `api_url`, or log in to the server it names and run `ostra hook setup codex --endpoint <url>`: it uses the key file of that server, creating a new key when there is none. This is also the way after a server changed its URL: a new key is made under the new URL, and the previous one stays valid until you revoke it.

#### Shared triggers

A slug of the agent may belong to a trigger that someone shared with you. Slugs are unique across the instance, so setup cannot create yours. It reports the trigger as `shared`, leaves it where it is, and cannot check that you have the `hit` permission on it: the setup is not confirmed (`complete` is `false`, exit 1), even when everything else is in place. If you have that permission, the hook works. Else ask the owner for it, or to rename or delete the trigger and run setup again.

#### Plan limits

On an instance with plans enabled, the free plan allows 5 triggers and `codex` uses 9. Setup creates what it can, reports each refused trigger (`HTTP 403: trigger limit reached for your plan`) and exits 3. The events of the missing triggers are dropped until the plan allows them and setup is run again.

The output lists what was found, created, attached and left alone (`-o json` for scripts, with `complete` and `changed`). The exit code is non-zero when something could not be done, with the [usual codes](#exit-codes): for instance 5 when a trigger slug is taken by another account (slugs are unique across the instance); the other triggers are still set up.

### Manual setup

Instead of `setup`, create an [API key](#api-key) yourself and write `hooks.json`.

### Configuration

`~/.config/ostra/hooks.json` (or the file named by `OSTRA_HOOK_CONFIG`), with common values and an optional section per agent that wins over them:

```json
{
  "api_url": "https://ostrakon.example.com",
  "api_key_file": "~/.config/ostra/hook.key",
  "detail": "minimal",
  "agents": {
    "codex": { "group": "Codex" }
  }
}
```

The hooks do not rely on environment variables for their setup: Codex runs them from a daemon shared by every session, which does not see the variables of your shell.

| Key | Use |
|-----|-----|
| `api_url` | Base URL of the instance (`/api/v1` is added; without a scheme, `https://`). Without it, `ostra`'s own `endpoint` is used, and the key follows it: set `api_url` to bind the key to its server, as `hook setup` does. |
| `api_key_file` | File holding the hook API key (first non-empty line). `~/` is expanded, a relative path starts at the directory of `hooks.json`. Keep it `0600`. |
| `detail`, `cwd`, `file`, `host`, `user` | Privacy, see below. |
| `domain_rules` | `<path-prefix>=<domain>` entries, as an array or one string separated by `;` or newlines. |
| `prices` | Model prices merged over the built-in table, see [Tokens and cost](#tokens-and-cost). |
| `group` | Name of the group of the triggers, `Codex` by default. `""` manages no group. |

| Variable | Use |
|----------|-----|
| `OSTRA_HOOK_API_KEY` | The hook key, wins over `api_key_file`. |
| `OSTRA_HOOK_CONFIG` | Path of the configuration file. |
| `OSTRAKON_TICKET` | `ticket` of the turn and subagent ends. Without it, taken from a `<letters>-<number>` git branch (`abc-316-fix` gives `ABC-316`). |
| `OSTRAKON_SESSION_LABEL` | `session_label` of the turn and subagent ends. |

### API key

The hook uses its own key: `OSTRA_HOOK_API_KEY`, else the agent's `api_key_file`, else the common one. It never uses your login session, `OSTRA_API_KEY` or the `api_key` / `api_key_file` of `config.yaml`, so that a broad credential is never on every hook. Without a key or an API URL nothing is sent, and the session start says what is missing.

`ostra hook setup` creates it with the first three scopes. By hand, create it in the web app (Settings, Developer, API keys) with:

| Scope | Used for |
|-------|----------|
| `trigger:read:*` | Find the triggers. |
| `trigger:create:*` | Create the missing ones. |
| `trigger:hit:*` | Send the events. |
| `group:read:*`, `group:manage:*` | Optional: find or create the group. |
| `trigger:manage:*` | Optional: attach existing ungrouped triggers to the group. |

For a missing, refused or under-scoped key and a missing configuration, the warning names `ostra hook setup <agent>`. The session start warns when the key file is readable by the group or others, when the key is refused or lacks `trigger:read`, when a trigger could not be created for lack of `trigger:create` or because the trigger limit of your plan is reached (both 403, told apart), when the key file is the one of another server, when the API is unreachable or redirects, and when a send was refused since the last start (3xx, 401, 403). A 403 on send says which it is, from the answer of the server: the key lacks `trigger:hit`, or the trigger belongs to another account that did not give you the `hit` permission. The latter is reported even when other sends succeeded since, and no setup is suggested for it: ask the owner for the permission, or to delete the trigger. At most once per session, within the 2.2 s of the hook (see above), and no request at all when the trigger cache is complete and less than a day old. Redirects are never followed, so the key does not reach another host.

### Privacy

Prompts, assistant messages, tool inputs, tool outputs and error texts are never sent, logged or stored. A shell command is reduced to its program name (`FOO=bar /usr/bin/git push` gives `git`, `bash -lc "cargo test"` gives `cargo`). Leading redirections are skipped (`2>/tmp/x git push` gives `git`). When the command cannot be read safely (substitution, subshell, here-document), `file` is empty.

Codex edits files with `apply_patch`: `file` is the path in the first `Add File`, `Update File` or `Delete File` header, resolved against the working directory, then reduced like any other path. A patch of several files gives one event, with the first one. No other line of the patch is read; a patch that is not understood for sure gives an empty `file`. `apply_patch` run through the shell tool is a command like any other: its program name, never the patch.

| `detail` | `cwd` | `file` | `host` | `user` |
|----------|-------|--------|--------|--------|
| `minimal` (default) | git root folder name (else last path segment) | file name | hostname | `$USER` |
| `paths` | relative to the git root (`.` at the root) | relative to the git root (file name outside it) | hostname | `$USER` |
| `full` | full path, 200 characters max | full path, 200 characters max | hostname | `$USER` |

`cwd` and `file` also take `none`, `name`, `relative` or `full`, and `host` and `user` take `on` or `off`; each wins over `detail` for its field. `none` and `off` leave the field out. An invalid value falls back to the `minimal` value of that field and is reported at session start.

### Events

| Codex event | Trigger |
|-------------|---------|
| `SessionStart` | `codex-session-start` (`session_source`) |
| `SessionEnd` | `codex-session-stop` (`reason`) |
| `UserPromptSubmit` | `codex-user-prompt` |
| `PreToolUse` | `codex-tool-use`, and `codex-mcp-tool-use` for `mcp__*` tools |
| `SubagentStart` | `codex-agent-spawn` (`agent_type`) |
| `SubagentStop` | `codex-agent-stop`, with the subagent's usage |
| `PreCompact` | `codex-compact` |
| `Stop` | `codex-turn-end`, with the turn's usage not sent yet |
| `Interrupt` | `codex-turn-end`, `reason: interrupted` |
| `PostModelRequest` | None: counts tokens. A failed `sampling` request of the main thread ends the turn, see below. |
| `PreModelRequest`, `PostToolUse`, `PermissionRequest` | None: they show that the turn goes on. Register `PreModelRequest`, which signals a retry. |

Every event carries `source` (`codex`), `trigger`, `tool` (tool name, else event name), `session`, `domain` (your `domain_rules`, else `project:<repo>`, else `unknown`) and, per the privacy settings, `host`, `user`, `cwd`, `file`. A call of a `Skill` tool adds `skill`. Turn and subagent ends add `session_label`, `ticket`, `model`, `tok_in`, `tok_out`, `tok_cache_read`, `tok_cache_write` and `cost_usd`.

A turn can send more than one `codex-turn-end`, each holding the usage since the previous one: sum them, do not count them as turns. A model request is never counted twice.

| `reason` of `codex-turn-end` | Meaning |
|------------------------------|---------|
| absent | `Stop`: the first end of the turn |
| `interrupted` | `Interrupt` |
| `failed` | A request failed and nothing followed |
| `continued` | Usage that arrived after an earlier end of the same turn: another `Stop` hook made Codex go on, or a retry came after `failed` |
| `abandoned` | The turn never ended (no `Stop`, `Interrupt` or failure), for example you quit in the middle of it |

A `Stop` or `Interrupt` of a turn already ended sends nothing when there is no new usage. When no `Stop` follows the later requests, they are sent with `reason: continued` by the next prompt or the session end.

Codex sends no `Stop` after a request that failed for good, but the payload does not say whether a failed request will be retried. So the turn end (`reason: failed`) is sent only when nothing else happens in that turn for 30 seconds, or at once on the next prompt or session end (an interruption gives `interrupted`). Only the failure of a `sampling` request (or one without a `kind`) does this.

Tokens spent in a turn that never ended are counted too: the next prompt (a new turn id) or the session end sends them with `reason: abandoned`. A subagent may outlive the turn that started it, so one without a `SubagentStop` is sent only at the session end, as a `codex-agent-stop` with `reason: abandoned`. A turn or subagent without usage sends nothing. A later `Stop` or request of the same turn or subagent follows the `continued` rules: only new usage is sent.

An event counted after a later prompt or session end than itself (a busy lock, or two hooks running at once) does not wait for another one: what it leaves is sent at once, by the same rules.

A session killed without `SessionEnd` keeps its counters on disk: if you resume it, they go out by the rules above. A hook that cannot use its counter file (busy, or for example read-only) leaves its event spooled for a later event of the session or the next session start; a `codex-agent-stop` waits with it. Usage is still lost when no later prompt or `SessionEnd` of the session comes (for subagents, no `SessionEnd`), when the counters are more than a day old at a session start or a spooled event is more than a day old (they are dropped, a waiting `codex-agent-stop` with them), when a spooled event cannot be read, or when a process is killed between saving the counters and starting the send. A hook that can neither use its counter file nor spool its event (on Windows, which spools nothing, any hook that cannot use its counter file) loses the usage of that event.

A subagent that goes on after its `SubagentStop` works the same way: the next `codex-agent-stop` holds only the new usage, with `reason: continued`, and the next prompt or the session end sends what no `SubagentStop` took.

### Tokens and cost

`PostModelRequest` gives the usage of each request. In Codex `input_tokens` includes the cached and cache write tokens, so `tok_in` is what remains of it. `output_tokens` includes reasoning. Requests of a subagent are counted on its `codex-agent-stop`, not in the turn. `model` is the one with the most output.

`cost_usd` is the **API-equivalent price at the Standard tier**, not what a subscription bills. It is computed per request, then summed: above 272,000 input tokens a request is billed at the long context rates. When one request has no known price (unknown model, unpublished rate, no usage), the whole turn has no `cost_usd`. Cache writes are priced at the 30-minute tier: the payload does not say which tier was used.

The built-in table holds OpenAI's prices read on 2026-12-23. `prices` overrides it, in USD per million tokens, field by field:

```json
{
  "prices": {
    "my-model": { "input": 1, "cache_read": 0.1, "cache_write": 1.25, "output": 4,
                  "long": { "input": 2, "cache_read": 0.2, "cache_write": 2.5, "output": 6 } }
  }
}
```

A model matches its key exactly or with a date suffix. A model without `long` rates has no cost above 272,000 input tokens.

### Triggers, group and local files

Triggers are found by slug, then by exact name among your own (a trigger shared with you is only used when it has the slug), and created only after the whole trigger list was read, so a network error or a refused key creates nothing. Resolution runs in the detached process, one at a time, at most once a minute when it fails. The event that found no cached id waits for it and is then sent. A send answered 404 resolves again. The group is found by name (then ignoring case) or created; new triggers go in it, your existing ungrouped ones are attached, and a trigger of another group or of another account is never moved. Whose an ungrouped trigger is takes one more list request (`owner=personal`), made only when there is one.

Files are under `$XDG_CACHE_HOME/ostra/hook/` (default `~/.cache/ostra/hook/`), `0600`: trigger ids per API URL, the token counters of the sessions (counters, model names, ids, subagent types, what the end of a subagent was sent with, the time of the last request or other event of each turn and of the last prompt or session end, and the names of the spooled files counted last, nothing else), the events waiting to be counted (ids, token counts and their metadata as it is sent, reduced by the privacy settings in force when the hook ran) and once-per-session markers. Send failures go to `ostra`'s [failure log](#hook-mode---hook), without payload or key. On Windows there is no file lock: concurrent hooks can lose a count or send one twice, and concurrent first runs can create duplicate triggers unless the server refuses the second slug.

## PATCH semantics

`triggers update` uses a three-state mapping: `Flags().Changed()` detects the flag, the value tells set from null.

| Flag | JSON sent |
|------|-----------|
| `--name "foo"` | `{"name": "foo"}` |
| `--name ""` | `{"name": null}` |
| flag omitted | field absent |

Fields: `name`, `color`, `description`, `group` (as `group_id`), `tags` (empty becomes `null`, otherwise split on commas).

`tenants update` sends plain values (an empty string clears `description` and `color`), see [Tenants](#tenants).

`groups update` sends the same three-state values for `name` and `color`. An icon is required and cannot be cleared: `--icon ""` fails locally (exit 1, `an icon cannot be cleared: pass an icon name`) without any request.

## Config file

Path: `~/.config/ostra/config.yaml` (`0600`, tightened on every write).

```yaml
endpoint: https://ostrakon.example.com/api/v1
output: table
timeout: 10s
connect_timeout: 5s
aliases:
  pc-hit: 7c9e6679-7425-40de-944b-e07fc1f90ae7
```

Order of precedence: CLI flag, then `OSTRA_*` env var, then file, then default. The former `BCTL_*` variable names are no longer read.

### Keys

Settable with `ostra config set <key> <value>`; `unset` restores the default.

| Key | Default | Role |
|-----|---------|------|
| `endpoint` | none (required) | API base URL |
| `output` | auto (TTY) | `json`, `table` or `csv` |
| `timeout` | `10s` | Total request timeout |
| `connect_timeout` | `5s` | Connect timeout |
| `api_key_file` | — | File holding the API key |
| `aliases_file` | — | `{slug: uuid}` file, JSON or YAML |
| `fail_log` | `$XDG_STATE_HOME/ostra/failed.log` | Hook failure log path |
| `fail_log_max_lines` | `200` | Failure log cap (`0` = none) |
| `max_body_bytes` | `4096` | Hook body cap (`0` = none) |
| `alias.<slug>` | — | Trigger alias (value is a UUID) |

`api_key` can be written by hand in the file (lowest-priority key source) but `config set` refuses it: a key on the command line ends up in shell history.

### Environment variables

| Variable | Flag | Config key | Default |
|----------|------|------------|---------|
| `OSTRA_ENDPOINT` | `--endpoint` | `endpoint` | none (required) |
| `OSTRA_TIMEOUT` | `--timeout` | `timeout` | `10s` |
| `OSTRA_CONNECT_TIMEOUT` | `--connect-timeout` | `connect_timeout` | `5s` |
| `OSTRA_API_KEY_FILE` | `--api-key-file` | `api_key_file` | — |
| `OSTRA_OUTPUT` | `--output` | `output` | auto (TTY) |
| `OSTRA_API_KEY` | `--api-key` | — | — (never persisted) |

`XDG_STATE_HOME` moves the failure log. The install script has its own variables, see [Install script](#install-script).

## Development

### Independence from the API code

`ostra` is its own repository and Go module (`github.com/ostrakon-app/ostra`). It imports nothing of the server: HTTP `/api/v1/` is the only contract.

### Generated API client

Request and response types and the HTTP calls live in `internal/apiclient`, generated from `openapi.json`, a copy of `docs/openapi.json` of the [ostrakon](https://github.com/ostrakon-app/ostrakon) repo (itself generated by swag from the handler annotations, never edited by hand). The `openapi-contract` workflow fails when the copy differs from the file of the latest ostrakon release tag.

```bash
make gen-client  # openapi.json -> internal/apiclient/apiclient.gen.go
```

- Generator: [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) v2 (models and client, pinned in the `Makefile`, config in `oapi-codegen.yaml`). It produces plain `net/http` code with one typed method per operation and an `HttpRequestDoer` hook, which `client.Client` implements so auth, token refresh, timeouts and exit codes stay in one place. Rejected: go-swagger (Swagger 2.0 native, but a heavy runtime and generated tree) and a hand-written client (what drifted before).
- swag only emits OpenAPI 2.0 and oapi-codegen needs 3.x: `tools/swagger2openapi` (kin-openapi, its own Go module so `go.mod` stays clean) converts on the fly; the converted spec is not committed.
- The output is committed, so building `ostra` needs no generator. `make gen-client` needs network access (`go run` fetches oapi-codegen).
- The generator needs Go 1.25+ (it may fetch a newer toolchain). Its runtime dependency is pinned to `oapi-codegen/runtime` v1.8.0 because v1.9 needs Go 1.26.
- Spec conventions that make the generated types usable are set on the DTOs of the server, not in the CLI: swag runs with `--requiredByDefault` (a field without `omitempty` is required, so not a pointer), `uuid.UUID` and `time.Time` fields carry `format:"uuid"` / `format:"date-time"`, and free-form event metadata carries `extensions:"x-go-type=json.RawMessage"` so it is printed byte for byte. If a command needs something the spec lacks, fix the annotation in the server repo, copy the new `openapi.json` and regenerate, do not work around it in the CLI.

### Minimum API version

`minAPIVersion` (`cmd/ostra/apiversion.go`) is the oldest API this `ostra` supports. After a command that sent a request, `ostra` reads `version` from `GET /system/info` (at most once per 24h and endpoint, cached in `~/.config/ostra/api-version-check.json`, 2s timeout) and prints a warning on stderr when it is older. It never blocks or fails a command: auth errors, network errors, dev builds (`version` not semver), `events send --hook` and `OSTRA_NO_VERSION_CHECK=1` are silent. Raise `minAPIVersion` when a command starts relying on something a release introduced.

### Smoke test against a real API

`scripts/smoke.sh` starts throwaway timescaledb and redis containers and the API image (`ghcr.io/ostrakon-app/api:latest`, or the one in `OSTRA_SMOKE_API_IMAGE`), builds `ostra` from the checkout and runs the commands for real (auth, positional `create`, `events send` / `list` / `stats --measure`, groups, tenants, panes, API keys, version warning). It needs Docker, go, curl, jq and openssl, and runs in the `smoke` job of `ci.yml`. Not part of `make test`; run it after touching the CLI, the client or the spec.

### Release

A `vX.Y.Z` tag runs `release.yml`: `scripts/build-archives.sh` builds the archives, `scripts/test-install.sh` checks `install.sh` against them with a local mirror, and `gh release create` publishes the archives, `SHA256SUMS` and `VERSION`.

### License

`LICENSE` is the MIT license of this repository. The server it talks to is AGPL-3.0, in [ostrakon-app/ostrakon](https://github.com/ostrakon-app/ostrakon).
