#!/usr/bin/env bash
# The client CLI's release assets (make cli-dist; the release workflow's cli job attaches them to the
# GitHub Release): in dist/cli/, one static binary per platform, skills-registry-<os>-<arch>[.exe],
# built from cmd/skills-registry at the version in VERSION; NOTICES, a copy of
# third_party/cli/NOTICES (the licences of the Go modules the binaries link, kept current by
# tools/notices); and SHA256SUMS over all of them (sha256sum format, file names only).
# Run from anywhere; dist/cli/ must not exist yet (make cli-dist removes it first).
set -euo pipefail

cd "$(dirname "$0")/.."
version="$(tr -d '[:space:]' < VERSION)"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "cli-dist: VERSION must hold MAJOR.MINOR.PATCH, got '$version'" >&2; exit 1; }
out=dist/cli
[ ! -e "$out" ] || { echo "cli-dist: $out already exists: remove it first (make cli-dist does)" >&2; exit 1; }
mkdir -p "$out"

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  ext=''
  [ "$os" = windows ] && ext=.exe
  name="skills-registry-$os-$arch$ext"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/$name" ./cmd/skills-registry
  echo "built $out/$name"
done
cp third_party/cli/NOTICES "$out/NOTICES"

cd "$out"
files=(skills-registry-* NOTICES)
if command -v sha256sum >/dev/null; then
  sha256sum "${files[@]}" > SHA256SUMS
else
  shasum -a 256 "${files[@]}" > SHA256SUMS
fi
echo "wrote $out/SHA256SUMS"
