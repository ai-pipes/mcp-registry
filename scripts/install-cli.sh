#!/bin/sh
# mcp-registry: install or update the client CLI skills-registry on this machine (Linux or macOS).
#
#   curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.sh | sh
#   curl -fsSL .../install-cli.sh | sh -s -- --version 3.0.0 --dir ~/bin --verify-attestation
#
# What it does, in order: detects the OS (Linux, Darwin) and the architecture (amd64, arm64); finds
# the newest 3.x release that has a binary for them (GitHub's release list; no drafts, no
# prereleases, never another major), or takes the one --version names; stops there when that
# version is installed already; downloads skills-registry-<os>-<arch> and SHA256SUMS of that release
# from its GitHub Release page; checks the binary's SHA-256 against SHA256SUMS (sha256sum or
# shasum -a 256) and refuses a mismatch; with --verify-attestation also checks its build provenance
# with `gh attestation verify`; runs it once (`--version` must print the release); then moves it into
# place as <dir>/skills-registry in one rename, so a failed run leaves an earlier install as it was.
# On macOS it removes the quarantine attribute if the file has one. It never calls sudo.
#
# Running it again updates to the newest 3.x release (`skills-registry self-update` does the same).
# Windows: scripts/install-cli.ps1 in PowerShell.
#
# Options:
#   --version <x.y.z>     install exactly this release (3.0.0 or later, any major) instead of the
#                         newest 3.x
#   --dir <directory>     install into this directory (default: $SKILLS_REGISTRY_INSTALL_DIR, else
#                         /usr/local/bin as root and ~/.local/bin otherwise; created if missing)
#   --verify-attestation  also verify the binary's build provenance with the GitHub CLI
#                         (gh attestation verify; needs gh, logged in)
#   -h, --help            this text
# Exit codes: 0 installed or up to date, 1 failed (nothing changed), 2 wrong invocation.
# Environment: SKILLS_REGISTRY_INSTALL_DIR (as --dir). For testing: SKILLS_REGISTRY_CLI_BASE_URL
# replaces https://github.com/ai-pipes/mcp-registry/releases/download (a URL or a local directory
# holding v<x.y.z>/<assets>, and releases.json in the shape of GitHub's release list, which then
# replaces the list), and SKILLS_REGISTRY_UNAME_S / SKILLS_REGISTRY_UNAME_M what `uname -s` /
# `uname -m` report.
set -eu

# The major this installer belongs to: it installs the newest release of it.
MAJOR=3
REPO=ai-pipes/mcp-registry
VERSION=
DIR=${SKILLS_REGISTRY_INSTALL_DIR:-}
ATTEST=no
TMP=

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
usage_error() { printf 'error: %s (try --help)\n' "$*" >&2; exit 2; }
usage() { sed -n '2,/^set -eu/p' "$0" 2>/dev/null | sed -e '/^set -eu/d' -e 's/^# \{0,1\}//'; }
cleanup() { [ -z "$TMP" ] || rm -rf "$TMP"; }

# fetch <URL or local path> <destination>: 0, or 1 when it cannot be had.
fetch() {
  case $1 in
    http://* | https://*) curl -fsSL --retry 3 --connect-timeout 30 --max-time 600 -o "$2" "$1" ;;
    *) [ -r "$1" ] && cp "$1" "$2" ;;
  esac
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

# newest_release <release list JSON>: the highest v<MAJOR>.<minor>.<patch> tag that is neither a
# draft nor a prerelease and has $asset, without the v; nothing when there is none. A string value
# in JSON cannot hold an unescaped quote, so these key patterns match only real keys (a release's
# body text cannot fake one); GitHub lists tag_name before draft, prerelease and the assets.
newest_release() {
  grep -Eo '"(tag_name|draft|prerelease|name)"[[:space:]]*:[[:space:]]*("([^"\\]|\\.)*"|true|false)' "$1" |
    awk -v major="$MAJOR" -v asset="$asset" '
      function consider(   v) {
        if (tag !~ ("^v" major "\\.[0-9]+\\.[0-9]+$") || drafts != 1 || pres != 1 || draft || pre || !has) return
        split(substr(tag, 2), v, ".")
        if (best == "" || v[2] + 0 > bmin || (v[2] + 0 == bmin && v[3] + 0 > bpat)) {
          best = substr(tag, 2); bmin = v[2] + 0; bpat = v[3] + 0
        }
      }
      {
        key = $0; sub(/^"/, "", key); sub(/".*/, "", key)
        val = $0; sub(/^"[a-z_]*"[[:space:]]*:[[:space:]]*/, "", val); sub(/^"/, "", val); sub(/"$/, "", val)
        if (key == "tag_name") { consider(); tag = val; drafts = pres = draft = pre = has = 0; next }
        if (key == "draft") { drafts++; draft = (val == "true") }
        else if (key == "prerelease") { pres++; pre = (val == "true") }
        else if (key == "name" && val == asset) has = 1
      }
      END { consider(); if (best != "") print best }'
}

