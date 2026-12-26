#!/bin/sh
# mcp-registry: install on this machine and connect Claude Code, in one command.
#
#   curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --port 8080 --example deepwiki
#
# What it does, in order: checks Docker and Compose; starts the quick start
# (quickstart.compose.yml of the same release: the gateway and Postgres, compose project
# `mcp-registry`, published on 127.0.0.1 only); waits until the gateway answers; creates an API
# token for the admin `local-admin`; optionally adds an example upstream server; registers the
# gateway in Claude Code when the `claude` command is found (user scope), otherwise prints the
# settings for another MCP client; prints a one-time link to sign in to the web UI.
#
# Running it again is safe: the same containers and data are kept, a new token is created and the
# Claude Code entry is replaced.
#
# Options:
#   --port <port>        host port (default 3000, or $PORT)
#   --token-name <name>  name of the API token (default: agent-<hostname>)
#   --example deepwiki   add DeepWiki (https://mcp.deepwiki.com/mcp, public, no key) as an
#                        example server open to everyone; its questions leave this machine
#   --no-claude          do not register the gateway in Claude Code
#   -h, --help           this text
# Environment: PORT, COOKIE_SECURE, MCP_REGISTRY_IMAGE and the other settings the quick start
# passes through (see quickstart.compose.yml). MCP_REGISTRY_COMPOSE overrides where the compose
# file comes from (a URL or a local path) and MCP_REGISTRY_PROJECT the compose project name
# (default mcp-registry); both for testing.
set -eu

RELEASE=3.1.0
COMPOSE_SRC=${MCP_REGISTRY_COMPOSE:-https://raw.githubusercontent.com/ai-pipes/mcp-registry/v${RELEASE}/quickstart.compose.yml}
PROJECT=${MCP_REGISTRY_PROJECT:-mcp-registry}
PORT=${PORT:-3000}
TOKEN_NAME=
EXAMPLE=
CLAUDE=auto
WAIT_SECONDS=180

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
usage() { sed -n '2,/^set -eu/p' "$0" 2>/dev/null | sed -e '/^set -eu/d' -e 's/^# \{0,1\}//'; }

# Everything runs inside main, called on the last line: with `curl ... | sh` the shell reads the
# script from stdin, so it must have read all of it before any command can touch stdin.
main() {
while [ $# -gt 0 ]; do
  case $1 in
    --port) [ $# -ge 2 ] || die "--port needs a value"; PORT=$2; shift 2 ;;
    --token-name) [ $# -ge 2 ] || die "--token-name needs a value"; TOKEN_NAME=$2; shift 2 ;;
    --example) [ $# -ge 2 ] || die "--example needs a value"; EXAMPLE=$2; shift 2 ;;
    --no-claude) CLAUDE=no; shift ;;
    -h | --help)
      if [ -f "$0" ]; then usage; else say "See the header of scripts/install.sh in the repository."; fi
      exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

case $PORT in '' | *[!0-9]*) die "--port must be a number" ;; esac
[ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "--port must be from 1 to 65535"
case $EXAMPLE in '' | deepwiki) ;; *) die "--example knows only: deepwiki" ;; esac
[ -n "$TOKEN_NAME" ] || TOKEN_NAME="agent-$(hostname 2>/dev/null | cut -d. -f1 | tr -cd 'A-Za-z0-9_-')"
[ "$TOKEN_NAME" != "agent-" ] || TOKEN_NAME=agent

BASE_URL=${PUBLIC_URL:-http://localhost:${PORT}}
BASE_URL=${BASE_URL%/}
export PORT

step "Checking Docker"
command -v docker >/dev/null 2>&1 || die "Docker is not installed: https://docs.docker.com/get-docker/"
docker info >/dev/null 2>&1 || die "Docker is installed but not running (or this user may not use it)"
docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is missing (the 'docker compose' command)"
say "ok"

# `--env-file /dev/null`: a .env in the current directory (another project's) must not apply.
compose() { docker compose --env-file /dev/null -p "$PROJECT" "$@"; }
# </dev/null unless a caller redirects: stdin may be the script itself (curl | sh).
cli() { compose exec -T app mcp-registry "$@"; }
cli0() { cli "$@" </dev/null; }

step "Starting the gateway and Postgres (release ${RELEASE}, port ${PORT})"
case $COMPOSE_SRC in
  http://* | https://*)
    command -v curl >/dev/null 2>&1 || die "curl is needed to download ${COMPOSE_SRC}"
    compose_file=$(curl -fsSL "$COMPOSE_SRC") || die "cannot download ${COMPOSE_SRC}" ;;
  *) [ -r "$COMPOSE_SRC" ] || die "cannot read ${COMPOSE_SRC}"; compose_file=$(cat "$COMPOSE_SRC") ;;
