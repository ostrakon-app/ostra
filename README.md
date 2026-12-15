<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./.github/assets/ostrakon-symbol-dark.svg">
  <img src="./.github/assets/ostrakon-symbol-light.svg" alt="Ostrakon" width="96">
</picture>

# ostra

Terminal client for the [Ostrakon](https://github.com/ostrakon-app/ostrakon) API: register, send
events, list triggers, stream counts, manage API keys, organisations and panes.

[![CI](https://img.shields.io/github/actions/workflow/status/ostrakon-app/ostra/ci.yml?branch=main&style=flat&label=CI)](https://github.com/ostrakon-app/ostra/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ostrakon-app/ostra?style=flat)](https://github.com/ostrakon-app/ostra/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue?style=flat)](./LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/ostrakon-app/ostra?style=flat)](./go.mod)
[![Go Report Card](https://goreportcard.com/badge/github.com/ostrakon-app/ostra?style=flat)](https://goreportcard.com/report/github.com/ostrakon-app/ostra)

[Docs](https://docs.ostrakon.dev/guides/cli/) · [Install](#install) · [Releases](https://github.com/ostrakon-app/ostra/releases) · [Version française](./README.fr.md)

</div>

Everything it does can also be done with `curl`; `ostra` saves the typing and handles auth.

> [!NOTE]
> Status: early.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/ostrakon-app/ostra/main/install.sh | sh
```

- Installs the latest [release](https://github.com/ostrakon-app/ostra/releases) into `~/.local/bin`, no sudo, after checking the archive against `SHA256SUMS`.
- `OSTRA_VERSION` picks another release, `OSTRA_INSTALL_DIR` another directory.
- Linux and macOS, amd64 and arm64. Needs `curl` or `wget`.
- With Go: `go install github.com/ostrakon-app/ostra/cmd/ostra@latest`.

Build from source:

```bash
make build-cli    # -> bin/ostra
```

Go 1.25 or later. Check it worked with `ostra version`.

## First commands

Point ostra at your instance (there is no default endpoint), create an API key in the web app
(Settings, Developer, API keys), then:

```bash
ostra config set endpoint https://<your instance>/api/v1   # or --endpoint, or OSTRA_ENDPOINT
export OSTRA_API_KEY=sk_...
ostra triggers list
ostra events send <trigger> --meta page=/home
```

Or sign up / log in with your username or email and password:

```bash
ostra register     # prompts for username, email and password, then logs you in
ostra login        # prompts for username or email and password
ostra login --sso  # single sign-on through your browser (add --device to approve from another device)
```

Output is a table on a terminal and JSON when piped. `-o json|table|csv` overrides it.

## Hook mode

For git hooks, shell functions and cron jobs, `--hook` sends in the background, stays silent and
exits 0 whatever happens unless `--strict` is set, so the caller is not slowed down and does not
fail on an ostra error:

```bash
ostra events send pc-hit --hook --meta-str cmd="$cmd" --meta exit=$?
```

## Documentation

- [CLI guide](https://docs.ostrakon.dev/guides/cli/) (curl and ostra side by side)
- [Command reference](./docs/cli/ostra.md): flags, exit codes, config, completion, update
- [Authentication](https://docs.ostrakon.dev/guides/authentication/)
- [API keys](https://docs.ostrakon.dev/guides/api-keys/)

## Licence

MIT, see [LICENSE](./LICENSE). The server it talks to is AGPL-3.0, in
[ostrakon-app/ostrakon](https://github.com/ostrakon-app/ostrakon).

Contributing: [CONTRIBUTING.md](./CONTRIBUTING.md). Security: [SECURITY.md](./SECURITY.md).
