import type { AuditEntry, CallsSummary, PersonServers, UsageResponse } from '@mcp/contracts';
import { focusManager, QueryClientProvider, type UseQueryResult } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import {
  queryKeys,
  useCallsSummary,
  useGrants,
  useLastChanges,
  useTokens,
  useUsage,
  useUserServers,
} from './queries.ts';
import { createQueryClient } from './queryClient.ts';

/** The app's client, without the wait before a retry. */
function setup() {
  const client = createQueryClient();
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retryDelay: 0 } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return { client, wrapper };
}

function countingHandler(path: string, answer: (url: URL) => Response) {
  const asked: string[] = [];
  server.use(
    http.get(path, ({ request }) => {
      asked.push(request.url);
      return answer(new URL(request.url));
    }),
  );
  return asked;
}

const visit = ({ wrapper }: ReturnType<typeof setup>) => renderHook(() => useGrants(), { wrapper });

describe('useGrants', () => {
  it('with sign-in through the browser off (404) answers null and is not asked at the next visit', async () => {
    const asked = countingHandler('/api/oauth/grants', () => errorResponse(404, 'not_found'));
    const app = setup();
    const first = visit(app);
    await waitFor(() => expect(first.result.current.isSuccess).toBe(true));
    expect(first.result.current.data).toBeNull();
    first.unmount();

    const second = visit(app);
    expect(second.result.current.data).toBeNull();
    expect(second.result.current.isFetching).toBe(false);
    expect(asked).toHaveLength(1);
  });

  it('a list is asked again at the next visit', async () => {
    const asked = countingHandler('/api/oauth/grants', () => HttpResponse.json([]));
    const app = setup();
    const first = visit(app);
    await waitFor(() => expect(first.result.current.isSuccess).toBe(true));
    first.unmount();
    visit(app);
    await waitFor(() => expect(asked).toHaveLength(2));
  });

  it("another error fails after the app's retries, and is asked again at the next visit", async () => {
    const asked = countingHandler('/api/oauth/grants', () => errorResponse(500, 'internal'));
    const app = setup();
    const first = visit(app);
    await waitFor(() => expect(first.result.current.isError).toBe(true));
    expect(asked).toHaveLength(4);
    first.unmount();
    visit(app);
    await waitFor(() => expect(asked).toHaveLength(8));
  });
});

const inZone = (timeZone: string) => {
  const options = { ...new Intl.DateTimeFormat().resolvedOptions(), timeZone };
  vi.spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions').mockReturnValue(options);
};

const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