esac
printf '%s\n' "$compose_file" | compose -f - up -d --quiet-pull ||
  die "docker compose up failed (is port ${PORT} taken? then run again with --port <another>)"

step "Waiting for the gateway (up to ${WAIT_SECONDS}s; the first start pulls the image)"
waited=0
until cli0 healthcheck >/dev/null 2>&1; do
  [ "$waited" -lt "$WAIT_SECONDS" ] || die "the gateway did not answer in ${WAIT_SECONDS}s; see: docker compose -p ${PROJECT} logs app"
  sleep 3; waited=$((waited + 3))
done
say "ready at ${BASE_URL}"

step "Creating the API token \"${TOKEN_NAME}\" for local-admin"
token_out=$(cli0 create-token local-admin --name "$TOKEN_NAME" 2>&1) ||
  die "create-token failed: ${token_out}
(an install with other people than local-admin: create the token in the web UI under My work > My agents,
or just My agents for a person who is not an administrator)"
TOKEN=$(printf '%s\n' "$token_out" | sed -n 's/^\(sk_[A-Za-z0-9_-]*\)$/\1/p' | head -n 1)
[ -n "$TOKEN" ] || die "create-token printed no token"
say "created (valid for API_TOKEN_MAX_DAYS, 90 days by default)"

if [ "$EXAMPLE" = deepwiki ]; then
  step "Adding the example server DeepWiki"
  if cli create-server --json /dev/stdin --as local-admin >/dev/null 2>&1 <<'JSON'
{"slug":"deepwiki","name":"DeepWiki","description":"Documentation and Q&A for public GitHub repositories",
 "url":"https://mcp.deepwiki.com/mcp","access":{"kind":"all"},"auth":{"kind":"none"}}
JSON
  then say "added: deepwiki.* tools are in the catalog"
  else say "not added (it may exist already, or DeepWiki is unreachable; see Manage > Servers in the web UI)"
  fi
fi

MCP_URL="${BASE_URL}/mcp"
registered=no
if [ "$CLAUDE" = auto ] && command -v claude >/dev/null 2>&1; then
  step "Registering the gateway in Claude Code (user scope, name mcp-registry)"
  claude mcp remove --scope user mcp-registry </dev/null >/dev/null 2>&1 || true
  if claude mcp add --scope user --transport http mcp-registry "$MCP_URL" \
    --header "Authorization: Bearer ${TOKEN}" </dev/null >/dev/null 2>&1; then
    registered=yes
    say "done: start claude in any directory; the agent sees list_servers, search_tools, describe_tool, call_tool, search_skills, list_folders, get_skill"
  else
    say "claude mcp add failed; register it by hand (below)"
  fi
fi

if [ "$registered" = no ]; then
  step "Connect your MCP client"
  say "Endpoint: ${MCP_URL}"
  say "Header:   Authorization: Bearer ${TOKEN}"
  say "Claude Code:"
  say "  claude mcp add --scope user --transport http mcp-registry ${MCP_URL} --header \"Authorization: Bearer ${TOKEN}\""
  say "The token is shown once; keep it like a password."
fi

step "Sign in to the web UI"
link=$(cli0 login-link local-admin 2>/dev/null | head -n 1) || link=
if [ -n "$link" ]; then
  say "Open within 15 minutes (works once): ${link}"
else
  say "Get a sign-in link with: docker compose -p ${PROJECT} exec app mcp-registry login-link local-admin"
fi
case $BASE_URL in http://localhost* | http://127.0.0.1*)
  say "Safari refuses the session cookie on plain http://localhost: use another browser, or run again with COOKIE_SECURE=false." ;;
esac

step "Done"
if [ "$EXAMPLE" = deepwiki ]; then
  say "Ask the agent, for example:"
  say "  \"Using the gateway, ask DeepWiki how routing works in the honojs/hono repository.\""
fi
say "Add your services in the web UI under Manage > Servers (README: \"Add your first server\")."

say "Stop: docker compose -p ${PROJECT} down   (data stays; 'down -v' deletes it and the secrets key)"
}

main "$@"
