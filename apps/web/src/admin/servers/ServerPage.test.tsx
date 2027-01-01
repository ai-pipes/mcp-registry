import {
  SetStatusRequest,
  SYNC_NEEDS_CONNECTION,
  type AdminTool,
  type ServerView,
} from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { adminTool, serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { silentConnections } from '../../../test/silentConnections.ts';
import { ServerPage } from './ServerPage.tsx';

const KEEPS = 'Agents keep the tools of the last successful update.';
const NONE = 'Agents see no tools of it.';
const WORKING = { lastSyncAt: '2026-12-24T10:00:00Z', toolCount: 1, protocolVersion: '2026-07-28' };
const OWN_TOKEN: ServerView['auth'] = { kind: 'pat_user', header: 'A', template: '{secret}' };

const SHARED: ServerView['auth'] = { ...OWN_TOKEN, kind: 'shared_secret' };
const OAUTH: ServerView['auth'] = {
  kind: 'oauth_user',
  header: 'Authorization',
  template: 'Bearer {secret}',
  oauth: {
    authorizeUrl: 'https://a.example.com/authorize',
    tokenUrl: 'https://a.example.com/token',
    clientId: 'gateway',
    scopes: [],
  },
};
const REJECTED = 'Upstream rejected the credentials (HTTP 401)';
const TO_SETTINGS = ['Open settings', '/admin/servers/gitea?tab=settings'] as const;
const TO_TOOLS = ['Sign in on Tools', '/catalog?q=gitea'] as const;

/** A server of the API: `state` is what it answers with now. */
function mount({
  view = {},
  tools = [adminTool('create_issue'), adminTool('list_repos', { hidden: true })],
  search = '',
  page = <ServerPage />,
}: {
  view?: Partial<ServerView>;
  tools?: AdminTool[];
  search?: string;
  page?: React.ReactElement;
} = {}) {
  const state = { view: serverView({ ...WORKING, ...view }), tools };
  const path = `/api/servers/${encodeURIComponent(state.view.slug)}`;
  server.use(
    http.get(path, () => HttpResponse.json(state.view)),
    http.get(`${path}/tools`, () => HttpResponse.json(state.tools)),
  );
  const app = renderWithApp(page, {
    route: `/admin/servers/${encodeURIComponent(state.view.slug)}${search}`,
    path: '/admin/servers/:slug',
  });
  return { ...app, state };
}

const button = (name: string) => screen.findByRole('button', { name });
const text = (element: HTMLElement) => element.textContent;

/** What the request for an update is answered with. */
const answer = (respond: () => Response | Promise<Response>) =>
  server.use(http.post('/api/servers/gitea/sync', respond));

/** Takes the changes of the state. */
const accept = (state: { view: ServerView }, sent: unknown[] = []) =>
  server.use(
    http.post('/api/servers/gitea/status', async ({ request }) => {
      const body = SetStatusRequest.parse(await request.json());
      sent.push(body);
      state.view = { ...state.view, status: body.status };
      return new HttpResponse(null, { status: 204 });
    }),
  );

describe('the head', () => {
  it('says what the server is and how it is', async () => {
    mount({ view: { description: 'Git\u202E hosting' } });
    const title = await screen.findByRole('heading', { level: 1, name: /Gitea/ });
    expect(text(title)).toContain('Working');
    expect(screen.getByText('U+202E')).toBeTruthy();
    expect(screen.getByText('gitea.example.com')).toBeTruthy();
    expect(screen.getByText('gitea')).toBeTruthy();
    expect(text(screen.getByText(/^Tools updated/))).toContain('Dec 24');
    expect(screen.getByRole('link', { name: 'Servers' }).getAttribute('href')).toBe(
      '/admin/servers',
    );
  });

  it('shows the upstream MCP protocol version when it is known', async () => {
    mount();
    expect(text(await screen.findByText(/^MCP protocol/))).toBe('MCP protocol 2026-07-28');
  });

  it('shows no MCP protocol when the version is unknown, and no time of an update without one', async () => {
    mount({ view: { protocolVersion: undefined, lastSyncAt: null } });
    await button('Update tools');
    expect(screen.queryByText(/MCP protocol/)).toBeNull();
    expect(screen.getByText('Tools never updated')).toBeTruthy();
  });
});

const current = () =>
  within(screen.getByRole('navigation', { name: 'Parts of the server' }))
    .getAllByRole('link')
    .filter((link) => link.getAttribute('aria-current') === 'page')
    .map(text);

it('a server that could not be read again is not said to be never updated', async () => {
  const { queryClient } = mount({ view: { lastSyncAt: null } });
  await screen.findByText('Tools never updated');
  expect(screen.getByText('Not updated yet')).toBeTruthy();
  server.use(http.get('/api/servers/gitea', () => errorResponse(500, 'internal')));
  void queryClient.invalidateQueries({ queryKey: queryKeys.servers });
  await screen.findByText('This page may be out of date');
  expect(screen.queryByText('Tools never updated')).toBeNull();
  expect(screen.queryByText('Not updated yet')).toBeNull();
});

describe('the tabs', () => {
  it.each([
    ['', 'Tools 2'],
    ['?tab=nothing', 'Tools 2'],
    ['?tab=access', 'Access'],
    ['?tab=settings', 'Settings'],
  ])('"%s" opens %s', async (search, name) => {
    mount({ search });
    await screen.findByRole('link', { name: 'Tools 2' });
    expect(current()).toEqual([name]);
    const isTools = name === 'Tools 2';
    expect(screen.queryByRole('searchbox') !== null).toBe(isTools);
    expect(screen.queryByRole('textbox', { name: 'Name' }) !== null).toBe(name === 'Settings');
    expect(screen.queryByRole('button', { name: 'Save access' }) !== null).toBe(name === 'Access');
  });

  it('keeps what is typed in the form while the tools are looked at', async () => {
    const { user } = mount({ search: '?tab=settings' });
    await user.type(await screen.findByRole('textbox', { name: 'Name' }), ' two');
    await user.click(await screen.findByRole('link', { name: 'Tools 2' }));
    await screen.findByText('create_issue');
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
    await user.click(screen.getByRole('link', { name: 'Access' }));
    await screen.findByRole('button', { name: 'Save access' });
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
    await user.click(screen.getByRole('link', { name: 'Settings, unsaved changes' }));
    const name = await screen.findByRole<HTMLInputElement>('textbox', { name: 'Name' });
    expect(name.value).toBe('Gitea two');
  });
});

describe('the answers of the page', () => {
  it('a 404 that is not of the gateway does not say that the server is gone', async () => {
    mount();
    server.use(
      http.get('/api/servers/gitea', () => new HttpResponse('No backend', { status: 404 })),
    );
    expect(await screen.findByText('This server could not be loaded')).toBeTruthy();
    expect(screen.queryByText('Server not found')).toBeNull();
  });

  it('a missing server leads back to the list', async () => {
    mount();
    server.use(http.get('/api/servers/gitea', () => errorResponse(404, 'not_found')));
    expect(await screen.findByText('Server not found')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All servers' }).getAttribute('href')).toBe(
      '/admin/servers',
    );
  });

  it('a server that could not be loaded is asked for again', async () => {
    const { user, state } = mount();
    server.use(
      http.get('/api/servers/gitea', () => errorResponse(500, 'internal'), { once: true }),
    );
    expect(text(await screen.findByRole('alert'))).toContain('This server could not be loaded');
    expect(screen.queryByText('Server not found')).toBeNull();
    await user.click(await button('Try again'));
    expect(await screen.findByRole('heading', { level: 1, name: /Gitea/ })).toBeTruthy();
    expect(state.tools).toHaveLength(2);
  });

  it('tools that could not be loaded leave the rest of the page working', async () => {
    const { user } = mount();
    server.use(http.get('/api/servers/gitea/tools', () => errorResponse(500, 'internal')));
    expect(text(await screen.findByRole('alert'))).toContain('The tools could not be loaded');
    expect(screen.queryByText(/no tools/i)).toBeNull();
    await user.click(screen.getByRole('link', { name: 'Settings' }));
    expect(await screen.findByRole('textbox', { name: 'Name' })).toBeTruthy();
    expect(await button('Turn off')).toBeTruthy();
  });

  it('a refresh that failed takes nothing away and is told once', async () => {
    const { queryClient } = mount();
    await screen.findByText('create_issue');
    server.use(
      http.get('/api/servers/gitea', () => errorResponse(500, 'internal')),
      http.get('/api/servers/gitea/tools', () => errorResponse(500, 'internal')),
    );
    void queryClient.invalidateQueries({ queryKey: queryKeys.servers });
    expect(text(await screen.findByRole('alert'))).toContain('This page may be out of date');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.getByText('create_issue')).toBeTruthy();
    expect(await button('Update tools')).toBeTruthy();
  });
});

