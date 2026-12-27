// The API answers of the pages in the screenshot checks. The specs in e2e/visual send them, so
// every date is fixed and nothing here depends on the day of the run.
import {
  SYNC_NEEDS_CONNECTION,
  type AuditEntry,
  type CallsSummary,
  type CatalogServer,
  type CatalogTool,
  type ConnectionSummary,
  type CreateTokenResponse,
  type ExpiringServiceTokens,
  type FailingServers,
  type MeResponse,
  type OAuthGrantSummary,
  type ReviewItem,
  type ServerView,
  type TokenSummary,
  type UsageResponse,
  type UserSummary,
} from '@mcp/contracts';
import {
  artifactSummary,
  auditEntry,
  folderView,
  reviewItem,
  serverView,
  skillSetEntry,
  userSummary,
} from '../test/fixtures.ts';

const UPDATED = '2026-12-25T18:12:00Z';
const TRIED = '2026-12-23T21:40:00Z';

const header = { header: 'Authorization', template: 'Bearer {secret}' };
const NO_SIGN_IN: ServerView['auth'] = { kind: 'none' };
const SHARED_KEY: ServerView['auth'] = { kind: 'shared_secret', ...header };
const OWN_TOKEN: ServerView['auth'] = { kind: 'pat_user', ...header };
const OWN_ACCOUNT: ServerView['auth'] = {
  kind: 'oauth_user',
  oauth: {
    authorizeUrl: 'https://id.example.com/authorize',
    tokenUrl: 'https://id.example.com/token',
    clientId: 'gateway',
    scopes: [],
  },
  ...header,
};

const groups = (...names: string[]) => ({ kind: 'groups' as const, groups: names });
const PEOPLE = ['00000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000002'];

type Rest = Partial<ServerView>;

function working(name: string, auth: ServerView['auth'], toolCount: number, rest: Rest = {}) {
  const slug = name.toLowerCase().replaceAll(/[^a-z0-9]+/g, '-');
  return serverView({
    slug,
    name,
    description: '',
    url: `https://mcp-${slug}.example.com/mcp`,
    auth,
    toolCount,
    lastSyncAt: UPDATED,
    ...rest,
  });
}

/**
 * Two pages of servers. The first one has every state, every sign-in and what is hard to fit: a
 * name of 60 characters, 30 groups and an address without a host.
 */
export const SERVERS: ServerView[] = [
  working('GitLab', OWN_ACCOUNT, 48, { access: groups('developers') }),
  working('Jira', OWN_TOKEN, 5),
  working('Grafana', SHARED_KEY, 14, {
    access: { ...groups('developers', 'local:oncall'), users: PEOPLE },
  }),
  working('ClickHouse', SHARED_KEY, 3, { access: groups('analytics'), status: 'disabled' }),
  working('Confluence', OWN_ACCOUNT, 4, {
    lastSyncAt: TRIED,
    lastSyncError: 'Upstream did not respond in time',
  }),
  working('Sentry', OWN_ACCOUNT, 3, {
    access: groups('developers'),
    lastSyncAt: TRIED,
    lastSyncError: SYNC_NEEDS_CONNECTION,
  }),
  working('DeepWiki', NO_SIGN_IN, 0, { lastSyncAt: null }),
  working('Customer support knowledge base and ticket search for a team', OWN_TOKEN, 1204, {
    url: 'https://knowledge-base.support.internal.example.com:8443/mcp',
    access: { ...groups(), users: PEOPLE.slice(0, 1) },
  }),
  working('Data warehouse', SHARED_KEY, 27, {
    access: groups(
      ...Array.from({ length: 30 }, (_, i) => `team-${String(i + 1).padStart(2, '0')}`),
    ),
  }),
  working('Old wiki', NO_SIGN_IN, 0, {
    url: 'oops',
    lastSyncAt: TRIED,
    lastSyncError: 'Could not reach the upstream',
  }),
  working('Notion', OWN_ACCOUNT, 19),
  working('Slack', OWN_ACCOUNT, 11),
  working('Figma', OWN_TOKEN, 6, { access: groups('design') }),
  working('Linear', OWN_ACCOUNT, 22, { access: groups('developers', 'design') }),
  working('PagerDuty', SHARED_KEY, 9, { access: groups('local:oncall') }),
  working('Kubernetes', SHARED_KEY, 31, { access: groups('platform') }),
  working('Terraform', OWN_TOKEN, 8, { access: groups('platform') }),
  working('Postgres', SHARED_KEY, 7, { access: groups('analytics', 'developers') }),
  working('Context7', NO_SIGN_IN, 2),
  working('Time', NO_SIGN_IN, 2),
  working('Stripe', OWN_TOKEN, 26, { access: groups('finance') }),
  working('HubSpot', OWN_ACCOUNT, 17, { access: groups('sales') }),
  working('Zendesk', OWN_ACCOUNT, 13, { access: groups('support') }),
  working('Miro', OWN_ACCOUNT, 10),
];

