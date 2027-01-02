// The served UI under the served, strict CSP (see apps/web/CLAUDE.md, CSP): no violations in a real browser, and
// no <style> element at all (a dependency that starts inserting one fails here). Toasts are
// covered by Toaster.test.tsx.
import { expect, test, type Page } from '@playwright/test';

type Violation = { directive: string; blockedURI: string; sourceFile: string };

declare global {
  interface Window {
    cspViolations: Violation[];
  }
}

test('the UI loads without CSP violations', async ({ page }) => {
  const cspMessages: string[] = [];
  page.on('console', (m) => {
    if (/Content Security Policy/i.test(m.text())) cspMessages.push(m.text());
  });
  await page.addInitScript(() => {
    window.cspViolations = [];
    document.addEventListener('securitypolicyviolation', (e) =>
      window.cspViolations.push({
        directive: e.effectiveDirective,
        blockedURI: e.blockedURI,
        sourceFile: e.sourceFile,
      }),
    );
  });

  const res = await page.goto('/');
  expect(res?.headers()['content-security-policy']).toBe(
    "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
      "base-uri 'none'; object-src 'none'; form-action 'self'; frame-ancestors 'none'",
  );
  await expect(page.locator('#root')).not.toBeEmpty();
  expect(await page.evaluate(() => document.querySelectorAll('style').length)).toBe(0);
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
  expect(cspMessages).toEqual([]);
});

// Every page of the signed-in UI under the same CSP. The API is stubbed in the browser
// (`page.route`), so this needs no login; the HTML, scripts and CSS are the served ones.
const server = {
  slug: 'gitea',
  name: 'Gitea',
  description: 'Git hosting',
  url: 'https://gitea.example.com/mcp',
  auth: {
    kind: 'oauth_user',
    header: 'Authorization',
    template: 'Bearer {secret}',
    oauth: {
      authorizeUrl: 'https://gitea.example.com/login/oauth/authorize',
      tokenUrl: 'https://gitea.example.com/login/oauth/access_token',
      clientId: 'cid',
      scopes: ['read'],
      extraAuthorizeParams: { access_type: 'offline' },
    },
  },
  secretSet: true,
  access: { kind: 'all' },
  timeoutMs: 120000,
  dailyLimit: null,
  status: 'active',
  lastSyncAt: '2026-10-30T10:00:00Z',
  lastSyncError: 'OAuth provider unavailable',
  toolCount: 1,
};
/** What a person or a service account can use. */
const usableServers = [
  {
    slug: 'gitea',
    name: 'Gitea',
    status: 'active',
    access: { kind: 'all' },
    allowed: true,
    reasons: [{ kind: 'everyone' }],
    tools: 1,
    toolCount: 1,
  },
];
const tool = {
  ref: 'gitea.create_issue',
  name: 'create_issue',
  title: null,
  description: 'Create an issue',
  annotations: { destructiveHint: true },
  inputSchema: {},
  outputSchema: null,
  hidden: false,
};
const SHA = 'a'.repeat(64);
const general = { slug: 'general', name: 'General' };
const version = {
  id: '00000000-0000-4000-8000-000000000001',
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
  message: 'First version',
  restoredFrom: null,
  sourceCommit: null,
  createdAt: '2026-12-01T10:00:00Z',
  publishedAt: '2026-12-01T10:00:00Z',
  reviewerId: null,
  reviewNote: null,
};
const pending = {
  ...version,
  id: '00000000-0000-4000-8000-000000000002',
  number: null,
  state: 'pending',
  baseVersion: 1,
  authorId: 's1',
  authorName: 'CI Bot',
  message: 'Add the rollback step',
  createdAt: '2026-12-05T09:30:00Z',
  publishedAt: null,
};
/** A new skill of the reader's own, which was rejected. */
const rejectedSkill = {
  kind: 'skill',
  slug: 'run-tests',
  name: 'run-tests',
  description: 'Run the tests',
  status: 'active',
  folder: general,
  version: null,
  hasPending: false,
  updatedAt: '2026-12-05T09:30:00Z',
  current: null,
  pending: null,
  entry: null,
  source: null,
  rejected: {
    ...version,
    id: '00000000-0000-4000-8000-000000000003',
    number: null,
    state: 'rejected',
    name: 'run-tests',
    files: version.files.slice(0, 1),
    publishedAt: null,
    reviewerId: 'u2',
    reviewerName: 'Maria',
    reviewNote: 'Say which tests come first.',
    rejectedAt: '2026-12-05T09:30:00Z',
  },
};
const skillSummary = {
  kind: 'skill',
  slug: 'deploy-docker',
  name: 'deploy-docker',
  description: 'Deploy with Docker',
  status: 'active',
  folder: general,
  version: 1,
  hasPending: true,
  updatedAt: '2026-12-05T09:30:00Z',
};
const skillView = {
  ...skillSummary,
  current: version,
  pending,
  entry: {
    path: 'SKILL.md',
    content: '---\nname: deploy-docker\ndescription: Deploy with Docker\n---\n# Deploy\n',
    sha256: SHA,
  },
  source: null,
};
const subagentMd =
  '---\nname: reviewer\ndescription: Reviews changes\nmodel: inherit\nskills:\n  - deploy-docker\n---\nReview the diff.\n';
