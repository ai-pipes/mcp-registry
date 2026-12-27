import type { AuditEntry, ServerView, UserSummary } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { auditEntry, serverView, userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { CHANGE_ACTIONS, GROUPS } from './actions.ts';
import { AuditPage } from './AuditPage.tsx';

const ANNA = '11111111-1111-4111-8111-111111111111';
const BOT = '22222222-2222-4222-8222-222222222222';
const GONE = 'cccccccc-3333-4333-8333-333333333333';
const YEAR = new Date().getFullYear();

const GITEA = serverView({ slug: 'gitea', name: 'Gitea' });
const PEOPLE = [
  userSummary({ id: ANNA, name: 'Anna', email: 'anna@example.com' }),
  userSummary({ id: BOT, name: 'ci-bot', sub: 'svc-ci', kind: 'service' }),
];

const row = (n: number, rest: Partial<AuditEntry> = {}): AuditEntry =>
  auditEntry({ id: String(1000 - n), actorId: ANNA, target: `server-${n}`, ...rest });
const rowsOf = (count: number, from = 1) => Array.from({ length: count }, (_, i) => row(from + i));

type Answer<T> = T[] | (() => Response | Promise<Response>);
const answer = <T,>(body: Answer<T>) =>
  typeof body === 'function' ? body() : HttpResponse.json(body);
const failed = () => errorResponse(500, 'internal', 'boom');
const never = () => new Promise<Response>(() => {});

interface Serve {
  servers?: Answer<ServerView>;
  users?: Answer<UserSummary>;
  /** By the query without `limit`. */
  records?: AuditEntry[] | ((query: Record<string, string>) => Answer<AuditEntry>);
}

/** Opens the page and records the query of every `GET /api/audit`, without its `limit`. */
function open(search = '', { servers = [GITEA], users = PEOPLE, records = [row(1)] }: Serve = {}) {
  const seen: Record<string, string>[] = [];
  const asked = { users: 0 };
  const now = { servers, users, records };
  server.use(
    http.get('/api/servers', () => answer(now.servers)),
    http.get('/api/users', () => {
      asked.users += 1;
      return answer(now.users);
    }),
    http.get('/api/audit', ({ request }) => {
      const { limit, ...query } = Object.fromEntries(new URL(request.url).searchParams);
      expect(limit).toBe('51');
      seen.push(query);
      return answer(typeof now.records === 'function' ? now.records(query) : now.records);
    }),
  );
  const app = renderWithApp(<AuditPage />, { route: `/admin/audit${search}` });
  return {
    ...app,
    seen,
    /** How many times. */
    asked,
    /** What the server answers from now on. */
    now,
    address: () => Object.fromEntries(new URLSearchParams(app.router.state.location.search)),
    choose: async (name: string, option: string) => {
      await app.user.click(filter(name));
      await app.user.click(await screen.findByRole('option', { name: option }));
    },
  };
}

const filter = (name: string) => screen.getByRole('combobox', { name });
/** The choice a filter shows, without the arrow. */
const shown = (name: string) => filter(name).textContent.replace('▼', '');
const button = (name: string) => screen.getByRole('button', { name });
/** The texts of the rows without the time, cell by cell. */
const table = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) =>
      within(r)
        .getAllByRole('cell')
        .slice(1)
        .map((cell) => cell.textContent),
    );
const options = async () => (await screen.findAllByRole('option')).map((o) => o.textContent);
/** What an open record says, by the names of its fields. */
const record = async () => {
  const dialog = await screen.findByRole('dialog');
  const fields: Record<string, string | undefined> = {};
  for (const term of dialog.querySelectorAll('dt')) {
    fields[term.textContent] = term.nextElementSibling?.textContent;
  }
  return fields;
};

afterEach(() => {
  vi.useRealTimers();
});