# Everything runs inside main, called on the last line: with `curl ... | sh` the shell reads the
# script from stdin, so it must have read all of it before any command can touch stdin.
main() {
while [ $# -gt 0 ]; do
  case $1 in
    --version) [ $# -ge 2 ] || usage_error "--version needs a value"; VERSION=${2#v}; shift 2 ;;
    --dir) [ $# -ge 2 ] || usage_error "--dir needs a value"; DIR=$2; shift 2 ;;
    --verify-attestation) ATTEST=yes; shift ;;
    -h | --help)
      if [ -f "$0" ]; then usage; else say "See the header of scripts/install-cli.sh in the repository."; fi
      exit 0 ;;
    *) usage_error "unknown option: $1" ;;
  esac
done

if [ -n "$VERSION" ]; then
  case $VERSION in
    *[!0-9.]* | .* | *. | *..*) usage_error "--version must look like 3.0.0, got '${VERSION}'" ;;
  esac
  [ "$(printf '%s\n' "$VERSION" | tr -cd . | wc -c | tr -d ' ')" = 2 ] ||
    usage_error "--version must look like 3.0.0, got '${VERSION}'"
  [ "${VERSION%%.*}" -ge 3 ] || usage_error "the client CLI is released from 3.0.0 on, not ${VERSION}"
fi

ROOT=${SKILLS_REGISTRY_CLI_BASE_URL:-https://github.com/${REPO}/releases/download}
ROOT=${ROOT%/}
if [ -n "${SKILLS_REGISTRY_CLI_BASE_URL:-}" ]; then
  RELEASES="${ROOT}/releases.json"
else
  RELEASES="https://api.github.com/repos/${REPO}/releases?per_page=100"
fi

uname_s=${SKILLS_REGISTRY_UNAME_S:-$(uname -s)}
uname_m=${SKILLS_REGISTRY_UNAME_M:-$(uname -m)}
case $uname_s in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  MINGW* | MSYS* | CYGWIN* | Windows_NT)
    die "this is the installer for Linux and macOS; on Windows run in PowerShell:
  irm https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.ps1 | iex" ;;
  *) die "unsupported operating system: ${uname_s} (binaries exist for Linux, macOS and Windows: https://github.com/${REPO}/releases)" ;;
esac
case $uname_m in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "unsupported architecture: ${uname_m} (binaries exist for amd64 and arm64)" ;;
esac
# A shell under Rosetta reports x86_64 on an Apple silicon Mac: take the native binary.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ -z "${SKILLS_REGISTRY_UNAME_M:-}" ] &&
  [ "$(sysctl -in sysctl.proc_translated 2>/dev/null)" = 1 ]; then
  arch=arm64
fi
asset="skills-registry-${os}-${arch}"

if [ -z "$DIR" ]; then
  if [ "$(id -u)" = 0 ]; then
    DIR=/usr/local/bin
  else
    [ -n "${HOME:-}" ] || die "HOME is not set: choose a directory with --dir"
    DIR="${HOME}/.local/bin"
  fi
fi
DIR=${DIR%/}
[ -n "$DIR" ] || DIR=/
target="${DIR}/skills-registry"

command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 ||
  die "neither sha256sum nor shasum is installed: the download cannot be checked"
case $ROOT in
  http://* | https://*) command -v curl >/dev/null 2>&1 || die "curl is needed to download from ${ROOT}" ;;
esac
if [ "$ATTEST" = yes ]; then
  command -v gh >/dev/null 2>&1 ||
    die "--verify-attestation needs the GitHub CLI (gh, https://cli.github.com); install it or run without the option"
fi

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
TMP=$(mktemp -d "${TMPDIR:-/tmp}/skills-registry-install.XXXXXX") || die "cannot create a temporary directory"

if [ -z "$VERSION" ]; then
  step "Finding the newest ${MAJOR}.x release"
  fetch "$RELEASES" "$TMP/releases.json" ||
    die "cannot read the release list ${RELEASES} (GitHub allows 60 such requests an hour without a token: try again later, or name a release with --version <x.y.z>; https://github.com/${REPO}/releases)"
  VERSION=$(newest_release "$TMP/releases.json")
  [ -n "$VERSION" ] ||
    die "the release list names no ${MAJOR}.x release with ${asset}: name one with --version <x.y.z> (https://github.com/${REPO}/releases)"
  say "${VERSION}"
