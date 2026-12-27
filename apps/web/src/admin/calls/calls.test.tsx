import type { CallEntry, ServerView, UserSummary } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { serverView, userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { strings } from '../../strings.ts';
import { AuditPage } from '../audit/AuditPage.tsx';
import { CallsPage } from './CallsPage.tsx';

const { outcome: outcomes } = strings.calls;
const ANNA = '11111111-1111-4111-8111-111111111111';
const BOT = '22222222-2222-4222-8222-222222222222';
const GONE = 'cccccccc-3333-4333-8333-333333333333';
const NOW = '2026-12-27T09:20:30.400Z';

const JIRA = serverView({ slug: 'jira', name: 'Jira' });
const PEOPLE = [
  userSummary({ id: ANNA, name: 'Anna', email: 'anna@example.com' }),
  userSummary({ id: BOT, name: 'ci-bot', sub: 'svc-ci', kind: 'service' }),
];

const row = (n: number, rest: Partial<CallEntry> = {}): CallEntry => ({
  id: String(1000 - n),
  userId: ANNA,
  tokenId: null,
  server: 'jira',
  tool: `tool_${n}`,
  startedAt: '2026-10-30T10:00:00.000Z',
  durationMs: 1,
  outcome: 'ok',
  ...rest,
});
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
  calls?: Answer<CallEntry> | ((query: Record<string, string>) => Answer<CallEntry>);
}

/** Opens the page and records the query of every `GET /api/calls`, without its `limit`. */
function open(search = '', { servers = [JIRA], users = PEOPLE, calls = [row(1)] }: Serve = {}) {
  const seen: Record<string, string>[] = [];
  const now = { servers, users, calls };
  server.use(
    http.get('/api/servers', () => answer(now.servers)),
    http.get('/api/users', () => answer(now.users)),
    http.get('/api/calls', ({ request }) => {
      const { limit, ...query } = Object.fromEntries(new URL(request.url).searchParams);
      expect(limit).toBe('51');
      seen.push(query);
      if (typeof now.calls !== 'function') return HttpResponse.json(now.calls);
      const body = now.calls(query);
      return body instanceof Response || body instanceof Promise ? body : answer(body);
    }),
  );
  const app = renderWithApp(<CallsPage />, { route: `/admin/calls${search}` });
  return {
    ...app,
    seen,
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
/** The texts of the rows, cell by cell. */
const table = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) =>
      within(r)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    );
const cells = async (column: number) => {
  await screen.findByRole('table');
  return table().map((r) => r[column]);
};

afterEach(() => {
  vi.useRealTimers();
});