describe('the filters of the audit log', () => {
  it('from the menu there are none', async () => {
    const { seen } = open();
    expect(await screen.findByText('Added a server')).toBeTruthy();
    expect(seen).toEqual([{}]);
    expect(['Who', 'What', 'Time'].map(shown)).toEqual(['Anyone', 'All records', 'Any time']);
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
  });

  it('an older link with all of them works', async () => {
    const from = '2026-12-01T08:00:00.000Z';
    const to = '2026-12-02T08:00:59.999Z';
    const { seen } = open(`?actor=${ANNA}&action=server.create&from=${from}&to=${to}`);
    await waitFor(() => expect(shown('Who')).toBe('Anna'));
    expect(shown('What')).toBe('Added a server');
    expect(shown('Time')).toBe('Choose dates');
    expect(seen).toEqual([{ actor: ANNA, action: 'server.create', from, to }]);
  });

  it.each([
    ['changes', 'All changes', CHANGE_ACTIONS],
    ['signIns', 'Sign-ins to the gateway', GROUPS.signIns],
  ])('%s asks for its actions', async (value, label, actions) => {
    const { seen } = open(`?action=${value}`);
    expect(await screen.findByText('Added a server')).toBeTruthy();
    expect(seen).toEqual([{ actions: actions.join(',') }]);
    expect(shown('What')).toBe(label);
  });

  it('a choice goes to the address and to the server, and Back returns the one before', async () => {
    const { seen, address, choose, router } = open();
    await screen.findByText('Added a server');
    await choose('What', 'Servers and tools');
    await waitFor(() => expect(seen.at(-1)).toEqual({ actions: GROUPS.servers.join(',') }));
    expect(address()).toEqual({ action: 'servers' });
    await choose('Who', 'ci-bot');
    await waitFor(() =>
      expect(seen.at(-1)).toEqual({ actor: BOT, actions: GROUPS.servers.join(',') }),
    );
    expect(address()).toEqual({ actor: BOT, action: 'servers' });
    await choose('Time', 'Last 24 hours');
    await waitFor(() => expect(address()).toEqual({ actor: BOT, action: 'servers', time: '24h' }));
    await act(() => router.navigate(-2));
    await waitFor(() => expect(shown('Who')).toBe('Anyone'));
    expect(shown('What')).toBe('Servers and tools');
    await choose('What', 'All records');
    await waitFor(() => expect(address()).toEqual({}));
  });

  it('"What" finds an action by its words and by its code', async () => {
    const { user, seen, address } = open();
    await screen.findByText('Added a server');
    await user.click(filter('What'));
    const all = await options();
    expect(all.slice(0, 8)).toEqual([
      'All records',
      'All changes',
      'Servers and tools',
      'People and groups',
      'Skills and folders',
      'Sign-ins to the gateway',
      'Tokens and sign-ins to services',
      'Keys and the log itself',
    ]);
    const search = filter('Search');
    await user.type(search, 'added a server');
    expect(await options()).toEqual(['Added a server']);
    await user.clear(search);
    await user.type(search, 'server.create');
    expect(await options()).toEqual(['Added a server']);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(seen.at(-1)).toEqual({ action: 'server.create' }));
    expect(address()).toEqual({ action: 'server.create' });
  });

  it('a code that is not in the list is taken as typed', async () => {
    const { user, seen } = open();
    await screen.findByText('Added a server');
    await user.click(filter('What'));
    await user.type(await screen.findByRole('combobox', { name: 'Search' }), 'x.y');
    expect(await options()).toEqual(['x.y']);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(seen.at(-1)).toEqual({ action: 'x.y' }));
    expect(shown('What')).toBe('x.y');
  });

  it('dates are taken when the field is left, the end with its whole minute', async () => {
    const { seen, address, choose } = open();
    await screen.findByText('Added a server');
    await choose('Time', 'Choose dates');
    const from = await screen.findByLabelText('From');
    fireEvent.change(from, { target: { value: '2026-12-01T09:30' } });
    fireEvent.blur(from);
    const start = new Date('2026-12-01T09:30:00.000').toISOString();
    await waitFor(() => expect(seen.at(-1)).toEqual({ from: start }));
    const to = screen.getByLabelText('To');
    fireEvent.change(to, { target: { value: '2026-12-02T18:00' } });
    fireEvent.blur(to);
    const bounds = { from: start, to: new Date('2026-12-02T18:00:59.999').toISOString() };
    await waitFor(() => expect(seen.at(-1)).toEqual(bounds));
    expect(address()).toEqual(bounds);
  });

  it('the last 24 hours are counted back from every request', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T09:20:30.400Z'), toFake: ['Date'] });
    const { seen, queryClient } = open('?time=24h');
    await screen.findByText('Added a server');
    vi.setSystemTime(new Date('2026-12-27T10:00:00Z'));
    await act(() => queryClient.refetchQueries({ queryKey: ['audit'] }));
    expect(seen).toEqual([
      { from: '2026-12-26T09:20:30.400Z' },
      { from: '2026-12-26T10:00:00.000Z' },
    ]);
  });

  it('Clear takes all of them away', async () => {
    const { seen, address, user } = open(
      `?actor=${ANNA}&action=changes&from=2026-12-01T09:00:00Z&to=2026-12-02T09:00:00Z`,
    );
    await screen.findByText('Added a server');
    await user.click(button('Clear'));
    await waitFor(() => expect(seen.at(-1)).toEqual({}));
    expect(address()).toEqual({});
  });

  it.each([
    ['somebody who is no id', 'actor=x'],
    ['neither a group nor a code', 'action=nonsense'],
    ['a code longer than the server takes', `action=a.${'x'.repeat(100)}`],
    ['an unreadable date', 'from=yesterday'],
  ])('%s in the address means any', async (_, query) => {
    const { seen } = open(`?${query}`);
    expect(await screen.findByText('Added a server')).toBeTruthy();
    expect(seen).toEqual([{}]);
    expect(['Who', 'What', 'Time'].map(shown)).toEqual(['Anyone', 'All records', 'Any time']);
  });

  it('an end before the start never reaches the server', async () => {
    const from = '2026-12-02T00:00:00.000Z';
    const { seen } = open(`?from=${from}&to=2026-12-01T00:00:00.000Z`);
    await screen.findByText('Added a server');
    expect(seen).toEqual([{ from }]);
  });

  it('an id that is not among the people stays chosen, as the id', async () => {
    const { seen } = open(`?actor=${GONE.toUpperCase()}`, { records: [row(1, { actorId: GONE })] });
    await screen.findByText('Someone who was removed');
    expect(shown('Who')).toBe(GONE);
    expect(seen).toEqual([{ actor: GONE }]);
  });
});