describe('useUsage', () => {
  const USAGE: UsageResponse = {
    hasCalls: false,
    days: Array.from({ length: 7 }, (_, i) => ({ day: `2026-12-0${i + 1}`, calls: 0, failed: 0 })),
    servers: [],
  };

  afterEach(() => {
    focusManager.setFocused(undefined);
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("asks for the days of the browser's zone and keeps them apart from another zone's", async () => {
    inZone('Europe/Belgrade');
    const asked = countingHandler('/api/usage', () => HttpResponse.json(USAGE));
    const { client, wrapper } = setup();
    const { result, rerender } = renderHook(() => useUsage(), { wrapper });
    await waitFor(() => expect(result.current.data).toEqual(USAGE));

    vi.restoreAllMocks();
    inZone('America/New_York');
    rerender();
    expect(result.current.data).toBeUndefined();
    await waitFor(() => expect(result.current.data).toEqual(USAGE));
    expect(asked.map((url) => new URL(url).searchParams.get('tz'))).toEqual([
      'Europe/Belgrade',
      'America/New_York',
    ]);
    expect(client.getQueryData(queryKeys.usage('Europe/Belgrade'))).toEqual(USAGE);
  });

  it('asks once unless told to poll', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = countingHandler('/api/usage', () => HttpResponse.json(USAGE));
    const { result } = renderHook(() => useUsage(), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    await pass(20_000);
    expect(asked).toHaveLength(1);
  });

  it('polls every 5 s, only while the tab is visible', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = countingHandler('/api/usage', () => HttpResponse.json(USAGE));
    const { result } = renderHook(() => useUsage({ poll: true }), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    await pass(4_000);
    expect(asked).toHaveLength(1);
    await pass(1_500);
    await waitFor(() => expect(asked).toHaveLength(2));

    act(() => focusManager.setFocused(false));
    await pass(20_000);
    expect(asked).toHaveLength(2);

    // The return itself asks once; then it goes on every 5 s.
    act(() => focusManager.setFocused(true));
    await waitFor(() => expect(asked).toHaveLength(3));
    await pass(5_500);
    await waitFor(() => expect(asked).toHaveLength(4));
    await pass(5_000);
    await waitFor(() => expect(asked).toHaveLength(5));
  });

  it('a zone the server does not know: the days are those of UTC', async () => {
    inZone('Etc/Unknown');
    const asked = countingHandler('/api/usage', ({ searchParams }) =>
      searchParams.get('tz') === 'UTC'
        ? HttpResponse.json(USAGE)
        : errorResponse(422, 'invalid_request'),
    );
    const { result } = renderHook(() => useUsage(), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.data).toEqual(USAGE));
    expect(asked.map((url) => new URL(url).searchParams.get('tz'))).toEqual(['Etc/Unknown', 'UTC']);
  });

  it.each([
    ['UTC itself refused', 'UTC', 422, 1],
    ['another failure', 'Europe/Belgrade', 400, 1],
    ['both refused', 'Etc/Unknown', 422, 2],
  ])('%s is a failure', async (_, zone, status, requests) => {
    inZone(zone);
    const asked = countingHandler('/api/usage', () => errorResponse(status, 'invalid_request'));
    const { result } = renderHook(() => useUsage(), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(asked).toHaveLength(requests);
  });

  it('goes on polling after an error', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let failing = true;
    countingHandler('/api/usage', () =>
      failing ? errorResponse(422, 'validation') : HttpResponse.json(USAGE),
    );
    const { result } = renderHook(() => useUsage({ poll: true }), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.isError).toBe(true));
    failing = false;
    await pass(5_500);
    await waitFor(() => expect(result.current.data).toEqual(USAGE));
  });
});

describe('the lists that show an agent', () => {
  afterEach(() => {
    focusManager.setFocused(undefined);
    vi.useRealTimers();
  });

  it.each([
    ['tokens', '/api/tokens', () => useTokens({ poll: true })],
    ['programs', '/api/oauth/grants', () => useGrants({ poll: true })],
  ] as const)(
    '%s: polled every 5 s while the tab is visible, also after an error',
    async (_, path, hook) => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      let failing = false;
      const asked = countingHandler(path, () =>
        failing ? errorResponse(422, 'validation') : HttpResponse.json([]),
      );
      const { result } = renderHook<Pick<UseQueryResult, 'isSuccess' | 'isError'>, unknown>(hook, {
        wrapper: setup().wrapper,
      });
      await waitFor(() => expect(result.current.isSuccess).toBe(true));
      await pass(4_000);
      expect(asked).toHaveLength(1);
      failing = true;
      await pass(1_500);
      await waitFor(() => expect(result.current.isError).toBe(true));
      failing = false;
      await pass(5_500);
      await waitFor(() => expect(result.current.isSuccess).toBe(true));

      const before = asked.length;
      act(() => focusManager.setFocused(false));
      await pass(20_000);
      expect(asked).toHaveLength(before);
    },
  );

  it.each([
    ['tokens', '/api/tokens', () => useTokens()],
    ['programs', '/api/oauth/grants', () => useGrants()],
  ] as const)('%s: asked once unless told to poll', async (_, path, hook) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = countingHandler(path, () => HttpResponse.json([]));
    const { result } = renderHook<Pick<UseQueryResult, 'isSuccess' | 'isError'>, unknown>(hook, {
      wrapper: setup().wrapper,
    });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    await pass(20_000);
    expect(asked).toHaveLength(1);
  });

  it('programs that the server does not have (404) are not polled', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = countingHandler('/api/oauth/grants', () => errorResponse(404, 'not_found'));
    const { result } = renderHook(() => useGrants({ poll: true }), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    await pass(20_000);
    expect(asked).toHaveLength(1);
  });
});

