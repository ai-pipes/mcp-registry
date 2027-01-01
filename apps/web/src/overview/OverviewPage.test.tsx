import {
  SYNC_NEEDS_CONNECTION,
  type AuditEntry,
  type CallsSummary,
  type ExpiringServiceTokens,
  type FailingServers,
  type ServerView,
  type UserSummary,
} from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { routes } from '@/app/routes.tsx';
import { formatDay } from '@/lib/format.ts';
import { auditEntry, serverView, userSummary } from '../../test/fixtures.ts';
import { errorResponse, problemHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { CHANGE_ACTIONS } from '../admin/audit/actions.ts';
import { OverviewPage } from './OverviewPage.tsx';

const HOUR = 60 * 60 * 1000;
/** `n` days and an hour from now, so that it stays `n` whole days while a test runs. */
const inDays = (n: number) => new Date(Date.now() + n * 24 * HOUR + HOUR).toISOString();

const BORIS = '00000000-0000-4000-8000-00000000000b';
const GONE = '00000000-0000-4000-8000-00000000000c';

const working = (name: string, over: Partial<ServerView> = {}) =>
  serverView({
    slug: name.toLowerCase(),
    name,
    toolCount: 3,
    lastSyncAt: '2026-12-01T10:00:00Z',
    ...over,
  });
const token = (over: Partial<ExpiringServiceTokens[number]> = {}) => ({
  tokenId: 't1',
  userId: 's1',
  userName: 'deploy-bot',
  name: 'deploy',
  expiresAt: inDays(6),
  lastUsedAt: '2026-12-01T10:00:00Z',
  ...over,
});
const USERS = [
  userSummary({ id: 'u1', name: 'Anna' }),
  userSummary({ id: BORIS, name: 'Boris' }),
  userSummary({ id: 'off', name: 'Olga', disabled: true }),
  userSummary({ id: 's1', name: 'deploy-bot', kind: 'service' }),
];
const DAYS = ['05', '06', '07', '08', '09', '10', '11'].map((day) => `2026-12-${day}`);
/** All calls are of the last day but one. */
const week = (calls: number, failed: number, over: Partial<CallsSummary> = {}): CallsSummary => ({
  days: DAYS.map((day, i) => ({ day, calls: i === 5 ? calls : 0, failed: i === 5 ? failed : 0 })),
  outcomes: [],
  servers: [],
  callers: [],
  ...over,
});
const USED = week(1500, 30, {
  outcomes: [{ outcome: 'timeout', calls: 30 }],
  servers: [
    { server: 'jira', calls: 1000, failed: 0 },
    { server: 'wiki', calls: 500, failed: 30 },
  ],
  callers: [
    { userId: 's1', calls: 1000, failed: 0 },
    { userId: BORIS, calls: 500, failed: 30 },
  ],
});

interface Gateway {
  servers?: ServerView[];
  failing?: FailingServers;
  tokens?: ExpiringServiceTokens;
  users?: UserSummary[];
  summary?: CallsSummary;
  changes?: AuditEntry[];
}
/** Two servers that work, unless the test says otherwise. */
function serve({
  servers = [working('Jira'), working('Wiki')],
  failing = [],
  tokens = [],
  users = USERS,
  summary = USED,
  changes = [],
}: Gateway = {}) {
  server.use(
    ...problemHandlers({ servers, failing, tokens }),
    http.get('/api/users', () => HttpResponse.json(users)),
    http.get('/api/calls/summary', () => HttpResponse.json(summary)),
    http.get('/api/audit', () => HttpResponse.json(changes)),
  );
}
function open(gateway: Gateway = {}) {
  serve(gateway);
  return renderWithApp(<OverviewPage />);
}

const PATHS = {
  servers: '/api/servers',
  failing: '/api/calls/failing',
  tokens: '/api/users/expiring-tokens',
  users: '/api/users',
  summary: '/api/calls/summary',
  changes: '/api/audit',
};
const fail = (...parts: (keyof typeof PATHS)[]) =>
  server.use(...parts.map((part) => http.get(PATHS[part], () => errorResponse(500, 'internal'))));

const heading = (name: string) => screen.findByRole('heading', { level: 1, name });
const region = (name: string) => screen.findByRole('region', { name });
const links = (part: HTMLElement) =>
  within(part)
    .getAllByRole('link')
    .map((link) => [
      link.getAttribute('aria-label') ?? link.textContent,
      link.getAttribute('href'),
    ]);
const rows = (part: HTMLElement) =>
  within(part)
    .getAllByRole('listitem')
    .map((row) => row.textContent);
const isRed = async (text: string) =>
  (await screen.findByText(text)).className.includes('text-destructive');
/** Every part has its answer or its failure. */
const settled = () => waitFor(() => expect(screen.queryByText('Loading…')).toBeNull());

describe('the heading', () => {
  it('counts the problems', async () => {
    open({
      servers: [
        working('Jira', { lastSyncError: 'Could not reach the upstream' }),
        working('Wiki'),
      ],
      tokens: [token()],
    });
    expect(await heading('2 problems in the gateway')).toBeTruthy();
    expect(screen.getByText('No other problems found.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Add a server' }).getAttribute('href')).toBe(
      '/admin/servers/new',
    );
  });

  it('says how much works when nothing is wrong', async () => {
    open();
    expect(await heading('No problems in the gateway')).toBeTruthy();
    const all = '2 servers, 2 people and 1 service account.';
    expect(await screen.findByText(all)).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Problems' })).toBeNull();
  });

  it('counts only the servers that are turned on', async () => {
    open({
      servers: [working('Jira'), working('Wiki', { status: 'disabled' })],
      users: USERS.slice(0, 1),
    });
    expect(await screen.findByText('1 server turned on and 1 person.')).toBeTruthy();
  });

  it('counts no people while it is not known who there is', async () => {
    serve();
    fail('users');
    renderWithApp(<OverviewPage />);
    expect(await heading('No problems in the gateway')).toBeTruthy();
    expect(screen.getByText('2 servers.')).toBeTruthy();
  });

  it('an empty gateway asks for its first server and shows nothing else', async () => {
    open({ servers: [], changes: [auditEntry({ action: 'user.create' })] });
    expect(await heading('Add the first server')).toBeTruthy();
    expect(
      screen.getByText('The gateway comes empty. Add an MCP server and choose who may use it.'),
    ).toBeTruthy();
    const page = screen.getByRole('group', { name: 'Overview' });
    expect(within(page).queryAllByRole('region')).toEqual([]);
  });

  it('says that no server is turned on', async () => {
    open({ servers: [working('Jira', { status: 'disabled' })] });
    expect(await heading('No server is turned on')).toBeTruthy();
  });

  it.each(['servers', 'failing', 'tokens'] as const)(
    'claims nothing when the %s could not be loaded',
    async (part) => {
      serve();
      fail(part);
      renderWithApp(<OverviewPage />);
      await screen.findByRole('alert');
      await settled();
      expect(await heading('Overview')).toBeTruthy();
      expect(screen.queryByText(/Nothing/)).toBeNull();
    },
  );

  it('claims nothing about what is out of date, and keeps its rows', async () => {
    const { queryClient } = open({ servers: [working('Jira', { lastSyncError: 'boom' })] });
    expect(await heading('1 problem in the gateway')).toBeTruthy();
    fail('servers');
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.servers, exact: true }));
    expect(await heading('Overview')).toBeTruthy();
    expect(screen.getByText('The servers may be out of date')).toBeTruthy();
    expect(screen.getByText('Jira: the tools could not be updated')).toBeTruthy();
  });

  it('says that it is still looking after an attempt that failed', async () => {
    serve();
    let attempts = 0;
    server.use(
      http.get(PATHS.failing, async () => {
        attempts += 1;
        if (attempts > 1) await delay('infinite');
        return errorResponse(500, 'internal');
      }),
    );
    renderWithApp(<OverviewPage />, { retry: 1 });
    expect(await screen.findByText('Still looking for problems…')).toBeTruthy();
    expect(await heading('Overview')).toBeTruthy();
  });
});