const subagentVersion = {
  ...version,
  name: 'reviewer',
  description: 'Reviews changes',
  fields: { tools: null, model: 'inherit', skills: ['deploy-docker'] },
  files: [{ path: 'SUBAGENT.md', size: subagentMd.length, binary: false, sha256: SHA }],
};
const subagentSummary = {
  ...skillSummary,
  kind: 'subagent',
  slug: 'reviewer',
  name: 'reviewer',
  description: 'Reviews changes',
  hasPending: false,
};
const patch = [
  'Index: SKILL.md',
  '===================================================================',
  '--- SKILL.md',
  '+++ SKILL.md',
  '@@ -1,1 +1,2 @@',
  ' # Deploy',
  '+Rollback\u200B',
  '',
].join('\n');
// The effective policy of a folder with its own (admins see both).
const folder = {
  ...general,
  description: 'Shared skills',
  status: 'active',
  review: 'required',
  canPublish: true,
  canReview: true,
  counts: { skill: { active: 1, archived: 0 }, subagent: { active: 1, archived: 0 } },
  policy: {
    visibility: { kind: 'all' },
    publishers: { kind: 'groups', groups: ['local:ops'] },
    review: 'required',
    reviewers: { kind: 'groups', groups: ['mcp-admins'] },
  },
  ownPolicy: true,
};

// Who sees the skill, with a person checked and a baseline that misses a group.
const artifactAccess = {
  status: 'active',
  published: true,
  folder: {
    ...general,
    status: 'active',
    policy: { ...folder.policy, visibility: { kind: 'groups', groups: ['local:ops'] } },
    ownPolicy: true,
  },
  baseline: {
    mode: 'required',
    access: { kind: 'groups', groups: ['backend'] },
    unreached: { everyone: false, groups: ['backend'], people: [] },
  },
  people: [],
  person: {
    id: 's1',
    name: 'CI Bot',
    kind: 'service',
    managed: false,
    lastLoginAt: null,
    sees: true,
    denied: null,
    reasons: [{ kind: 'group', group: 'local:ops' }],
    baseline: null,
  },
};

