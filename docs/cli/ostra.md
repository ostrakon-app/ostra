# ostra — Ostrakon CLI

Terminal client for Ostrakon. Binary `ostra`, code in `api/cmd/ostra/`, HTTP client in `api/internal/cli/`.

This is the reference: the code is the source of truth. For a task-oriented walkthrough (curl and ostra side by side), see the [CLI guide](https://docs.ostrakon.dev/guides/cli/). Design spec: [features/bctl.md](../features/bctl.md).

## Install

> Transition: the CLI was renamed from `bctl` to `ostra`. Until the download site is moved, `install.sh` and `update` still fetch the `bctl_*` archives and install the binary as `bctl`; it is the same program and prints a deprecation notice. Copy it to `ostra` or build it with `make build-cli`. The config moved from `~/.config/bctl/` to `~/.config/ostra/` (the old files are still read, see [configuration](../configuration.md)).

### Install script

```bash
curl -fsSL https://ostrakon.dev/install.sh | sh
```

Installs the version deployed on the site into `~/.local/bin` (no sudo) after checking the archive against `SHA256SUMS`. Nothing is fetched from GitHub: the web image serves the binaries under `/bctl/` (the repository is private). Needs `curl` or `wget`, and `sha256sum` or `shasum`. Linux and macOS, amd64 and arm64.

| Variable | Default | Role |
|----------|---------|------|
| `BCTL_VERSION` | the deployed version | Tag to install, e.g. `v0.7.0` (must be the one deployed, see below) |
| `BCTL_INSTALL_DIR` | `$HOME/.local/bin` | Target directory |
| `BCTL_BASE_URL` | `https://ostrakon.dev/bctl` | Root of the downloads: `<root>/<version>/` holds the archive and `SHA256SUMS`, `<root>/latest/VERSION` names the deployed version (mirrors, tests) |

`install.sh` only accepts `BCTL_VERSION`, `BCTL_INSTALL_DIR` and `BCTL_BASE_URL` for now, with no `OSTRA_*` fallback: it is tied to the rename of the download site. `ostra update` itself reads `OSTRA_BASE_URL` (see below).

Only the version currently deployed is served: each release replaces the previous one on the site. For an older version, use the GitHub release (people with access to the repository) or `go install`.

The whole script runs inside one function called on its last line: a download cut short never installs anything.

### Manual download and checksum

Archives are `bctl_<version>_<os>_<arch>.tar.gz` (`linux` or `darwin`, `amd64` or `arm64`), next to `SHA256SUMS`, under `https://ostrakon.dev/bctl/<version>/`. `/bctl/latest/` points at the deployed version and `/bctl/latest/VERSION` holds its tag. Settings > About links the CLI releases.

```bash
site=https://ostrakon.dev/bctl
v=$(curl -fsSL "$site/latest/VERSION") os=linux arch=amd64
curl -fsSLO "$site/$v/bctl_${v}_${os}_${arch}.tar.gz"
curl -fsSLO "$site/$v/SHA256SUMS"
sha256sum --ignore-missing -c SHA256SUMS    # macOS: shasum -a 256 -c SHA256SUMS
tar -xzf "bctl_${v}_${os}_${arch}.tar.gz" ostra
install -m 755 ostra ~/.local/bin/ostra
```

`SHA256SUMS` comes from the same site as the archives: it catches a corrupted download, not a compromised site. The GitHub release keeps the same archives and `SHA256SUMS` for people with access to the repository.

### `go install`

```bash
go install github.com/ostrakon-app/ostrakon/api/cmd/ostra@main      # or @<commit>
```

Produces `ostra`. `@vX.Y.Z` does not resolve: the Go module lives in `api/`, so Go looks for tags named `api/vX.Y.Z` and the repo tags are plain `vX.Y.Z`. `install.sh` is the official path. Details: [features/bctl-release.md](../features/bctl-release.md).

### Build from source

```bash
cd api && make build-cli    # -> api/bin/ostra
# manual equivalent
cd api && go build -o bin/ostra ./cmd/ostra
```

`build-cli` only exists in `api/Makefile`. It injects `main.Version` (`git describe --tags --always --dirty`), `main.Commit` and `main.BuildDate` through `-ldflags`. Without ldflags, `ostra version` falls back to the Go build info.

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
ostra update            # install the version the site serves, prints vOLD -> vNEW
ostra update --check    # only report; exit 10 when an update exists
```

`update` reads `<base>/latest/VERSION`, compares it with the running version (numerically: `v0.10.0` is newer than `v0.9.0`) and, when the site serves a newer one, downloads the archive for the current OS and architecture plus `SHA256SUMS`. The archive is checked against `SHA256SUMS` before anything is extracted, then only the `ostra` entry is written to a temporary file next to the binary and renamed over it (atomic). The downloaded binary is never run. Already up to date, or the site serving an older version than yours: it says so, exits 0 and changes nothing (no downgrade). Nothing runs in the background and no other command checks for updates.

| Flag | Default | Description |
|------|---------|-------------|
| `--check` | `false` | Report only. Exit 0 up to date, 10 update available, 1 or 7 error |
| `--version` | — | Install this version. It must be the one the site currently serves, anything else is refused (older versions: GitHub release for repository members, or `go install`) |
| `--force` | `false` | Update a dev build; reinstall the served version even when it is not newer |

- **Base URL.** `OSTRA_BASE_URL` (default `https://ostrakon.dev/bctl`, same as `install.sh`): the root of the downloads, a trailing slash is fine. It does not depend on `--endpoint` or `OSTRA_ENDPOINT`, and there is no config key. `--timeout` and `--connect-timeout` apply (the archive gets at least two minutes). No API key or token is read or sent: `update` works with no config at all.
- **Dev builds.** A release build is exactly `vMAJOR.MINOR.PATCH`. A build with version `dev`, empty, `git describe` output (`v0.7.0-3-gabcdef-dirty`) or a Go pseudo-version refuses to update unless `--force`.
- **What is replaced.** The real file behind `os.Executable()` (symlinks resolved), keeping its mode.
- **Unwritable location.** When the directory of the binary refuses a new file (system path, package manager), nothing is downloaded or modified and the error says to re-run the install script (`curl -fsSL https://ostrakon.dev/install.sh | sh`) or to use `sudo` / your package manager.
- **Safety.** A checksum mismatch, a missing `SHA256SUMS` entry, a truncated download or a corrupt archive leaves the current binary as it was. Every download is size-capped.
- `-o json` prints `current`, `latest`, `update_available` and `updated`; `--quiet` prints nothing (use the exit code).

[`install.sh`](#install-script) is the alternative: it installs into any directory and works without an existing `ostra`. Only the version currently deployed is served, both ways.

## Endpoint

`ostra` has no default API endpoint: set it once with `ostra config set endpoint https://host/api/v1`, or pass `--endpoint` / `OSTRA_ENDPOINT` per call. A command that sends a request fails with exit 1 and `no_endpoint` when none is set. `version`, `help`, `completion`, `config`, `update` and `logout` (without `--all`) work without one, and `events send --hook` stays silent (exit 0, the failure goes to the failure log).

## Auth

Ostrakon uses the **OSP (One-Shot Password)**: no email/password pair. The OSP is the only way to log in as a person. Scripts and agents use an API key.

### Human flow (OSP to JWT)

```bash
ostra register                 # POST /auth/register -> prints account ID + OSP
ostra login --osp <osp>        # POST /auth/login -> stores the tokens
ostra logout                   # removes the local tokens
ostra logout --all             # POST /auth/logout-all, then removes the local tokens
```

- `ostra logout --all` needs a login session (JWT): with an API key it fails locally, run `ostra login` first.
- `ostra login` without `--osp` prompts for the OSP on stdin.
- Tokens are written to `~/.config/ostra/auth.json` (`0600`): `access_token`, `refresh_token`, `expires_in`, `saved_at`.
- `register` prints the OSP but **does not store it**: keep it, it is the only way back in.
- **Automatic refresh.** When the stored access token is expired (30 s margin) and a refresh token is stored, the next command first calls `POST /auth/refresh`, saves the new tokens to `auth.json`, then runs. If the refresh fails, the original request goes out as is and the server answers 401 (exit 2): run `ostra login` again. API-key auth is never refreshed.
- **JWT-only commands are checked locally.** `ostra auth rotate`, every `ostra api-keys` command and every `ostra panes` command (message `panes require a login session`) fail before any request when the resolved auth is an API key (message `this command requires JWT auth`, exit 3).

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

Prints account ID, plan, auth method (`jwt`, `api-key` or `none`), its source, token expiry and plan limits (RPM, max triggers, retention). JSON with `--output json` (`method` and `source` fields).

The method and source come from the same resolution as the requests (see the order above). Source for an API key: `flag` (`--api-key`), `file` (`--api-key-file`), `env` (`OSTRA_API_KEY` or `OSTRA_API_KEY_FILE`) or `config` (`api_key_file` or `api_key` in the config file). For JWT it is `login` (stored tokens); `none` has an empty source.

### `ostra auth rotate`

```bash
ostra auth rotate              # POST /auth/rotate -> prints the new OSP
```

Revokes every refresh token (the old OSP no longer logs in). Access tokens already issued stay valid until they expire (15 min max). `--quiet` prints the OSP only. JWT auth required.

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
| `register`, `auth rotate` | the OSP only |
| `triggers create`, `groups create`, `tenants create`, `panes create` | the created ID only |
| `tenants invitations create` | the invitation token only |
| `api-keys create` | the key only |
| `version` | the version only |
| `login`, `logout`, `events send`, `delete`, `revoke`, `leave`, `remove`, `accept`, `set-role` | nothing |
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
| `ostra register` | `POST /auth/register` | Creates an account, prints account ID + OSP |
| `ostra login [--osp <osp>]` | `POST /auth/login` | OSP login, stores the tokens |
| `ostra logout [--all]` | `POST /auth/logout-all` (with `--all`) | Removes the local tokens |
| `ostra auth status` | `GET /auth/me` | Account, plan, auth method and source, expiry, limits |
| `ostra auth rotate` | `POST /auth/rotate` | OSP rotation (JWT only), prints the new OSP |
| `ostra account me` | `GET /auth/me` | ID, name (when set), plan, RPM, max triggers, retention, creation date |
| `ostra account usage` | `GET /account/usage` | Triggers, events, RPM (current / max) |
| `ostra account set-name <name>` / `--clear` | `PATCH /auth/me` | Sets or clears the display name shown to tenant members (JWT only) |

### Triggers

| Command | Route | Flags |
|---------|-------|-------|
| `ostra triggers list` | `GET /triggers` | — |
| `ostra triggers get <id>` | `GET /triggers/:id` | — |
| `ostra triggers create [name]` | `POST /triggers` | the name, as the argument or `--name` (required), `--color`, `--description`, `--tags a,b` |
| `ostra triggers update <id>` | `PATCH /triggers/:id` | `--name`, `--color`, `--description`, `--tags`, `--group <id>` |
| `ostra triggers delete <id>` | `DELETE /triggers/:id` | `--force` (skip confirmation) |
| `ostra triggers metadata <id>` | `GET /triggers/:id/metadata` | — |

- `list` (table): ID truncated to 8 characters, Name, Events, Group.
- A trigger joins a group with `triggers update --group <id>` (sent as `group_id`), not at create time.
- `delete` asks for confirmation only when stdout is a terminal; `--force` skips it.
- `update` needs at least one flag.

### Events

| Command | Route | Flags |
|---------|-------|-------|
| `ostra events send <trigger-or-alias>` | `POST /triggers/:id/events` | `--meta k=v`, `--meta-str k=v`, `--meta-json <json\|->`, `--aliases-file`, `--hook` and its flags |
| `ostra events send <trigger-or-alias> --batch <file\|->` | `POST /triggers/:id/events/batch` | `--batch <file>` (`-` = stdin) |
| `ostra events list <trigger-id>` | `GET /triggers/:id/events` | `--from`, `--to`, `--filter <json>`, `--sort asc\|desc`, `--limit <n>`, `--cursor <ts>` |
| `ostra events stats <trigger-id>` | `GET /triggers/:id/stats` | `--from`, `--to`, `--interval <dur>`, `--filter <json>`, `--measure count\|sum:<key>` |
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

The first argument is a UUID (used as is) or a slug resolved from:

1. `--aliases-file <path>` (or `aliases_file` in the config): an object `{slug: uuid}`, JSON or YAML. It wins over the config file aliases.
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
- A 403 (missing scope, insufficient role) prints the API message and exits 3.

### Panes

Explore panes (saved charts of a trigger or a group). The routes are **JWT-only**: with an API key every `panes` command fails locally before any request, exit 3, `panes require a login session (ostra auth login), API keys are not accepted`.

| Command | Route | Flags |
|---------|-------|-------|
| `ostra panes list` | `GET /panes` | — |
| `ostra panes list --trigger <id>` | `GET /triggers/:id/panes` | — |
| `ostra panes list --group <id>` | `GET /groups/:id/panes` | — |
| `ostra panes create` | `POST /panes` | `--trigger <id>` or `--group <id>` (exactly one), `--name`, `--viz`, `--dimension`, `--interval` (required), `--cross`, `--range`, `--filters '<json>'` |
| `ostra panes update <id>` | `PATCH /panes/:id` | `--name`, `--width half\|full`, `--viz`, `--dimension`, `--cross`, `--range`, `--interval`, `--filters` |
| `ostra panes delete <id>` | `DELETE /panes/:id` | — |

- `list` (table) ends with a `<n> pane(s)` line; `--trigger` and `--group` are mutually exclusive.
- Config flags map onto the pane `config` (`viz`, `dimension`, `cross`, `range`, `interval`, `filters`); `--filters` takes a JSON object. `viz`: `heatmap`, `punchcard`, `map`, `bars`, `donut`, `cols`, `line`, `table`, `stack`. `interval`: `1m`, `5m`, `30m`, `1h`, `6h`, `1d`. `range`: `1h`, `6h`, `24h`, `7d`, `30d`, or empty to follow the page.
- The API replaces the whole config on update: when a config flag is passed, `update` first reads the pane (`GET /panes`) and sends its config back with your changes, so unchanged fields stay. `--cross ""` clears the cross dimension.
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

### Version

```bash
ostra version                  # version only (terminal)
ostra version --output json    # {"data": {"version": "...", "commit": "...", "build_date": "..."}}
ostra version --quiet          # version only
```

The version comes from `main.Version` (set at build with `-ldflags`, `dev` otherwise). When it is `dev`, the module version and `vcs.revision` / `vcs.time` of the Go build info fill in; `unknown` if nothing is available.

### Completion

`ostra completion bash|zsh|fish|powershell`, see [Shell completion](#shell-completion).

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

Order of precedence: CLI flag, then `OSTRA_*` env var, then file, then default. The old `BCTL_*` names are still read when the `OSTRA_*` one is unset or empty, and print a deprecation notice on stderr (once per variable). `events send --hook` stays silent, the notice included; with `--strict` it is shown.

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

## Known limits

- `register` does not store the OSP in `auth.json`: it only prints it.

## Development

### Independence from the API code

`ostra` is meant to leave the `api` module one day. `api/cmd/ostra` and `api/internal/cli/...` import nothing from the rest of `api/internal` (no DTO, no domain, no service, no config). `TestNoAPIInternalImports` (`api/cmd/ostra/imports_test.go`) runs `go list -deps` and fails when such an import comes back. HTTP `/api/v1/` is the only contract.

### Generated API client

Request and response types and the HTTP calls live in `api/internal/cli/apiclient`, generated from `docs/openapi.json` (itself generated by swag from the handler annotations, never edited by hand).

```bash
make -C api openapi     # handlers -> api/docs + docs/openapi.json
make -C api gen-client  # docs/openapi.json -> api/internal/cli/apiclient/apiclient.gen.go
```

- Generator: [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) v2 (models and client, pinned in `api/Makefile`, config in `api/oapi-codegen.yaml`). It produces plain `net/http` code with one typed method per operation and an `HttpRequestDoer` hook, which `client.Client` implements so auth, token refresh, timeouts and exit codes stay in one place. Rejected: go-swagger (Swagger 2.0 native, but a heavy runtime and generated tree) and a hand-written client (what drifted before).
- swag only emits OpenAPI 2.0 and oapi-codegen needs 3.x: `api/tools/swagger2openapi` (kin-openapi, its own Go module so `api/go.mod` stays clean) converts on the fly; the converted spec is not committed.
- The output is committed, so building `ostra` (and a future split repo) needs no generator. `openapi-check.yml` regenerates both and fails on any diff.
- The generator needs Go 1.25+ (it may fetch a newer toolchain). Its runtime dependency is pinned to `oapi-codegen/runtime` v1.8.0 because v1.9 needs Go 1.26.
- Spec conventions that make the generated types usable, set on the DTOs and not in the CLI: swag runs with `--requiredByDefault` (a field without `omitempty` is required, so not a pointer), `uuid.UUID` and `time.Time` fields carry `format:"uuid"` / `format:"date-time"`, and free-form event metadata carries `extensions:"x-go-type=json.RawMessage"` so it is printed byte for byte. If a command needs something the spec lacks, fix the annotation and regenerate, do not work around it in the CLI.

### Minimum API version

`minAPIVersion` (`api/cmd/ostra/apiversion.go`) is the oldest API this `ostra` supports. After a command that sent a request, `ostra` reads `version` from `GET /system/info` (at most once per 24h and endpoint, cached in `~/.config/ostra/api-version-check.json`, 2s timeout) and prints a warning on stderr when it is older. It never blocks or fails a command: auth errors, network errors, dev builds (`version` not semver), `events send --hook` and `OSTRA_NO_VERSION_CHECK=1` are silent. Raise `minAPIVersion` when a command starts relying on something a release introduced.

### Smoke test against a real API

`scripts/test-ostra-smoke.sh` starts throwaway timescaledb and redis containers, builds the API and `ostra` from the checkout, migrates, starts the API and runs the commands for real (auth, positional `create`, `events send` / `list` / `stats --measure`, groups, tenants, panes, API keys, version warning). It needs Docker and is not part of `make test`; run it after touching the CLI, the client or the spec.

### License

`api/cmd/ostra/LICENSE` is the MIT license of the future `ostra` repository. It has no effect while `ostra` lives in this AGPL monorepo, see `api/cmd/ostra/README.md`.

### Generate the command reference

Release tooling only (hidden from `--help`). `ostra docs --dir out` writes one Markdown page per command to `out/`, named `ostra_<cmd>_<sub>.md`, with a `title`/`description` frontmatter and relative `SEE ALSO` links. `--dir` is required, nothing is written to the current directory by default. The output has no date and no machine-dependent value, and it needs no endpoint, config or network.
