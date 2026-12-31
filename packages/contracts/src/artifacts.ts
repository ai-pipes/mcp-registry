import { z } from 'zod';
import { AccessInput, AccessReason } from './servers.ts';

/**
 * REST shapes of the artifacts module (`/api/artifacts/**`, `/api/reviews`, `/api/folders/**`,
 * `/api/skill-set/**`, `/api/baselines/**`). One kind-generic contract: `fields` carries the
 * kind's own frontmatter (a subagent's `tools`, `model`, `skills`), so a new kind adds no shapes.
 * Output timestamps are plain strings (ISO 8601), as in the other output contracts.
 */

/** An artifact's or folder's slug as the domain parses it: kebab-case, 1-64 characters. */
const Slug = z
  .string()
  .min(1)
  .max(64)
  .regex(/^[a-z0-9]+(-[a-z0-9]+)*$/);
const message = z.string().max(2000);
/** The largest version number (the database's int4). */
const MAX_VERSION = 2_147_483_647;
/**
 * Which state of an artifact or a folder an answer shows: it grows with every change, and says
 * nothing about what changed. A server of an earlier 3.x gives none.
 */
const revision = z.number().int().min(1).max(MAX_VERSION);
/** The folder's name and description as the domain bounds them (code points). */
const folderName = z.string().min(1).max(100);
const folderDescription = z.string().min(1).max(1000);
/** An upstream commit: a full lower-case sha. */
const sourceCommit = z.string().regex(/^[0-9a-f]{40}$/);

export const ArtifactKind = z.enum(['skill', 'subagent']);
export type ArtifactKind = z.infer<typeof ArtifactKind>;

export const ArtifactStatus = z.enum(['active', 'archived']);
export type ArtifactStatus = z.infer<typeof ArtifactStatus>;

/** `draft` is never stored; `pending` waits for review; `rejected` was refused by a reviewer. */
export const VersionState = z.enum(['draft', 'pending', 'published', 'rejected']);
export type VersionState = z.infer<typeof VersionState>;

export const FolderRef = z.object({ slug: z.string(), name: z.string() });
export type FolderRef = z.infer<typeof FolderRef>;

/** One file of a version's manifest; `sha256` is lower-case hex. */
export const ManifestFile = z.object({
  path: z.string(),
  size: z.number().int(),
  binary: z.boolean(),
  sha256: z.string(),
});
export type ManifestFile = z.infer<typeof ManifestFile>;

/** A version of an artifact; `number` is null until it is published. */
export const VersionView = z.object({
  id: z.string(),
  number: z.number().int().nullable(),
  state: VersionState,
  /** The published version this one was made from (0 when nothing was published). */
  baseVersion: z.number().int(),
  name: z.string(),
  description: z.string(),
  /** The kind's own frontmatter fields (a subagent's `tools`, `model`, `skills`). */
  fields: z.record(z.string(), z.unknown()),
  files: z.array(ManifestFile),
  /** "" for a version imported from skills-registry whose author matched no user here (only `authorName` is recorded). */
  authorId: z.string(),
  /** Null when the author is unknown (e.g. the user no longer exists). */
  authorName: z.string().nullable(),
  message: z.string().nullable(),
  restoredFrom: z.number().int().nullable(),
  /** The upstream commit this version was taken from; null when not imported. */
  sourceCommit: z.string().nullable(),
  createdAt: z.string(),
  publishedAt: z.string().nullable(),
  reviewerId: z.string().nullable(),
  reviewNote: z.string().nullable(),
});
export type VersionView = z.infer<typeof VersionView>;

/**
 * A version a reviewer rejected, for its author alone: administrators and reviewers do not get
 * another person's. `reviewerName` is null when the reviewer is unknown (e.g. no longer exists).
 */
export const RejectedVersion = VersionView.extend({
  reviewerName: z.string().nullable(),
  rejectedAt: z.string(),
});
export type RejectedVersion = z.infer<typeof RejectedVersion>;

