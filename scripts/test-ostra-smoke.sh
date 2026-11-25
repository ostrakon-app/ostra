#!/usr/bin/env bash
# Smoke test of the ostra CLI against a real local API (BEC-318).
#
# Starts throwaway timescaledb and redis containers on random loopback ports, builds
# the API and ostra from this checkout, applies the migrations, starts the API, then
# runs ostra for real: auth, triggers (positional create), events send / list / stats
# --measure, groups, tenants, panes, API keys, account, and the API version warning.
# Everything is removed on exit. It needs docker, go, curl, jq and openssl.
#
#   scripts/test-ostra-smoke.sh
#
# Not part of `make test`: it needs Docker and a few minutes. Run it after touching
# the CLI, the generated client (api/internal/cli/apiclient) or the OpenAPI spec.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
for tool in docker go curl jq openssl; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 2; }
done

work=$(mktemp -d)
suffix="ostra-smoke-$$"
api_pid=""
cleanup() {
  if [ -n "$api_pid" ]; then kill "$api_pid" 2>/dev/null || true; fi
  docker rm -f "${suffix}-db" "${suffix}-redis" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

pass=0
step() { printf '\n== %s\n' "$*"; }
ok() { pass=$((pass + 1)); printf 'ok   %s\n' "$*"; }
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# --- infrastructure -------------------------------------------------------------
db_pass=$(openssl rand -hex 12)
step "start timescaledb and redis"
docker run -d --name "${suffix}-db" -p 127.0.0.1::5432 \
  -e POSTGRES_USER=smoke -e POSTGRES_PASSWORD="$db_pass" -e POSTGRES_DB=smoke \
  timescale/timescaledb:2.24.0-pg16 >/dev/null
docker run -d --name "${suffix}-redis" -p 127.0.0.1::6379 redis:7-alpine >/dev/null
db_port=$(docker port "${suffix}-db" 5432/tcp | head -1 | sed 's/.*://')
redis_port=$(docker port "${suffix}-redis" 6379/tcp | head -1 | sed 's/.*://')

for _ in $(seq 1 60); do
  # The image restarts postgres once after its init scripts: ask over TCP, not the socket.
  docker exec "${suffix}-db" pg_isready -h 127.0.0.1 -U smoke -d smoke >/dev/null 2>&1 && break
  sleep 1
done
docker exec "${suffix}-db" pg_isready -h 127.0.0.1 -U smoke -d smoke >/dev/null || fail "postgres did not become ready"
sleep 2 # let the init-time restart finish

# --- build and start the API ------------------------------------------------------
api_port=$(shuf -i 20000-40000 -n 1)
export OSTRAKON_DATABASE_HOST=127.0.0.1 OSTRAKON_DATABASE_PORT="$db_port"
export OSTRAKON_DATABASE_USER=smoke OSTRAKON_DATABASE_PASSWORD="$db_pass" OSTRAKON_DATABASE_DATABASE=smoke
export OSTRAKON_DATABASE_SSL_MODE=disable
export OSTRAKON_REDIS_HOST=127.0.0.1 OSTRAKON_REDIS_PORT="$redis_port"
# jwt_secret and osp_pepper have underscores, so the API reads them from config.yaml only.
cat >"$work/config.yaml" <<EOF
auth:
  jwt_secret: "$(openssl rand -hex 32)"
  osp_pepper: "$(openssl rand -hex 32)"
EOF
export OSTRAKON_SERVER_HOST=127.0.0.1 OSTRAKON_SERVER_PORT="$api_port"

# The API is built twice: an unversioned binary (reports "dev", no warning expected) and
# one that reports v0.1.0, older than ostra's minimum, to see the warning.
step "build the API and ostra"
(cd "$root/api" && go build -o "$work/api" ./cmd/api \
  && go build -ldflags "-X github.com/ostrakon-app/ostrakon/api/internal/buildinfo.Version=v0.1.0" -o "$work/api-old" ./cmd/api \
  && go build -o "$work/ostra" ./cmd/ostra)

step "migrate"
(cd "$work" && ./api migrate up >"$work/migrate.log" 2>&1) || { cat "$work/migrate.log" >&2; fail "migrate up"; }
ok "migrations applied"

start_api() { # start_api <binary>
  (cd "$work" && exec "./$1" serve >"$work/api.log" 2>&1) &
  api_pid=$!
  for _ in $(seq 1 60); do
    curl -fsS "http://127.0.0.1:${api_port}/health" >/dev/null 2>&1 && return 0
    kill -0 "$api_pid" 2>/dev/null || { cat "$work/api.log" >&2; fail "the API exited"; }
    sleep 1
  done
  cat "$work/api.log" >&2
  fail "the API did not answer /health"
}
stop_api() { kill "$api_pid" 2>/dev/null || true; wait "$api_pid" 2>/dev/null || true; api_pid=""; }

# --- ostra helpers ---------------------------------------------------------------
export HOME="$work/home"
mkdir -p "$HOME"
export XDG_STATE_HOME="$work/state"
export OSTRA_ENDPOINT="http://127.0.0.1:${api_port}/api/v1"
export OSTRA_NO_VERSION_CHECK=1
unset OSTRA_API_KEY OSTRA_API_KEY_FILE OSTRA_OUTPUT OSTRA_TIMEOUT OSTRA_CONNECT_TIMEOUT
ostra() { "$work/ostra" "$@"; }
# oj is a thin wrapper: it runs ostra with JSON output and drops the {"data": ...} envelope.
oj() { ostra "$@" -o json | jq -c 'if type == "object" and has("data") then .data else . end'; }

assert_eq() { # assert_eq <what> <got> <want>
  [ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"
  ok "$1"
}
assert_json() { # assert_json <what> <json> <jq filter that must be true>
  printf '%s' "$2" | jq -e "$3" >/dev/null || { printf '%s\n' "$2" >&2; fail "$1 ($3)"; }
  ok "$1"
}

start_api api

# --- auth -----------------------------------------------------------------------------
step "auth"
reg=$(oj register)
osp=$(printf '%s' "$reg" | jq -r .osp)
account_id=$(printf '%s' "$reg" | jq -r .account_id)
if [ -z "$osp" ] || [ "$osp" = null ]; then fail "register returned no osp"; fi
ok "auth register"
ostra login --osp "$osp" >/dev/null
ok "auth login"
assert_json "auth status" "$(oj auth status)" ".account_id == \"$account_id\" and .method == \"jwt\""
assert_json "account me" "$(oj account me)" ".id == \"$account_id\""
assert_json "account usage" "$(oj account usage)" '.triggers.current >= 0'
assert_json "account set-name" "$(oj account set-name Smoke)" '.display_name == "Smoke"'

# --- triggers, positional create ---------------------------------------------------------
step "triggers"
trig=$(oj triggers create smoke-trigger)
trig_id=$(printf '%s' "$trig" | jq -r .id)
assert_json "triggers create (positional name)" "$trig" '.name == "smoke-trigger"'
assert_json "triggers list" "$(oj triggers list)" ". | map(.id) | index(\"$trig_id\") != null"
assert_json "triggers get" "$(oj triggers get "$trig_id")" '.name == "smoke-trigger"'
assert_json "triggers update" "$(oj triggers update "$trig_id" --description "smoke")" '.description == "smoke"'

# --- events send / list / stats --measure ----------------------------------------------------
step "events"
ostra events send "$trig_id" --meta-json '{"cost_usd": 1.5, "kind": "a"}' >/dev/null
ostra events send "$trig_id" --meta cost_usd=2.25 --meta-str kind=b >/dev/null
printf '{"events":[{"metadata":{"cost_usd":3,"kind":"c"}}]}' >"$work/batch.json"
assert_json "events send --batch" "$(oj events send "$trig_id" --batch "$work/batch.json")" '.accepted == 1'
# Ingestion goes through a buffer that flushes every second.
events=""
for _ in $(seq 1 20); do
  events=$(oj events list "$trig_id" --from now-1h)
  [ "$(printf '%s' "$events" | jq '. | length')" -ge 3 ] && break
  sleep 1
done
assert_json "events list sees the 3 events" "$events" '(. | length) == 3 and all(.[]; .metadata.cost_usd != null)'
stats=$(oj events stats "$trig_id" --from now-1h --interval 1h --measure sum:cost_usd)
assert_json "events stats --measure sum:cost_usd" "$stats" '.measure == "sum:cost_usd" and .total_value == 6.75 and .total == 3'
assert_json "events stats (count)" "$(oj events stats "$trig_id" --from now-1h --interval 1h)" '.total == 3'

# --- groups ---------------------------------------------------------------------------------------
step "groups"
grp=$(oj groups create smoke-group --color "#a855f7" --icon bot)
grp_id=$(printf '%s' "$grp" | jq -r .id)
assert_json "groups create (positional name)" "$grp" '.name == "smoke-group"'
assert_json "groups list" "$(oj groups list)" ". | map(.id) | index(\"$grp_id\") != null"
assert_json "triggers update --group" "$(oj triggers update "$trig_id" --group "$grp_id")" ".group_id == \"$grp_id\""
assert_json "groups triggers" "$(oj groups triggers "$grp_id")" ". | length == 1"
assert_json "groups stats" "$(oj groups stats "$grp_id" --from now-1h --interval 1h)" '.total == 3'

# --- tenants -------------------------------------------------------------------------------------------
step "tenants"
ten=$(oj tenants create smoke-tenant)
ten_id=$(printf '%s' "$ten" | jq -r .id)
assert_json "tenants create (positional name)" "$ten" '.name == "smoke-tenant"'
assert_json "tenants list" "$(oj tenants list)" ". | map(.id) | index(\"$ten_id\") != null"
assert_json "tenants get" "$(oj tenants get "$ten_id")" '.role == "owner"'
assert_json "tenants update" "$(oj tenants update "$ten_id" --description smoke)" '.description == "smoke"'
assert_json "tenants members list" "$(oj tenants members list "$ten_id")" '. | length == 1'
inv=$(oj tenants invitations create "$ten_id" --role member)
assert_json "tenants invitations create" "$inv" '.role == "member" and (.token | length > 0)'
assert_json "tenants invitations list" "$(oj tenants invitations list "$ten_id")" '. | length == 1'
assert_json "tenants invitations show (preview)" "$(oj tenants invitations show "$(printf '%s' "$inv" | jq -r .token)")" '.role == "member"'
ostra tenants invitations revoke "$ten_id" "$(printf '%s' "$inv" | jq -r .id)" >/dev/null
ok "tenants invitations revoke"

# --- panes (JWT only) -----------------------------------------------------------------------------------------
step "panes"
pane=$(oj panes create --trigger "$trig_id" --name "Smoke pane" --viz bars --dimension metadata.kind --interval 1h)
pane_id=$(printf '%s' "$pane" | jq -r .id)
assert_json "panes create" "$pane" '.name == "Smoke pane" and .config.viz == "bars"'
assert_json "panes list --trigger" "$(oj panes list --trigger "$trig_id")" ". | map(.id) | index(\"$pane_id\") != null"
assert_json "panes update keeps the rest of the config" "$(oj panes update "$pane_id" --viz donut)" '.config.viz == "donut" and .config.dimension == "metadata.kind"'
ostra panes delete "$pane_id" >/dev/null
ok "panes delete"

# --- API keys -------------------------------------------------------------------------------------------------------
step "api keys"
key=$(oj api-keys create --name smoke --scopes "trigger:read:*")
key_id=$(printf '%s' "$key" | jq -r .id)
assert_json "api-keys create" "$key" '(.key | length > 0) and .name == "smoke"'
assert_json "api-keys list" "$(oj api-keys list)" ". | map(.id) | index(\"$key_id\") != null"
assert_json "an API key authenticates (triggers list)" "$(oj --api-key "$(printf '%s' "$key" | jq -r .key)" triggers list)" '. | length >= 1'
ostra api-keys delete "$key_id" >/dev/null
ok "api-keys delete"

# --- cleanup of the created objects ------------------------------------------------------------------------------------
step "deletes"
ostra tenants delete "$ten_id" --yes >/dev/null
ok "tenants delete"
ostra triggers delete "$trig_id" --force >/dev/null
ok "triggers delete"
ostra groups delete "$grp_id" --force >/dev/null
ok "groups delete"

# --- version warning ------------------------------------------------------------------------------------------------------
step "API version warning"
unset OSTRA_NO_VERSION_CHECK
warn=$(ostra triggers list -o json 2>&1 >/dev/null)
assert_eq "no warning from a dev API" "$warn" ""

stop_api
start_api api-old
ostra login --osp "$osp" >/dev/null
rm -f "$HOME/.config/ostra/api-version-check.json"
warn=$(ostra triggers list -o json 2>&1 >/dev/null)
case "$warn" in
  *"the API reports version v0.1.0"*) ok "an older API warns on stderr" ;;
  *) fail "no version warning from an old API, stderr was: '$warn'" ;;
esac
ostra triggers list -o json >/dev/null || fail "the command must still succeed against an old API"
ok "the command still succeeds against an old API"

printf '\nostra smoke test: %d checks passed\n' "$pass"