const mcpUrl = 'https://agents.example.com/mcp';
export const ADMIN: MeResponse = {
  userId: 'u1',
  name: 'Anna Petrova',
  role: 'admin',
  groups: ['mcp-admins'],
  mcpUrl,
};
export const MEMBER: MeResponse = {
  userId: 'u2',
  name: 'Daniel Okafor',
  role: 'member',
  groups: ['developers'],
  mcpUrl,
};

/** Services of a person, `waiting` of them with an expired sign-in. */
export const connections = (waiting: number): ConnectionSummary[] =>
  Array.from({ length: waiting + 1 }, (_, i) => ({
    server: `service-${i}`,
    name: `Service ${i}`,
    authKind: 'oauth_user',
    status: i < waiting ? 'expired' : 'ready',
  }));

export const reviews = (count: number): ReviewItem[] =>
  Array.from({ length: count }, (_, i) =>
    reviewItem({
      artifact: artifactSummary({
        slug: `skill-${i}`,
        name: i === 0 ? 'deploy-docker' : `skill-${i}`,
        hasPending: true,
      }),
    }),
  );

const PLATFORM = { slug: 'platform', name: 'Platform' };
/** Folders the person may publish to and does not review. */
export const FOLDERS = [folderView(), folderView({ ...PLATFORM, description: 'Infrastructure' })];

const skill = (name: string, description: string, version: number, rest = {}) =>
  artifactSummary({ slug: name, name, description, version, ...rest });
export const SKILLS = [
  skill('deploy-docker', 'Builds an image, rolls it out and checks that it answers', 4),
  skill('incident-report', 'Writes a report of an incident from the logs and the chat', 2),
  skill('postgres-migrations', 'Plans a migration that the previous version survives', 7, {
    folder: PLATFORM,
  }),
  skill('release-notes', 'Turns the merged changes into notes for the people who upgrade', 1),
];

const READS = { readOnlyHint: true };
const DELETES = { destructiveHint: true };

/** What a tool may do (nothing said without `annotations`) after its name and description. */
type ToolRow = [name: string, description: string, annotations?: CatalogTool['annotations']];

const service = (
  slug: string,
  name: string,
  description: string,
  tools: ToolRow[],
): CatalogServer => ({
  slug,
  name,
  description,
  tools: tools.map(([tool, text, annotations = {}]) => ({
    ref: `${slug}.${tool}`,
    title: null,
    description: text,
    annotations,
  })),
});

const KNOWLEDGE_BASE = 'Customer support knowledge base and ticket search for a team';

/**
 * Two pages of services. The first one has every state with every sign-in, a service without tools,
 * one whose tools need pages, and names and descriptions that are hard to fit.
 */