describe('the rows of the audit log', () => {
  it('are in words: who, what and through what', async () => {
    open('', {
      records: [
        row(1, { target: 'gitea', ip: '203.0.113.7' }),
        row(2, { action: 'auth.login', target: null, via: null, ip: '203.0.113.8' }),
        row(3, { action: 'auth.login_failed', target: null, actorId: null, via: null }),
        row(4, {
          action: 'server.sync',
          target: 'gitea',
          actorId: null,
          via: 'scheduler',
          meta: { added: 2, changed: 1, removed: 0 },
        }),
        row(5, { action: 'user.block', target: BOT, actorId: null, via: 'scim' }),
        row(6, {
          action: 'oauth.grant',
          target: GONE,
          via: 'oauth',
          meta: { clientName: 'Cu\u200brsor' },
        }),
        row(7, { action: 'token.revoke', target: GONE, actorId: GONE, via: 'token' }),
        row(8, { action: 'thing.done', target: 'what', actorId: null, via: 'cli' }),
      ],
    });
    await screen.findByText('Someone who was removed');
    await screen.findAllByText(/Gitea/);
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Time',
      'Who',
      'What',
      'Through',
    ]);
    expect(table()).toEqual([
      ['Anna', 'Added a server Gitea', 'Web session, 203.0.113.7'],
      ['Anna', 'Signed in', '203.0.113.8'],
      ['Not known', 'Could not sign in', '—'],
      ['System', 'Tools updated: 2 added, 1 changed Gitea', 'Scheduler'],
      ['Identity provider', 'Blocked a person ci-bot', 'SCIM'],
      ['Anna', 'Allowed an agent CuU+200Brsor', 'MCP client (OAuth)'],
      ['Someone who was removed', 'Revoked a token', 'API token'],
      ['System', 'thing.done', 'CLI'],
    ]);
    expect(screen.getByTitle(GONE)).toBeTruthy();
    expect(screen.getByText('8 records')).toBeTruthy();
  });

  it('a person added after the list was loaded gets a name: the list is asked for again', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T09:20:30Z'), toFake: ['Date'] });
    const { now, queryClient, asked } = open();
    await screen.findByText('Anna');
    expect(asked.users).toBe(1);
    vi.setSystemTime(new Date('2026-12-27T09:30:00Z'));
    now.users = [...PEOPLE, userSummary({ id: GONE, name: 'Newcomer' })];
    now.records = [row(1, { action: 'user.create', target: GONE })];
    await act(() => queryClient.refetchQueries({ queryKey: ['audit'] }));
    await waitFor(() => expect(table()[0]![1]).toBe('Added a person Newcomer'));
    expect(asked.users).toBe(2);
  });

  it('for a person who is really gone the list is asked for once, not on and on', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T09:20:30Z'), toFake: ['Date'] });
    const { now, queryClient, asked, user } = open();
    await screen.findByText('Anna');
    vi.setSystemTime(new Date('2026-12-27T09:30:00Z'));
    now.records = [row(1, { action: 'user.block', target: GONE })];
    await act(() => queryClient.refetchQueries({ queryKey: ['audit'] }));
    await waitFor(() => expect(asked.users).toBe(2));
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    // What draws the page anew does not ask either.
    await user.click(button('Blocked a person'));
    await screen.findByRole('dialog');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(table()[0]![1]).toBe('Blocked a person');
    expect(asked.users).toBe(2);
  });

  it('are there without the names, which can be asked for again', async () => {
    const { user, now } = open('', {
      users: failed,
      servers: failed,
      records: [row(1, { target: 'gitea' })],
    });
    const message = await screen.findByText('People and service accounts could not be loaded');
    expect(await screen.findByText('The servers could not be loaded')).toBeTruthy();
    expect(table()).toEqual([[ANNA, 'Added a server gitea', 'Web session']]);
    now.users = PEOPLE;
    const alert = within(message.closest<HTMLElement>('[role=alert]')!);
    await user.click(alert.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(table()[0]![0]).toBe('Anna'));
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });
});