describe('the filters of the call log', () => {
  it('come from the address, in the order who, server, result, time', async () => {
    const { seen } = open(
      `?user=${ANNA}&server=jira&outcome=denied:expired&from=2026-12-01T09:00:00Z&to=2026-12-02T18:00:59.999Z`,
    );
    expect(await screen.findByText('tool_1')).toBeTruthy();
    await waitFor(() => expect(shown('Who')).toBe('Anna'));
    await waitFor(() => expect(shown('Server')).toBe('Jira'));
    expect(shown('Result')).toBe(outcomes['denied:expired']);
    expect(shown('Time')).toBe('Choose dates');
    expect(screen.getAllByRole('combobox').map((c) => c.getAttribute('aria-label'))).toEqual([
      'Who',
      'Server',
      'Result',
      'Time',
    ]);
    expect(seen).toEqual([
      {
        user: ANNA,
        server: 'jira',
        outcome: 'denied:expired',
        from: '2026-12-01T09:00:00Z',
        to: '2026-12-02T18:00:59.999Z',
      },
    ]);
  });

  it('a choice goes to the address and to the server, and Back returns the one before', async () => {
    const { seen, address, choose, router } = open('?server=jira', {
      servers: [JIRA, serverView({ slug: 'all', name: 'Everything' })],
    });
    await waitFor(() => expect(shown('Server')).toBe('Jira'));
    await screen.findByText('tool_1');

    await choose('Result', outcomes['timeout']!);
    await waitFor(() => expect(seen.at(-1)).toEqual({ server: 'jira', outcome: 'timeout' }));
    expect(address()).toEqual({ server: 'jira', outcome: 'timeout' });

    await choose('Who', 'ci-bot');
    await waitFor(() =>
      expect(seen.at(-1)).toEqual({ user: BOT, server: 'jira', outcome: 'timeout' }),
    );
    expect(address()).toEqual({ user: BOT, server: 'jira', outcome: 'timeout' });

    await choose('Who', 'Anyone');
    await waitFor(() => expect(address()).toEqual({ server: 'jira', outcome: 'timeout' }));

    // A server may be called what the choice of any server is.
    await choose('Server', 'Everything');
    await waitFor(() => expect(seen.at(-1)).toEqual({ server: 'all', outcome: 'timeout' }));
    expect(address()).toEqual({ server: 'all', outcome: 'timeout' });

    await choose('Server', 'All servers');
    await waitFor(() => expect(address()).toEqual({ outcome: 'timeout' }));

    await act(() => router.navigate(-1));
    await waitFor(() => expect(shown('Server')).toBe('Everything'));
    await act(() => router.navigate(-4));
    await waitFor(() => expect(shown('Server')).toBe('Jira'));
    expect(shown('Result')).toBe('Any result');
  });

  it('"Did not work" is a question of its own to the server', async () => {
    const { seen, address, choose, user } = open();
    await screen.findByText('tool_1');
    expect(seen).toEqual([{}]);
    await user.click(filter('Result'));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'Any result',
      'Did not work',
      ...Object.values(outcomes),
    ]);
    await user.click(screen.getByRole('option', { name: 'Did not work' }));
    await waitFor(() => expect(seen.at(-1)).toEqual({ failed: 'true' }));
    expect(address()).toEqual({ outcome: 'failed' });
    await choose('Result', 'Any result');
    await waitFor(() => expect(address()).toEqual({}));
  });

  it('the last 24 hours are counted back from every request, not from the first one', async () => {
    vi.useFakeTimers({ now: new Date(NOW), toFake: ['Date'] });
    const { seen, address, queryClient } = open('?time=24h');
    await screen.findByText('tool_1');
    expect(seen).toEqual([{ from: '2026-12-26T09:20:30.400Z' }]);
    vi.setSystemTime(new Date('2026-12-27T10:00:00Z'));
    await act(() => queryClient.refetchQueries({ queryKey: ['calls'] }));
    expect(seen.at(-1)).toEqual({ from: '2026-12-26T10:00:00.000Z' });
    expect(address()).toEqual({ time: '24h' });
  });

  it('a date is taken when its field is left', async () => {
    const { seen, address, choose } = open();
    await screen.findByText('tool_1');
    await choose('Time', 'Choose dates');
    const from = await screen.findByLabelText('From');
    expect(address()).toEqual({ time: 'dates' });
    fireEvent.change(from, { target: { value: '2026-12-01T09:00' } });
    fireEvent.blur(from);
    const instant = new Date('2026-12-01T09:00').toISOString();
    await waitFor(() => expect(seen.at(-1)).toEqual({ from: instant }));
    expect(address()).toEqual({ from: instant });
  });

  it('Clear takes all of them away, also a date that was only typed', async () => {
    const { seen, address, user } = open(
      `?user=${ANNA}&server=jira&outcome=failed&from=2026-12-01T09:00:00Z`,
    );
    await screen.findByText('tool_1');
    const to = screen.getByLabelText('To');
    await user.click(to);
    fireEvent.change(to, { target: { value: '2026-12-03T18:00' } });
    await user.click(button('Clear'));
    await waitFor(() => expect(seen.at(-1)).toEqual({}));
    expect(address()).toEqual({});
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
  });

  it.each([
    ['an unknown outcome', 'outcome=nonsense'],
    ['an id that is no id', 'user=anna'],
    ['a name longer than the server takes', `server=${'x'.repeat(201)}`],
    ['an unknown time', 'time=year&from=yesterday'],
    ['what stood for any server in older links', 'server=__all__'],
  ])('%s in the address means any', async (_, query) => {
    const { seen, user } = open(`?${query}`, { servers: [] });
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toEqual([{}]);
    expect(['Who', 'Server', 'Result', 'Time'].map(shown)).toEqual([
      'Anyone',
      'All servers',
      'Any result',
      'Any time',
    ]);
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
    await user.click(filter('Server'));
    expect(await screen.findAllByRole('option')).toHaveLength(1);
  });

  it.each([
    ['is no longer there', [JIRA]],
    ['is not loaded yet', never],
    ['could not be loaded', failed],
  ])('a server that %s stays chosen, by its slug', async (_, servers) => {
    const { seen, user } = open('?server=gone', { servers });
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toEqual([{ server: 'gone' }]);
    expect(shown('Server')).toBe('gone');
    await user.click(filter('Server'));
    expect(await screen.findByRole('option', { name: 'gone', selected: true })).toBeTruthy();
  });

  it('a hidden character in the name of a server is seen in the filter as in the row', async () => {
    const { user } = open('?server=jira', {
      servers: [serverView({ slug: 'jira', name: 'Ji\u200bra' })],
    });
    await waitFor(async () => expect(await cells(2)).toEqual(['JiU+200Bra']));
    expect(shown('Server')).toBe('JiU+200Bra');
    await user.click(filter('Server'));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'All servers',
      'JiU+200Bra',
    ]);
  });

  it('a person who is no longer there stays chosen', async () => {
    const { seen, user } = open(`?user=${GONE.toUpperCase()}`, { calls: [] });
    await waitFor(() => expect(shown('Who')).toBe('Someone who was removed'));
    expect(seen).toEqual([{ user: GONE }]);
    await user.click(filter('Who'));
    const chosen = { name: 'Someone who was removed', selected: true };
    expect(await screen.findByRole('option', chosen)).toBeTruthy();
  });

  it('two of one name are told apart by the email, or the subject of a service account', async () => {
    const { user } = open('', {
      users: [
        ...PEOPLE,
        userSummary({ id: '4', name: 'Anna', email: 'anna@other.example' }),
        userSummary({ id: '5', name: 'Anna', sub: 'svc-anna', kind: 'service' }),
      ],
    });
    // In the rows as well.
    expect(await screen.findByText('Anna (anna@example.com)')).toBeTruthy();
    await user.click(filter('Who'));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'Anyone',
      'Anna (anna@example.com)',
      'Anna (anna@other.example)',
      'Anna (svc-anna)',
      'ci-bot',
    ]);
  });
});

