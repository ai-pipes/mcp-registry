# catalog

Servers and the snapshots of their tools. Schema `catalog.*`.

## Vocabulary

- **Server**: slug (the tool-name prefix), upstream URL, auth mode, access, limits, status `active` | `disabled`.
- **Tool**: a snapshot of an upstream tool with an admin's `hidden` flag, which survives syncs. A hidden tool is neither found nor callable.
- **ToolRef**: `<server>.<tool>`, split at the **first** dot: upstream names may contain dots.
- **Auth mode**: `none`, `shared_secret`, `pat_user`, `oauth_user`. The outgoing header is built only by `catalog.HeaderFor`.
- **Access / CanUse**: everyone, or groups and named people. Admins may use any active server; nobody a disabled one. A person the directory owns is matched by groups only. This is the rule for people and service accounts; `Server.CanBeUsedBy` picks it, the agent rule or both (see "Rules that surprise").
- **Tool access rule**: narrows one tool to groups and people, never opens a server. It belongs to the tool's name, so a tool the upstream renames has none; only `newTools: hide` covers that.

## Rules that surprise

- **An agent of the agents registry (call token) is judged by its token's scope and the server's ecosystem flag only**; a server's access and "open to all" never apply to it; tool rules do, with its `ar:` groups. It is always a member, and a server with personal credentials is closed to it even with the flag on.
- **An agent acting for a person** (`Principal.OnBehalf`) needs the agent rule and the person's access both, as a member: an admin's "any active server" never passes to it (owner decision).
- **The stored secret is cleared when the place it would be sent to changes** (auth kind; the URL for `shared_secret`; token URL, revoke URL or client id for `oauth_user`). Otherwise an edit could redirect a secret to another host. The form saves the server first and the secret after it, so a secret entered in the same save is kept. `formModel.ts` in the web UI only mirrors the rule for its warning.
- **Reserved header names** (transport, `proxy-`, `x-forwarded-`, MCP protocol and trace headers) are refused only when they are chosen. A server stored with one before it was reserved keeps loading and saving.
- **Optimistic concurrency:** edits are written only at the version that was read, else 409 `server_conflict`. The secret is written only when it was changed, so an edit does not undo a concurrent `rotate-secrets-key`.
- `Server.Update` cannot set OAuth flow parameters or the scope `openid` (there is no discovery to verify an ID token).
- Named people are checked when they are added, not later. Access issues share one rule with the artifacts module (`kernel.AccessRequestIssues`, `kernel.CheckPeople`).
- Creating a server and its first sync are separate: a failed sync does not undo the creation. The CLI then exits 1.
- Upstream URLs and auth settings are never exposed over MCP.
- **`GetToolFor` is the one place that judges a tool** for describe, call, input rounds and tasks; do not test `Visible()` beside it. Hidden is stronger than a rule, for administrators too, who otherwise pass every rule. An unreadable stored rule is an error, never "no rule". What the upstream claims (`readOnlyHint`) decides nothing.
- Batch edits and syncs lock the server's row first, and `new_tools` is read under that lock.

## Agents (`kind: a2a`)

- A server of an agent of the agents registry: its tools are the agent's skills, its address comes from the agent card only. Open to groups only, never to the ecosystem, and an administrator is a member there: judge a tool with `Server.CanUseTool` (a stored rule alone with `AllowsToolRule`), never `Tool.CanBeUsedBy` or `ToolRuleAllows` with the raw actor.
- The address gets a person's token (`Server.ApplyAgentCard`): one on another host than the card's or the one in effect waits for an administrator. While it waits the server is unusable, the tools stay, and `ServerCallTarget` keeps the address in effect.
- `protocol_version` of an a2a server is written with its address (`Save`), never by the sync state.
- The bridge's needs are the visible tools of a2a servers; a server with none is left out. There is no server delete use case.
- `bridge_needs_changed` is added by the tool repository under the server's kind, so no path that changes tools can forget it.

## Sync

- A server with personal credentials is synced with those of the **sync owner**: the admin who pressed the button, or for the scheduler the last admin whose sync succeeded, and only while that person is an active admin (`MayLend`).
- A failed sync leaves the tools as they were. An older attempt never overwrites a newer one's record.
- A tool with an over-long description is skipped: a stored tool keeps its old snapshot, so a skip never becomes a removal. Too many tools fail the whole sync.
- The scheduler audits only news: changed tools, or a failure whose text differs from the stored one. Its audit record goes with the sync state; if that write fails, the state is written again without the record.
- Content checks run over the texts of new and changed tools and only ever warn.
- The protocol version and the `listChanged` capability are stored by a successful sync and cleared when the URL changes.

## Change watcher (`app/watch.go`, `UPSTREAM_WATCH`)

- On the leader, one stream per active server that announced `tools.listChanged`; a notification leads to one debounced sync, recorded as the scheduler's.
- The stream is keyed by what it depends on, deliberately not by `last_sync_at`: some upstreams announce a change whenever a stream opens, which would loop.
- After a stream that had been up is reopened, one sync follows: a redeployed upstream announces nothing that changed while no stream was open.
- A refused credential parks the server until its next successful sync or edit. The lender is judged again at every pass, so a disabled admin's token does not stay in use.
- Panics in a listener are recovered there: it runs the SDK on bytes the upstream controls.
