import type { ExpiringServiceTokens, FailingServers, ServerView } from '@mcp/contracts';
import { QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { delay, http } from 'msw';
import type { ReactNode } from 'react';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { createQueryClient } from '@/api/queryClient.ts';
import { serverView } from '../../test/fixtures.ts';
import { errorResponse, problemHandlers, server } from '../../test/msw/handlers.ts';
import { useProblems } from './useProblems.ts';

const SERVERS: ServerView[] = [
  serverView({ slug: 'jira', name: 'Jira', lastSyncError: 'boom' }),
  serverView({ slug: 'wiki', name: 'Wiki', lastSyncAt: '2026-12-01T10:00:00Z' }),
];
const FAILING: FailingServers = [{ server: 'wiki', calls: 40, failed: 30, reason: 'timeout' }];
const TOKENS: ExpiringServiceTokens = [
  {
    tokenId: 't1',
    userId: 's1',
    userName: 'CI Bot',
    name: 'ci',
    expiresAt: '2020-01-01T00:00:00Z',
    lastUsedAt: null,
  },
];
const ALL = ['sync', 'calls', 'tokenExpired'];

const PATHS = {
  servers: '/api/servers',
  failing: '/api/calls/failing',
  tokens: '/api/users/expiring-tokens',
};
const KEYS = {
  servers: queryKeys.servers,
  failing: queryKeys.failingServers,
  tokens: queryKeys.expiringTokens,
};
type Part = keyof typeof PATHS;

function setup({ enabled = true } = {}) {
  const asked: string[] = [];
  onTestFinished(() => server.events.removeAllListeners());
  server.events.on('request:start', ({ request }) => {
    asked.push(new URL(request.url).pathname);
  });
  const client = createQueryClient();
  client.setDefaultOptions({ queries: { retry: false } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result, rerender } = renderHook(useProblems, { wrapper, initialProps: { enabled } });
  return { asked, client, result, rerender };
}

const serve = () =>
  server.use(...problemHandlers({ servers: SERVERS, failing: FAILING, tokens: TOKENS }));
const fail = (part: Part) =>
  server.use(http.get(PATHS[part], () => errorResponse(500, 'internal')));
const kinds = (problems: { kind: string }[] | undefined) => problems?.map(({ kind }) => kind);

describe('useProblems', () => {
  it('knows the problems when all three answers are here', async () => {
    serve();
    const { result } = setup();
    expect(result.current).toMatchObject({ shown: [], known: undefined, loading: true });
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(kinds(result.current.known)).toEqual(ALL);
    expect(kinds(result.current.shown)).toEqual(ALL);
  });

  it('shows what is here while another answer is on its way', async () => {
    serve();
    server.use(http.get(PATHS.failing, () => delay('infinite')));
    const { result } = setup();
    await waitFor(() => expect(kinds(result.current.shown)).toEqual(['sync', 'tokenExpired']));
    expect(result.current).toMatchObject({ known: undefined, loading: true });
  });

  it.each<[Part, string[]]>([
    ['servers', ['tokenExpired']],
    ['failing', ['sync', 'tokenExpired']],
    ['tokens', ['sync', 'calls']],
  ])('without the %s shows the rest and knows nothing', async (part, shown) => {
    serve();
    fail(part);
    const { result } = setup();
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current[part].failure).toBeTruthy();
    expect(kinds(result.current.shown)).toEqual(shown);
    expect(result.current.known).toBeUndefined();
  });

  it.each<Part>(['servers', 'failing', 'tokens'])(
    'keeps the rows when the %s cannot be refreshed, but no longer knows them',
    async (part) => {
      serve();
      const { client, result } = setup();
      await waitFor(() => expect(kinds(result.current.known)).toEqual(ALL));
      fail(part);
      await act(() => client.refetchQueries({ queryKey: KEYS[part], exact: true }));
      await waitFor(() => expect(result.current.known).toBeUndefined());
      expect(kinds(result.current.shown)).toEqual(ALL);
      expect(result.current.loading).toBe(false);
    },
  );

  it('asks for nothing and knows nothing while it is not enabled', async () => {
    serve();
    const { asked, result, rerender } = setup({ enabled: false });
    // A request would have begun by now: enabling it makes all three, once each.
    await act(() => delay(20));
    expect(asked).toEqual([]);
    expect(result.current).toMatchObject({ shown: [], known: undefined, loading: false });
    rerender({ enabled: true });
    await waitFor(() => expect(kinds(result.current.known)).toEqual(ALL));
    expect(asked.toSorted()).toEqual(Object.values(PATHS).toSorted());
    rerender({ enabled: false });
    expect(result.current).toMatchObject({ shown: [], known: undefined, loading: false });
  });
});
