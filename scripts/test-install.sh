#!/usr/bin/env bash
# Run web/public/install.sh against a local http server serving the archives
# built by scripts/build-bctl.sh.
#
#   scripts/test-install.sh <version> <distdir>
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <version> <distdir>" >&2
  exit 2
fi

version=$1
dist=$(cd "$2" && pwd)
root=$(cd "$(dirname "$0")/.." && pwd)

work=$(mktemp -d)
server_pid=
cleanup() {
  [ -z "$server_pid" ] || kill "$server_pid" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

port=$((20000 + RANDOM % 20000))
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$dist" >/dev/null 2>&1 &
server_pid=$!
sleep 1

export BCTL_VERSION="$version"
export BCTL_BASE_URL="http://127.0.0.1:${port}"
export BCTL_INSTALL_DIR="${work}/bin"

echo "== install"
sh "$root/web/public/install.sh"
got=$("${BCTL_INSTALL_DIR}/bctl" version --quiet)
[ "$got" = "$version" ] || { echo "FAIL: installed version '$got', want '$version'" >&2; exit 1; }

echo "== corrupted checksum must be rejected"
cp -r "$dist" "${work}/bad"
sed -i 's/^./0/' "${work}/bad/SHA256SUMS"
port2=$((port + 1))
python3 -m http.server "$port2" --bind 127.0.0.1 --directory "${work}/bad" >/dev/null 2>&1 &
bad_pid=$!
sleep 1
if BCTL_BASE_URL="http://127.0.0.1:${port2}" BCTL_INSTALL_DIR="${work}/bad-bin" \
  sh "$root/web/public/install.sh"; then
  kill "$bad_pid" 2>/dev/null || true
  echo "FAIL: tampered checksum was accepted" >&2
  exit 1
fi
kill "$bad_pid" 2>/dev/null || true
[ ! -e "${work}/bad-bin/bctl" ] || { echo "FAIL: binary installed despite bad checksum" >&2; exit 1; }

echo "install.sh OK"
