# Contributing to ostra

Issues and pull requests are welcome. For anything beyond a small fix, open an issue first.

## Setup

Needs Go 1.25 or later.

```bash
make build-cli                          # -> bin/ostra, with version injected
make test                               # go test ./...
go test ./internal/... -run TestName -v # a single test
```

## Layout

| Path | Content |
|------|---------|
| `cmd/ostra/` | Cobra commands, one file per resource |
| `internal/client` | HTTP client, auth, token refresh |
| `internal/apiclient` | Generated from the server's OpenAPI file, committed, do not hand-edit |
| `internal/update` | `ostra update`: download, checksum, atomic replace |
| `install.sh`, `scripts/` | Install script, release archives, tests of both, smoke test |

The CLI never imports the server's code: HTTP `/api/v1/` is the only contract.

## Regenerating the client

The client in `internal/apiclient` comes from `openapi.json`, a copy of `docs/openapi.json` of the
[ostrakon](https://github.com/ostrakon-app/ostrakon) repo at its latest release tag. The
`openapi-contract` workflow fails when the copy differs from that tag. The comparison is suspended
while ostrakon is private (the runner cannot read it) and is re-enabled by setting the repo variable
`OSTRAKON_PUBLIC=true`. The same variable re-enables the smoke test against the API image
(`ghcr.io/ostrakon-app/api` is private too).

```bash
make gen-client
```

To follow a new server release: copy `docs/openapi.json` of that tag over `openapi.json`, run
`make gen-client`, commit both.

## The gate

```bash
go build ./... && go test ./...
go test -race ./...                     # before a change to concurrent code
scripts/smoke.sh                        # against the API image, needs Docker
```

## Conventions

- A new test should fail on the code before your change. Revert, run, restore.
- Exit codes and output formats are part of the contract, see the
  [reference](./docs/cli/ostra.md). Changing one is a breaking change.
- Hook mode (`--hook`) must never block or fail the caller. Keep it that way.
- Update the reference when a command or flag changes.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/).

```
<type>[(scope)][!]: <subject>

[body]
```

- Types: `feat` `fix` `perf` `refactor` `doc` `test` `ci` `build` `chore`
- Subject: 72 characters at most, English, imperative mood
- Body wrapped at 100 characters
- Breaking change: `!` before the colon

No AI attribution trailer in commits: no `Co-Authored-By` line for a tool, no "generated with"
footer. Use whatever tools you like, you answer for what you submit.

## Licence

Contributions are accepted under MIT. Conduct: [Code of Conduct](https://github.com/ostrakon-app/.github/blob/main/CODE_OF_CONDUCT.md).
Security issues: [SECURITY.md](./SECURITY.md), not public issues.
