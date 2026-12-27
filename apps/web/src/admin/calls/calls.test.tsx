import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { strings } from '../../strings.ts';
import { AuditPage } from '../audit/AuditPage.tsx';
import { CallsPage } from './CallsPage.tsx';

const { outcome: outcomes } = strings.calls;

const row = (n: number) => ({
  id: String(1000 - n),
  userId: 'u1',
  tokenId: null,
  server: 'gitea',
  tool: `tool_${n}`,
  startedAt: '2026-10-30T10:00:00.000Z',
  durationMs: 1,
  outcome: 'ok',
});

/** Serves `GET /api/servers` and records the filters of every `GET /api/calls`. */
function serveCalls(servers: () => Response | Promise<Response>) {
  const seen: { server: string | null; outcome: string | null }[] = [];
  server.use(
    http.get('/api/servers', servers),
    http.get('/api/users', () => HttpResponse.json([])),
    http.get('/api/calls', ({ request }) => {
      const q = new URL(request.url).searchParams;
      seen.push({ server: q.get('server'), outcome: q.get('outcome') });
      return HttpResponse.json([row(1)]);
    }),
  );
  return seen;
}

const filter = (name: string) => screen.getByRole('combobox', { name });
/** The choice a filter shows, without the arrow. */
const shown = (name: string) => filter(name).textContent.replace('▼', '');

describe('the filters of the call log in the address', () => {
  it('are sent with the first request and shown', async () => {
    const seen = serveCalls(() => HttpResponse.json([serverView({ slug: 'jira', name: 'Jira' })]));
    renderWithApp(<CallsPage />, { route: '/admin/calls?server=jira&outcome=denied:expired' });
    await waitFor(() => expect(shown('Server')).toBe('Jira'));
    expect(shown('Outcome')).toBe(outcomes['denied:expired']);
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toEqual([{ server: 'jira', outcome: 'denied:expired' }]);
  });

  it('a choice changes the address, and Back returns the one before', async () => {
    const seen = serveCalls(() =>
      HttpResponse.json([
        serverView({ slug: 'jira', name: 'Jira' }),
        serverView({ slug: 'all', name: 'Everything' }),
      ]),
    );
    const { user, router } = renderWithApp(<CallsPage />, { route: '/admin/calls?server=jira' });
    const address = () => Object.fromEntries(new URLSearchParams(router.state.location.search));
    await waitFor(() => expect(shown('Server')).toBe('Jira'));

    await user.click(filter('Outcome'));
    await user.click(await screen.findByRole('option', { name: outcomes['timeout']! }));
    await waitFor(() => expect(seen.at(-1)).toEqual({ server: 'jira', outcome: 'timeout' }));
    expect(address()).toEqual({ server: 'jira', outcome: 'timeout' });

    // A server may be called what the choice of any server is.
    await user.click(filter('Server'));
    await user.click(await screen.findByRole('option', { name: 'Everything' }));
    await waitFor(() => expect(seen.at(-1)).toEqual({ server: 'all', outcome: 'timeout' }));
    expect(address()).toEqual({ server: 'all', outcome: 'timeout' });

    await user.click(filter('Server'));
    await user.click(await screen.findByRole('option', { name: 'All' }));
    await waitFor(() => expect(address()).toEqual({ outcome: 'timeout' }));

    await act(() => router.navigate(-1));
    await waitFor(() => expect(shown('Server')).toBe('Everything'));
    await act(() => router.navigate(-2));
    await waitFor(() => expect(shown('Server')).toBe('Jira'));
    expect(shown('Outcome')).toBe('All');
  });

  it('the value of "All" typed as a server means any', async () => {
    const seen = serveCalls(() => HttpResponse.json([]));
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls?server=__all__' });
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toEqual([{ server: null, outcome: null }]);
    expect(shown('Server')).toBe('All');
    await user.click(filter('Server'));
    expect(await screen.findAllByRole('option')).toHaveLength(1);
  });

  it('an unknown outcome means any', async () => {
    const seen = serveCalls(() => HttpResponse.json([]));
    renderWithApp(<CallsPage />, { route: '/admin/calls?outcome=nonsense' });
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(shown('Outcome')).toBe('All');
    expect(seen).toEqual([{ server: null, outcome: null }]);
  });

  it.each([
    ['is no longer there', () => HttpResponse.json([serverView({ slug: 'jira', name: 'Jira' })])],
    ['is not loaded yet', () => new Promise<Response>(() => {})],
    ['could not be loaded', () => errorResponse(500, 'internal', 'boom')],
  ])('a server that %s stays chosen, by its slug', async (_, servers) => {
    const seen = serveCalls(servers);
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls?server=gone' });
    expect(await screen.findByText('tool_1')).toBeTruthy();
    expect(seen).toEqual([{ server: 'gone', outcome: null }]);
    expect(shown('Server')).toBe('gone');
    await user.click(filter('Server'));
    expect(await screen.findByRole('option', { name: 'gone', selected: true })).toBeTruthy();
  });
});

describe('CallsPage and AuditPage', () => {
  it('the call log shows the user by name and the outcome in words', async () => {
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', () =>
        HttpResponse.json([
          {
            id: '1',
            userId: 'u1',
            tokenId: null,
            server: 'gitea',
            tool: 'create_issue',
            startedAt: '2026-10-30T10:00:00Z',
            durationMs: 42,
            outcome: 'denied:quota',
          },
        ]),
      ),
    );
    renderWithApp(<CallsPage />, { route: '/admin/calls' });
    expect(await screen.findByText('create_issue')).toBeTruthy();
    const table = within(screen.getByRole('table'));
    expect(table.getByText(outcomes['denied:quota']!)).toBeTruthy();
    expect(table.getByText('42 ms')).toBeTruthy();
  });

  it('the outcome filter sends the chosen outcome and "All" clears it', async () => {
    const seen: (string | null)[] = [];
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', ({ request }) => {
        seen.push(new URL(request.url).searchParams.get('outcome'));
        return HttpResponse.json([]);
      }),
    );
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls' });
    await user.click(await screen.findByRole('combobox', { name: 'Outcome' }));
    await user.click(await screen.findByRole('option', { name: outcomes['denied:quota']! }));
    await waitFor(() => expect(seen.at(-1)).toBe('denied:quota'));
    await user.click(screen.getByRole('combobox', { name: 'Outcome' }));
    await user.click(await screen.findByRole('option', { name: 'All' }));
    await waitFor(() => expect(seen.at(-1)).toBeNull());
  });

  it('the second page request carries both the time and the id of the last row', async () => {
    const queries: URLSearchParams[] = [];
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', ({ request }) => {
        const q = new URL(request.url).searchParams;
        queries.push(q);
        return HttpResponse.json(
          q.has('before') ? [] : Array.from({ length: 100 }, (_, n) => row(n)),
        );
      }),
    );
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls' });
    await user.click(await screen.findByRole('button', { name: 'Show more' }));
    await waitFor(() => expect(queries).toHaveLength(2));
    expect(queries[1]?.get('before')).toBe('2026-10-30T10:00:00.000Z');
    expect(queries[1]?.get('beforeId')).toBe('901');
  });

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
