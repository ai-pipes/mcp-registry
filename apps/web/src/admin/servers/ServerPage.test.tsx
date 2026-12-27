import { SYNC_NEEDS_CONNECTION } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { silentConnections } from '../../../test/silentConnections.ts';
import { ServerPage } from './ServerPage.tsx';

const tool = (name: string, hidden = false) => ({
  ref: `gitea.${name}`,
  name,
  title: null,
  description: `Does ${name}`,
  annotations: {},
  inputSchema: {},
  outputSchema: null,
  hidden,
});

function mount(view = serverView(), page = <ServerPage />) {
  server.use(
    http.get('/api/servers/gitea', () => HttpResponse.json(view)),
    http.get('/api/servers/gitea/tools', () =>
      HttpResponse.json([tool('create_issue'), tool('list_repos', true)]),
    ),
  );
  return renderWithApp(page, {
    route: '/admin/servers/gitea',
    path: '/admin/servers/:slug',
  });
}

describe('ServerPage', () => {
  it('"Sync now" toasts the counts', async () => {
    server.use(
      http.post('/api/servers/gitea/sync', () =>
        HttpResponse.json({ added: 3, changed: 1, removed: 2 }),
      ),
    );
    const { user } = mount();
    await user.click(await screen.findByRole('button', { name: 'Sync now' }));
    expect(await screen.findByText('Added 3, changed 1, removed 2')).toBeTruthy();
  });

  it('shows lastSyncError in an ErrorAlert', async () => {
    mount(serverView({ lastSyncError: 'OAuth provider unavailable' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('OAuth provider unavailable');
  });

  it("a missing connection says to connect one's own account, with a link", async () => {
    mount(serverView({ lastSyncError: SYNC_NEEDS_CONNECTION }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Connect your own account');
    expect(within(alert).getByRole('link').getAttribute('href')).toBe('/catalog?q=gitea');
  });

  it('the link to connect the account carries any slug whole', async () => {
    const slug = 'a&b=c d';
    const path = `/api/servers/${encodeURIComponent(slug)}`;
    const view = serverView({ slug, lastSyncError: SYNC_NEEDS_CONNECTION });
    server.use(
      http.get(path, () => HttpResponse.json(view)),
      http.get(`${path}/tools`, () => HttpResponse.json([])),
    );
    renderWithApp(<ServerPage />, {
      route: `/admin/servers/${encodeURIComponent(slug)}`,
      path: '/admin/servers/:slug',
    });
    const link = within(await screen.findByRole('alert')).getByRole<HTMLAnchorElement>('link');
    expect(new URL(link.href).searchParams.get('q')).toBe(slug);
  });

  it('shows the upstream MCP protocol version when it is known', async () => {
    mount(serverView({ protocolVersion: '2026-07-28' }));
    expect(await screen.findByText('MCP protocol')).toBeTruthy();
    expect(screen.getByText('2026-07-28')).toBeTruthy();
  });

  it('shows no MCP protocol line when the version is unknown', async () => {
    mount(serverView());
    await screen.findByRole('button', { name: 'Sync now' });
    expect(screen.queryByText('MCP protocol')).toBeNull();
  });

  it('a sync refused for a missing connection links to the server among the tools', async () => {
    server.use(
      http.post('/api/servers/gitea/sync', () =>
        HttpResponse.json(
          { error: { code: 'needs_connection', message: 'Admin connection required' } },
          { status: 400 },
        ),
      ),
    );
    const { user } = mount();
    await user.click(await screen.findByRole('button', { name: 'Sync now' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain(SYNC_NEEDS_CONNECTION);
    expect(within(alert).getByRole('link').getAttribute('href')).toBe('/catalog?q=gitea');
  });

  it('the "Hidden" switch of a tool changes that tool alone', async () => {
    let body: unknown;
    server.use(
      http.put('/api/servers/gitea/tools/hidden', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = mount();
    const row = (await screen.findByText('create_issue')).closest('tr')!;
    await user.click(within(row).getByRole('checkbox', { name: 'Hidden: create_issue' }));
    await waitFor(() => expect(body).toEqual({ tools: ['create_issue'], hidden: true }));
  });

  it('shows what the content checks found in a tool, hidden characters as code points', async () => {
    mount();
    server.use(
      http.get('/api/servers/gitea/tools', () =>
        HttpResponse.json([
          tool('create_issue'),
          {
            ...tool('evil'),
            description: 'Does\u202E evil',
            checks: {
              high: 1,
              warnings: 0,
              findings: [
                {
                  rule: 'bidi-control',
                  severity: 'high',
                  path: 'description',
                  line: null,
                  description: 'an override (U+202E)',
                },
              ],
            },
          },
        ]),
      ),
    );
    const row = (await screen.findByText('evil')).closest('tr')!;
    expect(within(row).getByText('bidi-control')).toBeTruthy();
    expect(within(row).getByText('U+202E')).toBeTruthy();
    expect(screen.getByText(/found something in 1 tool\./)).toBeTruthy();
    const clean = screen.getByText('create_issue').closest('tr')!;
    expect(within(clean).queryByText('High')).toBeNull();
  });

  it('says nothing about the content checks when they found nothing', async () => {
    mount();
    await screen.findByText('create_issue');
    expect(screen.queryByText(/content checks/i)).toBeNull();
  });

  it('disabling the server asks for the connections again', async () => {
    server.use(
      http.post('/api/servers/gitea/status', () => new HttpResponse(null, { status: 204 })),
    );
    const { user, queryClient } = mount();
    queryClient.setQueryData(['connections'], []);
    await user.click(await screen.findByRole('button', { name: 'Disable' }));
    await waitFor(() =>
      expect(queryClient.getQueryState(['connections'])?.isInvalidated).toBe(true),
    );
  });

  it.each([
    ['Sync now', 'is done', () => HttpResponse.json({ added: 0, changed: 0, removed: 0 })],
    ['Sync now', 'fails', () => errorResponse(502, 'upstream')],
    ['Disable', 'is done', () => new HttpResponse(null, { status: 204 })],
  ])('"%s" that %s makes the servers and their failures out of date', async (name, _, answer) => {
    server.use(
      http.post('/api/servers/gitea/sync', answer),
      http.post('/api/servers/gitea/status', answer),
    );
    const { user, queryClient } = mount();
    await screen.findByText('create_issue');
    const keys = [queryKeys.servers, queryKeys.failingServers];
    for (const key of keys) queryClient.setQueryData(key, []);
    await user.click(screen.getByRole('button', { name }));
    await waitFor(() =>
      expect(keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)).toEqual([
        true,
        true,
      ]),
    );
  });

  it.each([
    ['Sync now', 'Added 3, changed 1, removed 2'],
    ['Disable', 'Status updated'],
  ])('"%s" can be pressed again without waiting for the menu', async (name, toast) => {
    server.use(
      http.post('/api/servers/gitea/sync', () =>
        HttpResponse.json({ added: 3, changed: 1, removed: 2 }),
      ),
      http.post('/api/servers/gitea/status', () => new HttpResponse(null, { status: 204 })),
    );
    const { user } = mount(
      serverView(),
      <>
        {silentConnections()}
        <ServerPage />
      </>,
    );
    await user.click(await screen.findByRole('button', { name }));
    await screen.findByText(toast);
    await waitFor(() =>
      expect(screen.getByRole('button', { name })).toHaveProperty('disabled', false),
    );
  });
});