// A string stub is a file body (text/plain); anything else is JSON.
const stubs: Record<string, unknown> = {
  '/api/auth/me': { userId: 'u1', name: 'Anna', role: 'admin', groups: ['mcp-admins'] },
  '/api/version': { version: '3.1.0' },
  // Home's heading counts a token that expires soon, and the browser has the real date: the token
  // below stays a year ahead of it.
  '/api/oauth/grants': [
    {
      id: 'g1',
      clientName: 'Claude Code',
      clientUri: null,
      startedAt: '2026-10-30T10:00:00Z',
      lastUsedAt: '2026-12-01T10:00:00Z',
    },
  ],
  '/api/catalog': [{ slug: 'gitea', name: 'Gitea', description: 'Git', tools: [tool] }],
  '/api/connections': [
    { server: 'gitea', name: 'Gitea', authKind: 'oauth_user', status: 'missing' },
    { server: 'grafana', name: 'Grafana', authKind: 'pat_user', status: 'ready' },
  ],
  '/api/tokens': [
    {
      id: 't1',
      name: 'laptop',
      prefix: 'sk_abcd',
      createdAt: '2026-10-30T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null,
      expiresAt: new Date(Date.now() + 365 * 24 * 60 * 60 * 1000).toISOString(),
    },
  ],
  // A bar of a day and one of a service, drawn without a style attribute.
  '/api/usage': {
    hasCalls: true,
    days: ['05', '06', '07', '08', '09', '10', '11'].map((day) => ({
      day: `2026-12-${day}`,
      calls: day === '09' ? 3 : 0,
      failed: day === '09' ? 1 : 0,
    })),
    servers: [{ server: 'gitea', calls: 3, failed: 1, signIn: 1, timeout: 0 }],
  },
  '/api/servers': [server],
  // The bars of a day, a reason, a server and a caller; the server is a problem as well.
  '/api/calls/summary': {
    days: ['05', '06', '07', '08', '09', '10', '11'].map((day) => ({
      day: `2026-12-${day}`,
      calls: day === '09' ? 30 : 0,
      failed: day === '09' ? 10 : 0,
    })),
    outcomes: [{ outcome: 'timeout', calls: 10 }],
    servers: [{ server: 'gitea', calls: 30, failed: 10 }],
    callers: [{ userId: 's1', calls: 30, failed: 10 }],
  },
  '/api/calls/failing': [{ server: 'gitea', calls: 30, failed: 10, reason: 'timeout' }],
  '/api/users/expiring-tokens': [],
  '/api/servers/gitea': server,
  '/api/servers/gitea/tools': [tool],
  '/api/users': [
    {
      id: 'u1',
      name: 'Anna',
      email: null,
      role: 'admin',
      groups: [],
      disabled: false,
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'person',
      sub: 'anna',
    },
    {
      id: 's1',
      name: 'CI Bot',
      email: null,
      role: 'member',
      groups: ['ops'],
      disabled: false,
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'service',
      sub: 'svc-ci-bot',
    },
  ],
  '/api/users/u1/tokens': [],
  '/api/users/u1/servers': usableServers,
  '/api/users/s1/tokens': [],
  '/api/users/s1/servers': usableServers,
  '/api/users/s1/connections': [
    { server: 'gitea', name: 'Gitea', authKind: 'oauth_user', status: 'missing' },
  ],
  '/api/groups': [
    {
      id: 'g1',
      name: 'local:ops',
      members: [{ id: 'u1', name: 'Anna', kind: 'person' }],
      createdAt: '2026-12-01T10:00:00Z',
    },
  ],
  '/api/groups/known': ['local:ops', 'mcp-users'],
  '/api/calls': [
    {
      id: '9',
      userId: 'u1',
      tokenId: null,
      server: 'gitea',
      tool: 'create_issue',
      startedAt: '2026-12-09T10:00:00.000Z',
      durationMs: 30012,
      outcome: 'timeout',
    },
  ],
  '/api/audit': [
    {
      id: '7',
      at: '2026-10-30T10:00:00.000Z',
      actorId: 'u1',
      action: 'server.create',
      target: 'gitea',
      meta: {},
      ip: '203.0.113.7',
      requestId: 'req-7f3a',
      via: 'session',
    },
  ],
  '/api/artifacts/skill': { artifacts: [skillSummary] },
  '/api/artifacts/subagent': { artifacts: [subagentSummary] },
  '/api/artifacts/skill/deploy-docker': skillView,
  '/api/artifacts/skill/deploy-docker/history': [version],
  '/api/artifacts/skill/deploy-docker/versions/1': version,
  '/api/artifacts/skill/deploy-docker/diff': [{ path: 'SKILL.md', status: 'modified', patch }],
  '/api/artifacts/skill/deploy-docker/file': '#!/bin/sh\necho deploy\u202E\n',
  '/api/artifacts/skill/deploy-docker/checks': {
    high: 1,
    warnings: 0,
    findings: [
      {
        rule: 'bidi-control',
        severity: 'high',
        path: 'scripts/run.sh',
        line: 2,
        description: 'text direction control (U+202E)',
      },
    ],
  },
  '/api/artifacts/skill/deploy-docker/access': artifactAccess,
  '/api/artifacts/subagent/reviewer/access': { ...artifactAccess, baseline: null },
  '/api/baselines/deploy-docker/check': {
    folder: general,
    unreached: { everyone: true, groups: [], people: [] },
  },
  '/api/artifacts/subagent/reviewer/checks': { high: 0, warnings: 0, findings: [] },
  '/api/artifacts/subagent/reviewer': {
    ...subagentSummary,
    current: subagentVersion,
    pending: null,
    entry: { path: 'SUBAGENT.md', content: subagentMd, sha256: SHA },
    source: null,
  },
  '/api/artifacts/skill/run-tests': rejectedSkill,
  '/api/artifacts/skill/run-tests/diff': [
    { path: 'SKILL.md', status: 'added', patch: '@@ -0,0 +1,1 @@\n+Run every test.\n' },
  ],
  '/api/folders': [folder],
  '/api/reviews': [{ artifact: skillSummary, pending }],
  '/api/skill-set': [
    {
      slug: 'deploy-docker',
      folder: general,
      name: 'deploy-docker',
      description: 'Deploy with Docker',
      version: 1,
      required: true,
    },
  ],
  '/api/skill-set/choices': { skills: [], folders: ['general'], hidden: ['old-skill'] },
  '/api/baselines': [
    { skill: 'deploy-docker', folder: 'general', access: { kind: 'all' }, mode: 'required' },
  ],
};