describe('"Update tools"', () => {
  it('tells the counts, and is off while it runs', async () => {
    const { user } = mount();
    const finish: (() => void)[] = [];
    const wait = new Promise<void>((resolve) => {
      finish.push(resolve);
    });
    answer(async () => {
      await wait;
      return HttpResponse.json({ added: 3, changed: 1, removed: 2 });
    });
    await user.click(await button('Update tools'));
    expect((await button('Updating…')).getAttribute('aria-disabled')).toBe('true');
    finish[0]!();
    expect(await screen.findByText('Tools updated: 3 added, 1 changed, 2 removed')).toBeTruthy();
    expect(await button('Update tools')).toBeTruthy();
  });

  it('a refusal for a missing sign-in leads to the server among the tools', async () => {
    const { user } = mount({ view: { auth: OWN_TOKEN } });
    answer(() => errorResponse(400, 'needs_connection', 'Admin connection required'));
    await user.click(await button('Update tools'));
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain('Sign in to Gitea to load its tools');
    expect(text(alert)).toContain('their own token');
    expect(text(alert)).toContain(KEEPS);
    expect(within(alert).getByRole('link').getAttribute('href')).toBe('/catalog?q=gitea');
  });

  it('a failure that the server records is one bar, with the time the server tells', async () => {
    const { user, state } = mount();
    const failed = 'Could not reach the upstream';
    answer(() => {
      state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z', lastSyncError: failed };
      return errorResponse(502, 'sync_failed', failed);
    });
    await user.click(await button('Update tools'));
    const time = await screen.findByText(/^Tools tried/);
    expect(text(time)).toContain('Dec 25');
    expect(screen.getAllByRole('alert').map(text)).toEqual([
      expect.stringMatching(
        /^The tools could not be updatedCould not reach the upstream\. Tried Dec 25/,
      ),
    ]);
    // It works the next time: the bar goes, and the focus of its button stays on the page.
    answer(() => {
      state.view = { ...state.view, lastSyncAt: '2026-12-25T09:40:00Z', lastSyncError: null };
      return HttpResponse.json({ added: 0, changed: 0, removed: 0 });
    });
    await user.click(await button('Try again'));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(document.activeElement).not.toBe(document.body);
  });

  it('a failure that the server does not know of is shown, also during the next attempt', async () => {
    const { user } = mount();
    answer(() => errorResponse(500, 'internal'));
    await user.click(await button('Update tools'));
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain('Server error (500)');
    expect(text(alert)).not.toContain('Tried');
    answer(async () => {
      await delay('infinite');
      return HttpResponse.json({});
    });
    await user.click(await button('Try again'));
    await button('Updating…');
    const again = await button('Try again');
    expect(again.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(again);
  });

  it.each([
    [500, 'internal'],
    [429, 'rate_limited'],
  ])(
    'a refusal %i stays at the first re-read and goes with a later update',
    async (status, code) => {
      const { user, state, queryClient } = mount();
      await button('Update tools');
      answer(() => {
        // A scheduled update from before the press, which the page did not know of.
        state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z' };
        return errorResponse(status, code);
      });
      await user.click(await button('Update tools'));
      const time = (day: string) =>
        waitFor(() => expect(text(screen.getByText(/^Tools updated/))).toContain(day));
      await time('Dec 25');
      expect(text(screen.getByRole('alert'))).toContain('The tools could not be updated');
      // Nothing new: it stays.
      await queryClient.invalidateQueries({ queryKey: queryKeys.servers });
      expect(text(screen.getByRole('alert'))).toContain('The tools could not be updated');
      state.view = { ...state.view, lastSyncAt: '2026-12-26T09:30:00Z' };
      void queryClient.invalidateQueries({ queryKey: queryKeys.servers });
      await time('Dec 26');
      expect(screen.queryByRole('alert')).toBeNull();
    },
  );

  it('a refusal gives way at once to a failure that the first re-read tells', async () => {
    const { user, state } = mount();
    await button('Update tools');
    answer(() => {
      const lastSyncError = 'Internal sync error';
      state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z', lastSyncError };
      return errorResponse(500, 'internal');
    });
    await user.click(await button('Update tools'));
    await screen.findByText(/^Tools tried/);
    expect(screen.getAllByRole('alert').map(text)).toEqual([
      expect.stringContaining('Internal sync error. Tried Dec 25'),
    ]);
  });

  it('the first re-read after a refusal is the first one that worked', async () => {
    const { user, state, queryClient } = mount();
    await button('Update tools');
    answer(() => errorResponse(500, 'internal'));
    server.use(
      http.get('/api/servers/gitea', () => errorResponse(500, 'internal'), { once: true }),
    );
    await user.click(await button('Update tools'));
    await screen.findByText('This page may be out of date');
    state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z' };
    void queryClient.invalidateQueries({ queryKey: queryKeys.servers });
    await waitFor(() => expect(text(screen.getByText(/^Tools updated/))).toContain('Dec 25'));
    expect(text(screen.getByRole('alert'))).toContain('The tools could not be updated');
  });

  it.each<[string, () => Response]>([
    ['no answer', () => HttpResponse.error()],
    ['a 502 of a proxy', () => new HttpResponse('Bad gateway', { status: 502 })],
    ['a 504 of a proxy', () => new HttpResponse('Timeout', { status: 504 })],
  ])('%s: the update may have worked, and then there is no bar', async (_, respond) => {
    const { user, state, queryClient } = mount();
    await button('Update tools');
    answer(respond);
    await user.click(await button('Update tools'));
    // It still runs at the first re-read.
    const told = text(await screen.findByRole('alert'));
    expect(told).toContain('The gateway did not confirm the update');
    expect(told).not.toContain('could not be updated');
    await queryClient.invalidateQueries({ queryKey: queryKeys.servers });
    expect(screen.getByRole('alert')).toBeTruthy();
    state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z' };
    void queryClient.invalidateQueries({ queryKey: queryKeys.servers });
    await waitFor(() => expect(text(screen.getByText(/^Tools updated/))).toContain('Dec 25'));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each<[string, () => Response]>([
    ['a lost answer', () => HttpResponse.error()],
    ['an answer that is not understood', () => HttpResponse.json({ ok: true })],
  ])('%s to an update that has worked by the first re-read leaves no bar', async (_, respond) => {
    const { user, state } = mount();
    await button('Update tools');
    answer(() => {
      state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z' };
      return respond();
    });
    await user.click(await button('Update tools'));
    await waitFor(() => expect(text(screen.getByText(/^Tools updated/))).toContain('Dec 25'));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a failure that the server records goes when a later update worked', async () => {
    const { user, state } = mount();
    await button('Update tools');
    answer(() => {
      state.view = { ...state.view, lastSyncAt: '2026-12-25T09:30:00Z' };
      return errorResponse(502, 'sync_failed', 'Could not reach the upstream');
    });
    await user.click(await button('Update tools'));
    await waitFor(() => expect(text(screen.getByText(/^Tools updated/))).toContain('Dec 25'));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    ['is done', () => HttpResponse.json({ added: 0, changed: 0, removed: 0 })],
    ['fails', () => errorResponse(502, 'upstream')],
  ])('that %s makes the servers and their failures out of date', async (_, respond) => {
    answer(respond);
    const { user, queryClient } = mount();
    await screen.findByText('create_issue');
    const keys = [queryKeys.servers, queryKeys.failingServers];
    for (const key of keys) queryClient.setQueryData(key, []);
    await user.click(await button('Update tools'));
    await waitFor(() =>
      expect(keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)).toEqual([
        true,
        true,
      ]),
    );
  });

  it('can be pressed again without waiting for the menu', async () => {
    answer(() => HttpResponse.json({ added: 3, changed: 1, removed: 2 }));
    const { user } = mount({
      page: (
        <>
          {silentConnections()}
          <ServerPage />
        </>
      ),
    });
    await user.click(await button('Update tools'));
    await screen.findByText(/3 added/);
    const again = await button('Update tools');
    expect(again.getAttribute('aria-disabled')).not.toBe('true');
  });
});

describe('the bar of the state', () => {
  it('an unknown failure is shown as the server said it, without advice', async () => {
    mount({ view: { lastSyncError: 'OAuth\u200B provider unavailable' } });
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('U+200B')).toBeTruthy();
    expect(text(alert)).toContain('provider unavailable.');
    expect(text(alert)).toContain(KEEPS);
    expect(within(alert).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(within(alert).queryByRole('link')).toBeNull();
  });

  it.each<[string, string, ServerView['auth'], string, string]>([
    ['The server secret is not set', 'OAuth', OAUTH, ...TO_SETTINGS],
    [REJECTED, 'a shared secret', SHARED, ...TO_SETTINGS],
    [REJECTED, 'OAuth', OAUTH, ...TO_TOOLS],
    [REJECTED, 'an own token', OWN_TOKEN, ...TO_TOOLS],
  ])('"%s" with %s leads to where the key is', async (lastSyncError, _, auth, link, to) => {
    mount({ view: { lastSyncError, auth, secretSet: auth.kind === 'shared_secret' } });
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain(`${lastSyncError}.`);
    expect(within(alert).queryByRole('button')).toBeNull();
    expect(within(alert).getByRole('link', { name: link }).getAttribute('href')).toBe(to);
  });

  it.each<[string, Partial<ServerView>]>([
    ['the last update worked', {}],
    ['the last update had no key either', { lastSyncError: 'The server secret is not set' }],
    ['the last update failed otherwise', { lastSyncError: 'Could not reach the upstream' }],
  ])('a shared key that is not there is asked for: %s', async (_, view) => {
    mount({ view: { ...view, auth: SHARED, secretSet: false } });
    const title = await screen.findByRole('heading', { level: 1, name: /Gitea/ });
    expect(text(title)).toContain('Needs a key');
    const alert = screen.getByRole('alert');
    expect(text(alert)).toContain('This server needs a key');
    expect(text(alert)).toContain('Agents cannot use it until you enter the key in Settings.');
    if (view.lastSyncError) expect(text(alert)).not.toContain(view.lastSyncError);
    expect(within(alert).getByRole('link', { name: TO_SETTINGS[0] }).getAttribute('href')).toBe(
      TO_SETTINGS[1],
    );
  });

  it.each<[string, Partial<ServerView>]>([
    ['no key', { secretSet: false }],
    ['a key that was refused', { secretSet: true, lastSyncError: REJECTED }],
  ])('the settings have no link to themselves: %s', async (_, view) => {
    const { user } = mount({ view: { ...view, auth: SHARED } });
    const link = await screen.findByRole('link', { name: TO_SETTINGS[0] });
    await user.click(link);
    expect(await screen.findByLabelText('Key')).toBeTruthy();
    expect(screen.queryByRole('link', { name: TO_SETTINGS[0] })).toBeNull();
    expect(screen.getByRole('alert')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('after the key is saved, the failure of the update without it is tried again', async () => {
    mount({
      view: { auth: SHARED, secretSet: true, lastSyncError: 'The server secret is not set' },
    });
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(within(alert).queryByRole('link')).toBeNull();
  });

  it('an update that is refused for the missing key asks for the key', async () => {
    const view = { auth: SHARED, secretSet: false };
    const { user } = mount({ view });
    answer(() => errorResponse(502, 'sync_failed', 'The server secret is not set'));
    await user.click(await button('Update tools'));
    await waitFor(async () =>
      expect((await button('Update tools')).hasAttribute('disabled')).toBe(false),
    );
    expect(text(screen.getByRole('alert'))).toContain('This server needs a key');
  });

  it('hidden characters of a name are shown in what it asks', async () => {
    mount({
      view: { name: 'Git\u202Eea', lastSyncError: SYNC_NEEDS_CONNECTION, auth: OWN_TOKEN },
    });
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain('Sign in to GitU+202Eea to load its tools');
  });

  it('a server that could not be read again is not said to have no tools for agents', async () => {
    const { user } = mount({
      view: { toolCount: 0, lastSyncError: 'Could not reach the upstream' },
      tools: [adminTool('create_issue', { hidden: true })],
    });
    expect(text(await screen.findByRole('alert'))).toContain(NONE);
    server.use(
      http.put('/api/servers/gitea/tools/hidden', () => new HttpResponse(null, { status: 204 })),
      http.get('/api/servers/gitea', () => errorResponse(500, 'internal')),
      http.get('/api/servers/gitea/tools', () => HttpResponse.json([adminTool('create_issue')])),
    );
    await user.click(await screen.findByRole('switch', { name: 'Agents see create_issue' }));
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.getByText(/Could not reach the upstream/)).toBeTruthy();
    expect(screen.queryByText(new RegExp(NONE))).toBeNull();
    expect(screen.queryByText(new RegExp(KEEPS))).toBeNull();
  });

  it('says nothing of earlier tools when there has been no successful update', async () => {
    mount({
      view: {
        lastSyncError: 'Could not reach the upstream',
        toolCount: 0,
        protocolVersion: undefined,
      },
      tools: [],
    });
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain(NONE);
    expect(text(alert)).not.toContain(KEEPS);
    expect(await screen.findByText('No tools yet')).toBeTruthy();
  });

  it('a missing sign-in of an administrator leads to the tools, with any slug whole', async () => {
    const slug = 'a&b=c d';
    mount({ view: { slug, lastSyncError: SYNC_NEEDS_CONNECTION, auth: OWN_TOKEN } });
    const alert = await screen.findByRole('alert');
    const link = within(alert).getByRole<HTMLAnchorElement>('link', { name: 'Sign in on Tools' });
    expect(new URL(link.href).searchParams.get('q')).toBe(slug);
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('does not send to a sign-in that the server does not have any more', async () => {
    mount({ view: { lastSyncError: SYNC_NEEDS_CONNECTION } });
    const alert = await screen.findByRole('alert');
    expect(text(alert)).toContain(SYNC_NEEDS_CONNECTION);
    expect(within(alert).queryByRole('link')).toBeNull();
  });
});

describe('turning off and on', () => {
  it('a server that is off says only that, and is turned on from its bar', async () => {
    const { user, state } = mount({ view: { status: 'disabled', lastSyncError: 'Nobody home' } });
    const sent: unknown[] = [];
    accept(state, sent);
    expect(await screen.findByText('This server is turned off')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Update tools' })).toBeNull();
    expect(screen.queryByText(/Nobody home/)).toBeNull();
    await user.click(await button('Turn on'));
    expect(await button('Update tools')).toBeTruthy();
    expect(sent).toEqual([{ status: 'active' }]);
    expect(screen.queryByText('This server is turned off')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('a refusal to turn on is shown', async () => {
    const { user } = mount({ view: { status: 'disabled' } });
    server.use(http.post('/api/servers/gitea/status', () => errorResponse(500, 'internal')));
    await user.click(await button('Turn on'));
    expect(text(await screen.findByRole('alert'))).toContain('The server could not be turned on');
  });

  it('asks before it turns off, and keeps the focus on the page', async () => {
    const { user, state } = mount({ search: '?tab=settings' });
    const sent: unknown[] = [];
    accept(state, sent);
    await user.click(await button('Turn off'));
    const question = await screen.findByRole('alertdialog', { name: 'Turn off Gitea?' });
    expect(sent).toEqual([]);
    await user.click(within(question).getByRole('button', { name: 'Turn off' }));
    expect(await screen.findByText('This server is turned off')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(sent).toEqual([{ status: 'disabled' }]);
    expect(screen.queryByText('Turn off the server')).toBeNull();
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  });

  it('hidden characters of a name are shown in the question', async () => {
    const { user } = mount({ view: { name: 'Git\u202Eea' }, search: '?tab=settings' });
    await user.click(await button('Turn off'));
    expect(await screen.findByRole('alertdialog', { name: 'Turn off GitU+202Eea?' })).toBeTruthy();
  });

  it('a refusal to turn off stays in the question', async () => {
    const { user } = mount({ search: '?tab=settings' });
    server.use(http.post('/api/servers/gitea/status', () => errorResponse(500, 'internal')));
    await user.click(await button('Turn off'));
    const question = await screen.findByRole('alertdialog');
    await user.click(within(question).getByRole('button', { name: 'Turn off' }));
    expect(await within(question).findByText(/Server error \(500\)/)).toBeTruthy();
  });

  it('makes the servers, their failures and the connections out of date, without waiting for the menu', async () => {
    const { user, queryClient, state } = mount({
      search: '?tab=settings',
      page: (
        <>
          {silentConnections()}
          <ServerPage />
        </>
      ),
    });
    accept(state);
    await button('Turn off');
    const keys = [queryKeys.servers, queryKeys.failingServers];
    for (const key of [...keys, queryKeys.usage('UTC')]) queryClient.setQueryData(key, []);
    await user.click(await button('Turn off'));
    const question = await screen.findByRole('alertdialog');
    await user.click(within(question).getByRole('button', { name: 'Turn off' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    const outdated = (key: readonly unknown[]) => queryClient.getQueryState(key)?.isInvalidated;
    expect(keys.map(outdated)).toEqual([true, true]);
    expect(outdated(queryKeys.usage('UTC'))).toBe(false);
    expect(queryClient.isFetching({ queryKey: queryKeys.connections })).toBe(1);
  });

  it('asks for the connections again', async () => {
    const { user, queryClient, state } = mount({ view: { status: 'disabled' } });
    accept(state);
    queryClient.setQueryData(queryKeys.connections, []);
    await user.click(await button('Turn on'));
    await waitFor(() =>
      expect(queryClient.getQueryState(queryKeys.connections)?.isInvalidated).toBe(true),
    );
  });
});