/** Where an imported artifact came from; `syncedVersion` is the last version taken from upstream. */
export const ArtifactSource = z.object({
  host: z.string(),
  repo: z.string(),
  path: z.string(),
  ref: z.string().nullable(),
  syncedVersion: z.number().int(),
});
export type ArtifactSource = z.infer<typeof ArtifactSource>;

/**
 * An artifact in a list. `name` and `description` come from the current (published) version, else
 * from the pending version the caller may see, else they are empty; `version` is null while
 * nothing is published. `score` is present on search results only.
 */
export const ArtifactSummary = z.object({
  kind: ArtifactKind,
  slug: z.string(),
  name: z.string(),
  description: z.string(),
  status: ArtifactStatus,
  folder: FolderRef,
  version: z.number().int().nullable(),
  hasPending: z.boolean(),
  updatedAt: z.string(),
  score: z.number().optional(),
});
export type ArtifactSummary = z.infer<typeof ArtifactSummary>;

/**
 * `GET /api/artifacts/{kind}`: one page of artifacts. Without `q` they are ordered by slug and
 * `nextCursor` (absent on the last page) is the `cursor` of the next page; a search is one page,
 * best first. Only what the caller may see counts, so a page with a `nextCursor` is always full.
 */
export const ArtifactList = z.object({
  artifacts: z.array(ArtifactSummary),
  nextCursor: z.string().optional(),
});
export type ArtifactList = z.infer<typeof ArtifactList>;

/** `GET /api/artifacts/{kind}/{slug}`: the current version, the pending one when visible, the entry file. */
export const ArtifactView = ArtifactSummary.extend({
  current: VersionView.nullable(),
  pending: VersionView.nullable(),
  /**
   * The caller's own newest version when somebody else rejected it and nothing was published since;
   * absent otherwise. Its text is `GET …/diff?from=0&to=rejected&id=`.
   */
  rejected: RejectedVersion.optional(),
  /** The kind's entry file (`SKILL.md`, `SUBAGENT.md`) of the current version. */
  entry: z.object({ path: z.string(), content: z.string(), sha256: z.string() }).nullable(),
  source: ArtifactSource.nullable(),
  /** For those who may publish into its folder. */
  revision: revision.optional(),
});
export type ArtifactView = z.infer<typeof ArtifactView>;

/**
 * One thing the content checks found. `line` is null when the file's name is meant. The description
 * spells hidden characters as code points (`U+202E`) and never shows a suspected secret.
 */
export const ContentFinding = z.object({
  rule: z.string(),
  severity: z.enum(['high', 'warning']),
  path: z.string(),
  line: z.number().int().min(1).nullable(),
  description: z.string(),
});
export type ContentFinding = z.infer<typeof ContentFinding>;

/**
 * `GET /api/artifacts/{kind}/{slug}/checks`: the content checks of one version. `high` and
 * `warnings` count every finding, `findings` holds the first of each rule, high ones first.
 */
export const ContentChecks = z.object({
  high: z.number().int().nonnegative(),
  warnings: z.number().int().nonnegative(),
  findings: z.array(ContentFinding),
});
export type ContentChecks = z.infer<typeof ContentChecks>;

/**
 * One version of an artifact (a create, publish, restore or a version read). `checks` comes with a
 * create and a publish only; `GET …/checks` answers for a stored version.
 */
export const ArtifactVersionResponse = z.object({
  kind: ArtifactKind,
  slug: z.string(),
  version: VersionView,
  checks: ContentChecks.optional(),
});
export type ArtifactVersionResponse = z.infer<typeof ArtifactVersionResponse>;

export const FileDiff = z.object({
  path: z.string(),
  status: z.enum(['added', 'removed', 'modified', 'unchanged']),
  patch: z.string().nullable(),
  tooLarge: z.literal(true).optional(),
});
export type FileDiff = z.infer<typeof FileDiff>;