/** Collects CSP violations (the DOM event) and CSP console messages of the page. */
async function watchCsp(page: Page): Promise<() => Promise<void>> {
  const cspMessages: string[] = [];
  page.on('console', (m) => {
    if (/Content Security Policy/i.test(m.text())) cspMessages.push(m.text());
  });
  await page.addInitScript(() => {
    window.cspViolations = [];
    document.addEventListener('securitypolicyviolation', (e) =>
      window.cspViolations.push({
        directive: e.effectiveDirective,
        blockedURI: e.blockedURI,
        sourceFile: e.sourceFile,
      }),
    );
  });
  return async () => {
    expect(await page.evaluate(() => document.querySelectorAll('style').length)).toBe(0);
    expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
    expect(cspMessages).toEqual([]);
  };
}

/** Answers the API from `stubs` by pathname; anything else is a 404. */
async function stubApi(page: Page): Promise<void> {
  await page.route('**/api/**', async (route) => {
    const body = stubs[new URL(route.request().url()).pathname];
    if (body === undefined) {
      await route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'x' } } });
    } else if (typeof body === 'string') {
      await route.fulfill({ contentType: 'text/plain; charset=utf-8', body });
    } else {
      await route.fulfill({ json: body });
    }
  });
}

// Each page with the section of the menu it belongs to. The artifact pages also name a text their
// stubbed data renders, so a stub the page refuses (a contract mismatch shows an error instead)
// fails here.
const pages: [path: string, section: string, heading: string, shows?: string][] = [
  ['/', 'Home', '2 things need you', 'Because you are not signed in to Gitea.'],
  ['/catalog', 'Tools', 'Tools'],
  ['/tokens', 'My agents', 'My agents', 'Whoever has a token acts'],
  ['/connections', 'Tools', 'Tools'],
  ['/connections?connected=gitea', 'Tools', 'Tools'],
  ['/admin', 'Overview', '1 problem in the gateway', '10 did not work'],
  ['/admin/servers', 'Servers', 'Servers'],
  ['/admin/servers/new', 'Servers', 'Add a server', 'Where is the server?'],
  ['/admin/servers/gitea', 'Servers', 'Gitea', 'The tools could not be updated'],
  ['/admin/servers/gitea?tab=access', 'Servers', 'Gitea', 'Only some groups and people'],
  ['/admin/servers/gitea?tab=settings', 'Servers', 'Gitea', 'More OAuth settings'],
  ['/admin/users', 'People', 'People', 'local:ops'],
  ['/admin/users/u1', 'People', 'Anna', 'Can use 1 of 1'],
  ['/admin/service-accounts', 'People', 'Service accounts', 'None expires soon'],
  ['/admin/service-accounts/s1', 'People', 'CI Bot', 'Can use 1 of 1'],
  ['/admin/groups', 'People', 'Groups', 'Set on service accounts'],
  ['/admin/calls', 'Activity', 'Call log', 'create_issue'],
  ['/admin/audit', 'Activity', 'Audit', 'Added a server'],
  ['/skills', 'Library', 'Skills', 'Deploy with Docker'],
  ['/skills/deploy-docker', 'Library', 'deploy-docker', 'A new version waits for review'],
  ['/skills/deploy-docker?file=scripts%2Frun.sh', 'Library', 'deploy-docker', 'echo deploy'],
  [
    '/skills/deploy-docker/access',
    'Library',
    'deploy-docker',
    'These are the rules of the folder General.',
  ],
  [
    '/skills/deploy-docker/access?user=s1',
    'Library',
    'deploy-docker',
    'Through the group local:ops.',
  ],
  ['/skills/deploy-docker/history', 'Library', 'deploy-docker', 'Tick two versions'],
  [
    '/skills/deploy-docker/diff?from=1&to=pending',
    'Library',
    'What the waiting version changes',
    '1 file changed',
  ],
  ['/skills/new', 'Library', 'New skill', 'It cannot be changed later.'],
  ['/skills/deploy-docker/edit', 'Library', 'Edit deploy-docker', 'scripts/run.sh'],
  ['/skills/run-tests', 'Library', 'run-tests', 'Say which tests come first.'],
  [
    '/skills/run-tests/edit?from=rejected',
    'Library',
    'Edit run-tests',
    'You go on from the rejected version.',
  ],
  ['/subagents', 'Library', 'Subagents', 'Reviews changes'],
  ['/subagents/reviewer', 'Library', 'reviewer', 'Review the diff.'],
  ['/subagents/new', 'Library', 'New subagent', 'Only the chosen ones'],
  ['/folders', 'Library', 'Folders', 'Changes are reviewed'],
  ['/admin/folders/general', 'Library', 'General', 'Group local:ops'],
  ['/admin/folders/new', 'Library', 'New folder', 'A new folder is open to everyone.'],
  ['/reviews', 'Reviews', 'Reviews', 'Add the rollback step'],
  ['/reviews/skill/deploy-docker', 'Reviews', 'deploy-docker', 'Approved, it becomes version'],
  ['/my-skills', 'Library', 'My skills', 'Required by an administrator'],
  ['/admin/baselines', 'Team skills', 'Team skills', 'Cannot remove it'],
];

