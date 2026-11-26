#!/usr/bin/env bash
# Build the release archives, their checksums and the VERSION file.
#
#   scripts/build-archives.sh <version> <commit> <date> <outdir>
#
# Writes ostra_<version>_<os>_<arch>.tar.gz (ostra + LICENSE) for linux/darwin x amd64/arm64,
# a SHA256SUMS file and a VERSION file (the tag and a newline) into <outdir>. These are the
# assets of a GitHub release (release.yml); install.sh and `ostra update` read them. The dry run
# of ci.yml runs it with a dummy version, nothing is published. Run it locally the same way.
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
  name="ostra_${version}_${os}_${arch}"
  dir="${stage}/${name}"
  mkdir -p "$dir"

  echo "building ${name}"
  (cd "$root" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "$ldflags" -o "${dir}/ostra" ./cmd/ostra)
  cp "$root/LICENSE" "$dir/LICENSE"

  tar -C "$dir" -czf "${outdir}/${name}.tar.gz" ostra LICENSE
done

(cd "$outdir" && sha256sum ostra_"${version}"_*.tar.gz > SHA256SUMS)
printf '%s\n' "$version" > "${outdir}/VERSION"
echo "done:"
ls -l "$outdir"
