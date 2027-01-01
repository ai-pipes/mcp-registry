import type {
  AdminTool,
  ArtifactAccess,
  ArtifactSummary,
  ArtifactView,
  AuditEntry,
  Baseline,
  FolderView,
  RejectedVersion,
  ReviewItem,
  ServerView,
  SkillSetEntry,
  UserSummary,
  VersionView,
} from '@mcp/contracts';

/** A `ServerView` as the admin REST returns it; tests override what they care about. */
export function serverView(overrides: Partial<ServerView> = {}): ServerView {
  return {
    slug: 'gitea',
    name: 'Gitea',
    description: 'Git hosting',
    url: 'https://gitea.example.com/mcp',
    auth: { kind: 'none' },
    secretSet: false,
    access: { kind: 'all' },
    timeoutMs: 120_000,
    dailyLimit: null,
    status: 'active',
    lastSyncAt: null,
    lastSyncError: null,
    toolCount: 0,
    ...overrides,
  };
}

/** A tool of `serverView` that says nothing of what it does. */
export function adminTool(name: string, overrides: Partial<AdminTool> = {}): AdminTool {
  return {
    ref: `gitea.${name}`,
    name,
    title: null,
    description: `Does ${name}`,
    annotations: {},
    inputSchema: {},
    outputSchema: null,
    hidden: false,
    ...overrides,
  };
}

const VERSION_ID = '00000000-0000-4000-8000-000000000001';
const SHA = 'a'.repeat(64);
const general = { slug: 'general', name: 'General' };

/** A published version 1 of `deploy-docker` by Anna (`u1`) with `SKILL.md` and `scripts/run.sh`. */
export function versionView(overrides: Partial<VersionView> = {}): VersionView {
  return {
    id: VERSION_ID,
    number: 1,
    state: 'published',
    baseVersion: 0,
    name: 'deploy-docker',
    description: 'Deploy with Docker',
    fields: {},
    files: [
      { path: 'SKILL.md', size: 120, binary: false, sha256: SHA },
      { path: 'scripts/run.sh', size: 20, binary: false, sha256: SHA },
    ],
    authorId: 'u1',
    authorName: 'Anna',
    message: null,
    restoredFrom: null,
    sourceCommit: null,
    createdAt: '2026-12-01T10:00:00Z',
    publishedAt: '2026-12-01T10:00:00Z',
    reviewerId: null,
    reviewNote: null,
    ...overrides,
  };
}

/** A version of `deploy-docker` made from version 1, which Maria rejected with a note. */
export function rejectedVersion(overrides: Partial<RejectedVersion> = {}): RejectedVersion {
  return {
    ...versionView({
      id: '00000000-0000-4000-8000-0000000000f1',
      number: null,
      state: 'rejected',
      baseVersion: 1,
      publishedAt: null,
      reviewerId: 'u8',
      reviewNote: 'Say which browsers we test.',
    }),
    reviewerName: 'Maria',
    rejectedAt: '2026-12-03T10:00:00Z',
    ...overrides,
  };
}

export function artifactSummary(overrides: Partial<ArtifactSummary> = {}): ArtifactSummary {
  return {
    kind: 'skill',
    slug: 'deploy-docker',
    name: 'deploy-docker',
    description: 'Deploy with Docker',
    status: 'active',
    folder: general,
    version: 1,
    hasPending: false,
    updatedAt: '2026-12-01T10:00:00Z',
    ...overrides,
  };
}

export function artifactView(overrides: Partial<ArtifactView> = {}): ArtifactView {
  return {
    ...artifactSummary(),
    current: versionView(),
    pending: null,
    entry: { path: 'SKILL.md', content: '# Deploy\n', sha256: SHA },
    source: null,
    ...overrides,
  };
}

/** An active folder the caller can publish to; no review, not a reviewer. */
export function folderView(overrides: Partial<FolderView> = {}): FolderView {
  return {
    ...general,
    description: 'Shared skills',
    status: 'active',
    review: 'none',
    canPublish: true,
    canReview: false,
    counts: { skill: { active: 1, archived: 0 }, subagent: { active: 0, archived: 0 } },
    ...overrides,
  };
}

/** A pending version 2 of `deploy-docker` waiting for review. */
export function reviewItem(overrides: Partial<ReviewItem> = {}): ReviewItem {
  return {
    artifact: artifactSummary({ hasPending: true }),
    pending: versionView({
      id: '00000000-0000-4000-8000-000000000002',
      number: null,
      state: 'pending',
      baseVersion: 1,
      publishedAt: null,
    }),
    ...overrides,
  };
}

export function skillSetEntry(overrides: Partial<SkillSetEntry> = {}): SkillSetEntry {
  return {
    slug: 'deploy-docker',
    folder: general,
    name: 'deploy-docker',
    description: 'Deploy with Docker',
    version: 1,
    required: false,
    ...overrides,
  };
}

export function baseline(overrides: Partial<Baseline> = {}): Baseline {
  return {
    skill: 'deploy-docker',
    folder: 'general',
    access: { kind: 'all' },
    mode: 'default',
    ...overrides,
  };
}

/** Who sees `deploy-docker` in `general` without a policy of its own: everyone. */
export function artifactAccess(overrides: Partial<ArtifactAccess> = {}): ArtifactAccess {
  return {
    status: 'active',
    published: true,
    folder: {
      ...general,
      status: 'active',
      policy: { visibility: { kind: 'all' }, publishers: { kind: 'all' }, review: 'none' },
      ownPolicy: false,
    },
    baseline: null,
    people: [],
    ...overrides,
  };
}

/** A person who may use the gateway. */
export function userSummary(overrides: Partial<UserSummary> = {}): UserSummary {
  return {
    id: 'u1',
    sub: 'anna',
    name: 'Anna',
    email: null,
    role: 'member',
    groups: [],
    kind: 'person',
    disabled: false,
    createdAt: '2026-12-01T10:00:00Z',
    lastLoginAt: null,
    accessSuspendedAt: null,
    ...overrides,
  };
}

/** A record of the audit log that an administrator (`u1`) caused in the web UI. */
export function auditEntry(overrides: Partial<AuditEntry> = {}): AuditEntry {
  return {
    id: '1',
    at: '2026-12-01T10:00:00Z',
    actorId: 'u1',
    action: 'server.create',
    target: null,
    meta: {},
    ip: null,
    requestId: null,
    via: 'session',
    ...overrides,
  };
}