for (const [path, section, heading, shows] of pages) {
  test(`${path} renders under the strict CSP`, async ({ page }) => {
    const checkCsp = await watchCsp(page);
    await stubApi(page);
    await page.goto(path);
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
    if (shows !== undefined) await expect(page.getByText(shows).first()).toBeVisible();
    // Signed in as admin: the way to the administration is part of the shell on every page. The bar
    // shows the page's own section; its name may go on with a number.
    const bar = page.getByRole('banner');
    await expect(bar.getByRole('button', { name: 'Manage', exact: true })).toBeVisible();
    await expect(
      bar.getByRole('navigation', { name: 'Navigation' }).locator('[aria-current]'),
    ).toHaveText(new RegExp(`^${section}\\d*$`));
    await checkCsp();
  });
}

// The cards without the menu. Nobody is signed in on the first two; the last asks for no session.
const SIGNED_OUT = new Set(['/', '/login#link=ll_example', '/consent/error?code=server_error']);
const cards: [path: string, heading: string, shows: string][] = [
  ['/', 'Sign in to MCP Registry', 'mcp-registry login-link'],
  ['/login#link=ll_example', 'Sign in with a one-time link?', 'Continue only if you asked for it'],
  ['/consent?request=r1', 'Claude Code wants to connect', 'Did you start this yourself?'],
  [
    '/consent/error?code=server_error',
    'The agent could not connect',
    'The gateway could not process the request.',
  ],
];

for (const [path, heading, shows] of cards) {
  test(`the card of ${path} renders under the strict CSP`, async ({ page }) => {
    const checkCsp = await watchCsp(page);
    await stubApi(page);
    await page.route('**/api/auth/methods', (route) =>
      route.fulfill({ json: { oidc: false, links: true } }),
    );
    await page.route('**/api/oauth/authorization', (route) =>
      route.fulfill({
        json: {
          clientName: 'Claude Code',
          clientUri: null,
          redirectHost: '127.0.0.1:33418',
          scope: 'mcp',
          clientHost: 'claude.example.com',
          loopbackRedirect: true,
        },
      }),
    );
    if (SIGNED_OUT.has(path)) {
      await page.route('**/api/auth/me', (route) =>
        route.fulfill({ status: 401, json: { error: { code: 'unauthenticated', message: 'x' } } }),
      );
    }
    await page.goto(path);
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
    await expect(page.getByText(shows).first()).toBeVisible();
    await expect(page.getByRole('banner')).toHaveCount(0);
    await checkCsp();
  });
}