export const SERVICES: CatalogServer[] = [
  service('gitlab', 'GitLab', 'Repositories, merge requests and pipelines', [
    ['list_merge_requests', 'List merge requests of a project', READS],
    ['get_merge_request_diff', 'Get the changes of a merge request', READS],
    ['create_merge_request', 'Open a merge request'],
    ['merge_merge_request', 'Merge an approved merge request', DELETES],
    ['list_pipelines', 'List pipelines of a project', READS],
    ['retry_pipeline', 'Run the failed jobs of a pipeline again'],
    [
      'search_repository_files_by_content_and_path_across_all_projects',
      'Search the files of every project you can read, by their content and by their path. Returns at most 100 files with the lines around each match; narrow the search with a group or a branch when there are more.',
      READS,
    ],
    ['delete_branch', 'Delete a branch that is not protected', DELETES],
    ['whoami', '', READS],
    ['create_issue', 'Create an issue in a project'],
    ...Array.from({ length: 14 }, (_, i): ToolRow => [
      `get_report_${i + 1}`,
      'Get a report of a project',
      READS,
    ]),
  ]),
  service('jira', 'Jira', 'Issues, sprints and boards', [
    ['search_issues', 'Find issues with a JQL query', READS],
    ['get_issue', 'Get an issue with its comments', READS],
    ['create_issue', 'Create an issue in a project'],
    ['transition_issue', 'Move an issue to another status'],
    ['delete_issue', 'Delete an issue for good', DELETES],
  ]),
  service('confluence', 'Confluence', 'Team knowledge base', [
    ['search_pages', 'Find pages by text', READS],
    ['get_page', 'Get the content of a page in Markdown', READS],
    ['create_page', 'Create a page in a space'],
    ['delete_page', 'Move a page to the trash', DELETES],
  ]),
  service('grafana', 'Grafana', 'Dashboards, metrics and alerts', [
    ['query_metrics', 'Run a PromQL query over a time range', READS],
    ['list_alerts', 'List alerts that are firing now', READS],
    ['silence_alert', 'Silence an alert for a period'],
  ]),
  service('figma', 'Figma', 'Design files', [['get_file', 'Get a design file', READS]]),
  service('linear', 'Linear', 'Product planning', [
    ['list_issues', 'List issues of a team', READS],
    ['update_issue', 'Change an issue'],
  ]),
  service(
    'customer-support-knowledge-base-and-ticket-search',
    KNOWLEDGE_BASE,
    'Articles for customers, answers of the support team and the history of every ticket since 2019, from https://knowledge-base.support.internal.example.com:8443/articles. Ask the support team to open a section to you before your agents search in it.',
    Array.from({ length: 1204 }, (_, i): ToolRow => [`section_${i + 1}`, 'Search', READS]),
  ),
  service('deepwiki', 'DeepWiki', '', []),
  service('sentry', 'Sentry', 'Errors and performance of our apps', [
    ['search_errors', 'Find errors by text, project or release', READS],
    ['get_issue_details', 'Get an error with its stack trace', READS],
    ['resolve_issue', 'Mark an error as resolved'],
  ]),
  service('clickhouse', 'ClickHouse', 'Analytics warehouse, read-only', [
    ['list_tables', 'List tables of a database with row counts', READS],
    ['run_select_query', 'Run a SELECT query and return the rows', READS],
  ]),
  service('notion', 'Notion', 'Product notes', [['search', 'Find pages by text', READS]]),
  service('slack', 'Slack', 'Channels and messages', [['post_message', 'Post a message']]),
];

const signIn = (
  server: string,
  name: string,
  authKind: ConnectionSummary['authKind'],
  status: ConnectionSummary['status'],
): ConnectionSummary => ({ server, name, authKind, status });

/** The person's own sign-ins; the services that are not here need none. */
export const SIGN_INS: ConnectionSummary[] = [
  signIn('gitlab', 'GitLab', 'oauth_user', 'ready'),
  signIn('jira', 'Jira', 'pat_user', 'missing'),
  signIn('confluence', 'Confluence', 'oauth_user', 'expired'),
  signIn('figma', 'Figma', 'pat_user', 'ready'),
  signIn('linear', 'Linear', 'pat_user', 'expired'),
  signIn(
    'customer-support-knowledge-base-and-ticket-search',
    KNOWLEDGE_BASE,
    'oauth_user',
    'missing',
  ),
  signIn('sentry', 'Sentry', 'oauth_user', 'missing'),
  signIn('notion', 'Notion', 'oauth_user', 'ready'),
];

/** One sign-in has expired, two services were never connected. */
const forHome = (slug: string) => slug !== 'linear' && slug !== 'sentry';
export const HOME_SERVICES = [
  ...SERVICES.filter(({ slug }) => forHome(slug) && slug !== 'slack'),
  // It has a tool that only reads here, so there is something to ask about it.
  service('slack', 'Slack', 'Channels and messages', [
    ['list_channels', 'List the channels you are in', READS],
    ['post_message', 'Post a message'],
  ]),
];
export const HOME_SIGN_INS = SIGN_INS.filter(({ server }) => forHome(server));