describe('useCallsSummary', () => {
  const SUMMARY: CallsSummary = { days: [], outcomes: [], servers: [], callers: [] };

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("asks for the days of the browser's zone, once in a minute", async () => {
    inZone('Europe/Belgrade');
    const asked = countingHandler('/api/calls/summary', () => HttpResponse.json(SUMMARY));
    const { wrapper } = setup();
    const first = renderHook(() => useCallsSummary(), { wrapper });
    await waitFor(() => expect(first.result.current.data).toEqual(SUMMARY));
    first.unmount();
    const second = renderHook(() => useCallsSummary(), { wrapper });
    expect(second.result.current.isFetching).toBe(false);
    expect(asked.map((url) => new URL(url).searchParams.get('tz'))).toEqual(['Europe/Belgrade']);
  });

  it('counts in UTC when the server does not know the zone', async () => {
    inZone('Mars/Olympus');
    const asked = countingHandler('/api/calls/summary', (url) =>
      url.searchParams.get('tz') === 'UTC'
        ? HttpResponse.json(SUMMARY)
        : errorResponse(422, 'validation'),
    );
    const { result } = renderHook(() => useCallsSummary(), { wrapper: setup().wrapper });
    await waitFor(() => expect(result.current.data).toEqual(SUMMARY));
    expect(asked).toHaveLength(2);
  });
});

describe('useLastChanges', () => {
  const entry: AuditEntry = {
    id: '1',
    at: '2026-12-10T10:00:00Z',
    actorId: 'u1',
    action: 'server.create',
    target: 'jira',
    meta: {},
    ip: null,
    requestId: null,
    via: 'session',
  };

  it('asks for the last five records of the actions, again at every visit', async () => {
    const asked = countingHandler('/api/audit', () => HttpResponse.json([entry]));
    const { wrapper } = setup();
    const visitPage = () =>
      renderHook(() => useLastChanges(['server.create', 'tool.hide']), { wrapper });
    const first = visitPage();
    await waitFor(() => expect(first.result.current.data).toEqual([entry]));
    first.unmount();
    // The administrator has changed something meanwhile, on any page.
    visitPage();
    await waitFor(() => expect(asked).toHaveLength(2));
    expect(Object.fromEntries(new URL(asked[0]!).searchParams)).toEqual({
      actions: 'server.create,tool.hide',
      limit: '5',
    });
  });

  // A replica of the release before does not know the filter and answers with the whole log.
  it('leaves out the records of other actions', async () => {
    const other = { ...entry, id: '2', action: 'auth.login' };
    countingHandler('/api/audit', () => HttpResponse.json([other, entry]));
    const { result } = renderHook(() => useLastChanges(['server.create']), setup());
    await waitFor(() => expect(result.current.data).toEqual([entry]));
  });

  it('fails when there are records, but none of the actions', async () => {
    countingHandler('/api/audit', () => HttpResponse.json([{ ...entry, action: 'auth.login' }]));
    const { result } = renderHook(() => useLastChanges(['server.create']), setup());
    await waitFor(() =>
      expect(result.current.failureReason).toMatchObject({ code: 'bad_response' }),
    );
    expect(result.current.data).toBeUndefined();
  });
});

describe('useUserServers', () => {
  it('asks for one person, and again when the people change', async () => {
    const servers: PersonServers = [
      {
        slug: 'jira',
        name: 'Jira',
        status: 'active',
        access: { kind: 'groups', groups: ['developers'] },
        allowed: true,
        reasons: [{ kind: 'group', group: 'developers' }],
        tools: 4,
        toolCount: 5,
      },
    ];
    const asked = countingHandler('/api/users/:id/servers', () => HttpResponse.json(servers));
    const { client, wrapper } = setup();
    const { result } = renderHook(() => useUserServers('a/b'), { wrapper });
    await waitFor(() => expect(result.current.data).toEqual(servers));
    expect(new URL(asked[0]!).pathname).toBe('/api/users/a%2Fb/servers');
    await act(() => client.invalidateQueries({ queryKey: queryKeys.users }));
    expect(asked).toHaveLength(2);
  });
});