/** `GET /api/reviews`: a pending version waiting for the caller's review. */
export const ReviewItem = z.object({ artifact: ArtifactSummary, pending: VersionView });
export type ReviewItem = z.infer<typeof ReviewItem>;

const ReviewMode = z.enum(['none', 'required']);

/**
 * A folder's own policy (`PUT /api/folders/{slug}/policy`); `reviewers` only with `review: required`.
 * With `?revision=` (of the folder as it was seen) a folder changed since is not written: 409
 * `version_conflict`. So it is for `DELETE`, which clears the policy.
 */
export const FolderPolicy = z.object({
  visibility: AccessInput,
  publishers: AccessInput,
  review: ReviewMode,
  reviewers: AccessInput.optional(),
});
export type FolderPolicy = z.infer<typeof FolderPolicy>;

export const KindCounts = z.object({ active: z.number().int(), archived: z.number().int() });
export type KindCounts = z.infer<typeof KindCounts>;

/**
 * A folder as the caller sees it; `review` is the effective mode. `policy` (the effective one) and
 * `ownPolicy` (whether the folder has its own) are given to admins only. `audience` is whether
 * everyone sees the folder or not, without saying who; it is given to those who may publish there, as
 * `revision` is, which changes with the folder itself and not with what is in it.
 */
export const FolderView = z.object({
  slug: z.string(),
  name: z.string(),
  description: z.string(),
  status: ArtifactStatus,
  review: ReviewMode,
  canPublish: z.boolean(),
  canReview: z.boolean(),
  counts: z.object({ skill: KindCounts, subagent: KindCounts }),
  policy: FolderPolicy.optional(),
  ownPolicy: z.boolean().optional(),
  audience: z.enum(['everyone', 'restricted']).optional(),
  revision: revision.optional(),
});
export type FolderView = z.infer<typeof FolderView>;

/** `GET /api/skill-set`: one skill of the caller's skill set (what `skills/list` serves). */
export const SkillSetEntry = z.object({
  slug: z.string(),
  folder: FolderRef,
  name: z.string(),
  description: z.string(),
  version: z.number().int(),
  required: z.boolean(),
});
export type SkillSetEntry = z.infer<typeof SkillSetEntry>;

/** `GET /api/skill-set/choices`: the caller's own choices: subscribed skills and folders, and skills hidden from the set. */
export const SkillSetChoices = z.object({
  skills: z.array(z.string()),
  folders: z.array(z.string()),
  hidden: z.array(z.string()),
});
export type SkillSetChoices = z.infer<typeof SkillSetChoices>;

const BaselineMode = z.enum(['default', 'required']);

/** `GET /api/baselines`: a skill given to everyone the access admits; `required` cannot be hidden. */
export const Baseline = z.object({
  skill: z.string(),
  folder: z.string(),
  access: AccessInput,
  mode: BaselineMode,
});
export type Baseline = z.infer<typeof Baseline>;

const PersonRef = z.object({ id: z.string(), name: z.string() });

/**
 * Whom of a baseline's access the skill's folder leaves out: `everyone` when the baseline is for all
 * and the folder is not, the groups that do not open the folder by themselves, the people named who
 * do not see it.
 */
export const Unreached = z.object({
  everyone: z.boolean(),
  groups: z.array(z.string()),
  people: z.array(PersonRef),
});
export type Unreached = z.infer<typeof Unreached>;

/**
 * Whether one person or service account sees the artifact now. `denied` is null when they do;
 * `reasons` is why the folder is visible to them (a disabled person may have reasons and see
 * nothing). `managed`: only the identity provider's groups count for them. Their own choices
 * (subscriptions, hidden skills) are not told.
 */