// The panel under the name and the menu of a phone are Base UI popups: placed by script, with the
// page behind the menu locked.
test('the account panel and the phone menu open under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/servers');
  await page.getByRole('button', { name: 'Anna, account' }).click();
  const panel = page.getByRole('dialog', { name: 'Anna' });
  await expect(panel.getByText('v3.1.0')).toBeVisible();
  await panel.getByRole('radio', { name: 'Dark' }).click();
  await expect(page.locator('html')).toHaveClass(/dark/);
  await checkCsp();
  await page.keyboard.press('Escape');
  await expect(panel).toBeHidden();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('button', { name: 'Open menu' }).click();
  const menu = page.getByRole('dialog', { name: 'Menu' });
  await expect(menu.getByRole('button', { name: 'Manage', exact: true })).toBeVisible();
  await checkCsp();
  await menu.getByRole('link', { name: 'Groups' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Groups' })).toBeVisible();
  await expect(menu).toBeHidden();
  await checkCsp();
});

// The tools under a service, the two dialogs of a sign-in and the question before Disconnect.
test('the Tools page opens its tools and dialogs under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/catalog');
  await page.getByRole('button', { name: '1 tool, Gitea' }).click();
  await expect(page.getByRole('listitem')).toHaveCount(1);
  const opens = async (button: string, role: 'dialog' | 'alertdialog', name: string) => {
    await page.getByRole('button', { name: button }).click();
    const dialog = page.getByRole(role, { name });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  };
  await opens('Connect Gitea', 'dialog', 'Sign in to Gitea');
  await opens('Replace the token for Grafana', 'dialog', 'Replace the token for Grafana');
  await opens('Disconnect Grafana', 'alertdialog', 'Disconnect Grafana?');
  await checkCsp();
});

test('hidden characters are marked in the file, the diff and the editor under the CSP', async ({
  page,
}) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/skills/deploy-docker?file=scripts%2Frun.sh');
  await expect(page.locator('pre mark')).toHaveText('U+202E');
  await expect(page.getByRole('link', { name: 'scripts/run.sh, line 2' })).toHaveAttribute(
    'href',
    '/skills/deploy-docker?file=scripts%2Frun.sh',
  );
  await page.goto('/reviews/skill/deploy-docker');
  await expect(page.locator('[data-diff-line="add"] mark').first()).toHaveText('U+200B');
  await expect(page.getByText('scripts/run.sh:2')).toBeVisible();
  await page.goto('/skills/deploy-docker/edit');
  const content = page.locator('.cm-content');
  await content.click();
  await page.keyboard.insertText('a\u202Eb');
  const mark = page.locator('.cm-hidden-char');
  await expect(mark).toHaveText('U+202E');
  // Styled from the adopted sheet, not an inline style.
  expect(await mark.evaluate((el) => getComputedStyle(el).borderTopStyle)).toBe('solid');
  await checkCsp();
});

// A record is a dialog, "What" a popup with a search: both placed by script.
test('a record and the filters of the audit log work under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/audit');
  await page.getByRole('button', { name: 'Added a server' }).click();
  const record = page.getByRole('dialog', { name: 'Added a server' });
  await expect(record.getByText('req-7f3a')).toBeVisible();
  await expect(record.getByText('server.create')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(record).toBeHidden();
  await expect(page.getByRole('button', { name: 'Added a server' })).toBeFocused();
  await page.getByRole('combobox', { name: 'What' }).click();
  await page.getByRole('combobox', { name: 'Search' }).fill('server.create');
  await page.getByRole('option', { name: 'Added a server' }).click();
  await expect(page).toHaveURL(/\?action=server\.create$/);
  await page.getByRole('combobox', { name: 'Time' }).click();
  await page.getByRole('option', { name: 'Choose dates' }).click();
  await page.getByLabel('From').fill('2026-12-01T09:30');
  await page.getByLabel('From').press('Enter');
  await page.getByLabel('To', { exact: true }).fill('2026-12-02T18:00');
  await page.getByLabel('To', { exact: true }).press('Enter');
  await expect(page).toHaveURL(/from=2026-12-01T.*to=2026-12-02T/);
  await checkCsp();
});