fi

current=
if [ -x "$target" ]; then
  current=$("$target" --version 2>/dev/null </dev/null | sed -n 's/^skills-registry \([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)$/\1/p') || current=
fi

if [ "$current" = "$VERSION" ]; then
  step "skills-registry ${VERSION} is already installed in ${DIR}: up to date"
else
  BASE="${ROOT}/v${VERSION}"
  step "Downloading ${asset} ${VERSION}"
  fetch "${BASE}/SHA256SUMS" "$TMP/SHA256SUMS" || die "cannot download ${BASE}/SHA256SUMS"
  fetch "${BASE}/${asset}" "$TMP/$asset" || die "cannot download ${BASE}/${asset}"
  say "from ${BASE}"

  step "Checking its SHA-256 against SHA256SUMS"
  want=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$TMP/SHA256SUMS")
  case $want in
    '') die "SHA256SUMS has no entry for ${asset}" ;;
    *[!0-9a-fA-F]*) die "SHA256SUMS has more than one entry, or a malformed one, for ${asset}" ;;
  esac
  [ "${#want}" -eq 64 ] || die "SHA256SUMS has a malformed entry for ${asset}"
  got=$(sha256_of "$TMP/$asset")
  want=$(printf '%s' "$want" | tr 'A-F' 'a-f')
  [ "$got" = "$want" ] || die "checksum mismatch for ${asset}: SHA256SUMS says ${want}, the download is ${got}; nothing was installed"
  say "ok (${got})"

  if [ "$ATTEST" = yes ]; then
    step "Verifying the build provenance (gh attestation verify)"
    gh attestation verify "$TMP/$asset" -R "$REPO" --source-ref "refs/tags/v${VERSION}" </dev/null ||
      die "gh attestation verify refused ${asset}; nothing was installed"
  fi

  chmod 755 "$TMP/$asset"
  if [ "$os" = darwin ] && xattr -p com.apple.quarantine "$TMP/$asset" >/dev/null 2>&1; then
    xattr -d com.apple.quarantine "$TMP/$asset" 2>/dev/null || true
  fi
  printed=$("$TMP/$asset" --version 2>&1 </dev/null) || die "the downloaded binary does not run here: ${printed}"
  [ "$printed" = "skills-registry ${VERSION}" ] ||
    die "the downloaded binary reports '${printed}', expected 'skills-registry ${VERSION}'; nothing was installed"

  step "Installing into ${DIR}"
  mkdir -p "$DIR" 2>/dev/null && [ -w "$DIR" ] ||
    die "cannot write to ${DIR}: run again with sudo, or choose another directory with --dir"
  # Copy next to the target, then rename over it: the rename is atomic within one directory.
  staged="${DIR}/.skills-registry.install.$$"
  cp "$TMP/$asset" "$staged" || { rm -f "$staged"; die "cannot write to ${DIR}"; }
  chmod 755 "$staged"
  mv -f "$staged" "$target" || { rm -f "$staged"; die "cannot replace ${target}"; }
  if [ -n "$current" ]; then
    say "updated ${current} -> ${VERSION}: ${target}"
  else
    say "installed ${target}"
  fi
  say "$("$target" --version </dev/null)"
fi

case ":${PATH:-}:" in
  *":${DIR}:"*)
    found=$(command -v skills-registry 2>/dev/null || true)
    if [ -n "$found" ] && [ "$found" != "$target" ]; then
      say ""
      say "warning: another skills-registry comes first on your PATH: ${found}"
      say "  (skills-registry's earlier TypeScript CLI? remove it from your PATH)"
    fi ;;
  *)
    case ${SHELL:-} in
      */zsh) rc="${HOME:-~}/.zshrc" ;;
      */bash) if [ "$os" = darwin ]; then rc="${HOME:-~}/.bash_profile"; else rc="${HOME:-~}/.bashrc"; fi ;;
      *) rc="${HOME:-~}/.profile" ;;
    esac
    say ""
    say "warning: ${DIR} is not on your PATH. Add it, then open a new terminal:"
    case ${SHELL:-} in
      */fish) say "  fish_add_path ${DIR}" ;;
      *) say "  echo 'export PATH=\"${DIR}:\$PATH\"' >> ${rc}" ;;
    esac ;;
esac

step "Next: log in to your gateway"
say "Create a token on the gateway's Tokens page (My agents in the menu), then run:"
say "  skills-registry login <your gateway URL>"
say "and paste the token (read without echo; on a pipe, from stdin). Then: skills-registry help"
say "Update later with: skills-registry self-update (or run this installer again)"
}

main "$@"