export const PersonAccess = PersonRef.extend({
  kind: z.enum(['person', 'service']),
  managed: z.boolean(),
  lastLoginAt: z.string().nullable(),
  sees: z.boolean(),
  denied: z.enum(['disabled', 'suspended', 'folder', 'unpublished']).nullable(),
  reasons: z.array(AccessReason),
  baseline: z
    .object({ mode: BaselineMode, reasons: z.array(AccessReason), gets: z.boolean() })
    .nullable(),
});
export type PersonAccess = z.infer<typeof PersonAccess>;

/**
 * `GET /api/artifacts/{kind}/{slug}/access?folder=&user=` (admins, signed-in session): who may see an
 * artifact and why. `folder` answers as if it were in that folder; `person` comes with `user`.
 * `people` names the people the policy and the baseline list.
 */
export const ArtifactAccess = z.object({
  status: ArtifactStatus,
  published: z.boolean(),
  folder: FolderRef.extend({
    status: ArtifactStatus,
    policy: FolderPolicy,
    ownPolicy: z.boolean(),
  }),
  baseline: z.object({ mode: BaselineMode, access: AccessInput, unreached: Unreached }).nullable(),
  people: z.array(PersonRef),
  person: PersonAccess.optional(),
});
export type ArtifactAccess = z.infer<typeof ArtifactAccess>;

/** `POST /api/baselines/{slug}/check`: whom a baseline would not reach; nothing is saved. */
export const BaselineCheck = z.object({ folder: FolderRef, unreached: Unreached });
export type BaselineCheck = z.infer<typeof BaselineCheck>;

// Requests.

/** `POST /api/folders` */
export const CreateFolderRequest = z.object({
  slug: Slug,
  name: folderName,
  description: folderDescription,
});
export type CreateFolderRequest = z.infer<typeof CreateFolderRequest>;

/** `PUT /api/folders/{slug}` */
export const UpdateFolderRequest = z.object({
  name: folderName,
  description: folderDescription,
});
export type UpdateFolderRequest = z.infer<typeof UpdateFolderRequest>;

/** `POST /api/artifacts/{kind}/{slug}/restore`: publish an old version's content again. */
export const RestoreVersionRequest = z.object({
  version: z.number().int().min(1).max(MAX_VERSION),
  baseVersion: z.number().int().min(1).max(MAX_VERSION),
});
export type RestoreVersionRequest = z.infer<typeof RestoreVersionRequest>;

/**
 * `POST /api/artifacts/{kind}/{slug}/move`. `seen` is the revisions the move was decided on: of the
 * artifact, of the folder it was in and of the one it goes to. When one is no longer so, nothing is
 * moved: 409 `version_conflict`.
 */
export const MoveArtifactRequest = z.object({
  folder: Slug,
  seen: z.object({ artifact: revision, from: revision, to: revision }).optional(),
});
export type MoveArtifactRequest = z.infer<typeof MoveArtifactRequest>;

/** `POST /api/artifacts/{kind}/{slug}/{approve,reject}`: the pending version the reviewer saw. */
export const ReviewRequest = z.object({
  versionId: z.uuid(),
  note: z.string().max(2000).optional(),
});
export type ReviewRequest = z.infer<typeof ReviewRequest>;

/** `POST /api/skill-set/{subscribe,unsubscribe}`: exactly one of a skill or a folder. */
export const SubscriptionRequest = z
  .object({ skill: Slug.optional(), folder: Slug.optional() })
  .refine((s) => (s.skill === undefined) !== (s.folder === undefined), {
    message: 'give exactly one of skill or folder',
    path: ['skill'],
  });
export type SubscriptionRequest = z.infer<typeof SubscriptionRequest>;

/** `PUT /api/skill-set/hidden/{slug}` */
export const SetHiddenSkillRequest = z.object({ hidden: z.boolean() });
export type SetHiddenSkillRequest = z.infer<typeof SetHiddenSkillRequest>;

/** `PUT /api/baselines/{slug}` */
export const SetBaselineRequest = z.object({ access: AccessInput, mode: BaselineMode });
export type SetBaselineRequest = z.infer<typeof SetBaselineRequest>;

