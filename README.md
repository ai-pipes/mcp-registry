<h1><img src=".github/assets/logo.svg" width="44" height="44" alt="" align="top"> mcp-registry</h1>

**A self-hosted MCP gateway.** One MCP endpoint for Claude Code, Codex and other AI agents in front of all the MCP servers your team uses. Each person calls each service with their own account, and the agent sees seven tools instead of hundreds: four to find and call upstream tools, three to find and load your team's skills.

[![Release](https://img.shields.io/github/v/release/ai-pipes/mcp-registry)](https://github.com/ai-pipes/mcp-registry/releases)
[![CI](https://github.com/ai-pipes/mcp-registry/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ai-pipes/mcp-registry/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
[![Image](https://img.shields.io/badge/ghcr.io-ai--pipes%2Fmcp--registry-2496ED?logo=docker&logoColor=white)](https://github.com/ai-pipes/mcp-registry/pkgs/container/mcp-registry)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/ai-pipes/mcp-registry/badge)](https://scorecard.dev/viewer/?uri=github.com/ai-pipes/mcp-registry)
[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/ai-pipes/mcp-registry)

> Not the [official MCP Registry](https://registry.modelcontextprotocol.io), which is a public catalogue of MCP servers: mcp-registry is the gateway your agents connect to.

[Quick start](#quick-start) · [Compared with others](#compared-with-other-gateways) · [Install with an AI agent](#install-with-an-ai-agent) · [Connect an agent](#connect-an-agent) · [Documentation](#documentation) · [Security](SECURITY.md)

<p align="center"><img src=".github/assets/demo.gif" width="800" alt="An AI agent connected to mcp-registry finds a DeepWiki tool with search_tools, reads its schema with describe_tool and calls it with call_tool; real responses of a running gateway, abridged"></p>

## Why

Without a gateway, every agent on every laptop carries its own list of MCP servers and their keys; a dozen servers put hundreds of tool definitions into the agent's context on every request; a shared service key hides who did what; and nobody sees which tools are used.

- **One endpoint, seven tools.** The agent sees `list_servers`, `search_tools`, `describe_tool` and `call_tool` for the upstream servers, and `search_skills`, `list_folders` and `get_skill` for the skills your team keeps in the gateway. It finds what it needs with a hybrid full-text and vector search, so its context stays small however many servers and skills you add.
- **Every call as the person.** Each person connects their own account to each service (OAuth with automatic token refresh, or a personal access token). A shared server secret is possible too and never leaves the gateway.
- **Access from your identity provider.** Sign in with any OIDC provider, or with one-time links when there is none. Servers are visible to groups or named people, with per-person daily limits, a call log and an audit log.
- **Yours to run, offline.** One container plus Postgres; the embedding model is in the image, so no external service is called. Signed multi-architecture images, a Helm chart, and a written promise of what stays stable within 3.x.

## How it works

```mermaid
flowchart LR
  A[Claude Code<br/>Bearer sk_...] -->|/mcp| G[mcp-registry]
  B[Browser] -->|OIDC or<br/>one-time link| G
  G -->|person's OAuth token / PAT<br/>or shared secret| U1[Gitea MCP]
  G --> U2[YouTrack MCP]
  G --> U3[Other MCP servers]
  G --- DB[(Postgres + pgvector)]
```

The agent sees exactly seven tools, whatever the catalog contains:

| Tool            | What it does                                                                                  |
| --------------- | --------------------------------------------------------------------------------------------- |
| `list_servers`  | Servers the person may use, and whether they still need to connect an account (with a link).  |
| `search_tools`  | Hybrid search (full-text + vector) over tool descriptions; returns `<server>.<tool>` refs.    |
| `describe_tool` | Full description and `inputSchema` of one tool.                                               |
| `call_tool`     | Calls the upstream tool with the person's credentials; the upstream result is returned as is. |
| `search_skills` | Searches the skills (`SKILL.md` and its files) the person may see.                            |
| `list_folders`  | The skill folders the person sees, to narrow `search_skills`.                                 |
| `get_skill`     | A skill's `SKILL.md` and its file list, or one of its files.                                  |

Search returns an empty list when nothing is relevant enough, rather than padding results with near misses. Clients that speak the MCP Skills Extension (SEP-2640) also get the person's skill set (what an administrator gives out, what the person added and the folders they follow) through `skills/list`, `skills/get` and `resources/read` (see [Skills at `/mcp`](MCP.md#skills-at-mcp)).

## Who it is for

- People and teams who use several MCP servers (Gitea, YouTrack, Grafana, internal tools, public servers) from Claude Code, Codex or other clients and want one place to manage agents' access to them.
- Organisations that need single sign-on, group-based access, an audit trail and offline operation. Several replicas behind a load balancer are supported; the enterprise image adds SCIM provisioning and a tamper-evident audit export (see [the enterprise edition](ee/README.md)).

Not a fit (yet):

- Starting stdio servers for you: the gateway reaches upstreams over Streamable HTTP. You can run such a server yourself and give it a URL, see [Connecting a stdio server](CONFIGURATION.md#connecting-a-stdio-server).
- Several organisations on one install: there is no multi-tenancy.
- A hosted service: you run it on your own machine or cluster.

## Compared with other gateways

Checked on 2026-12-12 against each project's own README and docs; corrections are welcome in an issue. MetaMCP (archived) and Gate22 (no commits for a year) are left out.

|                                    | mcp-registry                           | [MCPHub][mcphub]                         | [ToolHive][toolhive]                        | [MCPJungle][mcpjungle] | [Docker MCP Gateway][docker] |
| ---------------------------------- | -------------------------------------- | ---------------------------------------- | ------------------------------------------- | ---------------------- | ---------------------------- |
| Licence                            | MIT (+ enterprise edition)             | Apache-2.0 (+ paid tier)                 | Apache-2.0 (+ Stacklok Enterprise)          | MPL-2.0                | MIT                          |
| Built for                          | a team, self-hosted                    | a team, self-hosted                      | Kubernetes, desktop                         | a team, self-hosted    | one developer, local         |
| Runs stdio servers itself          | no: Streamable HTTP upstreams only     | yes                                      | yes, in containers                          | yes                    | yes, in containers           |
| Each person's own upstream account | yes: OAuth with refresh, or a PAT      | yes                                      | yes, through your IdP (token exchange)      | no: gateway-wide only  | n/a (one user)               |
| People sign in with                | OIDC or one-time links                 | password, passkeys, OIDC, GitHub, Google | your IdP's tokens                           | static tokens          | one shared token             |
| MCP clients sign in with OAuth     | yes                                    | yes                                      | yes, on Kubernetes                          | no                     | no                           |
| Tool search instead of every tool  | yes: 4 tools, embedding model built in | yes: needs an OpenAI-compatible API      | yes: needs an embedding server you deploy   | no: tool groups        | no: finds servers, not tools |
| Per-person daily limits            | yes                                    | not documented                           | not documented                              | no                     | no                           |
| Audit log of admin changes         | yes, plus a call log                   | yes, plus an activity log                | audit events; central reports in Enterprise | limited                | no                           |
| Several replicas                   | yes                                    | yes                                      | yes (Redis)                                 | not documented         | no                           |
| SCIM provisioning                  | enterprise edition                     | not documented                           | Stacklok Enterprise                         | no                     | no                           |
| Signed images, SBOM, provenance    | cosign, SBOM, provenance               | SBOM, provenance                         | cosign, SLSA 3 provenance                   | signed checksums       | SBOM, provenance             |

Choose another gateway if your MCP servers are local stdio programs and you do not want to wrap them in HTTP: MCPHub, ToolHive and MCPJungle run them for you.

[mcphub]: https://github.com/samanhappy/mcphub
[toolhive]: https://github.com/stacklok/toolhive
[mcpjungle]: https://github.com/mcpjungle/MCPJungle
[docker]: https://github.com/docker/mcp-gateway

## Quick start

You need Docker with Compose. Run this in an empty directory. Compose also reads a `.env` file from the directory it runs in, so settings left there by another project would apply.

```sh
curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/quickstart.compose.yml | docker compose -f - up -d
```

This starts the gateway and Postgres with no `.env` and no identity provider. The secrets key and the database password are generated into a Docker volume, and the port is published on `127.0.0.1` only, so the gateway is reachable from this machine at <http://localhost:3000>. On a remote machine, forward the port with `ssh -L 3000:localhost:3000 <host>` and open the link on your own machine; it works as is, because `PUBLIC_URL` is `http://localhost:3000`. To expose the gateway for real, see [Production setup](#production-setup).

On the first start the gateway creates the admin `local-admin` and logs a one-time sign-in link. Print it:

```sh
docker compose -p mcp-registry logs app | grep "one-time link"
```

If it prints nothing, wait a few seconds and run it again: the link is logged after the database migrations.

The link is in the `url` field of the log record and looks like `http://localhost:3000/login#link=ll_...`. Open it within 15 minutes; the page asks for one click on **Sign in with the link**, then you are signed in as an admin and see **Home**, the start page. The link works once.

- **Port 3000 is taken.** Set `PORT` on the `docker compose` side of the command, for example:

  ```sh
  curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/quickstart.compose.yml | PORT=8080 docker compose -f - up -d
  ```

  The sign-in link then points to that port. Settings are not remembered between commands: repeat `PORT` whenever you run `up` again.

- **Safari** does not accept the `Secure` session cookie on plain `http://localhost`. Use another browser, or start with `COOKIE_SECURE=false` (same place as `PORT`).
- **A new link**, if the first one expired or was used by mistake:

  ```sh
  docker compose -p mcp-registry exec app mcp-registry login-link local-admin
  ```

  Until `local-admin` has signed in once, every start also logs a new link.

To stop the gateway, run `docker compose -p mcp-registry down`; your data stays in the volumes, and running the quick-start command again starts it with the same data. `docker compose -p mcp-registry down -v` also deletes the volumes: the database and the generated secrets key are gone for good.

The quick start is for trying the gateway and for a single machine. For a permanent installation behind HTTPS with your own identity provider, see [Production setup](#production-setup).

## Install with an AI agent

Paste this into Claude Code, Codex or another coding agent on the machine where the gateway should run:

```text
Install mcp-registry (https://github.com/ai-pipes/mcp-registry) on this machine for me:
run `curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install.sh | sh -s -- --example deepwiki`,
then tell me the sign-in link it prints and how to stop the gateway.
```

Or run the same command yourself:

```sh
curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install.sh | sh
```

[`scripts/install.sh`](scripts/install.sh) checks Docker, starts the [quick start](#quick-start) of the same release, waits until the gateway answers, creates an API token for `local-admin`, registers the gateway in Claude Code when the `claude` command is found (user scope; otherwise it prints the endpoint and the token for your client) and prints a one-time link to sign in to the web UI. `--example deepwiki` also adds the public [DeepWiki](https://deepwiki.com) server as an example; its questions leave your machine. Other options: `--port <port>`, `--token-name <name>`, `--no-claude` (see `--help`). Running it again keeps the data and creates a new token.

## Add your first server

The example uses [DeepWiki](https://deepwiki.com), a public MCP server for questions about GitHub repositories. It needs no key. It is a third-party service: the questions your agent asks through it are sent to that server and leave your machine. Any other MCP server that speaks Streamable HTTP is added the same way (see [Adding upstream servers](CONFIGURATION.md#adding-upstream-servers) for the ones that need credentials).

1. In the web UI, press **Add a server** on **Home**. Later the button is on **Manage > Overview** and **Manage > Servers**: switch from **My work** to **Manage** at the top.
2. Fill in the three steps. Nothing is sent before **Add the server** on the last one. The prefix starts the names of the tools (`deepwiki.ask_wiki_question`) and cannot be changed later; it is made from the name unless you type another.

   | Step    | Field       | Value                                                  |
   | ------- | ----------- | ------------------------------------------------------ |
   | Address | Address     | `https://mcp.deepwiki.com/mcp`                         |
   | Address | Name        | `DeepWiki`                                             |
   | Address | Prefix      | `deepwiki`                                             |
   | Address | Description | `Documentation and Q&A for public GitHub repositories` |
   | Sign-in |             | No sign-in                                             |
   | Access  |             | Everyone who can sign in                               |

   Access starts with **Only me and other administrators, for now**, which is right for trying a server out before you open it to others on its **Access** tab.

3. The gateway creates the server and reads its tools at once. The server page lists them, and **My work > Tools** shows them too when you press **3 tools**; as of writing they are `deepwiki.ask_wiki_question`, `deepwiki.read_wiki_contents` and `deepwiki.read_wiki_structure`. If no tools appear, the server page says why the tools could not be updated; fix the cause (for example the address, on the **Settings** tab) and press **Update tools**. The gateway then re-reads this server's tool list on its sync schedule (every 6 hours by default) until the server is turned off.

![The form for a new server filled in with the DeepWiki values](.github/assets/server-form.png)

![The catalog listing the three DeepWiki tools](.github/assets/catalog.png)

## Connect an agent

1. Open **My work > Home**. Once a server is open to you, a short guide is there until an agent of yours makes its first call, and connecting the agent is its first step. If you skipped the guide, or an agent has made a call already, press **Connect an agent** there or on **My agents**. Leave **Claude Code** chosen, press **My agent has no browser, use a token**, give the token a name such as `laptop`, press **Create** and copy the command. The token is shown once.
2. Run the command. It registers the gateway in Claude Code:

   ```sh
   claude mcp add --transport http mcp-registry http://localhost:3000/mcp \
     --header "Authorization: Bearer sk_..."
   ```

   Claude Code registers it for the current directory only: start `claude` in the same directory, or add `--scope user` to the command to make the gateway available in every project.

![The new token dialog: the token field and the start of the claude mcp add command, with the token replaced by a placeholder](.github/assets/connect-agent.png)

For Codex, choose **Codex** in the same place: it shows two commands, one that puts the token in the variable `MCP_REGISTRY_TOKEN` and one that registers the gateway. Codex reads the variable at every start, so keep it, for example in your shell profile.

For OpenCode, choose **OpenCode**: one command registers the gateway with the token. Depending on its version, OpenCode writes it to your own settings or to those of the project you are in; the token is in that file, so do not commit it.

Other MCP clients work the same way: the endpoint is `<your URL>/mcp` and the token goes in an `Authorization: Bearer` header. Choose **Cursor** or **Another agent** for them: Home shows the address, and once you have created a token there, the header too. A client that supports MCP's OAuth sign-in, such as Claude Code, Codex or OpenCode, needs no token at all: register the address without it, as Home first suggests, and the client opens the gateway's sign-in and consent page in your browser (see [Sign in from an MCP client](MCP.md#sign-in-from-an-mcp-client-oauth)). The agent sees seven tools, whatever the catalog holds: `list_servers`, `search_tools`, `describe_tool`, `call_tool`, `search_skills`, `list_folders` and `get_skill` (see [How it works](#how-it-works)).

Now ask the agent something that needs the server (the guide on Home suggests a question too, and shows when the first call has arrived):

> Using the gateway, ask DeepWiki how routing works in the `honojs/hono` repository.

The agent typically makes three calls (it may call `list_servers` first):

1. `search_tools` with a short description such as "ask a question about a GitHub repository". It returns `deepwiki.ask_wiki_question` first.
2. `describe_tool` for `deepwiki.ask_wiki_question`, which returns its description and input schema (`repoName` and `question`).
3. `call_tool` for `deepwiki.ask_wiki_question` with `repoName` `honojs/hono` and the question. The gateway forwards the call to DeepWiki and returns its answer unchanged.

The call log in **Manage > Activity > Call log** (admins) shows who called which tool, the outcome and the duration, never the arguments or the results; it is filtered by person, server, result and time. **Manage > Activity > Audit** says what was changed and who signed in. **Manage > People** opens a page for each person that says which servers their agent can use and why. **Manage > Overview** sums up the week and lists the servers that fail ([the rules](OPERATIONS.md#problems-of-the-gateway)).

![The call log: three calls of the admin to DeepWiki and Context7 tools, each with its duration and the outcome Success](.github/assets/call-log.png)

## Client CLI

`skills-registry` is a command-line client for the team's skills and subagents: it imports skills from GitHub into the gateway, updates them from their source, and installs skills and subagents where coding agents read them. It talks to the gateway's REST API with an `sk_` token and needs nothing else.

**Install.** One command installs the newest 3.x release for your platform: it finds the release, downloads the binary and `SHA256SUMS` from its [releases page](https://github.com/ai-pipes/mcp-registry/releases), refuses a binary whose checksum does not match and puts it on your `PATH` (no sudo, no administrator rights).

```sh
# macOS and Linux: into ~/.local/bin (/usr/local/bin as root; --dir <path> for another)
curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.sh | sh
```

```powershell
# Windows (PowerShell 5.1 or 7): into %LOCALAPPDATA%\Programs\skills-registry, added to your user PATH
irm https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.ps1 | iex
```

Options of the shell script: `--version <x.y.z>` installs exactly that release, `--dir <path>` another directory (or `SKILLS_REGISTRY_INSTALL_DIR`), `--verify-attestation` also checks the build provenance with the GitHub CLI (`gh`, logged in); `-h` lists them. `iex` takes no options, so the PowerShell script reads `SKILLS_REGISTRY_VERSION`, `SKILLS_REGISTRY_INSTALL_DIR`, `SKILLS_REGISTRY_VERIFY_ATTESTATION=1` `SKILLS_REGISTRY_NO_MODIFY_PATH=1` (leave the user PATH alone) and `SKILLS_REGISTRY_CPU` (`AMD64` or `ARM64`, to take another architecture's binary) from the environment. On macOS a binary downloaded with a browser is quarantined by Gatekeeper and refused as from an unidentified developer; the script downloads with `curl`, which does not quarantine, and removes the quarantine attribute if a file has one anyway.

**Update.** `skills-registry self-update` replaces the binary with the newest release of its major (never the next major: that one is an upgrade you choose, see [UPGRADING.md](UPGRADING.md)), checking it against the release's `SHA256SUMS` like the installer; `skills-registry self-update --check` only reports (exit 0 up to date, exit 3 when an update is available) and `--version <x.y.z>` installs exactly that release. Running the installer again does the same; it says `already up to date` or `updated <old> -> <new>`. Nothing checks for updates on its own. To stay on one release, install it with `--version` (`SKILLS_REGISTRY_VERSION` on Windows) and do not run `self-update`. A binary in a directory you cannot write (for example `/usr/local/bin`) is updated with `sudo skills-registry self-update` or by running the installer as it was installed.

**Manual download.** Each release from 3.0.0 on carries one static binary per platform: `skills-registry-linux-amd64`, `skills-registry-linux-arm64`, `skills-registry-darwin-amd64`, `skills-registry-darwin-arm64`, `skills-registry-windows-amd64.exe` and `skills-registry-windows-arm64.exe`, with `SHA256SUMS` (their checksums) and `NOTICES` (the licences of the Go modules they contain). Download the binary for your platform and `SHA256SUMS` into one directory, check it and put it on your `PATH`:

```sh
sha256sum -c SHA256SUMS --ignore-missing     # macOS: shasum -a 256 -c SHA256SUMS --ignore-missing
gh attestation verify skills-registry-linux-amd64 -R ai-pipes/mcp-registry   # optional, needs gh
chmod +x skills-registry-linux-amd64 && mv skills-registry-linux-amd64 ~/.local/bin/skills-registry
skills-registry --version
```

The binaries are not signed with cosign, and the checksums come from the same release; each binary carries a GitHub build provenance attestation, which proves it was built by this repository's release workflow (`gh attestation verify`, above). On macOS, a binary downloaded with a browser is quarantined by Gatekeeper: after checking it, run `xattr -d com.apple.quarantine ~/.local/bin/skills-registry` (a download with `curl -LO` is not quarantined).

**Log in.** Create a token in the web UI under **My work > My agents** (just **My agents** if you are not an administrator), then run `skills-registry login <PUBLIC_URL>` and paste it (it is read without echo; on a pipe, from stdin). The CLI checks it against the server and saves the URL and the token. `logout` forgets them.

**Commands** (`skills-registry help` prints them):

| Command                                                                                                                                                                                                                                        | What it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `list [--folder <slug>]`, `search <query> [--folder <slug>]`                                                                                                                                                                                   | list or search the active skills you may see                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `import <source> [--skill <name>]... [--folder <slug>] [--ref <ref>] [--dry-run]`                                                                                                                                                              | import skills from a public GitHub repository (`owner/repo` or `https://github.com/owner/repo[/tree/<ref>/<path>]`) into an existing folder, `general` by default                                                                                                                                                                                                                                                                                                                              |
| `update <slug> [<source>] [--dry-run]`                                                                                                                                                                                                         | publish a new version of an imported skill from its GitHub source                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `install <slug>[@<version>]... [-g] [-a <agent>]... [--copy] [--dir <path>] [--force]`                                                                                                                                                         | install skills for coding agents (Claude Code, Codex, Cursor, Gemini CLI, GitHub Copilot and others; the detected ones by default), in the project or with `-g` in your home directory                                                                                                                                                                                                                                                                                                         |
| `self-update [--check] [--version <x.y.z>]`                                                                                                                                                                                                    | replace this binary with the newest release of its major, or exactly `--version`; `--check` only reports (exit 3: an update is available)                                                                                                                                                                                                                                                                                                                                                      |
| `uninstall <slug>... [-g] [-a <agent>]... [--dir <path>]`                                                                                                                                                                                      | remove installed skills                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `subagent list [--folder <slug>] [--installed] [-g] [-a <agent>]`                                                                                                                                                                              | list subagents, or the installed ones with their state                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `subagent install <slug>... [--folder <slug>] [-g] [-a <agent>]... [--mcp-server <name>] [--force] [--yes]`, `subagent update [<slug>...] [-g] [-a <agent>]... [--yes]`, `subagent uninstall <slug>... [--folder <slug>] [-g] [-a <agent>]...` | install, update and remove subagents for Claude Code (`.claude/agents/<slug>.md`, the default), OpenCode (`-a opencode`: `.opencode/agents/<slug>.md`, with `-g` `~/.config/opencode/agents`), Codex (`-a codex`: `.codex/agents/<slug>.toml`, with `-g` `~/.codex/agents`) or Cursor (`-a cursor`: `.cursor/agents/<slug>.md`, with `-g` `~/.cursor/agents`); their skills load over the gateway at run time, through the MCP server named `mcp-registry` unless `--mcp-server` names another |

The agents `install` knows (`-a`, or `-a '*'` for all of them): `claude-code`, `codex`, `cursor`, `gemini-cli`, `github-copilot`, `opencode`, `cline`, `windsurf`, `goose`, `amp`, `roo` and `pi`. A skill is written once to `.agents/skills/<slug>` (`~/.agents/skills/<slug>` with `-g`) and linked (or with `--copy` copied) into each agent's own skills directory where it reads another one, for example `.claude/skills` or, for pi with `-g`, `~/.pi/agent/skills`.

**Subagents for OpenCode.** OpenCode names the agent after its file and takes `provider/model` ids, so the file has `description` and `mode: subagent` but no name and no model: OpenCode uses its configured model (`install` says so when the subagent names one). A subagent that restricts its tools gets a `permission` map that only narrows what your own OpenCode permission rules allow: it denies the built-in tools the subagent does not list (`Read`, `Write`/`Edit`/`MultiEdit` (`edit`), `Bash`, `Grep`, `Glob`, `LS` (`list`), `WebFetch`, `WebSearch`, `Task`/`Agent` (`task`), `TodoWrite` and `Skill` are the ones it can list, under their OpenCode names) and leaves the listed ones to your rules; it denies every MCP tool (`"*_*"`, which also denies the `external_directory` and `doom_loop` prompts) and puts back the listed ones (`mcp__<server>__<tool>` as `<server>_<tool>`) as `ask`. The one tool it allows without asking: when it has skills, `<mcp-server>_get_skill` and `<mcp-server>_search_skills`, which only read skills your token may already see, so loading them never prompts or blocks a headless `opencode run`. A built-in tool with no OpenCode equivalent (for example `NotebookEdit`) refuses the install.

**Subagents for Codex.** The file has the name, the description and the instructions. There is no model in it: Codex uses its configured model (`install` says so when the subagent names one). Codex reads `.codex/agents` only in a project you have marked as trusted; `~/.codex/agents` works everywhere. The subagent's skills load through the MCP servers of the session that starts it, so connect the gateway to Codex under the same name (`mcp-registry`, or the one given with `--mcp-server`). Codex cannot limit the tools of one agent, so a subagent that restricts its tools is refused, and so is an update to a version that begins to: the installed file stays as it is. Refused too are `default`, `explorer` and `worker`, the names of Codex's own agents, which such a file would replace, and a subagent with neither instructions nor skills.

**Subagents for Cursor.** The file has the name, the description on one line and the instructions. There is no model in it: the subagent runs on the model of the agent that starts it (`install` says so when the subagent names one). Cursor reads Claude Code's `.claude/agents` only when the import of other agents' configuration is on in its settings; `.cursor/agents` it always reads. Connect the gateway to Cursor under the same name as for Codex, so that the skills load. Cursor does not keep to a subagent's list of tools, so a subagent that restricts its tools is refused, and so is an update to a version that begins to. Refused too are the names of Cursor's own agents, such as `explore`, `browser`, `shell` or `debug`, also with an ending like `-agent`, which Cursor does not tell apart, and a subagent with neither instructions nor skills.

`-a '*'` installs, updates or removes for all four agents. With it, a subagent that Codex or Cursor cannot take, or a file in `.codex/agents` or `.cursor/agents` that skills-registry did not install (Codex writes some itself when it imports the agents of Claude Code), is left alone with a warning, also with `--force`, and the exit code stays the same; so is a directory of theirs that cannot be read or written; with `-a codex` or `-a cursor` alone it is an error, and `--force` takes such a file over. `subagent list --installed` shows one agent's (`-a`, Claude Code by default).

In a folder that requires review, `import` and `update` submit the version for review and say so. A token cannot create folders: an admin creates them in the web UI.

**Environment.** `SKILLS_REGISTRY_URL` and `SKILLS_REGISTRY_TOKEN` (both or neither) override the saved login; `GITHUB_TOKEN` is an optional GitHub API token for `import` and `update` (it is sent only to GitHub, never to the gateway); `GITHUB_API_URL` defaults to `https://api.github.com`; `SKILLS_REGISTRY_MAX_TARBALL_BYTES` and `SKILLS_REGISTRY_MAX_UNPACKED_BYTES` limit the GitHub archive.

**Exit codes.** `0` success, `1` the operation failed (`error: <message>`), `2` wrong invocation (the message and the usage), `3` an update is available (`self-update --check` only), `130` interrupted with Ctrl-C.

**Files it writes.** The login in `~/.config/skills-registry/config.json` (`$XDG_CONFIG_HOME/skills-registry/config.json` when set; mode 0600); for each installed skill a marker `.agents/skills/<slug>/.skills-registry.json` (server, slug, version, file hashes), so `install` and `uninstall` never overwrite or delete a skill you changed or one that is not theirs without `--force`; for subagents `.skills-registry.json` in the agents directory (`.claude/agents`, `.opencode/agents`, `.codex/agents`, `.cursor/agents`; with `-g` `~/.claude/agents`, `~/.config/opencode/agents`, `~/.codex/agents`, `~/.cursor/agents`), the record of the subagents it installed there. They are the files of skills-registry's earlier TypeScript CLI, read and written unchanged (see [UPGRADING.md](UPGRADING.md#from-the-npm-isqandermskills-registry-cli)).

## Features

- UI login through any OIDC provider that can put the person's groups or roles into a claim of the ID token or UserInfo, or, with no provider, through one-time sign-in links; no passwords stored.
- Personal API tokens (`sk_...`) for `/mcp`; the UI shows ready-to-paste commands for Claude Code and Codex, and the address and header for other agents.
- MCP clients can also sign in without a token: the gateway is the OAuth 2.1 authorization server of its own `/mcp` (dynamic client registration, PKCE, a consent page, rotating refresh tokens).
- Server catalog: add upstream MCP servers, restrict them to groups and people, narrow or hide individual tools (one or many at once), set per-call timeouts and per-person daily limits.
- Per-user credentials: OAuth 2.0 (Authorization Code + PKCE, automatic refresh) or personal access tokens; or one shared secret per server.
- Secrets encrypted at rest with AES-256-GCM; key rotation without downtime.
- Catalog synchronisation with upstream every 6 hours (configurable) and on demand.
- Local embeddings (`multilingual-e5-small`, baked into the image; no external service, works offline). An OpenAI-compatible embeddings API can be used instead.
- Call log (who, which tool, outcome, duration; never arguments or results), audit log of admin actions.
- Strict CSP web UI (`default-src 'self'`, no inline scripts or styles).
- Both eras of MCP: the classic revisions and the stateless `2026-07-28`, towards agents and towards upstream servers, detected per server ([MCP.md](MCP.md)).
- Several replicas on one database, `/readyz` and `/livez` probes, Prometheus metrics, a Helm chart ([OPERATIONS.md](OPERATIONS.md)).
- Signed multi-architecture images (cosign, SBOM, build provenance) and a written list of what stays stable within 3.x ([UPGRADING.md](UPGRADING.md#what-stays-stable-within-3x)).
- Enterprise image: SCIM provisioning from Entra ID or Okta and a tamper-evident audit export to a webhook, syslog or stdout ([ee/README.md](ee/README.md)).

## Production setup

This is the permanent installation: your own `.env`, a TLS-terminating reverse proxy and, if you want, your own OIDC provider. Plan upgrades with [Versioning and upgrades](UPGRADING.md#versioning-and-upgrades), and read [SECURITY.md](SECURITY.md) before exposing the gateway beyond localhost. The `quickstart.compose.yml` file can also be saved and kept as a permanent installation; see its header comment and [SECURITY.md](SECURITY.md#quick-start-compose-file).

Requirements: Docker with Compose, and (for anything beyond localhost) a TLS-terminating reverse proxy in front of the gateway. Let the proxy pass request bodies of at least 12 MiB: skill uploads to `/api/artifacts` may be up to 11 MiB, and `/mcp` takes up to `MCP_MAX_BODY_BYTES` (10 MiB). nginx refuses more than 1 MiB by default (`client_max_body_size 12m;`).

```sh
git clone https://github.com/ai-pipes/mcp-registry.git && cd mcp-registry
cp .env.example .env
```

Edit `.env`:

```sh
PUBLIC_URL=https://mcp.example.com
TRUST_PROXY=true                       # behind a reverse proxy
POSTGRES_PASSWORD=$(openssl rand -base64 32)
SECRETS_KEY=$(openssl rand -base64 32) # back this up: without it stored secrets are lost
# Optional: sign in through your OIDC provider. Set all three or none (see "First admin").
OIDC_ISSUER=https://id.example.com
OIDC_CLIENT_ID=...
OIDC_CLIENT_SECRET=...
```

(Generate the values with `openssl rand -base64 32` and paste them in; `.env` does not run shell commands.)

Start it:

```sh
docker compose up -d --build
curl http://localhost:3000/healthz   # ok
```

The port stays closed until the embedding model is loaded (a couple of seconds, at most 2 minutes), so `curl` right after `up` can be refused. Wait until `docker compose ps` shows the app as `healthy`, or retry.

Compose runs the app and `pgvector/pgvector:pg17` (pinned by the digest of its multi-arch index, so every start runs the same Postgres image; Dependabot proposes new digests); Postgres is not published. Migrations run on startup. A prebuilt image is published to `ghcr.io/ai-pipes/mcp-registry` for tagged releases.

Both compose files (`docker-compose.yml` and `quickstart.compose.yml`) harden the containers:

- **app**: `read_only: true` (the server keeps its state in Postgres and logs to stdout; nothing it runs, the embedding model included, writes to its filesystem, so there is no `tmpfs`), `cap_drop: [ALL]` (it runs as uid 1000 and listens on port 3000, which needs no capability) and `no-new-privileges:true` (no setuid binary can raise a process's privileges; the image also strips the setuid bits). A compromised process cannot change the image's files, plant something that survives a restart in the container, or gain root.
- **db**: the app connects as `mcp`, which owns the database but is no superuser; the superuser `postgres` has no password, so only a connection inside the `db` container can use it (a database made by a compose file before 3.0.0 keeps `mcp` as its superuser until moved, see UPGRADING.md, "The database role"). `no-new-privileges:true`. Postgres keeps its capabilities and a writable filesystem: its entrypoint takes ownership of the data directory and drops from root to `postgres`, and the server writes `/var/run/postgresql`.
- **init** (quick start only): `cap_drop: [ALL]` and `no-new-privileges:true`. It runs as root in a volume root owns, so writing and `chmod`-ing its own files needs no capability.

If you add mounts of your own to the app (for example a file to read with `create-server --json`), mount them read-only; pass a file to the CLI on stdin instead (`--json /dev/stdin`, see [A server with a shared key](CONFIGURATION.md#a-server-with-a-shared-key-shared_secret)).

**Kubernetes:** use the [Helm chart](deploy/helm/mcp-registry/README.md) (`oci://ghcr.io/ai-pipes/charts/mcp-registry`). **Several replicas** on one database behind a load balancer: see [Running several replicas](OPERATIONS.md#running-several-replicas); the chart's ready-made cluster mode is in the [enterprise edition](ee/README.md#several-replicas-enterprise-edition). Every setting is in [CONFIGURATION.md](CONFIGURATION.md).

## Documentation

| Where                                                      | What                                                                                                                                                     |
| ---------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [CONFIGURATION.md](CONFIGURATION.md)                       | Every environment variable, OIDC setup, adding upstream servers (Gitea, YouTrack, a shared key)                                                          |
| [OPERATIONS.md](OPERATIONS.md)                             | People and access (first admin, tokens, service accounts, local groups), several replicas, probes, metrics, the CLI, keys and the audit log              |
| [MCP.md](MCP.md)                                           | Sign-in from MCP clients through OAuth, MCP protocol versions towards agents and upstream servers, skills at `/mcp` (tools and the MCP Skills Extension) |
| [UPGRADING.md](UPGRADING.md)                               | What stays stable within 3.x, image tags, verifying the image, upgrading and going back                                                                  |
| [Helm chart](deploy/helm/mcp-registry/README.md)           | Kubernetes: installation, the Secret, values                                                                                                             |
| [Enterprise edition](ee/README.md)                         | Licence key, SCIM provisioning (Entra ID, Okta), audit export                                                                                            |
| [SECURITY.md](SECURITY.md)                                 | Security model, what the gateway guarantees, reporting a vulnerability                                                                                   |
| [CHANGELOG.md](CHANGELOG.md)                               | Changes per release                                                                                                                                      |
| [CONTRIBUTING.md](CONTRIBUTING.md), [CLAUDE.md](CLAUDE.md) | Development: architecture, rules, tests, the compatibility suite                                                                                         |

## Troubleshooting

### Recovering from a key mismatch

The app logs `SECRETS_KEY does not match the data in this database; ...` and restarts in a loop. First find out which case you are in.

**1. The server pinned a wrong key on the first start after an upgrade.** The check value is created from whatever key is configured on the first start with the check; it does not test existing secrets. If that key was wrong, the right key now looks like a mismatch. Put the right key back (`SECRETS_KEY` in `.env`, or the `secrets_key` file), remove the check, start:

```sh
docker compose run --rm app mcp-registry reset-key-check --yes   # docker-compose.yml + .env
docker compose up -d
```

For the quick start, the key is the `secrets_key` file in the `secrets` volume. Stop the stack, write the right key into the file (the same command as in the rotation section, with `$KEY` holding the right key), remove the check and start:

```sh
docker compose -p mcp-registry down                                           # not "down -v"
printf '%s\n' "$KEY" | docker run --rm -i -v mcp-registry_secrets:/secrets \
  --entrypoint sh pgvector/pgvector:pg17 -c 'cat > /secrets/secrets_key'
docker compose -p mcp-registry -f quickstart.compose.yml run --rm app mcp-registry reset-key-check --yes
docker compose -p mcp-registry -f quickstart.compose.yml up -d
```

Run the `-f quickstart.compose.yml` commands (here and in case 3) with the same `--env-file` and environment (including `MCP_REGISTRY_IMAGE`, if you set it) as when you started the stack; otherwise Compose recreates the stack with default settings.

When the app is in a restart loop `docker compose exec` fails ("container is restarting"); `run --rm` starts a separate one-off container with the same configuration and does not need the app to be up (the database starts if it is not running). The command prints `key check removed: the next start records the configured SECRETS_KEY`; the running app picks the new check up on its next restart attempt.

**2. The key is lost for good.** Server secrets and personal connections cannot be recovered. Put a new key in place (`openssl rand -base64 32`) and run the same `reset-key-check --yes`. People, tokens, the catalog and the call log remain; every server secret (UI: server, secret) and every person's connection must be entered again. Servers sealed under the lost key fail with an internal error until then.

**3. Quick start: the `secrets` volume was lost, `pgdata` kept.** `init` generates a new key and a new database password; Postgres still has the old password, so the app cannot connect. Set the database password to the new one, then continue as in case 2:

```sh
docker compose -p mcp-registry exec -T db sh -c \
  'printf "alter user mcp password '\''%s'\'';\n" "$(cat /secrets/pg_password)" | psql -U mcp -d mcp'
docker compose -p mcp-registry -f quickstart.compose.yml run --rm app mcp-registry reset-key-check --yes
```

`alter user` prints `ALTER ROLE`; the app then connects, and the second command ends the key mismatch loop. Do not use `down -v`: it deletes the data too.

See also [Things to know](OPERATIONS.md#things-to-know).

## Development

The server is Go (the version in `go.mod`) with cgo for the local embedder; the web UI is TypeScript (Node 22, pnpm as pinned in `package.json`). Docker runs the integration tests (Testcontainers), the image and the compatibility suite.

```sh
pnpm install                 # web tooling and git hooks (lefthook)
make go-verify               # Go lint, architecture rules, coverage gate, vet, unit and integration tests
pnpm verify                  # web: lint, format, types, architecture rules, knip, tests, UI build
docker compose up -d --build # the full image from source (cp .env.example .env first)
bash scripts/smoke.sh        # end-to-end check of the built image: CLI -> MCP search -> describe -> call
bash scripts/e2e-image.sh    # Playwright against the built image (pnpm exec playwright install chromium)
pnpm dev:web                 # UI dev server, proxies /api and /mcp to localhost:3000
```

`make go-build` builds `bin/mcp-registry` without the local embedder (search is text-only, the server logs why): run it against a Postgres with pgvector, with `DATABASE_URL`, `PUBLIC_URL` and `SECRETS_KEY` set, and use `pnpm dev:web` for the UI. The embedder needs ONNX Runtime and the model: `make native-libs native-model` fetches the pinned files (SHA-256 checked) into `.cache/native`, `make go-verify-onnx` tests that code, and the image builds it with `-tags onnx`.

Architecture, layer rules, the compatibility suite and conventions: [CONTRIBUTING.md](./CONTRIBUTING.md) and [CLAUDE.md](./CLAUDE.md). Security reports: [SECURITY.md](./SECURITY.md).

## License

mcp-registry is licensed under the [MIT License](./LICENSE), Copyright (c) 2026 Aleksandr Melnik. The MIT licence covers everything in this repository except `ee/` and `apps/web/src/ee/`, which are under their own licence, [`ee/LICENSE`](./ee/LICENSE). Contributions are accepted under the [Contributor License Agreement](./CLA.md) (see [CONTRIBUTING.md](./CONTRIBUTING.md)). The licence does not cover the name "mcp-registry" or its logo.
