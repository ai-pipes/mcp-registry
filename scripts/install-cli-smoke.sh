#!/usr/bin/env bash
# Smoke test of scripts/install-cli.sh (the client CLI's installer for Linux and macOS), run the
# documented way (the script piped into `sh`) against release assets built from this tree: make
# cli-dist, or the directory INSTALL_CLI_SMOKE_DIST names (not rebuilt then), as release v<VERSION>,
# and a host binary built here as the next patch release, behind a fake release list
# (SKILLS_REGISTRY_CLI_BASE_URL: <root>/v<x.y.z>/<assets> and <root>/releases.json). Checks: the
# newest release of VERSION's major is picked (drafts, prereleases, other majors, suffixed tags,
# releases without the asset and a body that quotes a tag are skipped; pretty and compact JSON);
# an install into --dir, SKILLS_REGISTRY_INSTALL_DIR and the default ~/.local/bin (a temporary HOME)
# reports the version; a rerun is "up to date", then "updated" once a newer release is listed, and
# --version installs an exact one; the same over HTTP when python3 is there; a corrupted SHA256SUMS,
# a corrupted binary, a missing entry or asset and an unreadable or empty release list are refused
# with nothing installed and an earlier install left as it was; --verify-attestation calls gh (a
# fake one) and a refusal from it installs nothing; unknown options and a bad --version exit 2; an
# unsupported OS or architecture is refused (SKILLS_REGISTRY_UNAME_S/_M); no temporary file is left.
# Never touches the real HOME, PATH or /usr/local/bin. Needs Go (the next release's binary).
#   bash scripts/install-cli-smoke.sh
#   INSTALL_CLI_SMOKE_DIST=dist/cli bash scripts/install-cli-smoke.sh
set -euo pipefail
cd "$(dirname "$0")/.."

fail() { echo "FAIL: $*" >&2; exit 1; }

version="$(tr -d '[:space:]' < VERSION)"
IFS=. read -r major minor patch <<<"$version"
next="$major.$minor.$((patch + 1))"
if [ -n "${INSTALL_CLI_SMOKE_DIST:-}" ]; then
  dist="$(cd "$INSTALL_CLI_SMOKE_DIST" && pwd)"
else
  echo "==> make cli-dist"
  make cli-dist >/dev/null
  dist="$PWD/dist/cli"
fi
[ -f "$dist/SHA256SUMS" ] || fail "$dist has no SHA256SUMS"

case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) fail "run this on Linux or macOS" ;; esac
case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) fail "unsupported machine $(uname -m)" ;; esac
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -in sysctl.proc_translated 2>/dev/null)" = 1 ]; then arch=arm64; fi
asset="skills-registry-$os-$arch"
[ -f "$dist/$asset" ] || fail "$dist has no $asset"

work="$(mktemp -d)"
server_pid=""
trap '[ -z "$server_pid" ] || kill "$server_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
mkdir -p "$work/tmp" "$work/home"

sums() { (cd "$1" && if command -v sha256sum >/dev/null; then sha256sum -- *; else shasum -a 256 -- *; fi) >"$work/SHA256SUMS.new" && mv "$work/SHA256SUMS.new" "$1/SHA256SUMS"; }

# The release root: v<VERSION> (the dist) and v<next> (a host binary reporting <next>).
root="$work/root"
mkdir -p "$root/v$next"
cp -R "$dist" "$root/v$version"
echo "==> go build ($asset $next)"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$next" -o "$root/v$next/$asset" ./cmd/skills-registry
sums "$root/v$next"

