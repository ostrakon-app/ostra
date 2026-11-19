#!/usr/bin/env bash
# Run web/public/install.sh against a local http server serving the layout of
# the web image's /bctl/ (scripts/stage-bctl-site.sh) built from the archives of
# scripts/build-bctl.sh.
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
script="${root}/web/public/install.sh"

work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

# serve <dir>: start a static server on a port the kernel picks (two jobs can share
# the machine), set $url to its root. -u: python buffers stdout when it is a file.
servers=0
serve() {
  servers=$((servers + 1))
  local log="${work}/server-${servers}.log" port=""
  python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$1" >"$log" 2>&1 &
  pids+=("$!")
  for _ in $(seq 1 50); do
    port=$(sed -n 's/^Serving HTTP on [^ ]* port \([0-9]*\).*/\1/p' "$log")
    [ -n "$port" ] && break
    sleep 0.1
  done
  if [ -z "$port" ]; then
    echo "FAIL: http server did not start" >&2
    cat "$log" >&2
    exit 1
  fi
  url="http://127.0.0.1:${port}"
}

# fails <label> <bindir> <cmd...>: the command must fail and install nothing.
fails() {
  local label=$1 bindir=$2
  shift 2
  if "$@"; then
    echo "FAIL: ${label}" >&2
    exit 1
  fi
  [ ! -e "${bindir}/bctl" ] || { echo "FAIL: ${label}: binary installed" >&2; exit 1; }
}

"${root}/scripts/stage-bctl-site.sh" "$version" "$dist" "${work}/site"
serve "${work}/site"
site=$url

echo "== latest resolved from /latest/VERSION"
BCTL_BASE_URL="${site}" BCTL_INSTALL_DIR="${work}/bin-latest" sh "$script"
got=$("${work}/bin-latest/bctl" version --quiet)
[ "$got" = "$version" ] || { echo "FAIL: installed version '$got', want '$version'" >&2; exit 1; }

echo "== explicit BCTL_VERSION, trailing slash on the base URL"
BCTL_VERSION="$version" BCTL_BASE_URL="${site}/" BCTL_INSTALL_DIR="${work}/bin-pinned" sh "$script"
got=$("${work}/bin-pinned/bctl" version --quiet)
[ "$got" = "$version" ] || { echo "FAIL: pinned version '$got', want '$version'" >&2; exit 1; }

echo "== unpublished version must fail with nothing installed"
fails "unpublished version was installed" "${work}/bin-missing" \
  env BCTL_VERSION=v9.9.9 BCTL_BASE_URL="${site}" BCTL_INSTALL_DIR="${work}/bin-missing" sh "$script"

echo "== unreachable site must fail with nothing installed"
fails "install worked without a site" "${work}/bin-down" \
  env BCTL_BASE_URL="http://127.0.0.1:9" BCTL_INSTALL_DIR="${work}/bin-down" sh "$script"

echo "== a non-version answer on /latest/VERSION must be rejected"
cp -r "${work}/site" "${work}/junk"
rm "${work}/junk/latest"
mkdir "${work}/junk/latest"
echo '<!doctype html><title>spa</title>' > "${work}/junk/latest/VERSION"
serve "${work}/junk"
fails "html was accepted as a version" "${work}/bin-junk" \
  env BCTL_BASE_URL="${url}" BCTL_INSTALL_DIR="${work}/bin-junk" sh "$script"

echo "== corrupted checksum must be rejected"
cp -r "${work}/site" "${work}/bad"
sed -i 's/^./z/' "${work}/bad/${version}/SHA256SUMS"
serve "${work}/bad"
fails "tampered checksum was accepted" "${work}/bad-bin" \
  env BCTL_BASE_URL="${url}" BCTL_INSTALL_DIR="${work}/bad-bin" sh "$script"

echo "== truncated script must install nothing"
head -c "$(($(wc -c < "$script") - 20))" "$script" > "${work}/truncated.sh"
BCTL_BASE_URL="${site}" BCTL_INSTALL_DIR="${work}/bin-trunc" sh "${work}/truncated.sh" >/dev/null 2>&1 || true
[ ! -e "${work}/bin-trunc/bctl" ] || { echo "FAIL: truncated script installed bctl" >&2; exit 1; }

echo "install.sh OK"
