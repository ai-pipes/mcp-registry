import { SYNC_NEEDS_CONNECTION, type BridgeStatus } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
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

function mount(view = serverView()) {
  server.use(
    http.get('/api/servers/gitea', () => HttpResponse.json(view)),
    http.get('/api/servers/gitea/tools', () =>
      HttpResponse.json([tool('create_issue'), tool('list_repos', true)]),
    ),
  );
  return renderWithApp(<ServerPage />, {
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
    expect(within(alert).getByRole('link').getAttribute('href')).toBe('/connections');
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

  it('a sync refused for a missing connection links to Connections', async () => {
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
    expect(within(alert).getByRole('link').getAttribute('href')).toBe('/connections');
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
});

const agentView = (extra = {}) =>
  serverView({
    url: 'https://agent.example.com/a2a',
    access: { kind: 'groups', groups: ['dev'] },
    kind: 'a2a',
    agentId: '0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f',
    protocolVersion: '1.0',
    ...extra,
  });
const bridge = (approved: boolean): BridgeStatus => ({
  configured: true,
  usable: true,
  agentId: 'x',
  thumbprint: 't',
  state: 'active',
  cardStatus: 'pending',
  problem: null,
  needs: [{ server: 'gitea', agentId: 'y', skills: ['a'], approved }],
});
const serveBridge = (status: BridgeStatus) =>
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json([])),
    http.get('/api/ecosystem/bridge', () => HttpResponse.json(status)),
  );
const serveNeed = (approved: boolean) => serveBridge(bridge(approved));
const cardBadge = 'Waiting for the agents registry to approve the bridge card';

describe('ServerPage of an agent (a2a)', () => {
  it('shows the card review badge', async () => {
    serveNeed(false);
    mount(agentView());
    expect(await screen.findByText(cardBadge)).toBeTruthy();
    expect(screen.getByText('A2A protocol')).toBeTruthy();
  });

  it('shows no badge once the need is approved', async () => {
    let read = false;
    serveNeed(true);
    const listener = ({ request }: { request: Request }) => {
      if (request.url.endsWith('/api/ecosystem/bridge')) read = true;
    };
    server.events.on('response:mocked', listener);
    try {
      mount(agentView());
      await waitFor(() => expect(read).toBe(true));
      await screen.findByText('create_issue');
      expect(screen.queryByText(cardBadge)).toBeNull();
      expect(screen.queryByText(/bridge/i)).toBeNull();
    } finally {
      server.events.removeListener('response:mocked', listener);
    }
  });

  it.each<[string, Partial<BridgeStatus>, string]>([
    [
      'no bridge is registered',
      { configured: false, usable: false, state: null, cardStatus: null, needs: [] },
      'The bridge is not ready',
    ],
    [
      'the bridge cannot work',
      { usable: false, problem: 'link_changed' },
      'The bridge is not ready',
    ],
    ['no need names the server', { needs: [] }, 'The bridge card does not list this server yet'],
  ])('says so when %s', async (_, change, text) => {
    serveBridge({ ...bridge(true), ...change });
    mount(agentView());
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByText(cardBadge)).toBeNull();
  });

  it('says that the bridge could not be read', async () => {
    serveNeed(true);
    server.use(http.get('/api/ecosystem/bridge', () => errorResponse(500, 'internal')));
    mount(agentView());
    expect(await screen.findByText('The bridge state could not be read')).toBeTruthy();
  });

  it('keeps the dialog open and says why an approval failed', async () => {
    serveNeed(true);
    server.use(
      http.post('/api/servers/gitea/agent-address/approve', () =>
        errorResponse(409, 'bridge_not_ready'),
      ),
    );
    const { user } = mount(agentView({ reviewUrl: 'https://elsewhere.example.org/a2a' }));
    await user.click(await screen.findByRole('button', { name: 'Approve address' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Approve address' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain(
      strings.errors.codes['bridge_not_ready'],
    );
  });

  it('approves a held address only after a confirmation', async () => {
    serveNeed(true);
    let body: unknown;
    const held = 'https://elsewhere.example.org/a2a';
    server.use(
      http.post('/api/servers/gitea/agent-address/approve', async ({ request }) => {
        body = await request.json();
        server.use(
          http.get('/api/servers/gitea', () => HttpResponse.json(agentView({ url: held }))),
        );
        return HttpResponse.json(agentView({ url: held }));
      }),
    );
    const { user } = mount(agentView({ reviewUrl: held }));
    expect(await screen.findByText(held)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Approve address' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(body).toBeUndefined();
    await user.click(within(dialog).getByRole('button', { name: 'Approve address' }));
    await waitFor(() => expect(body).toEqual({ url: held }));
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Approve address' })).toBeNull(),
    );
  });
});