describe('the problems', () => {
  it('each says what is wrong, what follows and where to go', async () => {
    const soon = inDays(6);
    const ago = new Date(Date.now() - 48 * HOUR).toISOString();
    const { user } = open({
      servers: [
        working('Confluence', { lastSyncError: SYNC_NEEDS_CONNECTION }),
        working('Jira', { lastSyncError: 'Could not reach the upstream' }),
        working('Empty', { lastSyncError: 'the server is too old', toolCount: 0 }),
        working('Airflow'),
        working('New', { lastSyncAt: null, toolCount: 0 }),
        working('Vault', {
          auth: { kind: 'shared_secret', header: 'X-Key', template: '{secret}' },
        }),
      ],
      failing: [{ server: 'airflow', calls: 25, failed: 18, reason: 'transport_error' }],
      tokens: [
        token({ expiresAt: soon }),
        token({ tokenId: 't2', userId: 's2', userName: 'ci-bot', name: 'ci', expiresAt: ago }),
      ],
    });
    await user.click(await screen.findByRole('button', { name: 'Show all 8' }));
    const part = await region('Problems');
    expect(rows(part)).toEqual([
      'Vault: the key is missingAgents cannot use this server until you enter the key in its settings.Open server',
      'Empty: the tools could not be updatedThe server is too old. Agents see no tools of it.Open server',
      'Jira: the tools could not be updatedCould not reach the upstream. Agents keep the tools of the last successful update.Open server',
      "Confluence: the tools could not be updatedThe update has no administrator's sign-in to use. Sign in to the server, then press “Update tools” on its page. Agents keep the tools of the last successful update.Open server",
      'Airflow: 18 of 25 calls did not work in the last 24 hoursMost often there was no answer from the server.See calls',
      `Token “ci” of ci-bot has expiredIt stopped working on ${formatDay(ago)}, and there is no new token of this name.Open account`,
      'New: the tools have not been loaded yetAgents see no tools of it until the first update.Open server',
      `Token “deploy” of deploy-bot expires in 6 daysWhat uses it stops working on ${formatDay(soon)}.Open account`,
    ]);
    expect(links(part)).toEqual([
      ['Open server Vault', '/admin/servers/vault?tab=settings'],
      ['Open server Empty', '/admin/servers/empty'],
      ['Open server Jira', '/admin/servers/jira'],
      ['Open server Confluence', '/admin/servers/confluence'],
      ['See calls of Airflow', '/admin/calls?server=airflow&outcome=failed&time=24h'],
      ['Open account ci-bot', '/admin/service-accounts/s2'],
      ['Open server New', '/admin/servers/new'],
      ['Open account deploy-bot', '/admin/service-accounts/s1'],
    ]);
  });

  it.each([
    ['timeout', 'Most often the server did not answer in time.'],
    ['upstream_error', 'Most often the server answered with an error.'],
  ] as const)('names %s as a reason', async (reason, text) => {
    open({ failing: [{ server: 'jira', calls: 25, failed: 18, reason }] });
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it('a token that nobody has used yet', async () => {
    open({ tokens: [token({ lastUsedAt: null })] });
    expect(await screen.findByText(/^Nobody has used it yet\. It stops working on /)).toBeTruthy();
  });

  it('shows five, and the others in the same place', async () => {
    const names = ['A', 'B', 'C', 'D', 'E', 'F'];
    const { user } = open({ servers: names.map((name) => working(name, { lastSyncError: 'x' })) });
    expect(await heading('6 problems in the gateway')).toBeTruthy();
    const part = await region('Problems');
    expect(rows(part)).toHaveLength(5);
    await user.click(within(part).getByRole('button', { name: 'Show all 6' }));
    expect(rows(part)).toHaveLength(6);
    expect(within(part).queryByRole('button')).toBeNull();
    // Not lost with the button.
    expect(document.activeElement).toBe(part);
  });
});

describe('the last seven days', () => {
  it('counts the calls, the failures and the people', async () => {
    open();
    const part = await region('Last 7 days');
    // Boris of Anna and Boris: Olga is disabled, and a service account is no person.
    expect(await within(part).findByText('of 2 people used an agent')).toBeTruthy();
    const text = part.textContent;
    expect(text).toContain('1,500 calls30 did not work1 of 2 people used an agent');
    expect(text).toContain('Thursday: 1,500 calls, 30 did not work');
  });

  it('leaves the people out while it is not known who there is', async () => {
    serve();
    fail('users');
    renderWithApp(<OverviewPage />);
    await screen.findByText('People and service accounts could not be loaded');
    const part = await region('Last 7 days');
    expect(within(part).getByText('did not work')).toBeTruthy();
    expect(within(part).queryByText(/used an agent/)).toBeNull();
  });

  it('five reasons lead to the log, the others are one number', async () => {
    const outcomes: CallsSummary['outcomes'] = [
      { outcome: 'denied:expired', calls: 61 },
      { outcome: 'transport_error', calls: 36 },
      { outcome: 'timeout', calls: 23 },
      { outcome: 'upstream_error', calls: 18 },
      { outcome: 'denied:invalid_arguments', calls: 12 },
      { outcome: 'denied:quota', calls: 4 },
      { outcome: 'denied:not_found', calls: 1 },
    ];
    open({ summary: week(1500, 155, { outcomes }) });
    const list = await screen.findByRole('list', { name: 'Why calls did not work' });
    expect(links(list)).toEqual([
      ['Sign-in to the service expired, 61 calls', '/admin/calls?outcome=denied%3Aexpired&time=7d'],
      ['No answer from the server, 36 calls', '/admin/calls?outcome=transport_error&time=7d'],
      ['Timed out, 23 calls', '/admin/calls?outcome=timeout&time=7d'],
      [
        'The server answered with an error, 18 calls',
        '/admin/calls?outcome=upstream_error&time=7d',
      ],
      ['Wrong arguments, 12 calls', '/admin/calls?outcome=denied%3Ainvalid_arguments&time=7d'],
    ]);
    expect(rows(list).at(-1)).toBe('Other reasons5');
  });

  it('a week in which every call worked', async () => {
    open({ summary: week(10, 0) });
    expect(await screen.findByText('Every call worked.')).toBeTruthy();
  });

  it('a week without calls has no rankings', async () => {
    open({ summary: week(0, 0), changes: [auditEntry()] });
    expect(await screen.findByText('No calls in the last 7 days')).toBeTruthy();
    expect(screen.getByText('They appear here when somebody’s agent uses a tool.')).toBeTruthy();
    expect(await region('Last changes')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Most used servers' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Who calls the most' })).toBeNull();
  });
});

