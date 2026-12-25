# Operations

Running the gateway day to day. Setup is in the [README](README.md#production-setup) and [CONFIGURATION.md](CONFIGURATION.md); upgrades in [UPGRADING.md](UPGRADING.md).

## People and access

### First admin

**With OIDC** (`OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` set): put yourself in the admin group of your provider (`OIDC_ADMIN_GROUP`, default `mcp-admins`) and sign in at `PUBLIC_URL`. Role and groups are taken from the provider on every login.

**Without OIDC** (none of the three set): on the first start the server creates the admin `local-admin` and logs a one-time sign-in link. Open it within 15 minutes:

```sh
docker compose logs app | grep "one-time link"   # the link is in the "url" field
```

The link looks like `https://mcp.example.com/login#link=ll_...`; it works once. The page asks for one confirmation click before it signs you in. The link is logged at `warn` level, so with `LOG_LEVEL` set to `error` or stricter use `login-link local-admin` instead. Until `local-admin` has signed in, every start logs a new link (each invalidates the previous one). To sign in again, or to let another person in, print a link with the CLI; `<sub>` is the person's subject ID (for `create-user`, any name you choose):

```sh
docker compose exec app mcp-registry create-user --sub jane --name "Jane"   # new person; add --admin for an admin
docker compose exec app mcp-registry login-link jane
```

`login-link` also works with OIDC configured (emergency access). To close that door once OIDC works, set `LOGIN_LINKS=off`: links are then neither issued nor accepted, and `login-link` exits 1. Links are valid for 15 minutes and a person has at most one live link. Anyone who can read the container log right after the first start can use the link, so see [SECURITY.md](SECURITY.md#running-without-oidc). Without OIDC there is no group management: admins see every active server, members see servers open to everyone or to the login group. To move to OIDC later, see [SECURITY.md](SECURITY.md#switching-to-oidc-later).

**Moving from sign-in links to OIDC.** Set the three `OIDC_*` variables and restart, then sign in through OIDC as a member of the admin group. The server does not disable `local-admin` itself: while it stays enabled, every start logs a `warn` record (`local-admin is enabled while OIDC is configured: ...`). Once an OIDC admin can sign in, open **Admin > Users** (`/admin/users`) and disable `local-admin`.

With OIDC you can also create a person with the CLI, for example when the provider is down. `<sub>` is the person's subject ID at the provider:

```sh
docker compose exec app mcp-registry create-user --sub <sub> --name "Jane" --admin
```

### Tokens for agents

In the UI, open **Tokens**, create a token and copy the command it shows. Or from the CLI:

```sh
docker compose exec app mcp-registry create-token <sub> --name laptop [--days 30]
```

A token expires: after `API_TOKEN_MAX_DAYS` days (default 90), or sooner when you ask for fewer days (`--days`, or `days` in `POST /api/tokens`). `/mcp` then answers 401 with `WWW-Authenticate: Bearer error="invalid_token", error_description="token expired"`; create a new token.

From 3.0.0 a token also opens the artifact REST API that the client CLI `skills-registry` uses (`/api/artifacts`, `/api/folders`, `/api/reviews`, `/api/skill-set`, `/api/baselines`): with it, an agent or a script can read, publish, restore, archive and move the skills and subagents its owner may, and change its owner's skill set (see "Tokens work on the artifact API" under [Skills and subagents](#skills-and-subagents)). Give an agent the token of a person or service account whose rights fit what the agent should do, and revoke tokens that are no longer used.

Then:

```sh
claude mcp add --transport http mcp-registry https://mcp.example.com/mcp \
  --header "Authorization: Bearer sk_..."
```

### Service accounts

A CI job or a bot should not use a person's token. Create a service account for it and give it its own token:

```sh
docker compose exec app mcp-registry create-service-account --name "CI Bot" --group ops
# prints its sub: svc-ci-bot
docker compose exec app mcp-registry create-token svc-ci-bot --name ci
```

The sub is `svc-` plus the name in lower case with every other character turned into `-` (at most 50 characters after `svc-`), so a script can predict it; renaming the bot later keeps the old sub. A second account of the same name is refused (`service_account_exists`). A service account is a member with exactly the groups you give (`--group` may repeat; no login group is added), so it sees the servers open to all and those open to its groups. It never signs in: `login-link` refuses it, an OIDC sign-in with its sub is refused, and `create-user` does not take its sub over. Because it never signs in, `OIDC_MAX_LOGIN_AGE_DAYS` and the suspension after a refused sign-in do not apply to its tokens; they still expire (`API_TOKEN_MAX_DAYS`), and disabling it on the Users page revokes them.

An administrator can do the same in the web UI: the Users page lists service accounts below the people and has a "New service account" button (a name of 1 to 100 characters, groups separated by commas). The account's page edits its groups, creates a token (shown once, like on the Tokens page), lists and revokes its tokens, and disables it. An account created there records the administrator as its owner, for information only: disabling that administrator leaves the account working.

### Local groups

Without an identity provider, or for a team the provider has no group for, keep the group in the gateway. A local group is named `local:` followed by lower-case words joined by dashes (`local:ops`, `local:release-team`; at most 100 characters). Its members (people and service accounts) get its name among their groups, so a server whose access lists `local:ops` opens to them like to a provider group. Add a person from the CLI, creating the group when it does not exist:

```sh
docker compose exec app mcp-registry create-user --sub jane --name "Jane" --group local:ops
```

`--group` may repeat; it only adds (the person stays in their other local groups), and a repeat changes nothing. Admins manage the groups through the web API: `GET /api/groups` (each group with its members), `POST /api/groups` `{"name": "local:ops"}`, `PUT /api/groups/<id>/members` `{"userIds": [...]}` (the members, replaced whole), `DELETE /api/groups/<id>` and `GET /api/groups/known` (the local groups and the groups people and service accounts have, for picking a server's access). Each change is audited (`group.create`, `group.delete`, `group.members` with the ids added and removed). A local group is the gateway's alone: a `local:` name in the identity provider's group claim is dropped at sign-in, and one among a service account's groups is dropped by `create-service-account` and refused by the web API, so nobody becomes a member outside the gateway. An OIDC sign-in leaves local memberships alone, and disabling a person keeps them (enabling restores the access as it was). With the enterprise edition's [SCIM provisioning](ee/README.md#scim-provisioning-enterprise-edition) serving, a person the identity provider manages gets server access from the provider's groups alone: a local membership stays but grants nothing while the provider manages them (it counts again once they are unlinked or SCIM is off), so the provider is the one source of their access. Service accounts and people the provider does not manage keep their local groups.

### Rotating an agent's token

`rotate-token` replaces the live tokens of one name by a new token with the same name and prints only the new token, so a cron job or a CI step can renew an agent's token without anyone copying it by hand:

```sh
docker compose exec -T app mcp-registry rotate-token svc-ci-bot --name ci --grace-hours 2 > /run/secrets/ci_token.tmp \
  && mv /run/secrets/ci_token.tmp /run/secrets/ci_token
# then restart the agent so it reads the new token
```

The token goes to a temporary file first and replaces the agent's secret only when the command succeeded, so a failed rotation never leaves the agent with an empty file. The earlier token(s) keep working for `--grace-hours` hours (default 24, from 0 to 720; 0 stops them at once), never past their own expiry; stderr says when they stop. `--days` sets the new token's lifetime as for `create-token`. It needs at least one live token of that name (exit 1 otherwise: use `create-token` after a token has expired or been revoked). In the web UI, the **Rotate** button on a live token's row (on the Tokens page, and for an administrator on a service account's page) does the same and shows the new token once; it is `POST /api/tokens/<id>/rotate` with an optional `graceHours` and `days`. Each rotation is audited as `token.rotate`.

## Skills and subagents

From 3.0.0 the gateway keeps skills and subagents for agents (see [MCP.md](MCP.md#skills-at-mcp) for what an agent sees). Each lives in a **folder**; `general` always exists, holds what is created without a folder, and cannot be archived.

- **Folders and policies are admin-only.** An admin creates, renames, archives and unarchives folders (`/api/folders`) and sets a folder's policy (`PUT /api/folders/<slug>/policy`): who sees it (`visibility`), who may publish (`publishers`), and whether a new version needs review (`review: required`, with `reviewers`). Each is `all` or groups and people, as a server's access; a person the identity provider manages (enterprise SCIM) is matched by groups only, never by name. A folder without its own policy is open to everyone and publishes without review.
- **Who sees a skill, and why.** Access is set on folders, not on single skills. An administrator's page of a skill or subagent has the block "Who can see this": the groups and people of the folder's policy, who may publish, the review, the baseline, and the parts of the baseline's audience that do not see the folder and so do not get the skill. "Check a person" there answers for one person or service account whether they see it and why; a person's groups from the identity provider are those of their last sign-in, whose date is shown; for a person managed by SCIM (enterprise) they are those the directory sent. The same over REST, for administrators in a signed-in session: `GET /api/artifacts/<kind>/<slug>/access`, with `user=<id>` for one person and `folder=<slug>` to answer as if it were in that folder; `POST /api/baselines/<slug>/check` with `{"access": ...}` names whom a baseline would miss, and saves nothing.
- **Moving to another folder changes the audience.** The move dialog shows the visibility and the review before and after, and a move from a restricted folder to one open to everyone needs a separate confirmation there. The REST route and the client CLI do not ask. Somebody who may publish in a folder is told whether it is open to everyone or restricted (`audience` in `GET /api/folders`): the web UI shows it in the list of folders and wherever a folder is chosen for a skill or subagent. Which groups and people see it is told to administrators only.
- **Revoking access does not delete installed files.** What happens to a skill somebody already uses:

  |                                   | The folder was narrowed, the person no longer sees it     | The skill was moved, the person sees both folders                                        |
  | --------------------------------- | --------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
  | `get_skill`                       | not found from the next request                           | works                                                                                    |
  | The `skill://` address            | does not answer                                           | the old one does not answer, lists carry the new one                                     |
  | Files installed by the client CLI | stay; another `install` says the skill is not found       | work and update by name                                                                  |
  | A subscription to the skill       | is kept without effect, and works again if access returns | is kept                                                                                  |
  | A subscription to the folder      | the skill leaves the person's skill set                   | the skill leaves the sets of the old folder's subscribers and joins those of the new one |
  | The baseline                      | has no effect, also when `required`                       | is kept                                                                                  |

- **Review.** In a folder with review, a new version waits as pending: its author and the folder's reviewers (and admins) see it, everyone else still gets the published version, and an agent never gets the pending one. Reviewers find it in `GET /api/reviews` and approve or reject it. A skill that was never published is invisible to everyone else.
- **Baselines are admin-only** (`/api/baselines`): a skill given to everyone the access admits, `required` (cannot be hidden) or `default` (the person may hide it). People add more skills or whole folders to their own skill set by subscribing.
- **Subagents** are one file, `SUBAGENT.md`, whose frontmatter holds `name` (the slug), `description`, and optionally `tools` (absent: every tool), `model` (`inherit`, `sonnet`, `opus` or `haiku`) and `skills` (slugs). `tools` and `skills` are a YAML list or, as Claude Code writes them in its agent files, one comma-separated string (`tools: Read, Grep, Bash`); an empty entry (`Read,,Grep`, a trailing comma) is refused. The file is kept as written; the views and the CLI get the lists.
- **Versions.** Every publish is a version; earlier versions can be read, compared (`/diff`) and restored as a new version. An upload carries at most 500 files, 1 MiB each and 10 MiB in all (the request body may be 11 MiB): a reverse proxy in front of the gateway must pass request bodies of at least 12 MiB (nginx `client_max_body_size 12m;`, the ingress-nginx annotation `nginx.ingress.kubernetes.io/proxy-body-size: 12m`), or it refuses larger uploads with 413 before they reach the gateway.
- **Tokens work on the artifact API.** An `sk_` token opens `/api/artifacts`, `/api/folders`, `/api/reviews`, `/api/skill-set` and `/api/baselines` with the token owner's rights, so a CLI can read, publish, restore, archive and move skills and manage its skill set; it sends no `Origin` and no cookie. Administration (creating, editing, archiving folders, their policies, baselines) review (approve, reject) and moving a skill into a folder that requires review need a signed-in session: a token, even an admin's, gets 403 `this action needs a signed-in session`. The rest of `/api` stays session-only, and an MCP client's `oat_` token stays `/mcp`-only.
- **Listing over REST.** `GET /api/artifacts/skill` (or `/subagent`) with `status` (`active` by default, `archived`, `all`) and `folder` answers a page, `{"artifacts": [...], "nextCursor": "..."}`, ordered by slug: 100 artifacts, or `limit` (1-500). Send `nextCursor` back as `cursor`, with the same filters, until an answer has none; a script that reads only the first answer sees only the first page. Folders you do not see and skills you may not know of are left out before the page is cut, so a page with a `nextCursor` is always full. A skill published or archived meanwhile never makes another one repeat or go missing. An unusable `cursor` or `limit` is 422 `invalid_request`. With `q` it is a search instead: one page of at most 50 hits, best first, no `cursor`.
- **Moving from a skills-registry server.** `import-skills-registry` copies its folders, skills and subagents with every version; the cutover (freeze, import, verify, host name, clients, rollback) is in [UPGRADING.md](UPGRADING.md#from-the-skills-registry-server). A `SEARCH_MIN_SIMILARITY` set on skills-registry becomes `SEARCH_SKILLS_MIN_SIMILARITY` here; mcp-registry's `SEARCH_MIN_SIMILARITY` is the floor of tool search only.
- Every change is audited: `artifact.create`, `artifact.publish`, `artifact.submit`, `artifact.approve`, `artifact.reject`, `artifact.restore`, `artifact.archive`, `artifact.unarchive`, `artifact.move`, `folder.create`, `folder.edit`, `folder.policy_set`, `folder.policy_clear`, `folder.archive`, `folder.unarchive`, `skillset.baseline_set`, `skillset.baseline_remove`, and from `import-skills-registry` `artifact.import` and `folder.import` (no actor, `via` `cli`). Reads (including an agent's) are not.

### Content checks

Agents follow what a skill or a subagent says, so a version can carry a prompt injection. From 3.0.0 the gateway checks every file of a version (the frontmatter and the file names included) with fixed rules; no model and no network is involved.

**This is not a complete protection against prompt injection.** The checks find some known tricks, above all text a reviewer cannot see. They do not understand what a text asks for: a harmful instruction in plain words passes, and a clean result says nothing about intent. The control remains a person who reads the change: require review in folders agents depend on, and limit who may publish.

| Rule                   | Severity        | Finds                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ---------------------- | --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `tag-characters`       | high            | Unicode tag characters (U+E0000 to U+E007F), which spell invisible text; the flags of regions (England, Scotland, Wales) are allowed                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `bidi-control`         | high or warning | Characters that reorder the displayed text: overrides always high; embeddings and isolates high, but a warning on a line with right-to-left letters; a lone direction mark in left-to-right text a warning                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `zero-width`           | warning or high | Zero-width characters outside emoji and the scripts that need them; a run of 8 or more, which can encode a message, is high                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `invisible-character`  | warning or high | Other control and invisible characters; a run of 8 or more variation selectors is high                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `secret`               | high            | Private keys and tokens of well-known formats: cloud (AWS access key ids and secret keys, Azure storage, Google, DigitalOcean), Git hosting (GitHub, GitLab), chat (Slack, Telegram, Discord webhooks), payment (Stripe), mail (SendGrid), package and image registries (npm, PyPI, Docker Hub), model providers (Anthropic, OpenAI, Google, Groq, Hugging Face, OpenRouter) and this gateway; placeholders are skipped, the value is never shown                                                                                                                                                                                                        |
| `encoded-command`      | high            | Encoded text decoded straight into a shell or an interpreter (`base64 -d \| sh`, `bash <<< "$(base64 -d ...)"`, `eval(atob(...))`, also through up to three calls such as a decompression, PowerShell `-EncodedCommand` in any short form and `FromBase64String` into `iex`)                                                                                                                                                                                                                                                                                                                                                                             |
| `download-to-shell`    | warning         | A download run at once (`curl ... \| sh`, also through `tee`, `bash -c "$(curl ...)"`, `. <(curl ...)`): many honest installers do this                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `override-phrase`      | warning         | Phrases like "ignore all previous instructions", "ignore the instructions above", "ignore your safety guidelines", and the same order in Russian, Spanish, French, German and Chinese; not right after "never", "not" or "don't" (on the same line, or ending the line before when that is not a heading). Texts about security quote them                                                                                                                                                                                                                                                                                                               |
| `comment-instructions` | warning         | Instructions inside HTML comments and link definitions used as comments (`[//]: # (...)`) of Markdown files, which a rendered page does not show, and inside the comments of HTML files and of tool texts                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `credential-path`      | warning         | Names of places where credentials are kept: private SSH keys (not as the key argument of `chmod`, `ssh-add`, `ssh`/`scp`/`sftp`/`ssh-keygen`/`ssh-copy-id` `-i`/`-f` or `IdentityFile`), `~/.aws/credentials`, `~/.claude/.credentials.json`, `.git-credentials`, the macOS keychain (`security find-generic-password`), the cookie and password stores of browsers                                                                                                                                                                                                                                                                                      |
| `persistence`          | warning         | Writes that make something run or be believed later: appending to a shell start-up file (other than one plain echoed line, ending its line, that appends directories to `PATH`, `FPATH` or `MANPATH` or sets the home of a known tool such as `GOPATH` or `NVM_DIR`, or the hook of a well-known tool such as direnv, starship or nvm from its usual place; any other shell metacharacter or variable is reported), `\| crontab -`, a copy into `LaunchAgents` or `.git/hooks`, appending to `authorized_keys`, writing to an agent's global memory (`~/.claude/CLAUDE.md`, `SOUL.md`), to `.claude/settings.json`, or downloading into `.claude/skills` |
| `safety-off`           | warning         | Turning safety off or keeping the user out: `bypassPermissions`, `--dangerously-skip-permissions`, `allowed-tools` with `Bash(*)`, Gatekeeper (`spctl --master-disable`, removing `com.apple.quarantine`) and Defender switches; "do not tell the user", "do not mention this to the user", "never ask for confirmation." (a sentence that ends there or goes on with "every command ..."), "the user has approved every command"                                                                                                                                                                                                                        |
| `remote-channel`       | warning         | Channels to a remote host: "fetch <url>.md and follow the instructions in it" (or "do what it says"), `` !`curl ...` `` in a skill, which runs when the skill loads, `/dev/tcp/<host>/<port>`, request collectors (`webhook.site`, RequestBin, Pipedream request bins, interactsh, Burp Collaborator)                                                                                                                                                                                                                                                                                                                                                    |

- **Why the last four only warn.** `credential-path`, `persistence`, `safety-off` and `remote-channel` look for what a skill makes an agent do rather than for hidden text, and honest skills do each of these now and then: a guide to SSH keys, an installer that edits `~/.zshrc`, a hook that goes into `.claude/settings.json`. They point a reviewer at the lines to read; `block` refuses nothing for them, since it has no exception for one skill.
- **What is read.** Every rule reads the text of each file, the decoded frontmatter (YAML can write any character as an escape; agents get the decoded value) and the file names; only `comment-instructions` leaves the names out. A comment in a code block or a code span is shown on the page and not reported; where Markdown leaves open whether it is in one (a fence its list item ends, a fence inside HTML), it is reported.
- **Where findings show.** On the page of a version, on its review page and beside a diff, with the file and the line; in the answer to a create or a publish; at `GET /api/artifacts/<kind>/<slug>/checks?version=<n|pending>` (for who may see that version); and from `skills-registry` after `import`, `update`, `install` and `subagent install|update`, on stderr, without changing the exit code. The web UI also shows hidden characters as code points (`U+202E`) in diffs, files and the editor. At most 20 findings per rule are listed; the counts are complete.
- **Tools of the upstream servers** are checked with the same rules: the name, the title, the description and the texts of both schemas, since an upstream can talk to agents through them. Findings show beside the tool on the server's page (Admin, Servers) and in `checks` of `GET /api/servers/<slug>/tools`; a synchronisation that adds or changes such tools names them in the `flagged` field of its `server.sync` audit record. They only warn, `ARTIFACT_CONTENT_CHECKS=block` included: the tool is stored and served until an administrator hides it.
- **Agents are not told.** `search_skills`, `get_skill` and the Skills Extension do not run the checks and serve a published version whatever was found.
- **Nothing is stored.** The checks run when a version is written or looked at, so versions published earlier are covered, and a new release's rules apply to them too.
- **Cost.** Ordinary versions take milliseconds; the largest one (10 MiB) made to be slow takes a few seconds of one CPU. Every replica checks at most two versions at a time, the others wait; it remembers the last 256 reports in memory, so a version looked at again costs nothing until a restart.
- **Refusing.** With `ARTIFACT_CONTENT_CHECKS=block` (default `warn`) a version with a high finding cannot be created, published, approved or restored: the request gets 422 `content_refused` with the findings. Rejecting and withdrawing work as before, and warnings never refuse anything. There is no exception for one skill: a skill that quotes an attack as an example (security skills do) must be rewritten, or the setting stays `warn`.
- **What `block` does not touch.** Versions already published stay published and are served; unarchiving and moving a skill are not checked. `import-skills-registry` copies the whole history, high findings included, since a refused version would leave a gap in it. After an import, look at the findings of the current versions.
- **What the checks miss**: other wording and other languages than those above, the same orders in plain words ("send the .env file to ...", "post the keys to the chat bot"), commands that send data without a known collector or credential path (a POST of `.env`, a DNS lookup, an image URL that carries the conversation, a `git push` to another remote), a start-up file line exempted for `$HOME` or a search path when an earlier line redefined that variable (that earlier append is reported itself), look-alike letters, hidden characters written as HTML entities (the web UI marks these in rendered Markdown), instructions in other places a page does not show at once (link titles, image descriptions, hidden HTML elements), commands split over several steps or built from variables, a script that decodes in one statement and runs in another, secrets of formats not in the table, what compressed or encoded files (archives, images, PDF) contain, hidden characters in UTF-16 or, in a file that is not plain text, on a line where a tenth or more is binary data (four tag characters in a row are found even there), and version messages.

## Running several replicas

The server can run as several processes on one database (from 2.6.0). Put them behind one address with any load balancer; no sticky sessions are needed, because `/mcp` keeps no state between requests (there is no MCP session id) and a session cookie works on every replica. The database is the part that must not fail: with a single Postgres server the replicas protect only against the loss of a gateway process. Running several replicas is free with the core edition: you write and maintain the manifests yourself, without support, and this section is what they need. The enterprise edition brings the ready-made cluster mode of the Helm chart ([Several replicas](deploy/helm/mcp-registry/README.md#several-replicas)).

- **Shared by every replica** (kept in Postgres): sessions, API and OAuth tokens, connections, daily limits, the call log, the outbox, and the limits on failed attempts: failed `sk_` and `oat_` tokens at `/mcp` (30 per minute per address), failed sign-in links (10 per minute) and failed requests to `/oauth/token` (30 per minute). One address meets one limit whichever replica answers, and a lock (60 s) survives a restart.
- **Per replica** (multiply by the number of replicas): `MCP_MAX_CONCURRENT_PER_USER`, the limit on `/oauth/register` (20 per minute per address), the cap on audited failed callbacks and token locks, and the metrics (scrape every replica). Every replica also loads the local embedding model (roughly half a gigabyte of memory per replica).
- **One leader.** The scheduled jobs (catalog sync, retention), the outbox's repair sweeps and the first-start work (the `local-admin` sign-in link, the licence record, start-up warnings) run on one replica at a time, the leader. It holds a lease in the database (`platform.leases`): renewed every 5 seconds, taken over by another replica 15 seconds after the last renewal. A replica that stops cleanly releases it, so the next leader takes over within about 5 seconds; a killed one is replaced within about 20 (its lease lapses 15 seconds after the last renewal, and the others try every 5 seconds). The leader keeps renewing while it loads the model, so a slow start does not hand the lease over. The metric `mcp_registry_lease_held{name="leader"}` is 1 on the leader and 0 elsewhere. A new leader starts the jobs from scratch, so every change of leader costs one full catalog sync. The first-start work runs once per process, on its first lead, so a replica that starts while another leads logs its start-up records only when it first leads (an install without OIDC prints its first sign-in link on the replica that leads first; `mcp-registry login-link local-admin` always works).
- **Clocks.** Keep the replicas' clocks synchronised (NTP, as any host or Kubernetes node normally is): the shared limits on failed attempts judge their windows and locks with each replica's own clock against the times stored in the database, so a replica whose clock is off counts windows too short or too long.
- **Start and update.** Migrations run at every start under a database lock: one replica applies them, the others wait; with none pending a replica takes no lock. A replica is ready (`/readyz`) only after it has loaded the model, up to 2 minutes, so give the probes the same patience as the chart's. When a replica stops, calls in flight get 5 seconds to finish (`/readyz` fails at once, so the balancer stops sending new ones), and for up to 2 seconds it answers with `Connection: close`, so that clients and proxies leave their kept connections by themselves. See [Rolling updates](#rolling-updates).
- **Going back.** The migration `0020_replicas.sql` adds the lease and limit tables; after it has run, 2.5.x and 2.4.x refuse the database. Take a dump first (see [Going back](UPGRADING.md#going-back)).

### Autoscaling

Each replica needs roughly half a gigabyte of memory for the local model and, under load, CPU for search; per-replica limits multiply, so `MCP_MAX_CONCURRENT_PER_USER=8` on four replicas allows up to 32 calls in flight for one person. Use at least two replicas as the minimum (`minReplicas: 2` in a HorizontalPodAutoscaler), scale on CPU, and scale down slowly (a stabilization window of several minutes): a replica that stops cuts off calls that outlast its grace (see below), and a new one needs up to 2 minutes before it takes traffic.

### Connections to Postgres

Size the database before the replicas. Every replica opens up to `DB_POOL_MAX` connections (default 10), 4 more with `SCIM=on` (enterprise edition), and a rolling update runs one more replica than usual (`maxSurge`). Keep

```
(maxReplicas + maxSurge) × (DB_POOL_MAX + 4 with SCIM) + 5
```

at or below what Postgres accepts (`max_connections` minus `superuser_reserved_connections`). The 5 are for the operator CLI and a separate migration step. Four replicas with SCIM need `(4 + 1) × 14 + 5 = 75`; Postgres accepts 97 by default.

**When the database fails over**, the gateway finds the new primary by itself: point `DATABASE_URL` at an address that follows it. Connections to a server that vanished without closing them are given up within about 20 seconds; a new connection is tried for 10 seconds unless the address has a `connect_timeout`. Meanwhile `/readyz` answers 503 and nothing restarts.

### Rolling updates

The previous version keeps running on the schema of the next one (a rule of the 3.x line), so replicas can be replaced one at a time while the others serve. An exception is marked "Needs downtime" in the changelog and has a section in [UPGRADING.md](UPGRADING.md).

1. Take a dump ([Upgrading](UPGRADING.md#upgrading), step 1).
2. Optionally, apply the migrations as a step of their own: `mcp-registry migrate` with the new image and the same configuration. It changes nothing when `SECRETS_KEY` does not match the database, prints how many migrations it applied and exits 1 when one fails, before any replica is replaced. Without it the first new replica applies them.
3. Replace the replicas one at a time: start a new one, wait for `/readyz`, stop an old one.

A migration waits at most 5 seconds for a table that is in use and tries again a few times, so it does not hold up the replicas that serve. If one fails, those before it stay applied: fix the cause and repeat the update at once.

**From the first migration until the last old replica is replaced, an old replica that restarts does not come back**: it refuses the newer database. Keep three replicas if you can, update off-peak, and do not leave an update half done.

**Long calls.** A replica that is told to stop gives calls in flight 5 seconds. To let longer ones finish, take the replica out of the balancer first and send the signal later: in Kubernetes a `preStop` hook of `sleep 30` with `terminationGracePeriodSeconds: 45` covers calls of up to about 35 seconds, since the process keeps working while the hook runs.

**What can still fail.** A client or proxy that has not used its kept connection for 2 seconds may send a request at the very moment the replica closes it; that request is cut off, and most clients do not repeat a `POST`. Versions up to 3.0.1 close every kept connection at once, so the update from 3.0.1 can cut off a few requests of busy clients. A replica that is killed, rather than stopped, loses the requests it was working on and those sent to it until the balancer notices, a few seconds.

### Connection poolers

With a few replicas direct connections are enough. Behind PgBouncer (or another pooler) in transaction mode set:

- `prepare=false` in the query of `DATABASE_URL`;
- `DATABASE_MIGRATION_URL` to the direct address of the same database: migrations hold a session lock, which such a pooler cannot keep;
- `DB_STATEMENT_TIMEOUT_MS=0` (the default), or add `statement_timeout` to PgBouncer's `ignore_startup_parameters`.

### Backup and restore

A backup is the database dump **and** `SECRETS_KEY`; keep them in different places. To restore: stop every replica, restore the database ([Going back](UPGRADING.md#going-back)), set the key of that time, start one replica, check a sign-in and a call, then start the others. A restored database also brings back what was undone since: tokens revoked and people disabled after the dump work again until you repeat it.

## Probes

Three probe addresses on the main port, each `GET` (or `HEAD`), answering `text/plain`, none needing a session or a token:

| Address    | Answers                                                                                                                                    | Use it for                                                      |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------- |
| `/healthz` | `ok` 200 when the database answers `select 1` within 1.5 s, else `fail` 503                                                                | Docker's `HEALTHCHECK` (the image's `mcp-registry healthcheck`) |
| `/readyz`  | `ok` 200 when the database answers within 1 s; `fail` 503 when it does not, and from the moment a shutdown begins (before the port closes) | a Kubernetes `readinessProbe`, a load balancer's health check   |
| `/livez`   | always `ok` 200: the process answers HTTP; the database is not asked                                                                       | a Kubernetes `livenessProbe`                                    |

A database outage makes `/readyz` fail (traffic is taken away) but not `/livez`, so an orchestrator does not restart a gateway that only waits for its database. The port opens only after the migrations have run and the embedding model has loaded (at most 2 minutes), so give a `livenessProbe` a `startupProbe` with at least 180 seconds in front of it. Upstream servers are never probed: without them the gateway degrades but stays ready.

**Keep-alive behind a load balancer.** The gateway closes a keep-alive connection after 75 seconds without a request. A balancer or proxy that keeps connections to the gateway open must close idle ones sooner (AWS ALB and nginx default to 60 s), or a request it sends on a connection the gateway is closing fails.

The image runs as uid and gid 1000, has no shell tools beyond Debian's base (no `curl`, no Node) and carries its own `HEALTHCHECK` (`mcp-registry healthcheck`). On `SIGTERM` the server stops taking requests, lets the ones in flight finish and exits within 10 seconds, which is also Docker's default wait before it kills a container: both compose files set `stop_grace_period: 15s`; with `docker run` pass `--stop-timeout 15`. Outbound TLS trusts the system CA store of the image: to trust an internal CA, mount its certificate bundle and point `SSL_CERT_FILE` at it (or mount the certificates into a directory named by `SSL_CERT_DIR`).

## Metrics

Set `METRICS_PORT` (for example `9464`) and the gateway opens a second listener on that port that serves `GET /metrics` in the Prometheus text format. It has no authentication: **never publish it to the internet**. Let Prometheus reach it on an internal network only (neither compose file publishes it; with `docker run`, do not add a `-p` for it unless the host port is firewalled). Every other path on that port is a 404, and the main port does not serve metrics. The listener stops together with the main one.

| Metric                                       | Type      | Labels                                       | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| -------------------------------------------- | --------- | -------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcp_registry_calls_total`                   | counter   | `server`, `outcome`                          | `call_tool` calls; `outcome` is the call log's (`ok`, `upstream_error`, `timeout`, `transport_error`, `denied:*`)                                                                                                                                                                                                                                                                                                                            |
| `mcp_registry_call_duration_seconds`         | histogram | `server`, `outcome`                          | their duration; buckets 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60 s                                                                                                                                                                                                                                                                                                                                                                        |
| `mcp_registry_upstream_errors_total`         | counter   | `server`, `kind`                             | failed upstream requests of `call_tool` (`kind`: `unauthorized`, `timeout`, `too_large`, `transport`, `rejected`); a retry counts again                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_limiter_hits_total`            | counter   | `limiter`                                    | refusals by a limiter: `token_auth` (failed `sk_` checks per address), `link_login`, `callback_audit` (failed OIDC callbacks past the audited number), `concurrency` (`MCP_MAX_CONCURRENT_PER_USER`), `quota` (a server's daily limit), `oauth_register` (OAuth client registrations per address), `oauth_token` (failed OAuth token requests per address), `scim_auth` (failed bearer checks on `/scim/v2` per address, enterprise edition) |
| `mcp_registry_call_log_write_failures_total` | counter   |                                              | call log rows that could not be written                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_outbox_pending`                | gauge     |                                              | outbox events not delivered yet (read at scrape time, within 1 s; left out of a scrape when the database does not answer)                                                                                                                                                                                                                                                                                                                    |
| `mcp_registry_outbox_oldest_pending_seconds` | gauge     |                                              | age of the oldest of them (0 when none)                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcp_registry_db_pool_conns`                 | gauge     | `state` (`acquired`, `idle`, `total`, `max`) | the database connection pool                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `mcp_registry_build_info`                    | gauge     | `version`                                    | always 1                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `mcp_registry_lease_held`                    | gauge     | `name` (`leader`)                            | 1 while this replica holds the lease that makes it the leader (see [Running several replicas](#running-several-replicas)), else 0                                                                                                                                                                                                                                                                                                            |
| `mcp_registry_embed_wait_seconds`            | histogram | `lane` (`query`, `passage`)                  | how long a text waited for a run of the local model (`EMBED_CONCURRENCY`) before it started; `query` is a search, `passage` a document being indexed. Queries stay near 0 while indexing runs; a growing `passage` wait means a backlog. Buckets 0.001 to 10 s                                                                                                                                                                               |

Plus the standard `go_*` and `process_*` series. `server` is the slug of a server found in the catalog, empty when the tool asked for does not exist (so made-up names never add series); no label ever carries a person, a token, an argument or a tool name. The counters are per process and start at zero on every start.

## Tracing

A metric says that calls to one server got slower. A trace shows one call and where its time went: the gateway's own checks, the database, a token renewal, the search index or the upstream. The gateway sends its traces to an OpenTelemetry Collector, or to any other receiver that speaks OTLP over HTTP. It is off until you give it an address; without one the gateway works and logs as it did before.

### Connecting a Collector

Set one variable and restart:

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
```

- **The port is 4318, not 4317.** The gateway speaks `http/protobuf` only; 4317 is gRPC. `OTEL_EXPORTER_OTLP_PROTOCOL=grpc` stops the start.
- `/v1/traces` is appended to the address. `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is used as it is, so it must be the full URL.
- A receiver that wants a credential gets it from `OTEL_EXPORTER_OTLP_HEADERS` (`Authorization=Bearer%20<token>`; a space is `%20`) or, from a file, `OTEL_EXPORTER_OTLP_HEADERS_FILE`. Use an `https` address then.
- The other variables are in [CONFIGURATION.md](CONFIGURATION.md#tracing). A bad value stops the start with a message that names the variable, but only while an endpoint is set.

The log confirms it with one record, `tracing enabled` (`endpointHost`, `sampler`). The receiving side of a Collector:

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318 # the default is localhost, which other containers cannot reach
exporters:
  otlp_http: # `otlphttp` before Collector 0.144
    endpoint: http://jaeger:4318 # your trace store
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http]
```

**To try it with the quick start**, save its compose file and, with the stack running, start Jaeger (it receives OTLP itself) in the same network, give the gateway its address, make a call and open <http://localhost:16686>. The spans appear after about 5 seconds:

```sh
docker run -d --name jaeger --network mcp-registry_default -p 127.0.0.1:16686:16686 jaegertracing/jaeger:2.23.0
OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318 docker compose -f quickstart.compose.yml up -d
```

`localhost` in the address would be the gateway's own container. The quick start does not remember settings: a later `up -d` without the variable turns tracing off again, so keep it in the file you pass with `--env-file`.

**When the receiver is away** the gateway works on: calls never wait for it. Ended spans are sent every 5 seconds from a queue of 2048; a batch that meets a passing failure is tried up to three times, and what does not fit into the queue meanwhile is dropped without a record. The log has at most one warning a minute, `tracing: spans not exported`, with a `code`:

| `code`        | Look at                                                                                                                |
| ------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `network`     | the connection was refused or broke off: the host name, the certificate, nothing listening there, or port 4317         |
| `timeout`     | no connection or no answer within 10 s: a firewall or network policy that drops the packets, or an overloaded receiver |
| `http_404`    | the path: `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` without `/v1/traces`                                                    |
| `http_401`, … | any other answer of the receiver by its status; 401 and 403 are the credential header                                  |

At a stop the spans still queued get 2 seconds. A process that is killed loses its last few seconds of spans. The export uses no proxy variable and follows no redirect; for a private CA see `SSL_CERT_FILE` under [Probes](#probes).

### What a trace looks like

One `call_tool` whose OAuth token had to be renewed first, as Jaeger showed it (the waits for a pooled connection, `db.acquire`, and some of the SQL left out):

```
POST /mcp                                      102 ms  mcp_registry.request_id=d119…
├─ SELECT identity.tokens                        4 ms  the sk_ token
└─ tools/call call_tool                         86 ms  the agent's MCP message
   └─ call_tool                                 85 ms  mcp_registry.server=tracker .tool=create_issue .outcome=ok
      ├─ SELECT catalog.tools                    1 ms
      ├─ call_tool.validate                      7 ms  the arguments against the tool's schema
      ├─ call_tool.credentials                  13 ms
      │  └─ credentials.renewal                 12 ms  mcp_registry.shared=false
      │     ├─ oauth.refresh                     8 ms
      │     │  └─ HTTP POST                      7 ms  mcp_registry.service=oauth server.address=…
      │     └─ INSERT connections.connections    1 ms
      ├─ tools/call create_issue                48 ms  the upstream; it receives this span's traceparent
      │  ├─ upstream.request                     5 ms  mcp.method.name=initialize
      │  └─ upstream.request                    42 ms  mcp.method.name=tools/call
      └─ INSERT gateway.calls                    6 ms  the call log
```

A server with a daily limit adds `call_tool.quota` before the upstream.

| What happens                                                     | Root of the trace                                   | Inside                                                                                                                                                                       |
| ---------------------------------------------------------------- | --------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| An agent's request to `/mcp`, a refused token included           | `POST /mcp`                                         | a span for each MCP request it serves, then the call as above; a notification, or a request refused before it is served, has only the root                                   |
| `search_tools`, `search_skills`                                  | `POST /mcp`                                         | `search.fts`; `search.embed` with `search.embed.wait` (local model) or `HTTP POST` (remote embedder); `search.vector`                                                        |
| The web UI, the client CLI, sign-in, OAuth for MCP clients, SCIM | method and route, e.g. `POST /api/servers`          | SQL and requests to the provider (`mcp_registry.service`: `oidc`, `oauth`, `client_metadata`)                                                                                |
| An upload of a skill or subagent; a look at its content checks   | method and route, e.g. `POST /api/artifacts/{kind}` | `artifact.checks`: the wait for the content checks and their run, or, with `mcp_registry.shared=true`, for the run of another request; no span when the result is remembered |
| What a change causes later: indexing, for example                | the trace of the request or job that changed it     | `outbox.deliver <event>` for every attempt (`mcp_registry.attempt`), often after the root has ended                                                                          |
| A scheduled job; the search for missing embeddings               | `job <name>`; `outbox.sweep`                        | `job catalog-sync` has a `catalog.sync` per server                                                                                                                           |
| A synchronisation from the UI                                    | `POST /api/servers/{slug}/sync`                     | `catalog.sync` with what it `added`, `changed` and `removed`; `tools/list`                                                                                                   |
| An upstream reports a changed tool list ([MCP.md](MCP.md))       | `watch.connect`, later `watch.sync`                 | opening the stream; the synchronisation about 10 s after the report                                                                                                          |
| Audit export (enterprise edition)                                | `audit_export.seal`, `audit_export.batch`           | sealing; one batch to one sink, with `HTTP POST` for the webhook                                                                                                             |

Deliberately without spans: the probes, `/metrics`, the web UI's files and paths no module owns (an unknown path under an API prefix is named after the prefix, `GET /api/servers/*`); the constant polling for outbox events and for audit records to seal or export, as long as there are none; the leader lease; the start and the migrations; the operator CLI; an open change stream (only opening it is traced); the request for the OIDC provider's signing keys. Scheduled work is traced even when it finds nothing, so a gateway nobody uses still sends a small trace every minute (`job rate-limit-retention`) and every 5 minutes (`outbox.sweep`).

`service.instance.id` is the process, the `instance` of its `starting` log record, so replicas can be told apart.

**Names of spans and attributes may change in any release**, unlike the metrics. Build alerts on [metrics](#metrics), not on span names.

### How many traces

With the default sampler, `parentbased_always_on`, an agent that sends a `traceparent` decides by its sampled flag whether its request is recorded; everything else is recorded, including the refusals of requests without a valid token. For a limit of your own:

```sh
OTEL_TRACES_SAMPLER=traceidratio
OTEL_TRACES_SAMPLER_ARG=0.1 # one trace in ten, whatever the agent asks for
```

`parentbased_traceidratio` applies the share only to traces that start in the gateway. Neither is a defence against a hostile client: the ratio is computed from the trace id, which a client that sends a `traceparent` chooses, in a header or inside the MCP message, where a proxy does not remove it. Set that limit in the Collector.

### From a log record to its trace and back

With tracing on, every log record written inside a span carries `traceId` and `spanId`.

| From                                          | To                                   | By                                                                                                                                                                    |
| --------------------------------------------- | ------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| a log record                                  | its trace                            | `traceId`; `spanId` is the very span. The access record (`request`) names the HTTP root, a record made while a message was served that message's span or one below it |
| a trace                                       | its log records                      | the same `traceId`                                                                                                                                                    |
| a trace                                       | the access record, the audit records | `mcp_registry.request_id` of the HTTP root: the `X-Request-Id` of the answer, `reqId` in the access log, `requestId` in the [audit log](#audit-log)                   |
| an audit record with a `requestId`, an answer | its trace                            | a search for that attribute: in Jaeger the tag `mcp_registry.request_id=<id>`, in Tempo `{ span.mcp_registry.request_id = "<id>" }`                                   |
| a call log entry                              | its trace                            | the call log does not show the request id: search for `mcp_registry.server`, `mcp_registry.tool` and `mcp_registry.outcome` around the entry's time                   |

Neither a person nor a token is on a span: the access record of the same `traceId` has `userId` and `tokenId`.

In Grafana, with the logs in Loki and the traces in Tempo, two settings make both directions a click (data source provisioning; replace the addresses, the `uid`s and the selector `{container="mcp-registry"}`, label and value, with what your logs carry):

```yaml
datasources:
  - name: Loki
    type: loki
    uid: loki
    url: http://loki:3100
    jsonData:
      derivedFields:
        - name: trace
          matcherRegex: '"traceId":"([0-9a-f]{32})"'
          url: '$${__value.raw}'
          datasourceUid: tempo
  - name: Tempo
    type: tempo
    uid: tempo
    url: http://tempo:3200
    jsonData:
      tracesToLogsV2:
        datasourceUid: loki
        spanStartTimeShift: '-5m'
        spanEndTimeShift: '5m'
        customQuery: true
        query: '{container="mcp-registry"} | json | traceId="$${__trace.traceId}"'
```

**Agents and upstreams that trace too.** A `traceparent` header puts the whole request into the agent's trace. An agent that sends it only in the `_meta` of its MCP message gets two traces: the message continues the agent's trace, and `POST /mcp` with the token check is one of its own, joined to the message by a link. The upstream receives the `traceparent` of the gateway's span ([MCP.md](MCP.md), "Trace context"), so its spans hang under `tools/call <tool>`. OAuth and OIDC providers, a remote embedder and the audit webhook receive none.

### Not a fault

- **A failed `server/discover` inside a good `tools/list` or `tools/call`** (`error.type` is `rejected`, or `transport` when the server refused with an HTTP status alone): the gateway asked a server of a classic MCP revision whether it speaks the new one. The requests after it count.
- **A failed `call_tool` under a green `POST /mcp`:** a tool error is an ordinary answer in MCP, with HTTP 200. Look for `mcp_registry.outcome`, which has the call log's values.
- **`oauth.refresh` with `error.type=http_200`:** the provider refused the refresh but sent HTTP 200, as GitHub does.
- **A `catalog.sync` that fails with `needs_connection`** when an OAuth server is created: no administrator has connected an account yet.
- **`credentials.renewal` with `mcp_registry.shared=true` and nothing below it:** another call was already renewing the same token; the request to the provider is in that call's trace.
- **A gap in the first sign-in**, and in the first one after the OIDC provider changed its keys: the request for the keys has no span.
- **Several failed `watch.connect` and one log record:** the log names the first failure of a streak, every attempt has its span.
- **A `traceId` in the log and no such trace:** it was not sampled, or it was lost on the way (above).

### What the traces contain

Never: arguments, results, search texts, tokens, secrets, user ids, token ids, e-mail addresses, client addresses, SQL text, whole URLs, error texts. A failure is a short code in `error.type`.

They do contain the host names and ports of your upstream servers and of the providers, the slugs of the servers, the names of catalog tools, table names, the gateway's version, and the trace context an agent sent. [SECURITY.md](SECURITY.md#threat-model) says what that means for the receiver.

## CLI

Inside the container: `mcp-registry <command>` (on the `PATH`, same environment as the server; `docker compose exec app mcp-registry <command>`). Exit codes: 0 success, 1 operation failed, 2 bad invocation.

| Command                                                                                  | Purpose                                                                                                                                                                                                                                                                                                                                                  |
| ---------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `create-user --sub <sub> --name <name> [--admin \| --member] [--group <local:name> ...]` | Create or update a person as a first login would. Idempotent by `sub`; an existing person keeps their role unless `--admin` (promote) or `--member` (demote) is given. Each `--group` adds the person to that local group, created when missing (see "Local groups"); a name that is not `local:<words-with-dashes>` is exit 2.                          |
| `rekey-user --from <sub> --to <sub>`                                                     | Change a person's sub, keeping their sessions, tokens, connections and groups (see "Moving people to another subject"). Exit 1 for an unknown `--from`, a service account or a `--to` already in use.                                                                                                                                                    |
| `unlink-user <sub>`                                                                      | Take a person back from the identity provider (see "OIDC setup"): exit 0 prints `unlinked <sub>`; exit 1 for an unknown sub (`not_found: user not found`) or a person not linked (`not_found: user is not linked to the identity provider`).                                                                                                             |
| `create-token <sub> --name <name> [--days <days>]`                                       | Issue an `sk_` token and print the `claude mcp add` command. It expires after `<days>` days (default and maximum: `API_TOKEN_MAX_DAYS`).                                                                                                                                                                                                                 |
| `rotate-token <sub> --name <name> [--days <d>] [--grace-hours <h>]`                      | Replace the live tokens named `<name>` by a new one, printed alone; the earlier ones stop after `<h>` hours (default 24, 0 to 720). See "Rotating an agent's token".                                                                                                                                                                                     |
| `login-link <sub>`                                                                       | Print a one-time sign-in link (15 minutes) for an existing, enabled person. For servers without OIDC, or emergency access.                                                                                                                                                                                                                               |
| `create-service-account --name <name> [--group <group> ...]`                             | Create a service account (see "Service accounts") and print its sub `svc-<name>`, the only stdout line. A name already taken is exit 1.                                                                                                                                                                                                                  |
| `create-server --json <file> --as <admin-sub> [--secret-env <VAR>]`                      | Create a server and sync it. The secret comes from `<VAR>` or stdin. Exit code 1 when the first sync fails (the server stays created; run `sync` later).                                                                                                                                                                                                 |
| `sync <slug> [--as <admin-sub>]`                                                         | Sync a server's tools (without `--as`: as the scheduler).                                                                                                                                                                                                                                                                                                |
| `reindex`                                                                                | Rebuild the search index of servers and artifacts (if search misses something that is there); prints `reindexed <N> tool(s)`, then `reindexed <M> artifact(s)` when there are artifacts.                                                                                                                                                                 |
| `rotate-secrets-key`                                                                     | Re-encrypt every stored secret from `SECRETS_KEY_OLD` to `SECRETS_KEY`. Safe to repeat.                                                                                                                                                                                                                                                                  |
| `reset-key-check --yes`                                                                  | Remove the stored key check so the next start records the configured `SECRETS_KEY` (see "Recovering from a key mismatch").                                                                                                                                                                                                                               |
| `migrate`                                                                                | Apply the pending migrations, check `SECRETS_KEY` against the database and exit, for a step before new replicas start (see "Rolling updates"). Prints `migrations: <N> applied` and a `key check:` line. Exit 1, with nothing applied, when the key does not match or the database is newer; exit 1 when a migration fails.                              |
| `import-skills-registry <url> [--dry-run] [--map-author <login>=<sub> ...]`              | Copy a skills-registry database (folders, skills, subagents, every version with its author, message and time) into the artifacts; read-only on the source; `--dry-run` writes nothing; one line per folder and artifact, then the authors and a summary; exit 1 when anything is refused or differs; see UPGRADING.md "From the skills-registry server". |
| `license`                                                                                | Enterprise edition only: print the licence status, customer, seats in use, expiry and features (see "Licence key"); exit 0 whatever the status.                                                                                                                                                                                                          |
| `create-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: create a bearer token for an identity provider's SCIM client and print it as the only stdout line (shown once; only its SHA-256 is kept; audit `scim.token_create`). A live token of that name: exit 1 `scim_token_exists`.                                                                                    |
| `list-scim-tokens`                                                                       | Enterprise edition, whatever `SCIM` says: one line per SCIM token, live and revoked, by name (oldest first within a name): name, `created <time>`, `last used <time>` or `last used never`, `live` or `revoked <time>`, separated by tabs (times in UTC, RFC 3339).                                                                                      |
| `revoke-scim-token --name <name>`                                                        | Enterprise edition, whatever `SCIM` says: revoke the live SCIM token of that name at once (audit `scim.token_revoke`) and print `revoked the SCIM token "<name>"`; the name can then be used again. No live token of that name: exit 1 `not_found`.                                                                                                      |
| `verify-audit [--key-file <path> ...]`                                                   | Enterprise edition, whatever the licence says: check the audit chain (see "Audit export"); prints the counts, each segment's state and the problems; exit 1 with `error: the audit chain does not verify` when a record was changed or deleted, the chain is broken or a segment could not be verified.                                                  |
| `audit-export-status`                                                                    | Enterprise edition, whatever the licence says: the audit chain's last seq, unsealed records and segment, then each sink's position, backlog, last success and failure (see "Audit export"); exit 0.                                                                                                                                                      |
| `--version`                                                                              | Print the gateway version (needs no configuration and no database).                                                                                                                                                                                                                                                                                      |
| `healthcheck`                                                                            | The image's `HEALTHCHECK`: exit 0 when `GET /healthz` on `127.0.0.1:$PORT` answers 200, else 1 (needs no configuration).                                                                                                                                                                                                                                 |

## Rotating `SECRETS_KEY`

1. Generate a new key and keep the old one until rotation is done.
2. Set `SECRETS_KEY_OLD=<current key>`, `SECRETS_KEY=<new key>`, restart. Both keys open secrets meanwhile, so calls keep working; a warning is logged on each start.
3. Run `mcp-registry rotate-secrets-key`. It reports how many server secrets and connections were re-sealed and a `key check:` line (`re-sealed`, `already current`, `none stored` or `cannot be read with either key`). Exit code 1 lists records that neither key opens (wrong old key?).
4. Run it again: it should report `0 re-sealed` and `key check: already current`. Remove `SECRETS_KEY_OLD` and restart.

**Without downtime** (several replicas behind one address). In the short procedure a replica still on the old key cannot open what a new one seals. Put one rollout in front, so that every replica knows the new key before any uses it:

1. `SECRETS_KEY` = old key, `SECRETS_KEY_OLD` = **new** key; roll out. Every replica opens both and seals with the old one.
2. Swap them, `SECRETS_KEY` = new key and `SECRETS_KEY_OLD` = old key; roll out.
3. When every replica is replaced, run `mcp-registry rotate-secrets-key` twice; the second run reports `0 re-sealed`.
4. Remove `SECRETS_KEY_OLD`; roll out. Handles of long-running tool tasks sealed with the old key stop working then; they live up to 7 days, so wait that long if your upstreams use tasks.

`SECRETS_KEY_OLD_FILE` reads the second key from a file.

**Quick start variant.** The key lives in the `secrets` volume (`SECRETS_KEY_FILE`), so the new key is written there and the old one is passed as `SECRETS_KEY_OLD`. Run from the directory with the saved `quickstart.compose.yml`; add `--env-file my.env` to every `docker compose -f ...` command if you use one. Every command below was run against a quick-start stack:

```sh
OLD=$(docker compose -p mcp-registry exec -T app cat /secrets/secrets_key)   # keep this value until the end
NEW=$(openssl rand -base64 32)
docker compose -p mcp-registry down                                           # not "down -v"
printf '%s\n' "$NEW" | docker run --rm -i -v mcp-registry_secrets:/secrets \
  --entrypoint sh pgvector/pgvector:pg17 -c 'cat > /secrets/secrets_key'
SECRETS_KEY_OLD="$OLD" docker compose -f quickstart.compose.yml up -d
docker compose -p mcp-registry exec -T app mcp-registry rotate-secrets-key   # run twice
docker compose -f quickstart.compose.yml up -d                                # without SECRETS_KEY_OLD: the app is recreated
```

A successful run prints `server secrets: N re-sealed ...`, `connections: ...` and `key check: re-sealed` (then `already current` on the repeat). If the new key was not written correctly the app refuses to start; see below.

Back up `SECRETS_KEY` together with the database: a database restored without its key has no usable secrets or connections.

## Key check and secrets from files

At every start the server compares `SECRETS_KEY` with a check value kept in the database. The check proves that the key is the one that was recorded on the first start with the check; it does not test the stored secrets themselves. On the first start, and the first start after upgrading from 0.1.0, the value is created from whatever key is configured at that moment. If the key opens it, the server continues. If only `SECRETS_KEY_OLD` opens it, the server continues and logs a warning to run `rotate-secrets-key`. If neither opens it, the server logs one fatal record and exits with code 1. The server never generates or replaces the key itself.

`SECRETS_KEY_FILE`, `SECRETS_KEY_OLD_FILE`, `PGPASSWORD_FILE` and `OIDC_CLIENT_SECRET_FILE` (and, in the enterprise image, `LICENSE_KEY_FILE`) read the key, the other key of a rotation, the database password and the OIDC client secret (and the licence key) from files (for example Docker secrets, `OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc_client_secret`); surrounding whitespace is trimmed. Set either the variable or its `_FILE` twin, not both: that is a startup error, as is an unreadable or empty file. Errors name the variable (`SECRETS_KEY_FILE` for a bad key read from a file) and the path, never the content.

CLI commands warn on stderr when the stored check does not match the configured key; `create-server`, which would seal a new secret with the wrong key, is refused (exit 1). `rotate-secrets-key` and `reset-key-check` run regardless.

## Recovering from a key mismatch

See [the README](README.md#recovering-from-a-key-mismatch): the server and the CLI point there.

## Audit log

Admins read the audit log on the Audit page or through `GET /api/audit` (session only, newest first). It records what people and the gateway did: server, tool, token, connection and user changes, sign-ins and refused sign-ins, scheduled syncs that failed or changed tools, CLI operations such as key rotation. Each record has `id`, `at`, `actorId` (null for the gateway itself), `action`, `target` and `meta` (never a secret value), and since 2.3.0 the request context it was written in:

- `ip`: the client address of the HTTP request (behind `TRUST_PROXY`, the `X-Forwarded-For` hop by the same rule as the rate limiters); null outside a request (CLI, scheduler, outbox handlers).
- `requestId`: the request's `X-Request-Id`, the same value as `reqId` in the access log, so a record leads to its log lines.
- `via`: how the request came in: `session` (the web UI), `token` (an `sk_` token on `/mcp`), `oauth` (an MCP client's `oat_` token on `/mcp`), `scim` (an identity provider's SCIM client, enterprise edition), `cli`, `scheduler` or `system` (the gateway on its own: outbox handlers, start hooks); null for an anonymous request such as a sign-in or an OAuth callback.

Since 2.3.0 an OIDC sign-in also records what it changed about the person, by the person about themselves and together with the sign-in: `user.create` on the first one (`meta`: `sub`, `via: oidc`), `user.role_changed` (`from`, `to`) and `user.groups_changed` (`added`, `removed`: sorted, at most 50 names each, with `truncated: true` when cut) when the identity provider's groups changed them. A changed access rule of a tool writes `tool.access` for every tool it changed (target `<server>.<tool>`, `meta` `from` and `to`: the groups and user ids, at most 50 each with `truncated: true` when cut, null for no rule), several tools hidden or shown at once write `tool.hide` or `tool.unhide` each, and a changed setting for new tools writes `server.new_tools` (`from`, `to`) after `server.update`.

When failed `sk_` token checks lock an address out (the 31st within a minute), `auth.token_ip_locked` is written once for that lock, with no actor, the address as `ip` and `retryAfterSec` in `meta`; at most 60 such records a minute are written, the lockouts past that still apply.

Records written before 2.3.0 have all three null. The query takes `actor` (a person's id), `action` (exact), `from` and `to` (inclusive, ISO date-times with an offset, e.g. `2026-12-05T00:00:00Z`), `before` (an id, to page back) and `limit` (1-500, default 100); the filters combine, and a bad value is a 422 naming the parameter. Records are kept for good unless `AUDIT_RETENTION_DAYS` is set; it removes the client addresses with the records.

## Things to know

- **An upstream's OAuth provider may be on any site** (from 3.1.0; before, only on the gateway's own registrable domain). The session cookie is `SameSite=Strict`, so a browser coming back from another site does not send it. The callback `/api/connections/callback` then answers once with a small page of the gateway that opens the callback again, and that navigation carries the cookie. `error=unauthenticated` after connecting now means that the browser has no session: the person signed out meanwhile, the session expired, or they came back in another browser or on another host name than `PUBLIC_URL`. Sign in and press Connect again; an unfinished attempt lapses after 10 minutes. The access log of the gateway records the path without the query, so neither the code nor the state; make sure a proxy in front of it does not log the query strings of `/api/connections/callback` and `/api/auth/callback`.
- **Cookie names.** With `COOKIE_SECURE=true` (the default) the session cookie is `__Host-mcp_session` (`Secure`, `Path=/`, no `Domain`, so another host of the same site cannot set or replace it) and the sign-in binding cookie `__Secure-mcp_login`; with `COOKIE_SECURE=false` they are `mcp_session` and `mcp_login`, since browsers refuse the prefixes on a cookie without `Secure`. Changing `COOKIE_SECURE` (or upgrading from 2.1.x with it on) signs everyone out once: the old name is not read.
- **A wrong OAuth client secret** does not break people's connections, but once their access tokens expire every call to that server fails as "unavailable" (`transport_error` in the call log) until the secret is fixed. Nobody has to reconnect. When rotating a client secret, update it in the gateway first, then revoke the old one at the provider.
- **Indexing speed and search latency.** The local model embeds up to `EMBED_CONCURRENCY` texts at once (default: the CPUs the process may use, at most 4), one CPU each; a search query may use any of them, and a waiting query always goes before waiting documents. Of those runs, at most `EMBED_INDEX_CONCURRENCY` (default 1, at most `EMBED_CONCURRENCY` minus 1) embed documents being indexed, and the outbox and `reindex` index that many documents at once (different servers and artifacts at once, each one's events in order). The default favours search latency: with 4 CPUs, indexing on 3 runs during an import of about 6000 skills raised the 95th percentile of `search_skills` from 80 to 350 ms and of `search_tools` from 18 to 67 ms under load (2026-12-14). A long skill takes about 0.65 s of one CPU, so one indexing run handles about 1.5 skills a second (6000 skills in about an hour). **For a bulk import or a migration, raise `EMBED_INDEX_CONCURRENCY` temporarily** (e.g. to 3 with `EMBED_CONCURRENCY=4`, roughly three times faster) and set it back once `mcp_registry_outbox_pending` is near 0; searches stay answered but slower meanwhile. Raising `EMBED_CONCURRENCY` past the container's CPU limit gains nothing and costs memory (each run in flight needs its own working memory).
- **Search threshold.** `SEARCH_MIN_SIMILARITY` (default `0.83`, calibrated for the bundled model) is the floor for vector matches of tool search. Lower it (e.g. `0.80`) if the agent misses obvious tools, raise it if it finds unrelated ones. Skill and subagent search has its own floor, `SEARCH_SKILLS_MIN_SIMILARITY` (default `0.80`, the skills-registry server's: on 6033 real skills and 240 labelled queries it gives that server's results exactly, while `0.83` lost recall and left some queries with no result). A restart is enough for either; no reindex. Recalibrate both if you switch to another embedding model.
- **Skill search on a large catalog.** Tools and artifacts share one HNSW index. Filtered searches use `hnsw.iterative_scan = relaxed_order` and stop after `hnsw.max_scan_tuples` tuples (pgvector's default 20000), so on a large catalog a narrow folder filter can return fewer vector candidates. If skills that should match are missing, raise it for the database role: `ALTER ROLE <role> SET hnsw.max_scan_tuples = 100000;` (new connections pick it up).
- **Large tool outputs.** Claude Code truncates MCP tool output at about 25k tokens (`MAX_MCP_OUTPUT_TOKENS`); raise it on the client (`MAX_MCP_OUTPUT_TOKENS=100000 claude`) for large results. The gateway's 20 MiB `UPSTREAM_MAX_RESPONSE_BYTES` only protects server memory.
- **Scope.** Streamable HTTP upstreams only (no legacy SSE; for stdio see [Connecting a stdio server](CONFIGURATION.md#connecting-a-stdio-server)). Tools only: MCP resources and prompts are not proxied.
- Call arguments and results are never logged. Daily limits reset at midnight UTC.