const program = (id: string, clientName: string, lastUsedAt: string): OAuthGrantSummary => ({
  id,
  clientName,
  clientUri: null,
  startedAt: '2026-12-01T10:00:00Z',
  lastUsedAt,
});
/** Agents that signed in through the browser. */
export const GRANTS = [
  program('g1', 'Claude Code', '2026-12-25T17:40:00Z'),
  program('g2', 'Cursor', '2026-12-24T09:05:00Z'),
];

export const token = (name: string, rest: Partial<TokenSummary> = {}): TokenSummary => ({
  id: `token-${name}`,
  name,
  prefix: 'sk_example',
  createdAt: '2026-12-10T10:00:00Z',
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: '2027-03-10T10:00:00Z',
  ...rest,
});
/** One was used, one was not yet, and one expires soon. */
export const TOKENS = [
  token('nightly-reports', { expiresAt: '2027-01-04T10:00:00Z' }),
  token('build-server', { lastUsedAt: '2026-12-24T21:15:00Z' }),
  token('laptop'),
];

/** The skills that the agents of the person get. */
export const SKILL_SET = SKILLS.map(({ slug, name, description, version, folder }, i) =>
  skillSetEntry({ slug, name, description, version: version ?? 1, folder, required: i === 0 }),
);

export const manySkills = (count: number) =>
  Array.from({ length: count }, (_, i) =>
    skillSetEntry({ slug: `skill-${i}`, name: `skill-${i}`, description: 'What it is for' }),
  );

/** Folders of a person who reviews in one of them. */
export const REVIEWED_FOLDERS = [folderView({ canReview: true }), ...FOLDERS.slice(1)];

const DAYS = ['19', '20', '21', '22', '23', '24', '25'].map((day) => `2026-12-${day}`);
const week = (
  calls: number[],
  failed: number[],
  servers: UsageResponse['servers'],
): UsageResponse => ({
  hasCalls: true,
  days: DAYS.map((day, i) => ({ day, calls: calls[i] ?? 0, failed: failed[i] ?? 0 })),
  servers,
});
const used = (
  server: string,
  calls: number,
  failed = 0,
  noSignIn = 0,
): UsageResponse['servers'][number] => ({
  server,
  calls,
  failed,
  signIn: noSignIn,
  timeout: failed - noSignIn,
});
/** A day without calls, more services than are listed, a long name, and a service that is not open to the person. */
export const USAGE: UsageResponse = week(
  [6, 0, 214, 268, 241, 187, 96],
  [0, 0, 4, 9, 3, 14, 2],
  [
    used('gitlab', 491, 3),
    used('grafana', 163, 5),
    used('clickhouse', 121, 2),
    used('hidden', 111),
    used('confluence', 38, 21, 21),
    used('figma', 23),
    used('notion', 22, 1),
    used('customer-support-knowledge-base-and-ticket-search', 43),
  ],
);
/** The same week when nothing failed. */
export const USAGE_WITHOUT_FAILURES: UsageResponse = week(
  USAGE.days.map(({ calls }) => calls),
  [],
  USAGE.servers.map(({ server, calls }) => used(server, calls)),
);
export const NO_CALLS = week([], [], []);
/** Nothing in the log at all: a newcomer. */
export const NEVER_CALLED: UsageResponse = { ...NO_CALLS, hasCalls: false };
export const FIRST_CALL = week([0, 0, 0, 0, 0, 0, 1], [], [used('gitlab', 1)]);
export const FIRST_CALL_FAILED = week(
  [0, 0, 0, 0, 0, 0, 1],
  [0, 0, 0, 0, 0, 0, 1],
  [used('jira', 1, 1, 1)],
);

/** A new token, once. Not a real one, and as long as a real one is. */
export const NEW_TOKEN: CreateTokenResponse = {
  id: 'token-laptop',
  prefix: 'sk_example',
  expiresAt: '2027-03-25T18:16:00Z',
  token: 'sk_example-only-this-is-not-a-real-token-000000',
};

