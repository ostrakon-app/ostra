# bctl — BeCounted CLI

Terminal client for BeCounted. WIP.

## Design

- Go binary, dual auth (interactive login + API key env var)
- TTY detection for output format (human vs JSON)
- v1 scope: auth, triggers CRUD, event send, stats query

## Installation

```bash
# From api/ submodule
cd api && go build -o bin/bectl ./cmd/bctl
```

## Auth

```bash
# Interactive login (OSP)
bctl auth login

# Or set API key
export BECOUNTED_API_KEY=bec_...
```

## Commands (planned)

```bash
bctl triggers list
bctl triggers create --name "..." --public
bctl triggers delete <id>
bctl events send <trigger-id> --data '{"key":"value"}'
bctl stats <trigger-id>
```

See [feature spec](../features/bctl.md) for full design.