describe('the rows of the call log', () => {
  it('are in words', async () => {
    open('', {
      calls: [
        row(1, { tool: 'create_issue', durationMs: 30_012, outcome: 'denied:quota' }),
        row(2, { userId: BOT, server: 'wiki', durationMs: 42 }),
      ],
    });
    await waitFor(async () => expect(await cells(1)).toEqual(['Anna', 'ci-bot']));
    await waitFor(async () => expect(await cells(2)).toEqual(['Jira', 'wiki']));
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Time',
      'Who',
      'Server',
      'Tool',
      'Result',
      'Took',
    ]);
    expect(table().map((r) => r.slice(3))).toEqual([
      ['create_issue', outcomes['denied:quota'], '30.0 s'],
      ['tool_2', outcomes['ok'], '42 ms'],
    ]);
    expect(screen.getByText('2 records')).toBeTruthy();
  });

  it('a call without a server has a dash, and a hidden character is seen', async () => {
    open('', { calls: [row(1, { server: '', tool: 'read\u200b_all' })] });
    expect(await cells(2)).toEqual(['—']);
    expect(await cells(3)).toEqual(['readU+200B_all']);
  });

  it('a person has the id until the list is there, and is then removed', async () => {
    let arrive!: (r: Response) => void;
    open('', {
      calls: [row(1, { userId: GONE }), row(2)],
      users: () => new Promise<Response>((resolve) => (arrive = resolve)),
    });
    expect(await cells(1)).toEqual([GONE, ANNA]);
    await act(async () => arrive(HttpResponse.json(PEOPLE)));
    await waitFor(async () => expect(await cells(1)).toEqual(['Someone who was removed', 'Anna']));
    // Which one is still to be told.
    expect(screen.getByTitle(GONE)).toBeTruthy();
  });

  it('a list older than the calls is asked again before somebody counts as removed', async () => {
    vi.useFakeTimers({ now: new Date(NOW), toFake: ['Date'] });
    const { now, queryClient } = open();
    await waitFor(async () => expect(await cells(1)).toEqual(['Anna']));
    vi.setSystemTime(new Date(Date.parse(NOW) + 60_000));
    now.users = [...PEOPLE, userSummary({ id: GONE, name: 'Newcomer' })];
    now.calls = [row(1, { userId: GONE })];
    await act(() => queryClient.refetchQueries({ queryKey: ['calls'] }));
    await waitFor(async () => expect(await cells(1)).toEqual(['Newcomer']));
  });

  it('are there without the names, which can be asked for again', async () => {
    const { user, now } = open(`?user=${ANNA}`, { users: failed, servers: failed });
    const message = await screen.findByText('People and service accounts could not be loaded');
    expect(await screen.findByText('The servers could not be loaded')).toBeTruthy();
    expect((await cells(1)).concat(await cells(2))).toEqual([ANNA, 'jira']);
    expect(shown('Who')).toBe(ANNA);
    now.users = PEOPLE;
    const alert = within(message.closest<HTMLElement>('[role=alert]')!);
    await user.click(alert.getByRole('button', { name: 'Try again' }));
    await waitFor(async () => expect(await cells(1)).toEqual(['Anna']));
    expect(screen.queryByText('People and service accounts could not be loaded')).toBeNull();
    // Not lost with the button.
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });
});