// A filter with a search, one without and the dates: two kinds of popups, both placed by script.
test('the filters of the call log work under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/calls');
  await page.getByRole('combobox', { name: 'Who' }).click();
  await page.getByRole('combobox', { name: 'Search' }).fill('CI');
  await expect(page.getByRole('option', { name: 'CI Bot' })).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('combobox', { name: 'Result' }).click();
  await page.getByRole('option', { name: 'Did not work' }).click();
  await expect(page).toHaveURL(/\?outcome=failed$/);
  await page.getByRole('combobox', { name: 'Time' }).click();
  await page.getByRole('option', { name: 'Choose dates' }).click();
  await page.getByLabel('From').fill('2026-12-01T09:30');
  await page.getByLabel('From').press('Enter');
  await expect(page).toHaveURL(/from=2026-12-01T/);
  await checkCsp();
});

// The folded settings of a server open by script, and the bar with the buttons sticks to the window.
test('the settings of a server open and are edited under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/servers/gitea?tab=settings');
  await page.getByRole('button', { name: 'How the token is sent' }).click();
  await page.getByLabel('Header', { exact: true }).fill('X-Api-Key');
  await expect(page.getByText('You have unsaved changes.')).toBeVisible();
  await page.getByRole('radio', { name: 'A shared key' }).click();
  await expect(page.getByLabel('Key', { exact: true })).toBeVisible();
  await checkCsp();
});

test('the steps of adding a server work under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/servers/new');
  await page.getByLabel('Address', { exact: true }).fill('https://yt.example.com/mcp');
  await page.getByLabel('Name', { exact: true }).fill('YouTrack');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'More OAuth settings' }).click();
  await page.getByRole('radio', { name: 'No sign-in' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Limits' }).click();
  await page.getByRole('radio', { name: 'Only some groups and people' }).click();
  await page.getByRole('combobox', { name: 'Groups' }).fill('mcp');
  await expect(page.getByRole('option', { name: 'mcp-users' })).toBeVisible();
  await checkCsp();
});

// The group and people pickers are Base UI Combobox popups positioned by script: opening them in
// the access of a server and in the panel of a group must not trip the policy either.
test('the group and people pickers open under the strict CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/admin/servers/gitea?tab=access');
  await page.getByRole('radio', { name: 'Only some groups and people' }).click();
  await page.getByRole('combobox', { name: 'Groups' }).fill('mcp');
  await expect(page.getByRole('option', { name: 'mcp-users' })).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('combobox', { name: 'People' }).fill('CI');
  await expect(page.getByRole('option', { name: /CI Bot/ })).toBeVisible();
  await page.keyboard.press('Escape');
  // The next goto runs the init script again and resets `window.cspViolations`: check this page first.
  await checkCsp();

  await page.goto('/admin/groups');
  await page.getByRole('link', { name: 'local:ops' }).click();
  const panel = page.getByRole('dialog', { name: 'local:ops' });
  await panel.getByRole('combobox', { name: 'Members' }).fill('CI');
  await expect(page.getByRole('option', { name: /CI Bot/ })).toBeVisible();
  await page.keyboard.press('Escape');
  await panel.getByRole('button', { name: 'Delete the group' }).click();
  await expect(page.getByRole('alertdialog')).toBeVisible();
  await checkCsp();
});

