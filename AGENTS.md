# Notes for AI agents

## Installing or using mcp-registry

mcp-registry is a self-hosted MCP gateway: one MCP endpoint (`<PUBLIC_URL>/mcp`, Streamable HTTP) in front of many upstream MCP servers. The agent connected to it sees seven tools: `list_servers`, `search_tools`, `describe_tool`, `call_tool` for upstream tools, and `search_skills`, `list_folders`, `get_skill` for the team's skills. To use an upstream tool: `search_tools` with a short description of the action, `describe_tool` for the chosen `<server>.<tool>`, then `call_tool` with arguments that match its `inputSchema`. To use a skill: `search_skills` with a short description of the task, then `get_skill` with the chosen slug and follow its `SKILL.md`. Clients of the MCP Skills Extension (SEP-2640) can also read the person's skill set with `skills/list`, `skills/get` and `resources/read`.

- **Install on this machine** (needs Docker with Compose; published on `127.0.0.1` only; prints a one-time sign-in link for the web UI and registers the gateway in Claude Code when `claude` is installed):

  ```sh
  curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install.sh | sh -s -- --example deepwiki
  ```

  Options: `--port <port>`, `--token-name <name>`, `--no-claude`, `--example deepwiki`. Stop with `docker compose -p mcp-registry down` (keeps the data); `down -v` deletes the data and the secrets key for good.

- **Operator CLI** inside the container: `docker compose -p mcp-registry exec app mcp-registry <command>` (`help` lists every command; `create-token <sub> --name <name>`, `login-link <sub>`, `create-server --json /dev/stdin --as <sub>`).
- **Client CLI** `skills-registry` (a binary on each GitHub Release from 3.0.0, README section "Client CLI"): `skills-registry login <PUBLIC_URL>` with an `sk_` token on stdin, then `search`, `import <owner/repo>`, `install <slug>`, `subagent install <slug>`; `skills-registry help` lists every command.
- **Connect a client by hand:** endpoint `<PUBLIC_URL>/mcp`, header `Authorization: Bearer sk_...` (a token from the web UI's Tokens page, **My agents** in the menu, or `create-token`); a client that supports MCP OAuth needs only the address.
- **Where things are:** [README.md](README.md) (quick start, production setup, troubleshooting), [CONFIGURATION.md](CONFIGURATION.md) (environment variables, OIDC, upstream servers), [OPERATIONS.md](OPERATIONS.md), [MCP.md](MCP.md), [UPGRADING.md](UPGRADING.md), [the Helm chart](deploy/helm/mcp-registry/README.md), [the enterprise edition](ee/README.md), [SECURITY.md](SECURITY.md).

Never print or log an `sk_` token, an `ll_` sign-in link or `SECRETS_KEY` beyond what the person needs to see once.

## Changing the code

See [CLAUDE.md](./CLAUDE.md): the rules for all agents and contributors (layers, import rules, design decisions, how to add a use case; `make go-verify`, `pnpm verify` and `pnpm test:e2e` before finishing). Its table points to the `CLAUDE.md` of each area, with vocabulary, invariants and accepted risks: read the one for the area before changing it, since not every agent loads nested files by itself.