export const SERVICE_ACCOUNT: UserSummary = {
  id: '00000000-0000-4000-8000-000000000009',
  sub: 'svc-nightly-reports',
  name: 'Nightly reports',
  email: null,
  role: 'member',
  groups: ['analytics'],
  kind: 'service',
  disabled: false,
  createdAt: '2026-12-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
};

/** What Overview asks for. The servers are `SERVERS`: four of them have a problem of their own. */
export const FAILING: FailingServers = [
  { server: 'data-warehouse', calls: 25, failed: 18, reason: 'transport_error' },
];
export const EXPIRING: ExpiringServiceTokens = [
  {
    tokenId: 'st1',
    userId: 'deploy-bot',
    userName: 'deploy-bot',
    name: 'deploy',
    expiresAt: '2026-12-31T20:00:00Z',
    lastUsedAt: '2026-12-25T10:00:00Z',
  },
  {
    tokenId: 'st2',
    userId: SERVICE_ACCOUNT.id,
    userName: SERVICE_ACCOUNT.name,
    name: 'reports',
    expiresAt: '2026-12-20T10:00:00Z',
    lastUsedAt: '2026-12-20T09:58:00Z',
  },
];
/** The servers of a gateway in which nothing is wrong. */
export const WORKING_SERVERS = SERVERS.map(({ name, auth, toolCount, url, access }) =>
  working(name, auth, toolCount || 3, { url, access }),
);

/** The people who call the most, then others: 39 people and 5 service accounts, and one who was suspended. */
export const USERS: UserSummary[] = [
  userSummary({ id: 'deploy-bot', name: 'deploy-bot', kind: 'service' }),
  SERVICE_ACCOUNT,
  ...['ci-bot', 'triage-bot', 'docs-bot'].map((id) =>
    userSummary({ id, name: id, kind: 'service' }),
  ),
  userSummary({ id: ADMIN.userId, name: ADMIN.name, role: 'admin' }),
  userSummary({ id: 'maximiliana', name: 'Maximiliana Konstantinopolskaya-Featherstonehaugh' }),
  ...Array.from({ length: 37 }, (_, i) => userSummary({ id: `p${i}`, name: `Person ${i + 1}` })),
  userSummary({
    id: 'viktor',
    name: 'Viktor Lindqvist',
    accessSuspendedAt: '2026-12-24T16:20:00Z',
  }),
];

const calledBy = (userId: string, calls: number) => ({ userId, calls, failed: 0 });
const calledServer = (server: string, calls: number, failed = 0) => ({ server, calls, failed });
export const CALLS_SUMMARY: CallsSummary = {
  days: [137, 68, 1436, 1572, 1367, 1436, 820].map((calls, i) => ({
    day: DAYS[i]!,
    calls,
    failed: [3, 1, 32, 34, 30, 31, 19][i]!,
  })),
  outcomes: [
    { outcome: 'denied:expired', calls: 57 },
    { outcome: 'transport_error', calls: 36 },
    { outcome: 'timeout', calls: 23 },
    { outcome: 'upstream_error', calls: 18 },
    { outcome: 'denied:invalid_arguments', calls: 12 },
    { outcome: 'denied:quota', calls: 3 },
    { outcome: 'denied:not_found', calls: 1 },
  ],
  servers: [
    calledServer('gitlab', 2480, 18),
    calledServer('jira', 1720, 28),
    calledServer('customer-support-knowledge-base-and-ticket-search-for-a-team', 824, 4),
    calledServer('grafana', 610, 6),
    calledServer('confluence', 192, 62),
    calledServer('old-tracker', 130),
    calledServer('clickhouse', 124, 2),
    calledServer('figma', 90),
    ...['linear', 'slack', 'kubernetes', 'postgres'].map((slug) => calledServer(slug, 88)),
    calledServer('hubspot', 80, 3),
    calledServer('notion', 80, 1),
    calledServer('data-warehouse', 60, 26),
    calledServer('pagerduty', 54),
    calledServer('zendesk', 40),
  ],
  callers: [
    calledBy('ci-bot', 1480),
    calledBy('maximiliana', 1310),
    calledBy(ADMIN.userId, 1012),
    calledBy('triage-bot', 604),
    calledBy('removed', 488),
    calledBy('deploy-bot', 214),
    ...Array.from({ length: 21 }, (_, i) => calledBy(`p${i}`, 90 - i)),
    calledBy(SERVICE_ACCOUNT.id, 48),
  ],
};
const CALM_FAILURES: Partial<Record<string, number>> = {
  gitlab: 9,
  jira: 16,
  grafana: 3,
  confluence: 29,
};
/** The same week without a server that fails: what is left are sign-ins that expired and the like. */
export const CALM_SUMMARY: CallsSummary = {
  ...CALLS_SUMMARY,
  days: CALLS_SUMMARY.days.map((day, i) => ({ ...day, failed: [3, 1, 12, 14, 11, 10, 6][i]! })),
  outcomes: [
    { outcome: 'denied:expired', calls: 31 },
    { outcome: 'upstream_error', calls: 14 },
    { outcome: 'timeout', calls: 9 },
    { outcome: 'denied:invalid_arguments', calls: 3 },
  ],
  servers: CALLS_SUMMARY.servers.map(({ server, calls }) =>
    calledServer(server, calls, CALM_FAILURES[server]),
  ),
};
export const NOBODY_CALLED: CallsSummary = {
  days: NO_CALLS.days,
  outcomes: [],
  servers: [],
  callers: [],
};