# release <tag> <draft> <prerelease> <asset names...>: one release in GitHub's JSON shape.
release() {
  local tag=$1 draft=$2 pre=$3 names="" n
  shift 3
  for n in "$@"; do names="$names{\"url\": \"https://example.invalid/a\", \"id\": 1, \"name\": \"$n\", \"label\": \"\", \"uploader\": {\"login\": \"bot\"}},"; done
  printf '{"url": "https://example.invalid/r", "author": {"login": "bot", "id": 1}, "tag_name": "%s", "name": "mcp-registry %s", "draft": %s, "prerelease": %s, "assets": [%s], "body": "notes: \\"tag_name\\": \\"v%s.90.0\\", \\"name\\": \\"%s\\"" }' \
    "$tag" "$tag" "$draft" "$pre" "${names%,}" "$major" "$asset"
}
# releases <file> <newest listed patch release>: the fake list, pretty-printed (one key per line)
# unless COMPACT=1.
releases() {
  {
    echo "["
    release "v$((major + 1)).0.0" false false "$asset"; echo ","
    release "v$major.99.0" false true "$asset"; echo ","
    release "v$major.98.0" true false "$asset"; echo ","
    release "v$major.97.0-rc.1" false false "$asset"; echo ","
    release "v$major.96.0" false false skills-registry-plan9-mips SHA256SUMS; echo ","
    if [ "$2" != "$version" ]; then release "v$next" false false "$asset" SHA256SUMS NOTICES; echo ","; fi
    release "v$version" false false skills-registry-linux-amd64 "$asset" SHA256SUMS NOTICES; echo ","
    release "v$((major - 1)).6.2" false false
    echo "]"
  } | if [ "${COMPACT:-}" = 1 ]; then tr -d '\n'; else sed 's/, "/,\
  "/g'; fi >"$1"
}
releases "$root/releases.json" "$version"

