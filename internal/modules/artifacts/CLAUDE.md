# artifacts

Skills and subagents, folders with policies, reviews, skill sets. Schema `artifacts.*`.

## Vocabulary

- **Artifact**: `skill` (entry file `SKILL.md`) or `subagent` (`SUBAGENT.md`), with numbered published versions and at most one **pending** version.
- **Folder**: every artifact is in one. Its policy (visibility, publishers, review, reviewers) may be its own or the default (open). `general` is the default folder and cannot be archived.
- **Skill set**: what a person's client gets without asking: baselines set by admins (`Default` or `Required`) plus their subscriptions, minus what they hid.
- **Checks**: fixed rules over a version's texts, high or warning.

## Visibility

- MCP serves only the current published version of an active artifact in a visible, active folder; never a pending or rejected one.
- An artifact with nothing published exists only for admins, the folder's reviewers while it is pending, and authors of any of its versions. Everyone else gets the answer for a missing one. `ListPage` applies the same rule in SQL as `knowsArtifact` in Go: **change both**.
- **A rejected version is its author's alone** (`LastRejected`): no role opens it, and only the read of one artifact and its diff carry it. Do not put it into `toArtifactView`, which lists, reviews, search and MCP share.
- **Every search hit is checked on the live artifact** (kind, status, version, its current folder) before the limit: the index follows a move only later.
- Folder policies are shown to admins only: group names and user ids are administrative information.
- Explain access only through `Reasons` / `CanSee`, so the explanation cannot differ from the decision. `audience` (everyone or restricted, no names) and `revision` go only to those who may publish in the folder.
- A person the directory owns is matched by groups only, as for servers.

## Writes

- Artifacts and folders are compare-and-set on `revision`; `baseVersion` catches an editor working from an old version. Approve and reject name the version id the reviewer saw, so a version replaced meanwhile is refused, never approved unseen.
- `seen` of a move and `?revision=` of a policy change are the revisions the person decided on. A move compares its two folders under their share locks: compared before, a folder opened between the read and the write would take the skill.
- Archiving a folder locks its row; creating or saving an active artifact locks it for share. Together they keep an archived folder free of active artifacts.
- Administration and review need a browser session: an `sk_` token is refused even for an admin. A move into a folder that requires review counts as review.
- File contents are stored once per SHA-256; a version is a manifest over them.
- Writes run detached from the request. Reads are not audited, changes are.
- An imported version may carry a recorded author name instead of a user id, never both.

## Untrusted content

- Uploads are streamed and bounded part by part. A file is served as `text/plain` or a download with a sandboxing CSP, never as something a browser runs.
- YAML decoding refuses duplicate keys, counts nodes with aliases followed, and never quotes document text in an error.
- Checks: linear time, one pass (`TestChecksAreLinear`), so look for the parts and compare their order instead of spanning them with one pattern. They never quote a suspected secret and are not shown over MCP. What can be read in two ways in Markdown counts as hidden. `ARTIFACT_CONTENT_CHECKS=block` turns a high finding into a refusal; an import is never refused. Test fixtures write hidden characters as escapes and assemble fake tokens from parts.

## MCP Skills Extension (SEP-2640)

- `skills/list` and `resources/list` show the caller's skill set, never the catalog; `skills/get`, `resources/read` and `get_skill` reach any skill the person may see.
- A file has exactly one URI, `skill://<folder>/<slug>/<path>`: anything the server would not write itself names nothing.
- `frontmatter` is the decoded JSON, not the verbatim text (decided).

## Performance

Requests cost what they answer, not the size of the catalog: listings page by keyset with every rule in the `WHERE`, folder counts are one aggregate, a skill set loads only its sources. `ListByKind` is for reindexing only.
