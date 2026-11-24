#!/usr/bin/env bash
# Build the bctl release archives and their checksums.
#
#   scripts/build-bctl.sh <version> <commit> <date> <outdir>
#
# Writes bctl_<version>_<os>_<arch>.tar.gz (ostra + bctl + LICENSE) for linux/darwin x
# amd64/arm64 and a SHA256SUMS file into <outdir>. Used by release.yml and by the
# dry run in bctl-release-check.yml; run it locally the same way.
#
# The CLI is now `ostra`. The archive keeps its bctl_ name and a `bctl` entry (a
# copy of the same binary, which prints a deprecation notice when run under that
# name) because install.sh, `update` and the download site still look for them.
set -euo pipefail

if [ "$#" -ne 4 ]; then
  echo "usage: $0 <version> <commit> <date> <outdir>" >&2
  exit 2
fi

version=$1
commit=$2
date=$3
outdir=$4

root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$outdir"
outdir=$(cd "$outdir" && pwd)

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

ldflags="-s -w -X main.Version=${version} -X main.Commit=${commit} -X main.BuildDate=${date}"

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os=${target%/*}
  arch=${target#*/}
  name="bctl_${version}_${os}_${arch}"
  dir="${stage}/${name}"
  mkdir -p "$dir"

  echo "building ${name}"
  (cd "$root/api" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "$ldflags" -o "${dir}/ostra" ./cmd/ostra)
  cp "${dir}/ostra" "${dir}/bctl"
  cp "$root/LICENSE" "$dir/LICENSE"

  tar -C "$dir" -czf "${outdir}/${name}.tar.gz" ostra bctl LICENSE
done

(cd "$outdir" && sha256sum bctl_"${version}"_*.tar.gz > SHA256SUMS)
echo "done:"
ls -l "$outdir"
