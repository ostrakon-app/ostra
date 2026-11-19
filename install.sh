#!/bin/sh
# Install bctl, the BeCounted CLI.
#
#   curl -fsSL https://ostrakon.dev/install.sh | sh
#
# Environment:
#   BCTL_VERSION      release tag to install (default: the version deployed on the
#                     site, read from <base>/latest/VERSION), e.g. v0.7.0
#   BCTL_INSTALL_DIR  target directory (default: $HOME/.local/bin), no sudo needed
#   BCTL_BASE_URL     root of the downloads (default: https://ostrakon.dev/bctl);
#                     files live at <base>/<version>/bctl_<version>_<os>_<arch>.tar.gz
#                     and <base>/<version>/SHA256SUMS
#
# Nothing is fetched from GitHub: the site serves the version it runs (the repo
# is private). Older versions are not served here.
#
# Everything that runs is inside main(), called on the last line: a download cut
# short leaves an unterminated function (a syntax error) or no call at all, so
# a partial script never installs anything.
set -eu

say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

# fetch <url> [outfile]: print to stdout, or write to outfile.
fetch() {
  if have curl; then
    if [ $# -ge 2 ]; then curl -fsSL -o "$2" "$1"; else curl -fsSL "$1"; fi
  else
    if [ $# -ge 2 ]; then wget -q -O "$2" "$1"; else wget -q -O - "$1"; fi
  fi
}

sha256() {
  if have sha256sum; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

main() {
  have curl || have wget || die "curl or wget is required"
  have sha256sum || have shasum || die "sha256sum or shasum is required"

  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "unsupported OS: $(uname -s) (bctl ships for linux and darwin)" ;;
  esac

  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "unsupported architecture: $(uname -m) (bctl ships for amd64 and arm64)" ;;
  esac

  base=${BCTL_BASE_URL:-https://ostrakon.dev/bctl}
  base=${base%/}

  version=${BCTL_VERSION:-}
  if [ -z "$version" ]; then
    say "Looking up the latest version"
    raw=$(fetch "${base}/latest/VERSION") || die "could not fetch ${base}/latest/VERSION, set BCTL_VERSION or BCTL_BASE_URL"
    version=$(printf '%s' "$raw" | tr -d '[:space:]' | cut -c1-64)
  fi
  case "$version" in
    *[!A-Za-z0-9._-]*) die "invalid version '${version}', expected something like v0.7.0" ;;
    v[0-9]*) ;;
    *) die "invalid version '${version}', expected something like v0.7.0" ;;
  esac

  release="${base}/${version}"
  dir=${BCTL_INSTALL_DIR:-$HOME/.local/bin}
  archive="bctl_${version}_${os}_${arch}.tar.gz"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT INT TERM

  say "Downloading ${archive}"
  fetch "${release}/${archive}" "${tmp}/${archive}" ||
    die "download failed: ${release}/${archive} (only the version deployed on the site is served)"
  fetch "${release}/SHA256SUMS" "${tmp}/SHA256SUMS" || die "download failed: ${release}/SHA256SUMS"

  expected=$(awk -v f="$archive" '$2 == f { print $1 }' "${tmp}/SHA256SUMS")
  [ -n "$expected" ] || die "${archive} is not listed in SHA256SUMS"
  actual=$(sha256 "${tmp}/${archive}")
  [ "$expected" = "$actual" ] || die "checksum mismatch for ${archive} (expected ${expected}, got ${actual})"
  say "Checksum OK"

  tar -xzf "${tmp}/${archive}" -C "$tmp" bctl
  mkdir -p "$dir"
  cp "${tmp}/bctl" "${dir}/bctl.new"
  chmod 755 "${dir}/bctl.new"
  mv -f "${dir}/bctl.new" "${dir}/bctl"

  say "Installed $("${dir}/bctl" version --quiet) to ${dir}/bctl"

  case ":${PATH}:" in
    *":${dir}:"*) ;;
    *) say "Note: ${dir} is not in your PATH. Add it, e.g.: export PATH=\"${dir}:\$PATH\"" ;;
  esac
}

main "$@"
