# Enterprise edition

The enterprise image `ghcr.io/ai-pipes/mcp-registry-ee` is the core gateway plus the features below, under [its own licence](LICENSE). Everything in the [README](../README.md) applies to it as well.

## Editions

mcp-registry has the core edition (everything outside `ee/`, MIT) and an enterprise edition, `mcp-registry-ee`, which runs on the same database and adds its own migrations (files `ee_NNNN_*.sql`, recorded in the same table). Moving between them:

- **Images:** from 2.6.0 on, every release publishes `ghcr.io/ai-pipes/mcp-registry-ee` next to `ghcr.io/ai-pipes/mcp-registry`, with the same tags, architectures, signature and attestations (see [Verifying the image](../UPGRADING.md#verifying-the-image)). The enterprise image takes the same configuration, plus `LICENSE_KEY` or `LICENSE_KEY_FILE` (see below), and its CLI is the same command, `mcp-registry <command>` (`docker compose exec app mcp-registry ...`): to switch an install, change the image name (`MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry-ee:3` for the quick start, `edition: ee` for the chart) and supply the key (see [Licence key](#licence-key-enterprise-edition)). Without a licence key it behaves as the core, apart from its own migrations, one `warn` record at start (`licence none: running as the core edition`) and the licence status it reports: the `license` command, `GET /api/license` and the licence badge in the admins' sidebar. Its `ee/` code is under the enterprise licence, shipped in the image as `/usr/share/licenses/mcp-registry/ee-LICENSE`.
- **Core to enterprise:** start `mcp-registry-ee` on the core's database; it applies its own migrations on top.
- **Enterprise to core:** needs core **2.6.0 or later**. The core skips the recorded migrations of a set it does not ship, so it starts on a database the enterprise edition migrated; 2.4.0 and earlier refuse such a database ("migrated by a newer version"; 2.5.0 was never published). The tables of the enterprise edition stay in the database, unused.
- **Restrictions:** an enterprise feature may restrict what the data allows. While such restrictions are active, the core refuses to start, before it applies any migration (one `fatal` record, exit code 1; the CLI prints the same text and exits 1): `this database carries restrictions of the enterprise edition; the core edition would lift them. Start mcp-registry-ee, or set ALLOW_EE_DOWNGRADE=true to start without them`. Set `ALLOW_EE_DOWNGRADE=true` to start anyway; the restrictions are then not enforced, and each start logs one `warn` record. No feature sets restrictions yet, so this never triggers today.

## Licence key (enterprise edition)

`mcp-registry-ee` reads an offline licence key from `LICENSE_KEY`, or from the file named by `LICENSE_KEY_FILE` (trimmed; setting both, or a file that cannot be read or is empty, stops the start like `SECRETS_KEY_FILE` does). The key is checked on the machine against public keys built into the binary: nothing is sent anywhere. The core image ignores both variables. To supply it:

- **Quick start:** `quickstart.compose.yml` passes `LICENSE_KEY` and `LICENSE_KEY_FILE` through from your shell or `--env-file` (`... | LICENSE_KEY='mrl1....' MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry-ee:3 docker compose -f - up -d`, the variables on the `docker compose` side as for `PORT`). `LICENSE_KEY_FILE` names a path inside the container, so it needs a read-only mount of your own.
- **`docker-compose.yml`:** put `LICENSE_KEY` (or `LICENSE_KEY_FILE` with a mount) into `.env`.
- **Helm chart:** add the key `license-key` to the existing Secret and set `edition=ee` and `license.enabled=true`; the chart mounts it with the other secrets and sets `LICENSE_KEY_FILE`. The key never goes into the values or the pod's environment.

- **Statuses:** `none` (no key), `invalid` (the key does not verify: malformed (non-canonical base64url included), unknown key id, bad signature or an unsupported version), `valid` (before its expiry), `grace` (up to 14 days after its expiry; a trial key has no grace) and `expired`. With `none`, `invalid` or an ended trial the server runs as the core edition; what a paid licence keeps after it expired is under [When a licence ends](#when-a-licence-ends). The status is logged once at start (`licence valid` with the customer and expiry at `info`; otherwise one `warn` record, with the reason when the licence is not valid: `not_set`, `malformed`, `unknown_key_id`, `bad_signature`, `unsupported_version`, `in_grace` or `expired`, such as `licence invalid: running as the core edition`). The key itself is never logged.
- **Reminders:** from 30 days before the expiry (14 for a trial), in the grace and after a paid licence expired, the server logs one `warn` a day and administrators see it at the bottom of the sidebar.
- **People:** a licence has no limit of people, servers or calls. The `seats` that keys issued for 3.1 and earlier carry is ignored.
- **See it:** `mcp-registry license` prints the edition, status, customer, expiry, features, the number of enabled people who have signed in at least once (`people`, for your information; nothing sends it anywhere) and the reason when the licence is not valid (exit 0 whatever the status; the core binary does not know the command). Admins get the same without `people` as JSON from `GET /api/license`.

### When a licence ends

A late payment must not leave a dismissed person with access or a gap in the audit log, so a paid licence that expired stops one thing only: sending audit records out. It counts in full for 14 more days first. A trial ends at its expiry.

| Feature        | Paid licence, 14 days after its expiry                                                              | Trial, at its expiry                                                                |
| -------------- | --------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------- |
| `scim`         | Keeps working, after a restart too                                                                  | `/scim/v2` answers 403; people and groups stay as they are                          |
| `audit_export` | Sealing, `AUDIT_RETENTION` and `verify-audit` go on; **sending stops** until the licence is renewed | Sealing and sending stop at their next run, with one warning; the audit log goes on |
| `ha`           | One warning from each process that becomes the leader; the replicas keep working                    | The same                                                                            |

Records that were not sent are kept, whatever the retention says, and are sent after the renewal. Until then your collector sees nothing new, so its alerts are blind, and the audit log grows. To renew, replace the key and restart. The right to use the edition comes from your licence agreement; that it goes on working does not extend it.

The gateway itself, sign-in and `/mcp` never depend on the licence.

## Several replicas (enterprise edition)

The Helm chart's cluster mode (`cluster.enabled`: several replicas, a disruption budget, a migration step before each upgrade, an autoscaler) belongs to the licence feature `ha`, which every enterprise licence includes: [Several replicas](../deploy/helm/mcp-registry/README.md#several-replicas). The chart sets `CLUSTER_MODE=on`, whose only effect is the check of that feature. The server's own ability to run as several replicas is part of the core and free, with manifests you write and maintain yourself, without support ([Running several replicas](../OPERATIONS.md#running-several-replicas)).

## SCIM provisioning (enterprise edition)

With SCIM 2.0 your identity provider (Microsoft Entra ID, Okta, or another SCIM client) pushes people and their groups to the gateway: a person exists with their groups before their first sign-in, a group change applies at once without a sign-in, and a deactivation in the provider ends the person's access at once. It needs the enterprise image, a licence whose features include `scim` (`mcp-registry license` lists them) and is meant to be used with OIDC: provisioned people sign in through the same provider.

**Before you start.** The provider's provisioning service connects from its own cloud, not from your network: `<PUBLIC_URL>/scim/v2` must be reachable from the internet over HTTPS with a certificate a public CA issued (a self-signed or internal CA certificate fails the provider's connection test), unless you run the vendor's on-premises provisioning agent (Entra's provisioning agent, Okta's On-Premises Provisioning agent) inside your network. Behind a reverse proxy set `TRUST_PROXY` (and `TRUST_PROXY_HOPS`), so the `scim_auth` limiter and the audit log see the provider's address instead of the proxy's: otherwise every failed check counts against the proxy, and one bad token locks out the provider's good one with it.

**Turn it on.** These steps hold for any provider; the [Entra ID](#scim-with-microsoft-entra-id) and [Okta](#scim-with-okta) recipes below follow them with the provider's exact settings.

1. Check the licence: `mcp-registry license` must list `scim` under `features:`.
2. Set `SCIM=on` and restart (leave `SCIM_GROUP_NAME` at its default `displayName` unless **Groups** below says otherwise). Check the start log: with the feature in the licence there is no `scim: the licence does not include scim; /scim/v2 is off` warning, the server serves `<PUBLIC_URL>/scim/v2` and runs in the **directory mode** (the provider owns the people it provisions; see [OIDC setup](../CONFIGURATION.md#oidc-setup)). With that warning (one per replica; the licence lacks the feature or has expired) nothing else changes: no SCIM route, `/scim` is the web UI's as before, the directory mode stays off.
3. Create a token for the provider: `mcp-registry create-scim-token --name entra` (in Docker Compose: `docker compose exec app mcp-registry create-scim-token --name entra`) prints `scim_...` as the only line. It is shown once; only its SHA-256 is stored. The token commands work whatever `SCIM` says, so the token can also be created first. `list-scim-tokens` lists the tokens, `revoke-scim-token --name entra` revokes one at once (see [CLI](../OPERATIONS.md#cli)); to rotate, create a token under a new name, give it to the provider, then revoke the old one.
4. In the provider's provisioning settings, the SCIM base URL (Entra's "Tenant URL", Okta's "SCIM connector base URL") is `<PUBLIC_URL>/scim/v2` (for example `https://mcp.example.com/scim/v2`) and the secret is the token, sent as `Authorization: Bearer scim_...` (the bare `scim_...` is accepted too). Test the connection, map the attributes and choose who is provisioned (the recipes below).
5. Start provisioning, then check that it worked: a provisioned person appears on **Admin → Users** marked "Managed by IdP", and **Admin → Audit** (Action `user.create`, or `user.directory_linked` for a person who had already signed in) lists them with Via "SCIM". A `401` in the provider's log is a wrong token; a `403` `the licence does not include scim` is the licence.

**What it serves.** Users (create, read, list with `filter=userName eq "..."` or `externalId eq "..."`, replace, PATCH, delete) and Groups (the same, with `filter=displayName eq "..."` and `excludedAttributes=members`), plus `ServiceProviderConfig`, `ResourceTypes` and `Schemas`, all behind the token; pages of at most 200 (`count`, default 100). There is no bulk, sorting, ETag or `/Me`; a group's members are people only (no nested groups), and a password the provider sends is ignored. Bodies are `application/scim+json` or `application/json`; errors are SCIM errors with a `scimType`. A User's `userName`, `externalId`, `displayName`, name parts and each email are at most 256 characters, a Group's `displayName` and `externalId` at most 200 (longer: 400 `invalidValue`); a body over 1 MiB is a 413 (the server-wide limit answers one with a declared or streamed length over it before SCIM reads it, in the gateway's own error format; a body the limit cuts while SCIM reads it is a SCIM error, `request body too large`).

- **People.** A user's subject (the person's `sub`, matched at OIDC sign-in) is its `externalId`, or its `userName` when the provider sends no `externalId`. A `POST` whose subject is a person who already exists links that person instead of creating another (adoption is by the exact subject only, never by email); a service account's subject is refused (409), and so is the break-glass `local-admin` (400). The subject cannot change afterwards (a `PUT` or `PATCH` that changes it is a 400 `mutability`): if the provider renames it, re-key the person with `rekey-user`. The name comes from `displayName` (else `name.formatted`, else the given and family names, else `userName`), the email from the primary (else the first) of `emails`; a `PATCH` `remove` of `emails[type eq "work"].value` removes that whole email. `active: false` (Entra sends `"False"`) or `DELETE` disables the person (people are never deleted; a later `POST` or `active: true` enables them again).
- **Groups.** A group's name is what its members get as a group, exactly like a group from the sign-in's claim: it decides server access, `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP` (the role follows the groups at every change). The simplest setup: in the provider, create groups named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP` (`mcp-users`, `mcp-admins`, or the names the servers' access lists), provision them, and keep `SCIM_GROUP_NAME=displayName` (the default: the group's display name is its name). A linked person's sign-in ignores the groups claim once the provider has set their groups (the SCIM groups decide; a person the provider created has none until a group names them, a person who had signed in before keeps the claim's groups until then), and a person the provider does not provision still signs in with the claim's groups, so keep the names the claim carries and the provisioned groups' names the same. `SCIM_GROUP_NAME=externalId` names a group by its `externalId` instead (Entra sends a group's object ID there): use it only when your configuration already holds object IDs (an Entra `groups` claim of object IDs in `OIDC_LOGIN_GROUP`, `OIDC_ADMIN_GROUP` and the servers' access) or when a rename in the provider must change nothing. Every group the provider writes then needs an `externalId` (else 400 `externalId is required: group names come from externalId`), and a group stored before the switch keeps naming its members by its display name until the provider writes it again, so choose the attribute before the first provisioning. Renaming a group under the configured attribute renames it for every member; deleting a group removes it from its members. Group names starting with `local:` are refused (local groups are the gateway's alone), and two groups cannot share a `displayName` or an `externalId` (409 `uniqueness`, compared without case).
- **Access follows the groups.** A person whose groups no longer include the login or admin group is suspended at once, as a refused sign-in suspends (`auth.access_suspended` with `reason: scim`; their tokens and sessions are refused), and a later group change that gives access back lifts it (`auth.access_restored`, `via: scim`). A person provisioned without access is simply not let in.
- **Never the last admin.** A SCIM change that would leave no enabled, unblocked, unsuspended admin is refused whole: 409 `the change would leave no active administrator; fix it in the identity provider` and an audit record `scim.change_refused` (`reason: last_admin`). `local-admin`, `login-link` and the CLI keep working whatever the provider sends.
- **What the provider owns, and the block.** While the directory mode is on, the provider owns a provisioned person's name, email, groups, role and whether they are enabled: the Users page shows them read-only with "Managed by IdP", `create-user --admin`/`--member` on their sub is refused (`directory_managed`, exit 1) and, instead of Disable, an admin can **Block** them, which the provider cannot lift (see [OIDC setup](../CONFIGURATION.md#oidc-setup)). Tokens, sign-outs and sign-in links stay the administrator's; local groups and a server's grant by id give a provisioned person no access while the provider manages them (see [Local groups](../OPERATIONS.md#local-groups) and the server's access). **Unlink** (Users page, `POST /api/users/:id/unlink`, `mcp-registry unlink-user <sub>`) hands a person back to the gateway; a later provisioning of the same subject links them again.
- **Audit.** Every SCIM write is audited in the transaction of the change, with no actor and `via: scim`: `user.create` (`sub`, `via: scim`, `active`), `user.directory_linked`, `user.profile_changed` (`fields`), `user.groups_changed`, `user.role_changed`, `user.disable` / `user.enable` (`via: scim`). The token commands write `scim.token_create` / `scim.token_revoke` (`name`; `via` `cli`).

**Tokens and limits.** A `scim_` token opens `/scim/v2` only: on `/mcp` and `/api/**` it is refused like any unknown token (at `/mcp` it counts as a failed token attempt), and a session, `sk_` or `oat_` token never opens `/scim/v2` (401). Failed bearer checks on `/scim/v2` are limited per client address like `sk_` tokens: after 30 within a minute the address gets 429 with `Retry-After` for 60 seconds (counted in Postgres and shared by the replicas; metric label `scim_auth`; a valid token is still accepted). The lock writes one `scim.token_ip_locked` audit record (no actor, the address as `ip`, `retryAfterSec` in `meta`; at most 60 a minute per replica, the lockouts past that still apply). The SCIM module keeps its own database pool of up to 4 connections per process (see `DB_POOL_MAX`).

**When the licence ends.** A paid licence that expired changes nothing here: the provider goes on creating, changing and deactivating people, and still owns them after a restart. When a trial ends, every authenticated `/scim/v2` request answers 403 `the licence does not include scim` (an anonymous one 401), people and groups stay as SCIM last left them, and the directory mode stays on until a restart. Add a paid key, or set `SCIM=off` and restart: the mode is then off and linked people are treated as anyone else (groups from the sign-in again, Disable and Enable), until SCIM comes back. A CLI run judges the licence itself when it starts: after a trial ended the CLI runs without the directory mode (so, for example, `create-user --admin` on a linked person's sub is accepted) while a server started before keeps the mode until its restart.

### SCIM with Microsoft Entra ID

Entra's `sub` differs per application, so people are keyed by their object ID (`oid`) on both sides: SCIM sends it as `externalId`, the sign-in reads the `oid` claim. In order:

1. **Subject.** Set `OIDC_SUBJECT_CLAIM=oid`. On an install where people have already signed in through Entra, re-key each of them in the same maintenance window, right after the restart that applies it: `mcp-registry rekey-user --from <old sub> --to <object id>` (the old sub is shown under each person's name on Admin → Users; the object ID is on the person's Entra profile; see [OIDC setup](../CONFIGURATION.md#oidc-setup)). A person who signs in between the restart and their re-key becomes a second person under the object ID (and `rekey-user` then refuses with `conflict`); so does anyone the first provisioning finds not yet re-keyed. On a new install, setting the variable is all.
2. **SCIM.** Set `SCIM=on`, keep `SCIM_GROUP_NAME=displayName`, restart, and check the start log has no `scim: the licence does not include scim` warning (steps 1 and 2 can share one restart).
3. **Token.** `mcp-registry create-scim-token --name entra`.
4. **Groups.** In Entra, create the groups `mcp-users` and `mcp-admins` (named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP`) and add the people. Entra's app roles are not provisioned as SCIM groups: if your configuration names app roles (`OIDC_GROUPS_CLAIM=roles`), create groups with the same names as the roles.
5. **Provider.** Provisioning runs in an enterprise application of its own, separate from the app registration you sign in with: **Enterprise applications → New application → Create your own application**, name it (for example `mcp-registry SCIM`), choose "Integrate any other application you don't find in the gallery (Non-gallery)" and create it. In it: **Users and groups** → assign `mcp-users` and `mcp-admins`, the same users and groups as the sign-in application (assigning groups needs Entra ID P1 or P2). **Provisioning** → Provisioning Mode `Automatic`; Admin Credentials: Tenant URL `<PUBLIC_URL>/scim/v2`, Secret Token the `scim_...` token; **Test Connection**, then Save. **Mappings** → "Provision Microsoft Entra ID Users": edit the target attribute `externalId` to take its value from `objectId` (instead of `mailNickname`), keep `userName` from `userPrincipalName`; "Provision Microsoft Entra ID Groups": enabled, with its defaults (`displayName` from `displayName`, `externalId` from `objectId`, `members`). **Settings** → Scope `Sync only assigned users and groups`.
6. **Start.** Set Provisioning Status `On` and Save. Entra provisions in cycles (about every 40 minutes); **Provision on demand** pushes one person at once to try it.
7. **Check.** The person appears on Admin → Users marked "Managed by IdP", the sub under their name is their object ID, Admin → Audit lists their `user.create` or `user.directory_linked` with Via "SCIM", and when they sign in they land as the same person.

### SCIM with Okta

Okta's `sub` is the user's Okta ID, which Okta's SCIM client sends as `externalId`, and its groups claim carries group names, so the defaults fit:

1. **Subject.** Keep `OIDC_SUBJECT_CLAIM=sub`.
2. **SCIM.** Set `SCIM=on`, keep `SCIM_GROUP_NAME=displayName`, restart, and check the start log has no `scim: the licence does not include scim` warning.
3. **Token.** `mcp-registry create-scim-token --name okta`.
4. **Groups.** In Okta, create the groups `mcp-users` and `mcp-admins` (named like `OIDC_LOGIN_GROUP` and `OIDC_ADMIN_GROUP`) and add the people.
5. **Provider.** In the app integration: General → App Settings → Provisioning `SCIM`. **Provisioning → Integration**: SCIM connector base URL `<PUBLIC_URL>/scim/v2`, Unique identifier field for users `userName`, Supported provisioning actions Push New Users, Push Profile Updates and Push Groups, Authentication Mode `HTTP Header`, with the `scim_...` token pasted into the Authorization field (with or without `Bearer `); **Test Connector Configuration**, then Save. **Provisioning → To App**: enable Create Users, Update User Attributes and Deactivate Users.
6. **Start.** **Assignments** → assign `mcp-users` and `mcp-admins`; **Push Groups** → push the same two groups.
7. **Check.** As for Entra: the person on Admin → Users marked "Managed by IdP", with their Okta user ID as the sub under their name (`00u...`). A subject that is their `userName` instead means the SCIM client sent no `externalId`: a sign-in would then not find them, so stop provisioning and compare with the `sub` of Okta's ID token.

These recipes follow the providers' documented settings, but the portals change: before you rely on sign-ins, compare the sub of a provisioned person (under their name on Admin → Users) with the claim `OIDC_SUBJECT_CLAIM` names in the provider's ID token for them.

## Audit export (enterprise edition)

The enterprise edition seals every audit record in a keyed hash chain, ships the records to your own collector as they happen, keeps them per event type and checks the chain from the CLI. It needs the enterprise image and a licence whose features include `audit_export` (`mcp-registry license` lists them); configuration is a few environment variables, with no UI and nothing else to run. Without the feature, and with any variable of this section set (`AUDIT_CHAIN_KEY`, `AUDIT_RETENTION`, a sink's...; the core's `AUDIT_RETENTION_DAYS` is not one of them), each replica logs one `warn` `audit export: the licence does not include audit_export; export and sealing are off`; nothing is sealed or exported (see "When the licence ends" for retention).

**What it proves, and what it does not.** `verify-audit` detects an audit record changed or deleted in the database (other than by a recorded retention run), a record slipped into the chain with a forged chain entry, and inconsistent edits of the chain's own tables (schema `ee_auditexport`: each chain row, segment, the head and the anchor carry a MAC under the chain key). Someone who can write the database can still reset those tables or rewrite them consistently: empty them so the sealer starts a new chain, or put back an earlier state and delete the chain rows after it (cutting off the tail of both the audit log and the chain). That is visible only against a copy kept elsewhere: every exported record carries its `seq` and `hash`, so the collector's copy is the real evidence; keep it where the gateway's database administrators cannot write, and compare it with the chain when you investigate. An attacker who holds `AUDIT_CHAIN_KEY` together with the database, or who controls the gateway process, is out of scope.

**Turn it on.**

1. Check the licence: `mcp-registry license` must list `audit_export` under `features:`.
2. Generate the chain key, `openssl rand -base64 32`, and give it as `AUDIT_CHAIN_KEY` or `AUDIT_CHAIN_KEY_FILE` (base64 of at least 32 bytes; otherwise the start stops with `AUDIT_CHAIN_KEY: must be base64 of at least 32 bytes (openssl rand -base64 32)`). Keep it out of the database and its backups, as `SECRETS_KEY`. Only a fingerprint of it is stored.
3. Configure one or more sinks (below) and, if you want, `AUDIT_RETENTION`. Restart.
4. Check: `mcp-registry audit-export-status` shows the chain growing and each sink's position following it; `mcp-registry verify-audit` exits 0.

Every existing record is sealed first, in id order, 1000 per pass (minutes on a large log), then each new record within about 5 seconds; a record whose transaction committed late is sealed on a later pass, and a daily catch-up seals any record still unsealed. Without a key the records are numbered without a hash (one `warn` `audit export: AUDIT_CHAIN_KEY is not set; records are numbered and exported without a hash`): export and retention work the same, but nothing is provable, `verify-audit` reports that segment `not verified: no hash` and exits 1, and its chain rows are never pruned. Set the key from the start; setting it later starts a keyed segment from the next record. Several replicas: only the leader seals and exports; the chain and the sinks' positions live in the database, so a new leader continues where the last one stopped.

**Sinks.** Any combination; each keeps its own position and delivers every sealed record **at least once, in chain order** (after a failure or a change of leader a record may be sent again: deduplicate by `seq`). A sink configured for the first time starts with the next sealed record, or, with `AUDIT_EXPORT_FROM=start` at that start, from the oldest chain entry left. Removing a sink's variables keeps its position for when it comes back; records whose chain entries `audit-chain-prune` removed meanwhile are then skipped, not sent as `pruned`. A failing sink retries after 2 seconds, doubling up to 1 minute, logs one `warn` `audit export: <sink> failing` (`reason`, a label such as `timeout`, `status_500`, `tls`, `transport`) per failing streak and writes `audit.sink_failing`; its recovery logs `audit export: <sink> recovered` and writes `audit.sink_recovered`. A slow or broken sink never slows a request or another sink. Each record is one JSON object:

```json
{
  "v": 1,
  "seq": 42,
  "id": 1234,
  "at": "2026-12-08T10:15:00.123456Z",
  "action": "auth.login",
  "actorId": "5f0c...",
  "target": null,
  "ip": "192.0.2.10",
  "requestId": "7d1e...",
  "via": null,
  "meta": { "via": "oidc" },
  "hash": "9f2c..."
}
```

`meta` is the stored JSON as Postgres prints it and `hash` lower-case hex, null without a key; a record retention had already removed when the sink reached it is `{"v":1,"seq":42,"id":1234,"pruned":true}`.

- **Webhook** (`AUDIT_WEBHOOK_URL`, `AUDIT_WEBHOOK_SECRET` or `_FILE`, optional `AUDIT_WEBHOOK_AUTHORIZATION` or `_FILE`): each batch of at most 100 records is `POST`ed as JSON lines (`application/x-ndjson`, each record byte for byte followed by a newline) with `X-Audit-Timestamp` (Unix seconds) and `X-Audit-Signature: sha256=<hex HMAC-SHA256(secret, timestamp + "." + body)>`, and `Authorization` verbatim when set (`Splunk <token>`, `Bearer <token>`). Any 2xx is delivered; anything else, a redirect included, is retried (10-second timeout, no proxy from the environment). The URL is `https` to any address, or plain `http` only to a loopback, private, link-local or `100.64/10` address (a host name's resolved addresses are checked on every connection; a public one fails with `http_public_address`), since records and the authorization value would travel in clear. The secret is at least 16 characters; a secret or authorization value without the URL stops the start. The receiver should check the signature and the timestamp's age; a minimal collector that does so and appends the records to a file:

  ```python
  import hashlib, hmac, os, time
  from http.server import BaseHTTPRequestHandler, HTTPServer

  SECRET = os.environ["AUDIT_WEBHOOK_SECRET"].encode()

  class Audit(BaseHTTPRequestHandler):
      def do_POST(self):
          body = self.rfile.read(int(self.headers["Content-Length"]))
          ts = self.headers.get("X-Audit-Timestamp", "")
          want = "sha256=" + hmac.new(SECRET, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
          fresh = ts.isdigit() and abs(time.time() - int(ts)) < 300
          ok = fresh and hmac.compare_digest(want, self.headers.get("X-Audit-Signature", ""))
          if ok:
              with open("audit.ndjson", "ab") as f:
                  f.write(body)
          self.send_response(204 if ok else 401)
          self.end_headers()

  HTTPServer(("", 8080), Audit).serve_forever()
  ```

  Behind your own TLS proxy, or on the same private network as `AUDIT_WEBHOOK_URL=http://collector:8080/`. Splunk HEC (raw endpoint), Elastic, Datadog HTTP inputs, Vector's or Fluent Bit's HTTP sources take the same body; most cannot check the signature, so put them behind something that does, or rely on `https` and the `Authorization` value.

- **Syslog** (`AUDIT_SYSLOG_URL=tls://host:port` or `tcp://host:port`, optional `AUDIT_SYSLOG_CA_FILE`): one RFC 5424 message per record, `<37>1 <at> <hostname> mcp-registry - <action> - <record>` (facility `auth`, severity `notice`), framed by RFC 6587 octet counting over one kept connection. `tls://` (RFC 5425) goes to any address and verifies the receiver against the system roots plus the PEM bundle of `AUDIT_SYSLOG_CA_FILE`; `tcp://` sends in clear, so it goes only to a loopback, private, link-local or `100.64/10` address (a public resolved address fails with `tcp_public_address`). No UDP. TCP has no acknowledgement of its own, so the gateway keeps what it wrote for 5 seconds and writes it again first on the next connection when the receiver drops the old one (one `warn` `audit export: syslog receiver closed the connection; unconfirmed records sent again` with the number of records): a receiver restart repeats records instead of losing them. Still lost can be records a receiver had not read 5 seconds after they were written when it drops the connection, those of the last 5 seconds when the gateway's process ends, and those written up to about 30 seconds before a silent network failure. Use the webhook when every record must be acknowledged. rsyslog's `imtcp` reads this framing as it is: `module(load="imtcp")` and `input(type="imtcp" port="6514")`, with `imtcp`'s TLS settings for `tls://`.
- **Stdout** (`AUDIT_STDOUT=on`): each record as one `info` log record `audit` with the record under `audit`, for a log collector that already reads the container's output. It needs `LOG_LEVEL` `info` or `debug` (otherwise the start stops with `AUDIT_STDOUT: needs LOG_LEVEL info or debug`). The logger re-encodes the record (keys sorted, `meta` compacted, `meta` keys that look like secrets shown as `[Redacted]`), so check hashes against the webhook or syslog copy, not this one.

**Retention per event type.** `AUDIT_RETENTION` is a comma list `<action prefix>=<days>`, for example `auth.=90,token.=365,scim.=730`: a prefix matches an action from its start, the longest matching prefix wins, days are 1 to 36500, and a malformed list stops the start naming the item. Records no prefix matches follow `AUDIT_RETENTION_DAYS` (unset: kept). Retention waits for the seal and for every configured sink: a record is deleted only once it is sealed and every configured sink has delivered it, so **a broken sink holds deletion back** until it delivers again (`audit-export-status` and its `failing` warning show it). Each run that deletes writes `audit.pruned` `{prefix, cutoff, deleted, beforeId}`, sealed like any record, so `verify-audit` judges a gone record by the runs recorded when it was deleted, not by today's `AUDIT_RETENTION`. A record whose transaction stayed open more than an hour and that lies more than 10 000 records behind can be deleted before the daily catch-up seals it (it was never sealed, so it is not reported). The chain rows of deleted records are removed 30 days after the longest retention in force, by the daily `audit-chain-prune`, but never past the position of a configured sink, and only over segments whose key is configured (`AUDIT_CHAIN_KEY` or `AUDIT_CHAIN_KEY_PREVIOUS`): it stops at an older segment with one `warn` `audit export: chain pruning stopped at segment <from_seq>: its key is not configured`, or `...: it was sealed without a key`. The latter repeats with every daily run: nothing can vouch for a segment sealed without a key, so its chain entries and every one after it stay (some 100 bytes per record); no action is needed, and setting `AUDIT_CHAIN_KEY` from the first start avoids it. If recording a run fails after its deletes (a database failover at that moment; logged as `audit retention: run failed`), its deletions stay unrecorded: `verify-audit` reports those records `deleted` from then on and `audit-chain-prune` stops. Without `audit_export`, `AUDIT_RETENTION` is ignored with one `warn` `audit export: AUDIT_RETENTION needs the audit_export feature; ignored`.

**Key rotation.**

1. Generate a new key. Set it as `AUDIT_CHAIN_KEY` and the old one as `AUDIT_CHAIN_KEY_PREVIOUS` (or `AUDIT_CHAIN_KEY_PREVIOUS_FILE`), and restart every replica. The sealer verifies the chain's head with the old key and opens a new segment from the next record (`audit.chain_segment` `{fromSeq}`).
2. Keep the old key. `verify-audit` needs it for the old segment (through `AUDIT_CHAIN_KEY_PREVIOUS` or `--key-file <file>`), and `audit-chain-prune` needs it until the old segment's chain rows are pruned. After a second rotation the oldest key is no longer configured: the prune stops at its segment (the `warn` above); set that key as `AUDIT_CHAIN_KEY_PREVIOUS` until a daily prune has passed it, then put the newer previous key back.
3. Right after the change `verify-audit` may report `changed segment from_seq=<n>` until the next seal pass (at most about 5 seconds) has sealed the segment's announcement; run it again.

The sealer never vouches for what it cannot verify. Without `AUDIT_CHAIN_KEY_PREVIOUS` it seals nothing after a key change and logs one `error` `audit export: the chain head was sealed with a key that is not configured; set AUDIT_CHAIN_KEY_PREVIOUS`. Removing `AUDIT_CHAIN_KEY` once a chain was sealed with it does the same (`...; restore AUDIT_CHAIN_KEY`): a key cannot be dropped silently. While sealing stops, the sinks stop at the last sealed record and retention deletes nothing; restore the key and both resume. A head that does not verify at all logs `audit export: the chain head does not verify; sealing stopped`: run `verify-audit`.

**Check it.** `mcp-registry verify-audit [--key-file <path> ...]` works with or without a licence (an auditor can check an install whose licence lapsed) and uses `AUDIT_CHAIN_KEY`, `AUDIT_CHAIN_KEY_PREVIOUS` and each `--key-file` (an older key in base64). It prints the counts, each segment's state and the problems (at most 100 lines), and writes `audit.verified`:

```
sealed: 18234
verified: 18190
pruned: 44
unsealed: 1
segment 1: verified
segment 15022: verified
unsealed id=18301
```

It exits 0 only when every segment verified and nothing was changed, deleted or broken (records not sealed yet alone are fine), otherwise 1 with `error: the audit chain does not verify`. Problem lines: `changed seq=<s> id=<id>`, `deleted seq=<s> id=<id>`, `chain broken at seq=<s>`, `changed segment from_seq=<s>`, `changed pruning id=<id>`, `changed anchor`, `unsealed id=<id>`; a segment whose key was not given is `not verified: key not given`.

`mcp-registry audit-export-status` (exit 0, no licence needed) shows the chain and every sink (`-` where nothing is known yet; "configured" reads the command's own environment, so run it in the server's, and says nothing of the licence: without `audit_export` a configured sink does not run):

```
chain: last seq 18234, unsealed 1, segment 15022 (key)
webhook: configured, position 18234, behind 0, last success 2026-12-08T10:15:02Z, failing since -, last error -
syslog: configured, position 18110, behind 124, last success 2026-12-08T10:09:41Z, failing since 2026-12-08T10:09:43Z, last error timeout
stdout: not configured, position -, behind -, last success -, failing since -, last error -
```

`unsealed` counts the records the sealer has not reached yet within its window; `behind` is the number of sealed records a sink has not delivered.

**Quick start and Helm.** `quickstart.compose.yml` passes every `AUDIT_*` variable through from your shell or `--env-file` (the `_FILE` forms and `AUDIT_SYSLOG_CA_FILE` name files inside the container, so they need a read-only mount of your own). The Helm chart takes the secrets only as keys of the existing Secret: add `audit-chain-key` (and `audit-chain-key-previous`, `audit-webhook-secret`, `audit-webhook-authorization`, `audit-syslog-ca` as needed) and set the matching `auditExport.chainKey`, `.chainKeyPrevious`, `.webhookSecret`, `.webhookAuthorization`, `.syslogCA` to `true`; put `AUDIT_WEBHOOK_URL`, `AUDIT_SYSLOG_URL`, `AUDIT_STDOUT`, `AUDIT_RETENTION` and `AUDIT_EXPORT_FROM` under `env` (the chart refuses the secret variables there).

**When the licence ends.** A paid licence that expired (past its 14 days of grace) stops the sinks only, with one `warn` per process: `audit export: the licence has expired; records are sealed and kept but not sent until it is renewed`. Sealing, `AUDIT_RETENTION` and the check go on. Retention goes on holding back what a configured sink has not sent, so nothing is lost and the audit log grows until the renewal; after it (and a restart with the new key) each sink continues where it stopped. To stop holding records back instead, remove the sink's variables and restart: records deleted meanwhile are then sent as `pruned` if the sink comes back.

When a trial ends, sealing stops as well (`audit export: the licence no longer includes audit_export; export and sealing stopped`) and retention stops holding records back, while the `AUDIT_RETENTION` rules stay until a restart. A restart then keeps sealing and the sinks off and ignores `AUDIT_RETENTION`, but once a chain exists each `AUDIT_RETENTION_DAYS` run is still recorded (under `AUDIT_CHAIN_KEY` when set), so `verify-audit` excuses the sealed records it deletes. Keep `AUDIT_CHAIN_KEY` set meanwhile: a run recorded without it carries no MAC, which a keyed chain does not accept, so the records it deleted are reported `deleted`. The core image records nothing, so records `AUDIT_RETENTION_DAYS` deletes while running it (`ALLOW_EE_DOWNGRADE=true`) are reported `deleted` afterwards.