const busy = () => screen.getByRole('table').closest('[aria-busy=true]') !== null;

describe('the pages of the call log', () => {
  it('Older goes on after the last row, and brings the top of the page', async () => {
    const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const { seen, user, address } = open('?outcome=failed', {
      calls: (query) => ('before' in query ? rowsOf(3, 51) : rowsOf(51)),
    });
    await screen.findByText('tool_50');
    expect(screen.queryByText('tool_51')).toBeNull();
    expect(screen.getByText('Page 1')).toBeTruthy();
    scrolled.mockClear();
    await user.click(button('Older'));
    expect(await screen.findByText('tool_51')).toBeTruthy();
    expect(seen.at(-1)).toEqual({
      failed: 'true',
      before: '2026-10-30T10:00:00.000Z',
      beforeId: '950',
    });
    expect(screen.getByText('Page 2')).toBeTruthy();
    expect(scrolled.mock.calls).toEqual([[0, 0]]);
    expect(document.activeElement).toBe(button('Older'));
    expect(address()).toEqual({ outcome: 'failed' });

    await user.click(button('Newer'));
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(scrolled).toHaveBeenCalledTimes(2);
    scrolled.mockRestore();
  });

  it('the rows of the page before are busy while another one is on its way', async () => {
    let arrive!: (r: Response) => void;
    const { user } = open('', {
      calls: (query) =>
        'before' in query
          ? () => new Promise<Response>((resolve) => (arrive = resolve))
          : rowsOf(51),
    });
    await screen.findByText('tool_50');
    expect(busy()).toBe(false);
    await user.click(button('Older'));
    expect(busy()).toBe(true);
    expect(screen.getByText('tool_1')).toBeTruthy();
    await act(async () => arrive(HttpResponse.json(rowsOf(3, 51))));
    expect(await screen.findByText('tool_51')).toBeTruthy();
    expect(busy()).toBe(false);
  });

  it('a page that could not be loaded leaves the one before, and the way to try again', async () => {
    let broken = true;
    const { user } = open('', {
      calls: (query) => (!('before' in query) ? rowsOf(51) : broken ? failed : rowsOf(2, 51)),
    });
    await screen.findByText('tool_50');
    await user.click(button('Older'));
    expect(await screen.findByText('The page you asked for could not be loaded')).toBeTruthy();
    expect(screen.getByText('tool_1')).toBeTruthy();
    expect(screen.getByText('Page 1')).toBeTruthy();
    broken = false;
    await user.click(button('Try again'));
    expect(await screen.findByText('tool_52')).toBeTruthy();
    expect(screen.queryByText('The page you asked for could not be loaded')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('another filter begins at the first page and leaves the page where it is', async () => {
    const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const { user, seen, choose } = open('', {
      calls: (query) => ('before' in query ? rowsOf(3, 51) : rowsOf(51)),
    });
    await screen.findByText('tool_50');
    await user.click(button('Older'));
    await screen.findByText('Page 2');
    scrolled.mockClear();
    await choose('Result', 'Did not work');
    expect(await screen.findByText('Page 1')).toBeTruthy();
    expect(seen.at(-1)).toEqual({ failed: 'true' });
    expect(scrolled).not.toHaveBeenCalled();
    scrolled.mockRestore();
  });
});

const nothingIsClaimed = () => {
  expect(screen.queryByText(/\d records?/)).toBeNull();
  expect(screen.queryByText('No calls yet')).toBeNull();
  expect(screen.queryByText('Nothing found')).toBeNull();
  expect(screen.queryByRole('table')).toBeNull();
};

describe('a call log without rows', () => {
  it('claims nothing before the first answer', async () => {
    open('', { calls: never });
    expect(await screen.findByText('Loading…')).toBeTruthy();
    await waitFor(() => expect(filter('Server')).toBeTruthy());
    nothingIsClaimed();
  });

  it('claims nothing after a failure; the filters stay, and one can try again', async () => {
    const { user, now, seen } = open('?server=jira', { calls: failed });
    expect(await screen.findByText('The calls could not be loaded')).toBeTruthy();
    nothingIsClaimed();
    expect(filter('Server')).toBeTruthy();
    expect(button('Clear')).toBeTruthy();
    now.calls = [row(1)];
    await user.click(button('Try again'));
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toHaveLength(2);
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('that was empty and then failed does not say that it is empty', async () => {
    const { now, queryClient } = open('', { calls: [] });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    now.calls = failed;
    await act(() => queryClient.refetchQueries({ queryKey: ['calls'] }));
    expect(await screen.findByText('The calls may be out of date')).toBeTruthy();
    nothingIsClaimed();
  });

  it('rows of an earlier answer stay when a new one fails', async () => {
    const { now, queryClient } = open();
    await screen.findByText('tool_1');
    now.calls = failed;
    await act(() => queryClient.refetchQueries({ queryKey: ['calls'] }));
    expect(await screen.findByText('The calls may be out of date')).toBeTruthy();
    expect(screen.getByText('tool_1')).toBeTruthy();
  });

  it('says that there are none yet', async () => {
    open('', { calls: [] });
    expect(await screen.findByText('No calls yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    // For a screen reader.
    expect(screen.getByText('0 records')).toBeTruthy();
  });

  it('with filters offers to clear them', async () => {
    const { user, address } = open('?time=7d', {
      calls: (query) => ('from' in query ? [] : [row(1)]),
    });
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(button('Clear filters'));
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(address()).toEqual({});
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });
});

describe('AuditPage', () => {
  it('the audit log lists actions', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/audit', () =>
        HttpResponse.json([
          {
            id: '5',
            at: '2026-10-30T10:00:00Z',
            actorId: null,
            action: 'server.created',
            target: 'gitea',
            meta: {},
            ip: null,
            requestId: null,
            via: null,
          },
        ]),
      ),
    );
    renderWithApp(<AuditPage />, { route: '/admin/audit' });
    expect(await screen.findByText('server.created')).toBeTruthy();
    expect(screen.getByText('system')).toBeTruthy();
  });
});