export const CHANGES: AuditEntry[] = [
  auditEntry({
    id: '95',
    at: '2026-12-25T09:02:00Z',
    action: 'tool.access',
    target: 'jira.search_issues',
    meta: { from: null, to: { kind: 'groups', groups: ['developers'] } },
  }),
  auditEntry({
    id: '94',
    at: '2026-12-25T08:31:00Z',
    actorId: null,
    action: 'server.sync',
    target: 'gitlab',
    meta: { added: 2, changed: 1, removed: 0 },
    via: 'scheduler',
  }),
  auditEntry({
    id: '93',
    at: '2026-12-24T17:44:00Z',
    action: 'user.service_account_create',
    target: 'docs-bot',
  }),
  auditEntry({
    id: '92',
    at: '2026-12-24T16:20:00Z',
    actorId: null,
    action: 'auth.access_suspended',
    target: 'viktor',
    meta: { reason: 'scim' },
    via: 'scim',
  }),
  auditEntry({
    id: '91',
    at: '2026-12-23T12:08:00Z',
    action: 'artifact.approve',
    target: 'skill/postgres-migrations',
    meta: { version: 7 },
  }),
];

/** A gateway on its first day: two servers, a few people, and no agent has called anything. */
export const FIRST_SERVERS = [
  working('GitLab', OWN_ACCOUNT, 48),
  working('Grafana', SHARED_KEY, 14),
];
export const FIRST_USERS: UserSummary[] = [
  userSummary({ id: ADMIN.userId, name: ADMIN.name, role: 'admin' }),
  userSummary({ id: MEMBER.userId, name: MEMBER.name }),
  userSummary({ id: 'viktor', name: 'Viktor Lindqvist' }),
];
export const FIRST_CHANGES: AuditEntry[] = [
  auditEntry({
    id: '5',
    at: '2026-12-25T17:52:00Z',
    actorId: 'viktor',
    action: 'user.create',
    target: 'viktor',
    meta: { sub: 'viktor', via: 'oidc' },
  }),
  auditEntry({
    id: '4',
    at: '2026-12-25T17:30:00Z',
    action: 'server.sync',
    target: 'grafana',
    meta: { added: 14, changed: 0, removed: 0 },
  }),
  auditEntry({
    id: '3',
    at: '2026-12-25T17:29:00Z',
    target: 'grafana',
    meta: { auth: 'shared_secret' },
  }),
  auditEntry({
    id: '2',
    at: '2026-12-25T17:11:00Z',
    action: 'server.sync',
    target: 'gitlab',
    meta: { added: 48, changed: 0, removed: 0 },
  }),
  auditEntry({
    id: '1',
    at: '2026-12-25T17:08:00Z',
    target: 'gitlab',
    meta: { auth: 'oauth_user' },
  }),
];
