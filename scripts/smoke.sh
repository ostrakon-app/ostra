#!/usr/bin/env bash
# Smoke test of the ostra CLI against the Ostrakon API image (BEC-318, BEC-343).
#
# Starts throwaway timescaledb and redis containers and the API image on a private Docker
# network, builds ostra from this checkout, then runs ostra for real: auth, triggers (positional
# create), events send / list / stats --measure, groups, tenants, panes, API keys, account, hook
# setup and one hook event, and the API version warning. Everything is removed on exit. It needs docker, go, curl, jq and openssl.
#
#   scripts/smoke.sh
#
# Environment:
#   OSTRA_SMOKE_API_IMAGE  the API image (default ghcr.io/ostrakon-app/api:latest); a locally built
#                          image works too: `docker build -t ostrakon-api:local ./api` in the ostrakon repo
#
# Not part of `go test ./...`: it needs Docker and a few minutes. Run it after touching the CLI, the
# generated client or openapi.json. The `smoke` job of ci.yml runs it.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
image=${OSTRA_SMOKE_API_IMAGE:-ghcr.io/ostrakon-app/api:latest}
for tool in docker go curl jq openssl; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 2; }
done

work=$(mktemp -d)
suffix="ostra-smoke-$$"
cleanup() {
  docker rm -f "${suffix}-api" "${suffix}-db" "${suffix}-redis" >/dev/null 2>&1 || true
  docker network rm "${suffix}-net" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

pass=0
step() { printf '\n== %s\n' "$*"; }
ok() { pass=$((pass + 1)); printf 'ok   %s\n' "$*"; }
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# --- infrastructure -------------------------------------------------------------
db_pass=$(openssl rand -hex 12)
step "start timescaledb, redis and the API ($image)"
docker network create "${suffix}-net" >/dev/null
docker run -d --name "${suffix}-db" --network "${suffix}-net" --network-alias db \
  -e POSTGRES_USER=smoke -e POSTGRES_PASSWORD="$db_pass" -e POSTGRES_DB=smoke \
  timescale/timescaledb:2.24.0-pg16 >/dev/null
docker run -d --name "${suffix}-redis" --network "${suffix}-net" --network-alias redis \
  redis:7-alpine >/dev/null

for _ in $(seq 1 60); do
  # The image restarts postgres once after its init scripts: ask over TCP, not the socket.
  docker exec "${suffix}-db" pg_isready -h 127.0.0.1 -U smoke -d smoke >/dev/null 2>&1 && break
  sleep 1
done
docker exec "${suffix}-db" pg_isready -h 127.0.0.1 -U smoke -d smoke >/dev/null || fail "postgres did not become ready"
sleep 2 # let the init-time restart finish

# The image entrypoint applies the migrations before serving. Every setting is an OSTRAKON_* variable.
docker run -d --name "${suffix}-api" --network "${suffix}-net" -p 127.0.0.1::3000 \
  -e OSTRAKON_DATABASE_HOST=db -e OSTRAKON_DATABASE_PORT=5432 \
  -e OSTRAKON_DATABASE_USER=smoke -e OSTRAKON_DATABASE_DATABASE=smoke \
  -e OSTRAKON_DATABASE_PASSWORD="$db_pass" -e OSTRAKON_DATABASE_SSL_MODE=disable \
  -e OSTRAKON_REDIS_HOST=redis -e OSTRAKON_REDIS_PORT=6379 \
  -e OSTRAKON_AUTH_JWT_SECRET="$(openssl rand -hex 32)" \
  -e OSTRAKON_COOKIE_SECURE=false \
  "$image" >/dev/null || fail "could not start $image (is it published and pullable?)"
api_port=$(docker port "${suffix}-api" 3000/tcp | head -n 1 | sed 's/.*://')
[ -n "$api_port" ] || fail "no host port for the API"

step "build ostra"
(cd "$root" && go build -o "$work/ostra" ./cmd/ostra)

step "wait for the API"
for _ in $(seq 1 90); do
  curl -fsS "http://127.0.0.1:${api_port}/health" >/dev/null 2>&1 && break
  docker inspect -f '{{.State.Running}}' "${suffix}-api" 2>/dev/null | grep -qx true \
    || { docker logs "${suffix}-api" >&2 || true; fail "the API container exited"; }
  sleep 1
done
curl -fsS "http://127.0.0.1:${api_port}/health" >/dev/null 2>&1 || { docker logs "${suffix}-api" >&2 || true; fail "the API did not answer /health"; }
ok "the API answers /health"

# --- ostra helpers ---------------------------------------------------------------
export HOME="$work/home"
mkdir -p "$HOME"
export XDG_STATE_HOME="$work/state"
export OSTRA_ENDPOINT="http://127.0.0.1:${api_port}/api/v1"
export OSTRA_NO_VERSION_CHECK=1
unset OSTRA_API_KEY OSTRA_API_KEY_FILE OSTRA_OUTPUT OSTRA_TIMEOUT OSTRA_CONNECT_TIMEOUT
# The former BCTL_* names are read as a fallback: a variable of the caller must not leak in.
for v in $(compgen -e | grep '^BCTL_' || true); do unset "$v"; done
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


# --- auth -----------------------------------------------------------------------------
step "auth"
smoke_pass="smoke-password-$(openssl rand -hex 8)"
reg=$(printf '%s\n' "$smoke_pass" | oj register --username smokeuser --email smoke@example.com --password-stdin)
account_id=$(printf '%s' "$reg" | jq -r .account_id)
if [ -z "$account_id" ] || [ "$account_id" = null ]; then fail "register returned no account_id"; fi
ok "auth register"
printf '%s\n' "$smoke_pass" | ostra login --identifier smokeuser --password-stdin >/dev/null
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

# --- hook setup ---------------------------------------------------------------------------------------------------------
step "hook setup"
export XDG_CACHE_HOME="$work/cache"
unset OSTRA_HOOK_API_KEY OSTRA_HOOK_CONFIG
assert_json "hook setup --dry-run creates nothing" "$(oj hook setup codex --dry-run)" '.dry_run and .complete and .key.status == "would_create"'
assert_json "no trigger after the dry run" "$(oj triggers list)" 'all(.[]; .name | startswith("codex-") | not)'
setup=$(oj hook setup codex)
assert_json "hook setup" "$setup" '.complete and .changed and .key.status == "created" and .group.status == "created" and (.triggers | length == 9 and all(.[]; .status == "created"))'
hook_key_file=$(printf '%s' "$setup" | jq -r .key.file)
[ -s "$hook_key_file" ] || fail "hook setup wrote no key file"
assert_eq "the key is bound to its server" "$(jq -r .agents.codex.api_url "$HOME/.config/ostra/hooks.json")" "$OSTRA_ENDPOINT"
assert_eq "hook key file mode" "$(find "$hook_key_file" -perm 600)" "$hook_key_file"
assert_json "hook setup twice changes nothing" "$(oj hook setup codex)" '.complete and (.changed | not) and .key.status == "kept"'
prompt_id=$(printf '%s' "$setup" | jq -r '.triggers[] | select(.name == "codex-user-prompt") | .id')
printf '{"session_id":"smoke","turn_id":"t1"}' | ostra hook codex UserPromptSubmit
# The hook detaches the send.
hook_events=""
for _ in $(seq 1 20); do
  hook_events=$(oj events list "$prompt_id" --from now-1h)
  [ "$(printf '%s' "$hook_events" | jq '. | length')" -ge 1 ] && break
  sleep 1
done
assert_json "the hook delivers with the key setup created" "$hook_events" '(. | length) == 1'

# --- cleanup of the created objects ------------------------------------------------------------------------------------
step "deletes"
ostra tenants delete "$ten_id" --yes >/dev/null
ok "tenants delete"
ostra triggers delete "$trig_id" --force >/dev/null
ok "triggers delete"
ostra groups delete "$grp_id" --force >/dev/null
ok "groups delete"

# --- version warning ------------------------------------------------------------------------------------------------------
# A released API is at least the version ostra expects, a main-<sha> build is not semver: both stay silent.
step "API version warning"
unset OSTRA_NO_VERSION_CHECK
rm -f "$HOME/.config/ostra/api-version-check.json"
warn=$(ostra triggers list -o json 2>&1 >/dev/null)
assert_eq "no version warning from this API" "$warn" ""

printf '\nostra smoke test: %d checks passed\n' "$pass"