// Who sees a skill, the check of a person, the move that opens it to everyone, the rules of a folder
// and who is given a skill: a popup and dialogs over the panels, all under the policy.
test('the access page, the move dialog, the rules of a folder and the panel of a given skill work under the strict CSP', async ({
  page,
}) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.route(/\/api\/folders(\?|$)/, (route) =>
    route.fulfill({
      json: [
        {
          ...folder,
          audience: 'restricted',
          policy: { ...folder.policy, visibility: { kind: 'groups', groups: ['local:ops'] } },
        },
        { ...folder, slug: 'docs', name: 'Docs', audience: 'everyone' },
      ],
    }),
  );
  // The preview of the move: in Docs everyone sees it.
  await page.route(/\/api\/artifacts\/skill\/deploy-docker\/access\?folder=docs$/, (route) =>
    route.fulfill({
      json: {
        ...artifactAccess,
        folder: { ...artifactAccess.folder, slug: 'docs', name: 'Docs', policy: folder.policy },
      },
    }),
  );
  await page.goto('/skills/deploy-docker/access');
  const given = page.getByRole('region', { name: 'Given out' });
  await expect(given.getByText(/is not visible to the group backend/)).toBeVisible();
  const checking = page.getByRole('region', { name: 'Check a person' });
  await checking.getByRole('combobox').fill('CI');
  await page.getByRole('option', { name: /CI Bot/ }).click();
  await expect(checking.getByText('Through the group local:ops.')).toBeVisible();

  await page.getByRole('button', { name: 'Move', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const move = dialog.getByRole('button', { name: 'Move', exact: true });
  await dialog.getByRole('combobox', { name: 'From General to' }).click();
  await page.getByRole('option', { name: /^Docs/ }).click();
  await expect(dialog.getByText('Everyone will see it')).toBeVisible();
  await expect(move).toBeDisabled();
  await dialog.getByRole('checkbox').click();
  await expect(move).toBeEnabled();
  await checkCsp();

  await page.goto('/admin/folders/general');
  await page.getByRole('button', { name: 'Change the rules' }).click();
  const rules = page.getByRole('dialog', { name: 'Rules of General' });
  await rules.getByRole('radio', { name: 'Everyone who can sign in' }).click();
  await rules.getByRole('checkbox').click();
  await expect(rules.getByRole('button', { name: 'Save the rules' })).toBeEnabled();
  await checkCsp();

  await page.goto('/folders');
  await expect(page.getByText('Seen by local:ops', { exact: true })).toBeVisible();
  await page.goto('/subagents/new');
  const folderField = page.getByRole('combobox', { name: 'Folder' });
  await folderField.click();
  await page.getByRole('option', { name: 'Docs — Visible to everyone' }).click();
  await expect(page.getByText('Everyone who can sign in will see it.')).toBeVisible();
  await checkCsp();

  await page.goto('/admin/baselines');
  await page.getByRole('button', { name: 'Change who gets deploy-docker' }).click();
  await expect(page.getByRole('dialog').getByText(/is not visible to everyone/)).toBeVisible();
  await checkCsp();
});

// The skill editor (port of the skills registry's editor CSP test): CodeMirror is mounted in an
// open shadow root, so its styles are constructable stylesheets, not <style> elements. The base
// theme applies (`.cm-editor` is `display: flex`), and typing works.
test('the skill editor works under the CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/skills/deploy-docker/edit');
  await expect(page.getByRole('heading', { level: 1, name: 'Edit deploy-docker' })).toBeVisible();

  // CSS locators pierce open shadow roots.
  const editor = page.locator('.cm-editor');
  await expect(editor).toBeVisible();
  expect(await editor.evaluate((el) => getComputedStyle(el).display)).toBe('flex');
  const adoptedSheets = await page
    .getByTestId('code-editor')
    .evaluate((host) => host.shadowRoot?.adoptedStyleSheets.length ?? -1);
  expect(adoptedSheets).toBeGreaterThan(0);
  expect(
    await page.evaluate(() =>
      [...document.querySelectorAll('style')].some((s) => s.textContent?.includes('.cm-')),
    ),
  ).toBe(false);

  const content = page.locator('.cm-content');
  await content.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type('Typed under the CSP');
  await expect(content).toContainText('Typed under the CSP');
  await checkCsp();
});

// The subagent editor mounts the same CodeMirror for the whole SUBAGENT.md.
test('the subagent editor works under the CSP', async ({ page }) => {
  const checkCsp = await watchCsp(page);
  await stubApi(page);
  await page.goto('/subagents/new');
  await expect(page.getByRole('heading', { level: 1, name: 'New subagent' })).toBeVisible();
  await page.getByRole('tab', { name: 'SUBAGENT.md' }).click();
  // The form has an editor too, and its panel stays for a moment after the tab is changed.
  const panel = page.getByRole('tabpanel', { name: 'SUBAGENT.md' });
  const editor = panel.locator('.cm-editor');
  await expect(editor).toBeVisible();
  expect(await editor.evaluate((el) => getComputedStyle(el).display)).toBe('flex');
  expect(
    await panel
      .getByTestId('code-editor')
      .evaluate((host) => host.shadowRoot?.adoptedStyleSheets.length ?? -1),
  ).toBeGreaterThan(0);
  const content = panel.locator('.cm-content');
  await content.click();
  await page.keyboard.type('Typed under the CSP');
  await expect(content).toContainText('Typed under the CSP');
  await checkCsp();
});
