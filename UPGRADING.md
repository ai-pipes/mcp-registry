# Versioning and upgrades

Releases follow [semantic versioning](https://semver.org); changes are listed in [CHANGELOG.md](./CHANGELOG.md). The version is shown by `mcp-registry --version`, under your name in the web UI sidebar, in the `serverInfo` that `/mcp` reports to MCP clients, and in the `version` field of the `starting` and `listening` log records.

## What stays stable within 3.x

- **Environment variables:** names and meaning. New ones may be added. The defaults of tuning values (`SEARCH_MIN_SIMILARITY`, `SEARCH_SKILLS_MIN_SIMILARITY`, `SYNC_INTERVAL_HOURS`, `CALL_LOG_RETENTION_DAYS`, `UPSTREAM_MAX_RESPONSE_BYTES`, `MCP_MAX_BODY_BYTES`, `EMBED_CONCURRENCY`, `EMBED_INDEX_CONCURRENCY`) may change in a minor release, with a changelog entry. Embeddings stay 384-dimensional for all of 3.x.
- **Rolling updates:** a release of 3.x runs on the schema of the next one, so replicas can be replaced one at a time ([Rolling updates](OPERATIONS.md#rolling-updates)). An exception is marked "Needs downtime" in the changelog and has a section here.
- **Operator CLI (`mcp-registry`):** command names, arguments and exit codes (0 success, 1 operation failed, 2 bad invocation). Output text is for people and may change, except that `create-token` prints the token on the first line of stdout (the second line is the `claude mcp add` command, the reminder goes to stderr) and `login-link` prints the link as the only line on stdout.
- **`/mcp`:** Streamable HTTP at `/mcp` with `Authorization: Bearer sk_...`; the seven tools `list_servers`, `search_tools`, `describe_tool`, `call_tool`, `search_skills`, `list_folders` and `get_skill`; their input and output fields are not removed or changed in meaning (new optional fields may appear); the `<server>.<tool>` ref format. The MCP Skills Extension (SEP-2640, `io.modelcontextprotocol/skills`): the methods `skills/list`, `skills/get`, `resources/list`, `resources/templates/list` and `resources/read`, the URI form `skill://<folder>/<slug>/<path>` (each path segment percent-encoded; a skill is named by its `SKILL.md`) and the `sha256:<hex>` digests of its files (see [Skills at `/mcp`](MCP.md#skills-at-mcp)).
- **Call tokens of an agents registry:** the variables `CALL_TOKEN_ISSUER`, `CALL_TOKEN_AUDIENCE`, `CALL_TOKEN_JWKS_URL`, `CALL_TOKEN_RESOURCE_NAME`, `CALL_TOKEN_RESOURCE_KEY_FILE` and `CALL_TOKEN_REGISTRY_URL`, the command `resource-public-key` (the public JWK is its only line on stdout), and the error code `call_token_issuer_unavailable` (503) of `/mcp` ([Agents from an agents registry](CONFIGURATION.md#agents-from-an-agents-registry-call-tokens)). The commands `ecosystem link`, `ecosystem unlink` and `ecosystem status` (the link string is read from stdin), and the metrics `mcp_registry_ecosystem_feed_polls_total{outcome}` and `mcp_registry_ecosystem_feed_last_success_timestamp_seconds` ([Linking with one string](OPERATIONS.md#linking-with-one-string)).
- **OAuth for MCP clients:** the metadata paths `/.well-known/oauth-protected-resource` (with `/mcp`, and with the path of `PUBLIC_URL` inserted) and `/.well-known/oauth-authorization-server`, which RFC 9728 and RFC 8414 fix; the `resource_metadata` and `scope="mcp"` parameters of the 401 challenge from `/mcp`; the variables `MCP_OAUTH`, `OAUTH_MAX_SESSION_DAYS` and `MCP_OAUTH_CIMD` and the metadata's `client_id_metadata_document_supported`. The endpoints under `/oauth/` (`register`, `authorize`, `token`, `revoke`) are not a promise: clients read them from the metadata, so they may move within that prefix. Route the whole `/oauth/` prefix to the gateway, not the four paths one by one.
- **URLs registered outside the gateway:** `<PUBLIC_URL>/api/auth/callback` and `<PUBLIC_URL>/api/connections/callback`; `/healthz` answers 200 with the body `ok`.
- **Probes:** `GET /readyz` and `GET /livez` on the main port, with the meaning described under [Probes](OPERATIONS.md#probes).
- **Audit export (enterprise edition):** the `AUDIT_*` variables, the export record (`"v":1` and its keys), the webhook's headers and signature, the syslog message layout and framing, and the commands `verify-audit` and `audit-export-status` with their exit codes.
- **Metrics:** the `METRICS_PORT` variable and the names and labels of the `mcp_registry_*` metrics listed under [Metrics](OPERATIONS.md#metrics). New metrics and label values may be added; none is renamed or removed within 3.x.
- **Data:** a database from any 2.x release or from an earlier 3.x is upgraded automatically at startup; existing `sk_` tokens, sessions, connections, skills and subagents keep working across upgrades. The tables themselves are internal: do not read or write them.
- **The client CLI `skills-registry`:** its commands and options (README, "Client CLI"), `self-update [--check] [--version <x.y.z>]` among them, which stays within the binary's major; its environment variables `SKILLS_REGISTRY_URL`, `SKILLS_REGISTRY_TOKEN`, `GITHUB_TOKEN`, `GITHUB_API_URL`, `SKILLS_REGISTRY_MAX_TARBALL_BYTES`, `SKILLS_REGISTRY_MAX_UNPACKED_BYTES` (and `XDG_CONFIG_HOME` for where the login is kept); its exit codes (0 success, 1 the operation failed, 2 wrong invocation, 3 an update is available from `self-update --check`, 130 interrupted); its files: the login in `skills-registry/config.json` and the `.skills-registry.json` markers (one in each installed skill's directory, one in each agents directory for its subagents), which a later 3.x CLI reads and writes unchanged. Output text is for people and may change.
- **The CLI's release assets:** on each release's GitHub page, `skills-registry-<os>-<arch>` (`linux`, `darwin` and `windows`, which adds `.exe`, on `amd64` and `arm64`), `SHA256SUMS` and `NOTICES`, under those names; the installers `scripts/install-cli.sh` and `scripts/install-cli.ps1` of every 3.x tag, with their options and environment variables, install the newest 3.x release.
- **A 3.x CLI works with any 3.x server.** To keep that, every 3.x server keeps the REST routes the CLI calls with an `sk_` token, and the fields of their answers it reads (the shapes are in `packages/contracts/src/artifacts.ts`):
  - `GET /api/folders?status=`: an array of folders with `slug`, `name`, `status`, `review`, `canPublish`;
  - `GET /api/artifacts/{kind}` (`kind` is `skill` or `subagent`) with `status`, `folder`, `q`, `limit` and `cursor`: `{artifacts, nextCursor}`, each artifact with `kind`, `slug`, `name`, `description`, `status`, `folder` (`slug`, `name`), `version`, `hasPending` and, for a search, `score`;
  - `GET /api/artifacts/{kind}/{slug}`: the same fields and `current`, `pending`, `entry` (`path`, `content`, `sha256`) and `source` (`host`, `repo`, `path`, `ref`, `syncedVersion`);
  - `GET /api/artifacts/{kind}/{slug}/history` and `.../versions/{n}`: versions with `id`, `number`, `state`, `baseVersion`, `name`, `description`, `fields`, `files` (`path`, `size`, `binary`, `sha256`), `authorName`, `message`, `sourceCommit`;
  - `GET /api/artifacts/{kind}/{slug}/file?path=&version=`: the file's bytes;
  - `GET /api/artifacts/{kind}/{slug}/checks?version=`: `high`, `warnings` and `findings` (`rule`, `severity`, `path`, `line`, `description`);
  - `POST /api/artifacts/{kind}` (multipart: `slug`, `folder`, `message`, the source fields `sourceHost`, `sourceRepo`, `sourcePath`, `sourceRef`, `sourceCommit`, and one part per file named by its path) and `PUT /api/artifacts/{kind}/{slug}` (`baseVersion`, `message`, `keep`, `sourceCommit` and the files): `kind`, `slug`, `version` and `checks`;
  - a refusal's body `{"error": {"code", "message"}}`.
- **Deployment names that the documented commands rely on:** in `quickstart.compose.yml` the project name `mcp-registry`, the services `app`, `db`, `init` and the volumes `secrets` and `pgdata`; in the image, port 3000 and the `mcp-registry` command.

Not covered: the individual endpoints under `/oauth/` (see above); the rest of `/api/**` (the web client's internal interface: other routes, and other fields of the answers above); the content checks' rule ids, their severities and what they find (rules may be added or changed in a minor release; the fields of a finding stay); the wording of `/mcp`'s instructions and tool descriptions; the shape and text of log records. Agents use `/mcp`, scripts use the CLIs; for automation use `login-link`, not log parsing.

What 2.x promised (the same list for its four tools, without the skill parts and the client CLI) held for the 2.x line, which ended with 2.6.2 (see [Image tags](#image-tags)).

## Image tags

`ghcr.io/ai-pipes/mcp-registry` (and `ghcr.io/ai-pipes/mcp-registry-ee`) is published for tagged releases only, and only after the release workflow has tested the image. `3.0.0` is exactly that release; `3.0` and `3` point to the latest release of their line, and `latest` to the highest release overall: the workflow moves `latest` only when the pushed version is higher than every earlier release, so a later 2.x release never moves it.

**The 2.x line.** 2.x ended with 2.6.2: it receives no further releases, security fixes included ([SECURITY.md](SECURITY.md#supported-versions)), and 2.6.2 carries published vulnerabilities of its Go toolchain that 3.0.0 fixes. `:2` and `:2.6` stay on 2.6.2. To stay on 2.x for now, use `:2` (or `:2.6`), not `latest`: the `quickstart.compose.yml` of a 2.x release already defaults to `:2`, so a quick start that keeps its 2.x compose file stays on 2.x; elsewhere set `MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry:2` (or the image of your Helm values or compose file). The quick start of 3.x defaults to `:3`. Plan the upgrade to 3.x.

1.x is unsupported, and neither an upgrade from it nor a return to it is supported; `1`, `1.0` and `1.0.1` stay on 1.0.1 and receive no further releases (see [SECURITY.md](SECURITY.md)). To control when you upgrade, pin an exact tag, for example `MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry:3.0.0`.

## Supply chain

- The images and the Helm chart are signed with cosign (keyless) by the release workflow of a `v*` tag; each image carries a build provenance and an SPDX SBOM attestation. Check them as shown in [Verifying the image](#verifying-the-image).
- Every image is scanned with Grype before it is pushed; base images are pinned by digest, GitHub Actions by commit SHA, and downloaded files (ONNX Runtime, the embedding model) by SHA-256.
- The parsers of untrusted input (the `/mcp` JSON-RPC handler, MCP OAuth's redirect addresses, the licence key) are fuzzed every night.
- The [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/ai-pipes/mcp-registry) is published weekly.
- Each release's GitHub page carries its changelog, the verification commands and, from 3.0.0, the client CLI: one static binary per platform (`skills-registry-<os>-<arch>`), `SHA256SUMS` and `NOTICES`. The binaries are not signed with cosign; each carries a GitHub build provenance attestation, checked with `gh attestation verify skills-registry-<os>-<arch> -R ai-pipes/mcp-registry` (for example `skills-registry-linux-amd64`), which proves the file was built by this repository's release workflow.
- How vulnerabilities are reported and handled: [SECURITY.md](SECURITY.md).

## Verifying the image

From 2.3.0 on, the release workflow signs every published image and attaches two attestations to it, all for the digest of the multi-architecture manifest list that the tags point to:

- a **cosign signature**, keyless: [Sigstore](https://www.sigstore.dev) certifies the GitHub Actions identity of the release workflow run for the tag, and the signature is recorded in the public transparency log. No signing key exists that could leak. Policy controllers (Kyverno, the Sigstore policy-controller) can require it.
- **build provenance** (SLSA, from `actions/attest-build-provenance`): which workflow, commit and run built the image.
- an **SBOM** in SPDX (generated by Syft from the published image, the linux/amd64 platform; the arm64 image is built from the same inputs).

Before the image is pushed, both architectures are scanned with [Grype](https://github.com/anchore/grype): a critical vulnerability with a fix available stops the release. Releases up to 2.2.1 carry neither the signature nor the attestations.

Check a tag (or a digest) with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 3.x and the [GitHub CLI](https://cli.github.com). The release workflow signs with cosign 3, which stores the signature as a Sigstore bundle attached to the image (an OCI referrer), not under the `sha256-<digest>.sig` tag older versions look for: cosign 2.x answers `no signatures found` unless it is given `--new-bundle-format` (checked with 2.6). The same holds for the chart's signature.

```bash
cosign verify ghcr.io/ai-pipes/mcp-registry:3.0.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry:3.0.0 -R ai-pipes/mcp-registry
gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry:3.0.0 -R ai-pipes/mcp-registry \
  --predicate-type https://spdx.dev/Document/v2.3
```

The first command proves the image was signed by this repository's release workflow for a `v*` tag; the second checks the build provenance, the third the SBOM attestation (`--format json` prints the SBOM itself). The release workflow runs the same checks on the image it has just published.

The enterprise image (from 2.6.0) is signed and attested by the same workflow run, so it is checked with the same identity and repository; only the image name differs:

```bash
cosign verify ghcr.io/ai-pipes/mcp-registry-ee:3.0.0 \
  --certificate-identity-regexp '^https://github.com/ai-pipes/mcp-registry/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry-ee:3.0.0 -R ai-pipes/mcp-registry
gh attestation verify oci://ghcr.io/ai-pipes/mcp-registry-ee:3.0.0 -R ai-pipes/mcp-registry \
  --predicate-type https://spdx.dev/Document/v2.3
```

## Upgrading

There are no down migrations, so a backup is the way back. In the commands below, `docker compose` is the one you already use for the stack (the quick start needs `-p mcp-registry`, plus the same `--env-file` or environment as before).

1. **Back up the database and the key.** Source layout (`docker-compose.yml` + `.env`):

   ```sh
   docker compose exec -T db pg_dump -Fc -U mcp -d mcp > mcp-$(date +%F).dump
   cp .env .env.backup                       # holds SECRETS_KEY
   ```

   Quick start (the key is the `secrets_key` file in the `secrets` volume):

   ```sh
   docker compose -p mcp-registry exec -T db pg_dump -Fc -U mcp -d mcp > mcp-$(date +%F).dump
   (umask 077; docker compose -p mcp-registry exec -T app cat /secrets/secrets_key > secrets_key.backup)
   ```

   Keep the dump and the key together: a database restored without its key has no usable secrets.

2. **Upgrade.** Source layout: check out the release tag and rebuild.

   ```sh
   git fetch --tags && git checkout v<version>
   docker compose up -d --build
   ```

   Quick start: replace your saved `quickstart.compose.yml` with the one from the release tag, then pull and start with the same `--env-file` or environment as before. The `--env-file my.env` flag in the commands below is needed only if you started the stack with a settings file; without one, run the same commands without it. `up -d` alone does not pull a tag that is already cached; `pull` fetches the new image and `up -d` then recreates the app.

   ```sh
   docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml pull
   docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml up -d
   ```

**The database role.** From 3.0.0 both compose files make the gateway's role `mcp` an ordinary role that owns the database `mcp`, and keep the superuser `postgres` without a password (only a connection inside the `db` container may use it). Before, `mcp` was the Postgres superuser, so whoever took over the app could also read files of the database container and run programs in it (`COPY ... FROM PROGRAM`). A new database gets the new layout; a volume made by an earlier compose file keeps `mcp` as its superuser, and the gateway runs on it as before. To move it, stop the app and run `scripts/db-drop-superuser.sql` from the release tag once (it renames the superuser to `postgres`, makes a new `mcp` with the same password and hands it the database and every object of the gateway; it changes nothing when `mcp` is no superuser and stops when a role `postgres` exists):

```sh
docker compose stop app
docker compose exec -T db psql -v ON_ERROR_STOP=1 -U mcp -d mcp < scripts/db-drop-superuser.sql
docker compose up -d
```

With the quick start, add `-p mcp-registry` and your `--env-file`, and download the script from the release tag first. It ends with `done: mcp is no longer a superuser`. Take the backup of step 1 before. An external Postgres (Helm, a managed service) is not touched by the compose files: give the gateway a role that owns its database but is no superuser, and have a superuser run `create extension vector` in that database once, before the first start (the gateway's first migration then finds it).

**Upgrading to 2.2.0 revokes every API token.** Its migration `0011_token_expiry.sql` revokes every `sk_` token that still worked (tokens now expire, see `API_TOKEN_MAX_DAYS`). After the upgrade an agent's token is refused with `error_description="token revoked by the upgrade to 2.2: create a new one at <PUBLIC_URL>/tokens"`: create a new token on the Tokens page or with `create-token` and give it to the agent. 2.2.0 is also the first 2.x release with a migration, so going back to 2.1.x means restoring the dump of step 1 (see "Going back").

3. **Start with the key you have been using.** The first start with a version that has the key check records it; a different key later stops the server (see "Recovering from a key mismatch"). Migrations run at startup under a lock; check `docker compose logs app` for the `starting` record with the new version and for `listening`.

**Several replicas and access rules of tools.** The migration `0030_tool_access.sql` only adds columns, so replicas of 3.0.x that are still running keep working while you replace them one by one. They do not know the rules, though: a 3.0.x replica shows and calls a restricted tool like any other, and its synchronisation stores new tools as visible on a server that hides them. Set the first rule, and turn on "Hide new tools", only after the last old replica has stopped.

**Agents of an agents registry and the next release after 3.1.0.** The migrations `0031_identity_ecosystem.sql` and `0032_catalog_ecosystem.sql` only add columns, `0033_identity_ecosystem_link.sql` only adds two tables and a sequence, `0034_gateway_call_actor.sql` only adds columns to the call log, `0035_identity_bridge.sql` only adds four tables, `0036_catalog_a2a.sql` only adds columns to the servers, and `0037_gateway_call_bridge.sql` adds columns to the call log and widens the check of its outcomes, so 3.1.0 replicas keep running during a rolling update, but 3.1.0 does not start on a database that has them: going back means restoring the dump. A 3.1.0 replica refuses call tokens, so open servers to agents after the last one has stopped. The group prefix `ar:` becomes reserved: rename groups of that name before upgrading. Add servers of kind `a2a` (agents as tools) only after the last old replica has stopped: a 3.1.0 replica does not know the kind, so it would let an administrator who is not in the server's groups reach such a server and call it as an MCP server, which fails.

## From skills-registry's TypeScript CLI

From 3.0.0 the client CLI is `skills-registry`, a single static binary attached to each GitHub Release (README, section "Client CLI"). It replaces skills-registry's TypeScript CLI (built from that repository with `pnpm build:cli`; it was never published to npm): remove the `skills-registry` command you made from it (for example the link or wrapper on your `PATH`), then install the binary under the same name with one command, which takes the newest 3.x release, checks it against the release's `SHA256SUMS` and puts it on your `PATH`:

```sh
# macOS and Linux (~/.local/bin; --dir <path> for another, --version <x.y.z> for one release)
curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.sh | sh
```

```powershell
# Windows (PowerShell 5.1 or 7; %LOCALAPPDATA%\Programs\skills-registry, added to your user PATH)
irm https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.ps1 | iex
```

Later, `skills-registry self-update` (or the same command again) updates it within 3.x; `self-update --check` only reports. The alternative is a manual download: the binary for your platform and `SHA256SUMS` from the release page, checked with `sha256sum -c SHA256SUMS --ignore-missing` (macOS: `shasum -a 256 -c ...`) and, if you have the GitHub CLI, `gh attestation verify <binary> -R ai-pipes/mcp-registry` (README, "Client CLI"). On macOS a binary downloaded with a browser is quarantined by Gatekeeper and refused; the installer downloads with `curl`, which avoids that (after a browser download: `xattr -d com.apple.quarantine <binary>`).

**Which CLI for which server.** The `skills-registry` binary needs mcp-registry 3.0.0 or later: it uses the artifact REST API, which 2.x does not have. A separate skills-registry server keeps needing its own TypeScript CLI, which was built for it; switch to the binary when you move to mcp-registry (see "From the skills-registry server"). Any 3.x binary works with any 3.x server (see [What stays stable within 3.x](#what-stays-stable-within-3x)).

- **Same commands, options, environment variables and exit codes**: `login`, `logout`, `list`, `search`, `import`, `update`, `install`, `uninstall` and `subagent list|install|update|uninstall` (and, new, `self-update`); `SKILLS_REGISTRY_URL`, `SKILLS_REGISTRY_TOKEN`, `GITHUB_TOKEN`, `GITHUB_API_URL`.
- **Same files, read and written unchanged**: the login in `~/.config/skills-registry/config.json`, the marker `.agents/skills/<slug>/.skills-registry.json` of every installed skill and `.claude/agents/.skills-registry.json` for subagents. Existing installs keep working: `install`, `uninstall` and `subagent update` recognise what the TypeScript CLI installed.
- **Log in again** with a token of the new server (Tokens page): `skills-registry login <url>`. Use the same URL as before (for example `https://skills.example.com`, not another host name for the same server): the markers record the server's URL, and installs made under another URL show as modified until you reinstall them with `--force`.
- **`import` no longer creates folders**: an API token cannot. The default folder is `general`; for another one an admin creates it in the web UI first, then `import --folder <slug>`.
- **`login` takes only an `sk_` token** (anything else is a usage error, exit 2), and on success prints `logged in to <url>` without the TypeScript CLI's `as <login>`.
- **Windows: skills the TypeScript CLI linked with a junction.** The TypeScript CLI linked an agent's skill directory to `.agents/skills/<slug>` with a directory junction on Windows; this CLI makes symlinks (or copies). Go reads a junction as a plain directory, so such a link shows as a copy of the skill (or as modified) rather than as a link: run `skills-registry install <slug> --force` once for each such skill to replace the junction with a link of this CLI.
- **The default `--mcp-server` of `subagent install` is now `mcp-registry`** (the name the gateway's `claude mcp add` command uses; it was `skills`). A subagent installed earlier keeps the name it was installed with; for a new one whose Claude Code connection is named otherwise, pass `--mcp-server <name>` once.
- In a folder that requires review, `import` and `update` submit the version for review and print so (exit 0); `install` refuses a skill that was never published, and an archived one unless a version is pinned with `<slug>@<n>` (the TypeScript CLI installed archived skills).

## From the skills-registry server

From 3.0.0 mcp-registry keeps skills and subagents itself, so a separate skills-registry server can be retired. The operator command `import-skills-registry` copies its database into mcp-registry; this section is the cutover, with Coolify as the worked example. `skills.example.com` stands for skills-registry's host name and `registry.example.com` for mcp-registry's `PUBLIC_URL`. The commands use the source layout (`docker compose exec app ...`); on Coolify run the same `mcp-registry ...` command in the mcp-registry application's terminal.

1. **What moves and what does not.** Folders, skills, subagents, every version with its number, author, message, time and `restoredFrom`, GitHub sources (with each version's source commit) and the artifacts' and folders' timestamps move, with their ids. People, sessions, API tokens, the audit log and skills-registry's search index do not: people sign in again through SSO, tokens are re-issued, the audit log stays in the dump of step 4 (the archive), and search is rebuilt from the import's events. Imported versions are published, and imported folders get the default open policy (everyone sees them and publishes, no review). A folder whose slug already exists here with another id is merged into the existing one, which keeps its own policy: in a merged folder that requires review, the imported versions are published without review. `general` exists on both sides and is kept as it is here, so a renamed `general` in skills-registry is not carried. The import writes the audit records `folder.import` and `artifact.import` (no actor, `via` `cli`). `ARTIFACT_CONTENT_CHECKS=block` does not refuse an imported version: the history arrives whole, and the findings show on each version afterwards (OPERATIONS.md, "Content checks").

2. **Before the window.**
   - Upgrade mcp-registry to this release (see "Upgrading"). The source must be a skills-registry with all twelve of its migrations (`0001_platform.sql` to `0012_search_kinds.sql`); an older one is refused with `lacks migration ...: upgrade skills-registry first`, so upgrade it first.
   - Configure the same identity provider: the same `OIDC_ISSUER` as skills-registry, and `OIDC_SUBJECT_CLAIM=sub` (skills-registry always stored the `sub` claim; with another claim here, no author is matched through the provider link and every author needs a `--map-author`).
   - Carry the search floor. If skills-registry had `SEARCH_MIN_SIMILARITY` set, set the same value as `SEARCH_SKILLS_MIN_SIMILARITY` on mcp-registry: that is the floor of skill and subagent search here (default `0.80`, skills-registry's default). mcp-registry's own `SEARCH_MIN_SIMILARITY` (default `0.83`) applies to tool search only; do not copy skills-registry's value into it.
   - Ask every author to sign in to mcp-registry once, or create them with `create-user --sub <sub> --name <name>`. Do this first: an author of skills-registry with no person here when the import runs keeps their skills-registry login as a recorded name, permanently. A later sign-in or re-run does not re-attribute their versions, and there is no command that does.

3. **Freeze.** Stop the skills-registry application, but not its database (Coolify: Stop on the app resource). From here on nothing can change in the source.

4. **Back up both databases.** A custom-format dump of each; the skills-registry dump is also its archive, audit log included. With skills-registry's own compose file (user and database `skills`):

   ```sh
   docker compose exec -T db pg_dump -Fc -U skills -d skills > skills-registry-$(date +%F).dump
   ```

   and for mcp-registry as in "Upgrading", step 1.

5. **Make the source reachable.** The simplest way is to restore the skills-registry dump into a new database on mcp-registry's Postgres server. The dump needs the extensions `vector` (pgvector, which mcp-registry's server already has installed) and `citext`; create both in the new database before `pg_restore`, as the superuser (`postgres`; `mcp` in a database an earlier compose file made that you have not moved, see "The database role"); with a managed Postgres, ask for a superuser or have both extensions created. Then let `mcp` read it:

   ```sh
   docker compose exec -T db psql -U postgres -d postgres -c 'create database skills_registry_import owner mcp template template0'
   docker compose exec -T db psql -U postgres -d skills_registry_import \
     -c 'create extension if not exists vector' -c 'create extension if not exists citext'
   docker compose cp skills-registry-<date>.dump db:/tmp/skills-registry.dump
   docker compose exec -T db sh -c "pg_restore -l /tmp/skills-registry.dump | grep -v ' EXTENSION ' > /tmp/skills-registry.list"
   docker compose exec -T db pg_restore -U mcp -d skills_registry_import --no-owner --no-acl --exit-on-error \
     -L /tmp/skills-registry.list /tmp/skills-registry.dump
   docker compose exec -T db rm /tmp/skills-registry.dump /tmp/skills-registry.list
   ```

   The restore leaves out the dump's `EXTENSION` entries (the extensions themselves and their comments): the superuser has created both extensions already, and `COMMENT ON EXTENSION` may only be run by an extension's owner, so with them `pg_restore` as `mcp` stops at `must be owner of extension citext`. `template template0` makes the database from the pristine template, so it is also created on a server whose `template1` reports a collation version mismatch (after an operating-system or libc update under the same data directory; `CREATE DATABASE` refuses such a template). On Coolify, run the same commands in the terminal of mcp-registry's database resource, with the dump copied into that container (`docker cp` on the host).

   Alternatively, give the mcp-registry container network access to the skills-registry database (Coolify: put both on one network, or expose the database). Either way, a role with only `SELECT` is enough and is the better choice; the command opens the source read-only in any case (`default_transaction_read_only=on` and one read-only `REPEATABLE READ` transaction, so it reads one consistent snapshot and never writes).

6. **Dry run.**

   ```sh
   docker compose exec app mcp-registry import-skills-registry "postgres://mcp@db:5432/skills_registry_import" --dry-run
   ```

   Do a first dry run before the window, on a dump taken while skills-registry still runs (restored as in step 5): refusals and unmatched authors are then fixed in skills-registry and here before the freeze, and the dry run in the window should only confirm them. Before restoring the dump of step 4, drop and recreate `skills_registry_import` (`drop database skills_registry_import`, then step 5 again).

   The URL is the source database's. A password in it is kept in your shell history and is visible in the process list while the command runs: the bundled `docker-compose.yml` sets `PGPASSWORD` in the app container, so for a database on the same server leave the password out, as above (`quickstart.compose.yml` reads the password from a file, which the command does not use: put it in the URL there, and clear it from the history afterwards, or use a temporary `SELECT`-only role). The command never prints the URL or any part of it.

   It prints one line per folder (`folder <slug>: would import`, `exists`, or `merged into the existing folder`; a folder that exists with other fields here says which, `exists (differs: name)`, for information: folders are not changed, their times are not compared, and the note does not change the exit code), one per skill and subagent (`skill <slug>: would import (<n> version(s))`), then `authors: <m> matched, <r> recorded by name: <logins>` and the summary `would import <f> folder(s), <s> skill(s), <a> subagent(s); <u> unchanged; <d> differ; <x> refused`.
   - **Read every `refused` line.** A refused artifact is not imported at all (one transaction per artifact): each of its versions must pass the same frontmatter, file and limit checks as an upload here, every file must match its sha256, the name, description (and a subagent's tools, model and skills) skills-registry stored must be what the file says, and the current version must be the last one. An active skill or subagent whose folder is merged into a folder archived here is refused (`archived: folder "<slug>" is archived`): unarchive the folder here, or archive the artifact in the source. A blob over 1 MiB in the source is refused with its hash named, never truncated. A refusal does not stop the run: one dry run shows every problem. Fix what is refused in the source before going on.
   - **Read the `authors:` line.** An author is matched through the provider link skills-registry stored, when its issuer is this `OIDC_ISSUER` and a person with that `sub` exists here. Logins listed after `recorded by name` will stay names. Password accounts (such as the first admin) have no provider link: map them to a person with `--map-author <login>=<sub>` (repeatable; an unknown login or sub is an error before anything is written). Run the dry run again until the line is what you want.

7. **Import.** The same command without `--dry-run`, with the same `--map-author` flags. Exit code 0 means everything was imported. Exit code 1 (`error: <n> item(s) refused or differ`) means some items were not: fix the cause and run it again. What was already imported is compared, not written again, and reported `unchanged`; the rest is imported. A failed connection or read also exits 1, with a message that names no part of the URL.

8. **Verify.**
   - Run the command once more with `--dry-run` and the same `--map-author` flags (without them, every mapped author's versions are reported `version <n>: author differs`). Every artifact must be `unchanged`, every folder `exists` (with or without a `(differs: ...)` note) or `merged into the existing folder`, the summary `would import 0 folder(s), 0 skill(s), 0 subagent(s); <n> unchanged; 0 differ; 0 refused`, and the exit code 0. Do this before anyone edits: after a change in mcp-registry, a re-run reports that artifact as `differs` (for example `differs: versions: registry 1-4, skills-registry 1-3; times differ`) and exits 1, which is expected after the cutover.
   - Compare counts with the source: `select count(*) from catalog.skills` and `select count(*) from catalog.subagents` in `skills_registry_import`, against the skill and subagent lists of mcp-registry's web UI (with archived ones shown).
   - Search for a known skill in the web UI once the outbox has delivered the import's events (the import writes one per artifact, and the running server indexes them). If search misses it, `docker compose exec app mcp-registry reindex` rebuilds the index.

9. **Hostname.** Add the old host name to the mcp-registry application's domains (Coolify: Domains, comma-separated, for example `https://registry.example.com,https://skills.example.com`; the proxy issues the certificate) and remove it from the stopped skills-registry application. If the two run on different servers, point the old name's DNS at mcp-registry's. Add it to `ALLOWED_HOSTS` (`ALLOWED_HOSTS=skills.example.com`) so that `/mcp` answers there, and redeploy. `PUBLIC_URL` stays mcp-registry's: sign-in, OAuth redirects and the browser `Origin` check use `PUBLIC_URL`, so people use the web UI and MCP OAuth at `https://registry.example.com`, and the old host serves the client CLI and token-authenticated `/mcp`. The web UI does not work on the old host: the session cookie belongs to the `PUBLIC_URL` host, so the web UI's requests there get 401, and an SSO sign-in started there fails. The old host serves `/mcp` (through `ALLOWED_HOSTS`) and calls with an `sk_` token (the client CLI, scripts); people use the web UI at `https://registry.example.com`. Optionally, have the proxy redirect browser paths of the old host (everything but `/api/` and `/mcp`) to `PUBLIC_URL`. Check with a token (step 10):

   ```sh
   curl -fsS -H "Authorization: Bearer $TOKEN" https://skills.example.com/api/folders
   ```

10. **Clients.**
    - Each person signs in at `PUBLIC_URL` and creates a token (Tokens page, or an admin runs `create-token <sub> --name <name>`).
    - CLI users install the Go `skills-registry` binary (see "From skills-registry's TypeScript CLI") and run `skills-registry login https://skills.example.com` with **the same URL as before**: the install markers record the URL, and with another one, existing installs show as modified until reinstalled with `--force`. Windows installs the TypeScript CLI linked with a junction need `--force` once as well.
    - MCP clients are added again with the `claude mcp add` command that `create-token` prints (`https://registry.example.com/mcp`); the skill tools are on mcp-registry's `/mcp`.

11. **Rollback.** The source was only read: remove the old host name from mcp-registry (domains and `ALLOWED_HOSTS`), give it back to the skills-registry application and start it. If you changed DNS in step 9, point the old name back at skills-registry's server; clients follow only once the record's TTL has expired, so lower the TTL before the window if you may need to roll back. CLI users go back to skills-registry's TypeScript CLI, and to their old skills-registry tokens, which still work there. Anything written in mcp-registry after the cutover is not carried back. To also undo the import, restore the mcp-registry dump of step 4 (see "Going back", "After a migration"): that discards everything mcp-registry wrote since step 4, the tokens created in step 10 included.

12. **Clean up.** After a period without rollback: drop the database `skills_registry_import` (`drop database skills_registry_import`), delete the skills-registry resources (Coolify: the application and its database), keep the skills-registry dump of step 4 as the archive, and archive the skills-registry repository.

## Going back

**From the release that adds access rules of tools.** It adds the migration `0030_tool_access.sql`: once it has started on a database, 3.0.x refuses it with the newer-database fatal below. Going back means restoring the dump taken before the upgrade, as below.

**From an enterprise edition (`-ee`) to the core.** The core skips the migrations of another edition's set (`ee_NNNN_...`), but only from 2.6.0 on: 2.4.0 and earlier refuse such a database as migrated by a newer version. Go back to the core at 2.6.0 or later, or restore a dump taken before the edition was started.

**From 3.0.0.** 3.0.0 adds the migrations `0026_artifacts.sql`, `0027_search_sources.sql`, `0028_artifacts_imported_authors.sql` and `0029_search_gin_pending.sql` (skills, subagents and their folders, the search sources, the author names imported from skills-registry, the full-text index without a pending list): once it has started on a database, 2.6.x refuses it with the newer-database fatal below. Going back to 2.x means restoring the dump taken before the upgrade, as below; skills and subagents written since are lost with it.

**From 2.6.0.** 2.6.0 adds the migrations `0020_replicas.sql` to `0025_upstream_list_changed.sql` (the leader lease and the shared failure limits of several replicas, the directory columns, the upstream's protocol version, the new call outcomes, client metadata documents, tool-list change notifications): once it has started on a database, 2.4.0 refuses it with the newer-database fatal below. Going back means restoring the dump taken before the upgrade, as below.

**From 2.4.0.** 2.4.0 adds the migration `0019_oauth.sql` (OAuth for MCP clients): once it has started on a database, 2.3.0 refuses it. Going back to 2.3.0 means restoring the dump taken before the upgrade, as below.

**From 2.3.0.** 2.3.0 adds the migrations `0016_audit_context.sql` (the request context of audit records), `0017_call_request_id.sql` (the request id of call log rows) and `0018_local_groups.sql` (local groups): once it has started on a database, 2.2.x refuses it. Going back to 2.2.x means restoring the dump taken before the upgrade, as below.

**Within 2.0.x and 2.1.x.** No 2.0.x or 2.1.x release adds a migration, so an earlier one starts on a database a later one has used, with the same key, and keeps its people, tokens, sessions, connections and catalog. It holds as long as no release with a migration has run on the database; take the backup anyway. Start the older image as in "Upgrading", step 2, with its tag.

**From 2.2.0.** 2.2.0 adds the first migrations of 2.x: once it has started on a database, 2.1.x and 2.0.x refuse it. There is no rollback to 2.1.x without the dump taken before the upgrade: going back means restoring it, as below.

**After a migration.** A database that a newer version has migrated is refused by an older one: the server logs `the database was migrated by a newer version of mcp-registry (unknown migration: ...)` and exits with code 1 (Compose keeps restarting it; the CLI fails the same way). Going back means restoring the dump taken before the upgrade, which discards everything written since. Stop the app, recreate the database as the superuser (`postgres`; `mcp` in a database an earlier compose file made that you have not moved, see "The database role"), restore, start the old version (use the `docker compose` of your layout as above):

```sh
docker compose stop app
docker compose exec -T db psql -U postgres -d postgres -c 'drop database mcp with (force)' -c 'create database mcp owner mcp'
docker compose exec -T db pg_restore -U postgres -d mcp --exit-on-error < mcp-2026-11-17.dump
```

Then start the old version: source layout, check out the old tag and `docker compose up -d --build`; quick start, `MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry:<old version> docker compose -p mcp-registry --env-file my.env -f quickstart.compose.yml up -d` with the old release's compose file (drop `--env-file my.env` if you do not use a settings file). Put the key from the backup back if you rotated it after the dump was taken.