# install [env assignments...] -- [installer options...]: the installer piped into sh, with a clean
# temporary directory and HOME, and the base URL on the fake root unless the caller sets one.
install() {
  local envs=()
  while [ $# -gt 0 ] && [ "$1" != -- ]; do envs+=("$1"); shift; done
  [ $# -eq 0 ] || shift
  env -u SKILLS_REGISTRY_INSTALL_DIR -u SKILLS_REGISTRY_UNAME_S -u SKILLS_REGISTRY_UNAME_M \
    TMPDIR="$work/tmp" HOME="$work/home" SKILLS_REGISTRY_CLI_BASE_URL="$root" ${envs[@]+"${envs[@]}"} \
    sh -s -- "$@" <scripts/install-cli.sh
}

# expect_installed <path> <version>: the binary is there, mode 755, and reports <version>.
expect_installed() {
  [ -f "$1" ] || fail "$1 was not installed"
  [ -n "$(find "$1" -perm 0755)" ] || fail "$1 is not mode 755"
  [ "$("$1" --version)" = "skills-registry $2" ] || fail "$1 --version printed '$("$1" --version)', want $2"
}

# expect_refused <want-exit> <message-pattern> <dir> [install args...]: the run fails with that exit
# code and message, and <dir> holds afterwards what it held before.
expect_refused() {
  local want=$1 pattern=$2 dir=$3 before after out code=0
  shift 3
  before="$(find "$dir" -mindepth 1 2>/dev/null | sort; [ ! -f "$dir/skills-registry" ] || cksum < "$dir/skills-registry")"
  out="$(install "$@" 2>&1)" || code=$?
  [ "$code" = "$want" ] || { echo "$out"; fail "exit $code, want $want: install $*"; }
  grep -Eq -e "$pattern" <<<"$out" || { echo "$out"; fail "no message matching '$pattern': install $*"; }
  after="$(find "$dir" -mindepth 1 2>/dev/null | sort; [ ! -f "$dir/skills-registry" ] || cksum < "$dir/skills-registry")"
  [ "$before" = "$after" ] || fail "$dir changed by a refused run: install $*"
}

echo "==> install the newest $major.x with --dir ($asset)"
out="$(install -- --dir "$work/a")" || { echo "$out"; fail "the installer failed"; }
echo "$out"
expect_installed "$work/a/skills-registry" "$version"
grep -q "^installed $work/a/skills-registry\$" <<<"$out" || fail "the installer did not say it installed"
grep -q "^skills-registry $version\$" <<<"$out" || fail "the installer did not print the installed version"
grep -q "skills-registry login <your gateway URL>" <<<"$out" || fail "the installer did not print the next step"
grep -q "is not on your PATH" <<<"$out" || fail "no warning about a directory off the PATH"

echo "==> a rerun is up to date; a stale binary is replaced"
out="$(install -- --dir "$work/a")" || fail "the rerun failed"
grep -q "skills-registry $version is already installed in $work/a: up to date" <<<"$out" || { echo "$out"; fail "the rerun did not say up to date"; }
printf '#!/bin/sh\necho stale\n' >"$work/a/skills-registry"
install -- --dir "$work/a" >/dev/null || fail "the run over a stale binary failed"
expect_installed "$work/a/skills-registry" "$version"
out="$(install PATH="$work/a:$PATH" -- --dir "$work/a")" || fail "the run with the directory on PATH failed"
if grep -q "is not on your PATH" <<<"$out"; then fail "a PATH warning although the directory is on PATH"; fi

echo "==> a newer release is listed: the rerun updates, --version goes back"
for compact in 0 1; do
  COMPACT=$compact releases "$root/releases.json" "$next"
  out="$(install -- --dir "$work/a")" || { echo "$out"; fail "the update failed (compact=$compact)"; }
  grep -q "^updated $version -> $next: $work/a/skills-registry\$" <<<"$out" || { echo "$out"; fail "the update did not say updated (compact=$compact)"; }
  expect_installed "$work/a/skills-registry" "$next"
  out="$(install -- --dir "$work/a" --version "$version")" || { echo "$out"; fail "--version $version failed"; }
  grep -q "^updated $next -> $version" <<<"$out" || { echo "$out"; fail "--version did not replace $next"; }
  expect_installed "$work/a/skills-registry" "$version"
done

echo "==> SKILLS_REGISTRY_INSTALL_DIR and the default directory"
install SKILLS_REGISTRY_INSTALL_DIR="$work/b" -- >/dev/null || fail "the install with SKILLS_REGISTRY_INSTALL_DIR failed"
expect_installed "$work/b/skills-registry" "$next"
if [ "$(id -u)" != 0 ]; then
  install -- >/dev/null || fail "the install into the default directory failed"
  expect_installed "$work/home/.local/bin/skills-registry" "$next"
fi

if command -v python3 >/dev/null 2>&1; then
  echo "==> over HTTP"
  python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$root" >"$work/http.log" 2>&1 &
  server_pid=$!
  port=""
  for _ in $(seq 1 50); do
    port="$(sed -n 's/.*port \([0-9][0-9]*\).*/\1/p' "$work/http.log" | head -n 1)"
    [ -z "$port" ] || break
    sleep 0.2
  done
  [ -n "$port" ] || fail "the HTTP server did not start: $(cat "$work/http.log")"
  install SKILLS_REGISTRY_CLI_BASE_URL="http://127.0.0.1:$port/" -- --dir "$work/http" >/dev/null ||
    fail "the install over HTTP failed"
  expect_installed "$work/http/skills-registry" "$next"
  mkdir -p "$work/http-missing"
  expect_refused 1 "cannot download .*/v$major\\.0\\.42/SHA256SUMS" "$work/http-missing" \
    SKILLS_REGISTRY_CLI_BASE_URL="http://127.0.0.1:$port" -- --dir "$work/http-missing" --version "$major.0.42"
  expect_refused 1 "cannot read the release list .*--version" "$work/http-missing" \
    SKILLS_REGISTRY_CLI_BASE_URL="http://127.0.0.1:$port/nowhere" -- --dir "$work/http-missing"
  kill "$server_pid" 2>/dev/null || true
  server_pid=""
else
  echo "==> over HTTP: skipped (no python3)"
fi

echo "==> corrupted downloads and release lists are refused, nothing installed"
corrupt() { # corrupt <name>: a copy of the root in $work/<name>
  rm -rf "${work:?}/$1"
  cp -R "$root" "$work/$1"
}
zeros="$(printf '0%.0s' $(seq 1 64))"
corrupt bad-sums
sed -E "s/^[0-9a-f]{64}( [ *]$asset)\$/$zeros\\1/" "$root/v$next/SHA256SUMS" >"$work/bad-sums/v$next/SHA256SUMS"
cmp -s "$root/v$next/SHA256SUMS" "$work/bad-sums/v$next/SHA256SUMS" && fail "the test did not change SHA256SUMS"
corrupt bad-binary
printf 'x' >>"$work/bad-binary/v$next/$asset"
corrupt no-entry
grep -v " [ *]$asset\$" "$root/v$next/SHA256SUMS" >"$work/no-entry/v$next/SHA256SUMS" || true
corrupt no-asset
rm "$work/no-asset/v$next/$asset"
corrupt no-list
rm "$work/no-list/releases.json"
corrupt empty-list
echo '[]' >"$work/empty-list/releases.json"
mkdir -p "$work/fresh"
for dir in "$work/fresh" "$work/a"; do # a fresh directory stays empty, an earlier install ($version) unchanged
  expect_refused 1 "checksum mismatch" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/bad-sums" -- --dir "$dir"
  expect_refused 1 "checksum mismatch" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/bad-binary" -- --dir "$dir"
  expect_refused 1 "SHA256SUMS has no entry for $asset" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/no-entry" -- --dir "$dir"
  expect_refused 1 "cannot download .*/v$next/$asset" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/no-asset" -- --dir "$dir"
  expect_refused 1 "cannot read the release list" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/no-list" -- --dir "$dir"
  expect_refused 1 "names no $major\\.x release with $asset" "$dir" SKILLS_REGISTRY_CLI_BASE_URL="$work/empty-list" -- --dir "$dir"
done
[ -z "$(ls -A "$work/fresh")" ] || fail "a refused run left files in an empty directory: $(ls -A "$work/fresh")"
expect_installed "$work/a/skills-registry" "$version"

echo "==> --verify-attestation calls gh, and its refusal installs nothing"
mkdir -p "$work/gh-ok" "$work/gh-no"
cat >"$work/gh-ok/gh" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >>"$work/gh-args"
EOF
printf '#!/bin/sh\necho "verification failed" >&2\nexit 1\n' >"$work/gh-no/gh"
chmod +x "$work/gh-ok/gh" "$work/gh-no/gh"
install PATH="$work/gh-ok:$PATH" -- --dir "$work/attested" --verify-attestation >/dev/null || fail "the install with a verifying gh failed"
expect_installed "$work/attested/skills-registry" "$next"
grep -Eq "^attestation verify .*/$asset -R ai-pipes/mcp-registry --source-ref refs/tags/v$next\$" "$work/gh-args" ||
  fail "gh was called as: $(cat "$work/gh-args" 2>/dev/null)"
mkdir -p "$work/unattested"
expect_refused 1 "gh attestation verify refused" "$work/unattested" PATH="$work/gh-no:$PATH" -- --dir "$work/unattested" --verify-attestation
# A PATH with only the tools the installer uses, and no gh.
mkdir -p "$work/no-gh"
for tool in sh uname id sha256sum shasum perl tr wc sed awk grep cut mkdir rm cp mv chmod mktemp cat sysctl xattr curl; do
  if p="$(command -v "$tool")"; then ln -s "$p" "$work/no-gh/$tool"; fi
done
expect_refused 1 "--verify-attestation needs the GitHub CLI" "$work/unattested" PATH="$work/no-gh" -- --dir "$work/unattested" --verify-attestation

echo "==> wrong invocations exit 2"
expect_refused 2 "unknown option: --nope" "$work/fresh" -- --dir "$work/fresh" --nope
expect_refused 2 "--dir needs a value" "$work/fresh" -- --dir
expect_refused 2 "--version must look like" "$work/fresh" -- --dir "$work/fresh" --version 3.0
expect_refused 2 "--version must look like" "$work/fresh" -- --dir "$work/fresh" --version latest
expect_refused 2 "released from 3.0.0 on" "$work/fresh" -- --dir "$work/fresh" --version 2.6.2
help="$(sh scripts/install-cli.sh --help)" || fail "--help failed"
grep -q -- "--verify-attestation" <<<"$help" || fail "--help does not list the options"

echo "==> unsupported platforms are refused"
expect_refused 1 "unsupported operating system: FreeBSD" "$work/fresh" SKILLS_REGISTRY_UNAME_S=FreeBSD -- --dir "$work/fresh"
expect_refused 1 "install-cli.ps1 \| iex" "$work/fresh" SKILLS_REGISTRY_UNAME_S=MINGW64_NT-10.0 -- --dir "$work/fresh"
expect_refused 1 "unsupported architecture: riscv64" "$work/fresh" SKILLS_REGISTRY_UNAME_M=riscv64 -- --dir "$work/fresh"
[ -z "$(ls -A "$work/fresh")" ] || fail "a refused run left files: $(ls -A "$work/fresh")"

[ -z "$(ls -A "$work/tmp")" ] || fail "the installer left temporary files: $(ls -A "$work/tmp")"
echo "install-cli smoke: ok"