describe('a record', () => {
  const FULL = row(1, {
    at: `${YEAR}-06-05T12:00:07Z`,
    action: 'tool.access',
    target: 'gitea.delete_issue',
    ip: '203.0.113.7',
    requestId: 'req-7f3a',
    meta: { from: null, to: ['develop\u200bers'] },
  });
  const WORDS = 'Changed who can use a tool';

  it('opens whole by its button, and Escape brings the focus back to it', async () => {
    const { user } = open('', { records: [FULL] });
    await screen.findByText('delete_issue (Gitea)', { exact: false });
    await user.click(button(WORDS));
    const dialog = await screen.findByRole('dialog', { name: WORDS });
    const { When, ...rest } = await record();
    expect(When).toContain(String(YEAR));
    expect(When).toMatch(/:07/);
    expect(rest).toEqual({
      Who: 'Anna',
      About: 'delete_issue (Gitea) gitea.delete_issue',
      Through: 'Web session',
      'IP address': '203.0.113.7',
      'Request ID': 'req-7f3a',
      Action: 'tool.access',
      Details: '{\n  "from": null,\n  "to": [\n    "developU+200Bers"\n  ]\n}',
    });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(dialog.isConnected).toBe(false));
    expect(document.activeElement).toBe(button(WORDS));
  });

  it('opens by its row too, and closes to its button', async () => {
    const { user } = open('', { records: [FULL, row(2)] });
    await user.click(await screen.findByText(/203\.0\.113\.7/));
    const dialog = await screen.findByRole('dialog', { name: WORDS });
    await user.click(within(dialog).getAllByRole('button', { name: 'Close' })[0]!);
    await waitFor(() => expect(dialog.isConnected).toBe(false));
    expect(document.activeElement).toBe(button(WORDS));
  });

  it('does not open when text in its row is selected', async () => {
    open('', { records: [FULL] });
    const cell = await screen.findByText(/203\.0\.113\.7/);
    window.getSelection()!.selectAllChildren(cell);
    fireEvent.click(cell);
    expect(screen.queryByRole('dialog')).toBeNull();
    window.getSelection()!.removeAllRanges();
    fireEvent.click(cell);
    expect(await screen.findByRole('dialog')).toBeTruthy();
  });

  it('of before 2.3 has none of what it does not know', async () => {
    const { user } = open('', {
      records: [row(1, { action: 'auth.login', target: null, via: null })],
    });
    await screen.findByText('Anna');
    expect(table()).toEqual([['Anna', 'Signed in', '—']]);
    await user.click(button('Signed in'));
    const { When: _, ...rest } = await record();
    expect(rest).toEqual({
      Who: 'Anna',
      About: 'None',
      Through: 'None',
      'IP address': 'None',
      'Request ID': 'None',
      Action: 'auth.login',
      Details: 'None',
    });
  });

  it('of an action without words has the code, and the target as recorded', async () => {
    const { user } = open('', { records: [row(1, { action: 'thing.done', target: GONE })] });
    await user.click(await screen.findByRole('button', { name: 'thing.done' }));
    expect(await screen.findByRole('dialog', { name: 'thing.done' })).toBeTruthy();
    expect(await record()).toMatchObject({ About: GONE, Action: 'thing.done' });
  });

  it('names whom it is about beside the id, and tells the id of who is gone', async () => {
    const { user } = open('', {
      records: [row(1, { action: 'user.block', target: BOT, actorId: GONE })],
    });
    await screen.findByText('Someone who was removed');
    await user.click(button('Blocked a person'));
    expect(await record()).toMatchObject({
      Who: `Someone who was removed ${GONE}`,
      About: `ci-bot ${BOT}`,
    });
  });
});