describe('the rankings', () => {
  it('lead to the servers and to those who call', async () => {
    open();
    const servers = await region('Most used servers');
    await within(servers).findByRole('list');
    expect(links(servers)).toEqual([
      ['All 2 servers', '/admin/servers'],
      ['Jira, 1,000 calls', '/admin/servers/jira'],
      ['Wiki, 500 calls, 30 did not work', '/admin/servers/wiki'],
    ]);
    const callers = await region('Who calls the most');
    await within(callers).findByRole('list');
    expect(links(callers)).toEqual([
      ['All calls', '/admin/calls?time=7d'],
      ['deploy-bot, 1,000 calls, service account', '/admin/service-accounts/s1'],
      ['Boris, 500 calls', `/admin/users/${BORIS}`],
    ]);
  });

  it('six servers and five callers; a call without a server takes no place', async () => {
    const many = Array.from({ length: 9 }, (_, i) => i);
    const servers = many.map((i) => ({ server: i === 0 ? '' : `s${i}`, calls: 99 - i, failed: 0 }));
    const callers = many.map((i) => ({ userId: `p${i}`, calls: 99 - i, failed: 0 }));
    open({ summary: week(855, 0, { servers, callers }) });
    const list = await screen.findByRole('list', { name: 'Most used servers' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(6);
    expect(within(list).getByText('s1')).toBeTruthy();
    const people = await screen.findByRole('list', { name: 'Who calls the most' });
    expect(within(people).getAllByRole('listitem')).toHaveLength(5);
  });

  it('name neither a server nor a person that is gone as one that is there', async () => {
    open({
      summary: week(30, 0, {
        servers: [{ server: 'old', calls: 30, failed: 0 }],
        callers: [{ userId: GONE, calls: 30, failed: 0 }],
      }),
    });
    const servers = await screen.findByRole('list', { name: 'Most used servers' });
    expect(within(servers).getByText('old')).toBeTruthy();
    const callers = await screen.findByRole('list', { name: 'Who calls the most' });
    expect(within(callers).getByText('Someone who was removed')).toBeTruthy();
    expect(within(servers).queryByRole('link')).toBeNull();
    expect(within(callers).queryByRole('link')).toBeNull();
  });

  it('the failures of a row are red when they are more than a fifth of its calls', async () => {
    open({
      summary: week(300, 61, {
        servers: [
          { server: 'jira', calls: 200, failed: 40 },
          { server: 'wiki', calls: 100, failed: 21 },
        ],
      }),
    });
    expect(await isRed('40 did not work')).toBe(false);
    expect(await isRed('21 did not work')).toBe(true);
  });

  it('say what they need and show no ids without it', async () => {
    serve();
    fail('servers', 'users');
    renderWithApp(<OverviewPage />);
    const callers = await region('Who calls the most');
    expect(
      await within(callers).findByText('People and service accounts could not be loaded'),
    ).toBeTruthy();
    expect(within(callers).queryByRole('list')).toBeNull();
    const servers = await region('Most used servers');
    expect(
      within(servers).getByText('Not available while the servers cannot be loaded.'),
    ).toBeTruthy();
    expect(within(servers).getByRole('link', { name: 'All servers' })).toBeTruthy();
  });

  it('ask again who there is before they call somebody removed', async () => {
    serve({
      summary: week(30, 0, {
        servers: [{ server: 'new', calls: 30, failed: 0 }],
        callers: [{ userId: GONE, calls: 30, failed: 0 }],
      }),
    });
    const later = [working('New')];
    const newcomer = [...USERS, userSummary({ id: GONE, name: 'Nina' })];
    const { queryClient } = renderWithApp(<OverviewPage />);
    await screen.findByText('Someone who was removed');
    let send!: () => void;
    const sent = new Promise<void>((resolve) => (send = resolve));
    server.use(
      http.get(PATHS.users, () => sent.then(() => HttpResponse.json(newcomer))),
      http.get(PATHS.servers, () => sent.then(() => HttpResponse.json(later))),
    );
    // The calls are newer than both lists.
    await delay(5);
    await act(() => queryClient.refetchQueries({ queryKey: ['callsSummary'] }));
    const callers = await region('Who calls the most');
    expect(await within(callers).findByText('Name not known')).toBeTruthy();
    const servers = await region('Most used servers');
    expect(await within(servers).findByText('Name not known')).toBeTruthy();
    send();
    expect(await within(callers).findByText('Nina')).toBeTruthy();
    expect(await within(servers).findByText('New')).toBeTruthy();
  });

  it('do not call somebody removed by a list that is out of date', async () => {
    const callers = [{ userId: GONE, calls: 30, failed: 0 }];
    const { queryClient } = open({ summary: week(30, 0, { callers }) });
    expect(await screen.findByText('Someone who was removed')).toBeTruthy();
    fail('users');
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    expect(await screen.findByText('Name not known')).toBeTruthy();
    expect(screen.queryByText('Someone who was removed')).toBeNull();
    expect(screen.getByText('People and service accounts may be out of date')).toBeTruthy();
  });
});

describe('the last changes', () => {
  it('says what was done, to what, by whom and when', async () => {
    const year = new Date().getFullYear() - 1;
    const at = `${year}-06-05T12:00:00Z`;
    open({
      changes: [
        auditEntry({
          id: '5',
          at,
          action: 'server.status',
          target: 'jira',
          meta: { status: 'active' },
        }),
        auditEntry({ id: '4', at, action: 'user.block', target: GONE }),
        auditEntry({ id: '3', at, action: 'folder.create', target: 'ops', actorId: GONE }),
        auditEntry({ id: '2', at, action: 'server.sync', target: 'wiki', actorId: null }),
        auditEntry({
          id: '1',
          at,
          action: 'user.disable',
          target: BORIS,
          actorId: null,
          via: 'scim',
        }),
      ],
    });
    const part = await region('Last changes');
    await within(part).findByRole('list');
    const date = within(part).getAllByRole('time')[0]!.textContent;
    expect(date).toContain(String(year));
    expect(rows(part)).toEqual([
      `Turned on a server JiraAnna, ${date}`,
      `Blocked a personAnna, ${date}`,
      `Created a folder opsSomeone who was removed, ${date}`,
      `Tools updated WikiSystem, ${date}`,
      `Disabled an account BorisIdentity provider, ${date}`,
    ]);
    expect(links(part)).toEqual([['All changes', '/admin/audit?action=changes']]);
  });

  it('asks for changes only, five of them', async () => {
    serve();
    const asked: string[] = [];
    server.use(
      http.get('/api/audit', ({ request }) => {
        asked.push(new URL(request.url).search);
        return HttpResponse.json([]);
      }),
    );
    renderWithApp(<OverviewPage />);
    expect(await screen.findByText('No changes yet')).toBeTruthy();
    const query = new URLSearchParams(asked[0]);
    expect(query.get('limit')).toBe('5');
    expect(query.get('actions')?.split(',')).toEqual(CHANGE_ACTIONS);
  });

  it('does not say that there are none when the answer has only other records', async () => {
    open({ changes: [auditEntry({ action: 'auth.login' })] });
    const part = await region('Last changes');
    expect(await within(part).findByText('The last changes could not be loaded')).toBeTruthy();
    expect(screen.queryByText('No changes yet')).toBeNull();
  });

  it('shows no id of an actor while it is not known who there is', async () => {
    serve({ summary: week(0, 0), changes: [auditEntry({ target: 'jira', actorId: BORIS })] });
    fail('users');
    renderWithApp(<OverviewPage />);
    const part = await region('Last changes');
    // Nothing else on the page tells it: there are no rankings.
    expect(
      await within(part).findByText('People and service accounts could not be loaded'),
    ).toBeTruthy();
    expect(rows(part)[0]).toMatch(/^Added a server JiraDec 1/);
    expect(part.textContent).not.toContain(BORIS);
  });
});

describe('a part that fails', () => {
  it.each([
    ['servers', 'The servers could not be loaded'],
    ['failing', 'The servers whose calls fail could not be loaded'],
    ['tokens', 'The tokens that expire soon could not be loaded'],
    ['users', 'People and service accounts could not be loaded'],
    ['summary', 'The calls of the last 7 days could not be loaded'],
    ['changes', 'The last changes could not be loaded'],
  ] as const)('the %s say so alone, and can be asked for again', async (part, text) => {
    serve({ changes: [auditEntry({ target: 'jira' })] });
    fail(part);
    const { user } = renderWithApp(<OverviewPage />);
    const alert = await screen.findByRole('alert');
    await settled();
    expect(screen.getAllByRole('alert')).toEqual([alert]);
    expect(within(alert).getByText(text)).toBeTruthy();
    serve({ changes: [auditEntry({ target: 'jira' })] });
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(await heading('No problems in the gateway')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });
});

it('hidden characters in names are shown as code points', async () => {
  const hidden = 'Ji\u200Bra';
  open({
    servers: [working('Jira', { name: hidden, lastSyncError: 'boom' })],
    changes: [auditEntry({ target: 'jira' })],
  });
  await screen.findByRole('list', { name: 'Most used servers' });
  const part = await region('Last changes');
  await within(part).findByRole('list');
  // The problem, the ranking and the change.
  expect(screen.getAllByText('U+200B')).toHaveLength(3);
  // Also in what only a screen reader or a tooltip says.
  expect(screen.getByRole('link', { name: 'Open server JiU+200Bra' })).toBeTruthy();
  const row = screen.getByRole('link', { name: 'JiU+200Bra, 1,000 calls' });
  expect(within(row).getByTitle('JiU+200Bra')).toBeTruthy();
  expect(document.body.innerHTML).not.toContain('\u200B');
});

describe('/admin', () => {
  it('is Overview for an administrator', async () => {
    signIn('admin');
    serve();
    const { router } = renderWithApp(routes, { route: '/admin' });
    expect(await heading('No problems in the gateway')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/admin');
    const section = screen.getByRole('link', { name: 'Overview' });
    expect(section.getAttribute('aria-current')).toBe('page');
  });

  it('a member reads that it is not for them, and nothing of it is asked for', async () => {
    signIn();
    const asked: string[] = [];
    server.events.on('request:start', ({ request }) => asked.push(new URL(request.url).pathname));
    onTestFinished(() => server.events.removeAllListeners());
    const { queryClient } = renderWithApp(routes, { route: '/admin' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Overview' })).toBeNull();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    // Only what the shell asks for any member.
    expect(asked.toSorted()).toEqual(['/api/auth/me', '/api/connections', '/api/folders']);
  });
});