/** `POST /api/baselines/{slug}/check` */
export const CheckBaselineRequest = z.object({ access: AccessInput });
export type CheckBaselineRequest = z.infer<typeof CheckBaselineRequest>;

const DEFAULT_ARTIFACTS_LIMIT = 100;
export const MAX_ARTIFACTS_LIMIT = 500;

/**
 * `GET /api/artifacts/{kind}?status=&folder=&q=&limit=&cursor=`. `cursor` is the `nextCursor` of the
 * previous page, opaque; the filters are sent again with it. A non-blank `q` searches: at most 50
 * hits, whatever the limit, and no `cursor`.
 */
export const ListArtifactsQuery = z.object({
  status: z.enum(['active', 'archived', 'all']).default('active'),
  folder: Slug.optional(),
  q: z.string().max(500).optional(),
  limit: z.coerce.number().int().min(1).max(MAX_ARTIFACTS_LIMIT).default(DEFAULT_ARTIFACTS_LIMIT),
  cursor: z.string().min(1).optional(),
});
export type ListArtifactsQuery = z.infer<typeof ListArtifactsQuery>;

/**
 * `GET /api/artifacts/{kind}/{slug}/diff?from=&to=&id=`; `from=0` is the empty version. `to=rejected`
 * is the caller's `rejected` version of the artifact and needs its `id`: when it is another one by
 * now, or not theirs, the answer is 404.
 */
export const DiffQuery = z
  .object({
    from: z.coerce.number().int().min(0).max(MAX_VERSION),
    to: z.union([z.enum(['pending', 'rejected']), z.coerce.number().int().min(1).max(MAX_VERSION)]),
    id: z.string().optional(),
  })
  .refine((q) => q.to !== 'rejected' || !!q.id, { message: 'is required', path: ['id'] });
export type DiffQuery = z.infer<typeof DiffQuery>;

/**
 * Text fields of the `POST /api/artifacts/{kind}` multipart body; every file part's field name is
 * its path. An imported artifact carries its source: `sourceHost`, `sourceRepo`, `sourcePath` (may
 * be `''` at the repository root) and `sourceCommit` all together, `sourceRef` only with them.
 */
export const CreateArtifactFields = z
  .object({
    slug: Slug,
    folder: Slug.optional(),
    message: message.optional(),
    sourceHost: z.string().optional(),
    /** `<owner>/<repo>` on the host. */
    sourceRepo: z
      .string()
      .max(200)
      .regex(/^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/)
      .optional(),
    sourcePath: z.string().optional(),
    sourceRef: z.string().min(1).max(255).optional(),
    sourceCommit: sourceCommit.optional(),
  })
  .refine(
    (f) => {
      const set = [f.sourceHost, f.sourceRepo, f.sourcePath, f.sourceCommit].filter(
        (v) => v !== undefined,
      ).length;
      if (set === 0) return f.sourceRef === undefined;
      return set === 4;
    },
    { message: 'source fields must be given all together', path: ['sourceRepo'] },
  );
export type CreateArtifactFields = z.infer<typeof CreateArtifactFields>;

/**
 * Text fields of the `PUT /api/artifacts/{kind}/{slug}` multipart body. The new version is the file
 * parts plus the base version's files named in `keep` (a JSON array of paths). `baseVersion` is the
 * current published number the change was made on: 0 while nothing is published (a first version
 * resubmitted while pending, or after it was rejected).
 */
export const PublishVersionFields = z.object({
  baseVersion: z.coerce.number().int().min(0).max(MAX_VERSION),
  message: message.optional(),
  keep: z.string().default('[]'),
  /** The upstream commit this version was taken from; only for an imported artifact. */
  sourceCommit: sourceCommit.optional(),
});
export type PublishVersionFields = z.infer<typeof PublishVersionFields>;