describe('the pages of the audit log', () => {
  it('Older goes on after the last row with the same filters, from the top', async () => {
    const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const { seen, user, address } = open('?action=server.create', {
      records: (query) => ('before' in query ? rowsOf(3, 51) : rowsOf(51)),
    });
    await screen.findByText(/server-50/);
    expect(screen.queryByText(/server-51/)).toBeNull();
    scrolled.mockClear();
    await user.click(button('Older'));
    expect(await screen.findByText(/server-51/)).toBeTruthy();
    expect(seen.at(-1)).toEqual({ action: 'server.create', before: '950' });
    expect(screen.getByText('Page 2')).toBeTruthy();
    expect(scrolled.mock.calls).toEqual([[0, 0]]);
    expect(address()).toEqual({ action: 'server.create' });
    scrolled.mockRestore();
  });
});

const nothingIsClaimed = () => {
  expect(screen.queryByText(/\d records?/)).toBeNull();
  expect(screen.queryByText('No records yet')).toBeNull();
  expect(screen.queryByText('Nothing found')).toBeNull();
  expect(screen.queryByRole('table')).toBeNull();
};

describe('an audit log without rows', () => {
  it('claims nothing before the first answer', async () => {
    open('', { records: () => never });
    expect(await screen.findByText('Loading…')).toBeTruthy();
    nothingIsClaimed();
  });

  it.each([
    ['a failure', failed],
    ['a refusal of the filters', () => errorResponse(422, 'invalid_request', 'to: wrong')],
  ])('after %s claims nothing; the filters stay, and one can try again', async (_, broken) => {
    const { user, now } = open('?action=changes', { records: () => broken });
    expect(await screen.findByText('The records could not be loaded')).toBeTruthy();
    nothingIsClaimed();
    expect(shown('What')).toBe('All changes');
    now.records = [row(1)];
    await user.click(button('Try again'));
    expect(await screen.findByText('Added a server')).toBeTruthy();
  });

  it('says that there are none yet', async () => {
    open('', { records: [] });
    expect(await screen.findByText('No records yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('with filters offers to clear them', async () => {
    const { user, address } = open('?time=7d', {
      records: (query) => ('from' in query ? [] : [row(1)]),
    });
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(button('Clear filters'));
    expect(await screen.findByText('Added a server')).toBeTruthy();
    expect(address()).toEqual({});
  });
});
