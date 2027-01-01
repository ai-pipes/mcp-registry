import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';
import { act, createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { formatDateTime, formatShortDateTime } from '@/lib/format.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServersPage } from './ServersPage.tsx';

const at = '2026-12-23T21:40:00Z';
const answer = (list: ServerView[]) =>
  server.use(http.get('/api/servers', () => HttpResponse.json(list)));

function mount(search = '') {
  return renderWithApp(
    [
      { path: '/admin/servers', element: <ServersPage /> },
      { path: '/admin/servers/:slug', element: <p>The page of a server</p> },
    ],
    { route: `/admin/servers${search}` },
  );
}

/** 24 servers, `Server 01` to `Server 24`; the last two failed to update. */
const many = Array.from({ length: 24 }, (_, i) => {
  const n = String(i + 1).padStart(2, '0');
  return serverView({
    slug: `s${n}`,
    name: `Server ${n}`,
    lastSyncAt: at,
    lastSyncError: i >= 22 ? 'boom' : null,
    access: i === 0 ? { kind: 'groups', groups: ['dev'] } : { kind: 'all' },
  });
});

const row = (name: string) => screen.findByRole('row', { name: new RegExp(name) });
const names = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) => within(r).getByRole('link').textContent);

/** The state and the update of a server, as its row shows them. */
const shown = async (name: string) => {
  const cells = within(await row(name)).getAllByRole('cell');
  return [cells[1]!.textContent, cells[5]!.textContent];
};

/** An answer that waits for `send`. */
function hold() {
  let send!: () => void;
  const sent = new Promise<void>((resolve) => {
    send = resolve;
  });
  return { sent, send };
}

async function choose(user: ReturnType<typeof mount>['user'], filter: string, option: string) {
  await user.click(screen.getByRole('combobox', { name: filter }));
  await user.click(await screen.findByRole('option', { name: option }));
}

/** The loaded page; from now on the server fails, and `refresh` is a refresh in the background. */
async function failingRefresh(list: ServerView[], search = '') {
  answer(list);
  const app = mount(search);
  await screen.findByRole('link', { name: list.length > 0 ? 'Server 21' : 'Add a server' });
  expect(screen.queryByRole('alert')).toBeNull();
  server.use(http.get('/api/servers', () => errorResponse(500, 'internal')));
  const refresh = () => act(() => app.queryClient.refetchQueries({ queryKey: queryKeys.servers }));
  return { ...app, refresh };
}
const tryAgain = () => screen.getByRole('button', { name: 'Try again' });

describe('ServersPage', () => {
  it('has a heading, an explanation and a link to add a server', async () => {
    answer([serverView()]);
    mount();
    expect(await screen.findByRole('heading', { level: 1, name: 'Servers' })).toBeTruthy();
    expect(screen.getByText('MCP servers behind the gateway. Each brings its tools.')).toBeTruthy();
    const add = screen.getByRole('link', { name: 'Add a server' });
    expect(add.getAttribute('href')).toBe('/admin/servers/new');
  });

  it('shows a server in a row under the names of the columns', async () => {
    answer([
      serverView({
        url: 'https://gitea.example.com:8443/mcp',
        access: { kind: 'groups', groups: ['dev', 'ops'] },
        toolCount: 1204,
        lastSyncAt: at,
      }),
    ]);
    mount();
    const cells = within(await row('Gitea')).getAllByRole('cell');
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Server',
      'State',
      'Who can use it',
      'People sign in with',
      'Tools',
      'Tools updated',
    ]);
    expect(within(cells[0]!).getByRole('link', { name: 'Gitea' })).toBeTruthy();
    expect(within(cells[0]!).getByText('gitea.example.com:8443')).toBeTruthy();
    expect(cells.slice(1).map((c) => c.textContent)).toEqual([
      'Working',
      'dev, ops',
      'No sign-in',
      '1,204',
      formatShortDateTime(at),
    ]);
    // What a phone shows in front of the value.
    expect(cells.map((c) => c.getAttribute('data-label'))).toEqual([
      null,
      null,
      'Open to',
      'Sign-in',
      'Tools',
      'Updated',
    ]);
    expect(screen.getByRole('status').textContent).toBe('1 server');
  });

  const header = { header: 'Authorization', template: 'Bearer {secret}' };

  it('names every state and when the tools were updated, never the raw error', async () => {
    const date = formatShortDateTime(at);
    answer([
      serverView({ slug: 'a', name: 'Ann', lastSyncAt: at }),
      serverView({ slug: 'b', name: 'Bob', lastSyncAt: at, lastSyncError: 'secret upstream text' }),
      serverView({ slug: 'c', name: 'Cat', lastSyncAt: at, lastSyncError: SYNC_NEEDS_CONNECTION }),
      serverView({ slug: 'd', name: 'Dan' }),
      serverView({
        slug: 'k',
        name: 'Kim',
        lastSyncAt: at,
        auth: { kind: 'shared_secret', ...header },
      }),
      serverView({ slug: 'e', name: 'Zed', lastSyncAt: at, status: 'disabled' }),
    ]);
    const { container } = mount();
    expect(await shown('Ann')).toEqual(['Working', date]);
    expect(await shown('Bob')).toEqual(['Tool update failed', `Tried ${date}`]);
    expect(await shown('Cat')).toEqual(["Needs an admin's sign-in", `Tried ${date}`]);
    expect(await shown('Dan')).toEqual(['Not updated yet', 'Never']);
    expect(await shown('Kim')).toEqual(['Needs a key', date]);
    // The full date is in the tooltip, also after a failure.
    for (const time of container.querySelectorAll('time')) {
      expect([time.title, time.dateTime]).toEqual([formatDateTime(at), at]);
    }
    expect(container.querySelectorAll('time')).toHaveLength(5);
    expect(await shown('Zed')).toEqual(['Turned off', date]);
    expect(container.innerHTML).not.toContain('secret upstream text');
    expect(container.innerHTML).not.toContain(SYNC_NEEDS_CONNECTION);
  });

  it('names how people sign in', async () => {
    const oauth = {
      authorizeUrl: 'https://id.example.com/authorize',
      tokenUrl: 'https://id.example.com/token',
      clientId: 'gateway',
      scopes: [],
    };
    answer([
      serverView({ slug: 'a', name: 'Ann', auth: { kind: 'oauth_user', oauth, ...header } }),
      serverView({ slug: 'b', name: 'Bob', auth: { kind: 'pat_user', ...header } }),
      serverView({ slug: 'c', name: 'Cat', auth: { kind: 'shared_secret', ...header } }),
      serverView({ slug: 'd', name: 'Dan' }),
    ]);
    mount();
    expect(within(await row('Ann')).getByText('Their own account')).toBeTruthy();
    expect(within(await row('Bob')).getByText('Their own token')).toBeTruthy();
    expect(within(await row('Cat')).getByText('A shared key')).toBeTruthy();
    expect(within(await row('Dan')).getByText('No sign-in')).toBeTruthy();
  });

  it('shows 20 servers a page', async () => {
    answer(many);
    const { user } = mount();
    expect(await screen.findByText('1–20 of 24')).toBeTruthy();
    expect(names()).toHaveLength(20);
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByText('21–24 of 24')).toBeTruthy();
    expect(names()).toEqual(['Server 21', 'Server 22', 'Server 23', 'Server 24']);
  });

  it('shows the last page there is when the address asks for a later one', async () => {
    answer(many);
    mount('?page=99&access=everyone');
    expect(await screen.findByText('21–23 of 23')).toBeTruthy();
    expect(names()).toEqual(['Server 22', 'Server 23', 'Server 24']);
  });

  it('applies a state from the address', async () => {
    answer(many);
    mount('?state=failed');
    expect(await screen.findByText('2 servers')).toBeTruthy();
    expect(names()).toEqual(['Server 23', 'Server 24']);
  });

  it('applies a group from the address once the servers are known', async () => {
    const { sent, send } = hold();
    server.use(
      http.get('/api/servers', async () => {
        await sent;
        return HttpResponse.json(many);
      }),
    );
    const { router } = mount('?access=g:dev');
    expect((await screen.findByRole('status')).textContent).toBe('Loading…');
    send();
    expect(await screen.findByText('1 server')).toBeTruthy();
    expect(names()).toEqual(['Server 01']);
    expect(screen.getByRole('combobox', { name: 'Who can use it' }).textContent).toContain('dev');
    expect(router.state.location.search).toBe('?access=g:dev');
  });

  it('offers the values of each filter and filters by them', async () => {
    answer(many);
    const { user } = mount();
    await row('Server 01');
    const options = async (filter: string) => {
      await user.click(screen.getByRole('combobox', { name: filter }));
      const texts = (await screen.findAllByRole('option')).map((o) => o.textContent);
      await user.keyboard('{Escape}');
      await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
      return texts;
    };
    expect(await options('State')).toEqual([
      'Any state',
      'Working',
      'Needs a key',
      'Tool update failed',
      "Needs an admin's sign-in",
      'Not updated yet',
      'Turned off',
    ]);
    expect(await options('Who can use it')).toEqual(['Any access', 'Everyone', 'dev']);
    expect(await options('Sign-in')).toEqual([
      'Any sign-in',
      'Their own account',
      'Their own token',
      'A shared key',
      'No sign-in',
    ]);
    await choose(user, 'State', 'Tool update failed');
    expect(await screen.findByText('2 servers')).toBeTruthy();
  });

  it('shortens a long list of groups, and finds the server by one it does not name', async () => {
    const groups = ['ops', 'dev', 'qa', 'design', 'sales'];
    answer([
      serverView({ slug: 'a', name: 'Ann', access: { kind: 'groups', groups } }),
      serverView({ slug: 'b', name: 'Bob' }),
    ]);
    const { user } = mount();
    const access = within(await row('Ann')).getAllByRole('cell')[2]!;
    expect(access.textContent).toBe('ops, dev, qa and 2 more');
    await choose(user, 'Who can use it', 'sales');
    expect(await screen.findByText('1 server')).toBeTruthy();
    expect(names()).toEqual(['Ann']);
  });

  it('says that nothing is found and shows the list again after clearing', async () => {
    answer(many);
    const { user, router } = mount('?state=failed');
    await screen.findByText('2 servers');
    await user.type(screen.getByRole('searchbox', { name: 'Find a server' }), 'zzz');
    expect(await screen.findByRole('heading', { name: 'Nothing found' })).toBeTruthy();
    expect(screen.getByText('Nothing matches the search and filters.')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByText('1–20 of 24')).toBeTruthy();
    expect(router.state.location.search).toBe('');
    // The button is gone: the focus stays in the list, not at the top of the page.
    const results = screen.getByRole('region', { name: 'Results' });
    expect(document.activeElement).toBe(results);
    expect(within(results).getByRole('table')).toBeTruthy();
  });

  // A screen reader announces a change of a live region, not one that appears with its text.
  it('announces the number of results in one place, also when there are none', async () => {
    answer(many);
    const { user } = mount();
    await screen.findByText('1–20 of 24');
    const status = screen.getByRole('status');
    const search = screen.getByRole('searchbox', { name: 'Find a server' });
    await user.type(search, 'zzz');
    await screen.findByRole('heading', { name: 'Nothing found' });
    expect(screen.getByRole('status')).toBe(status);
    expect(status.textContent).toBe('0 servers');
    await user.clear(search);
    await screen.findByRole('table');
    expect(screen.getByRole('status')).toBe(status);
    expect(status.textContent).toBe('1–20 of 24');
  });

  it('invites to add the first server, without filters', async () => {
    answer([]);
    mount();
    expect(await screen.findByRole('heading', { name: 'No servers yet' })).toBeTruthy();
    expect(screen.getByText('Add your first MCP server.')).toBeTruthy();
    const add = screen.getByRole('link', { name: 'Add a server' });
    expect(add.getAttribute('href')).toBe('/admin/servers/new');
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.queryByRole('combobox')).toBeNull();
  });

  it('tries again after an error and keeps the button until the answer', async () => {
    const { sent, send } = hold();
    server.use(http.get('/api/servers', () => errorResponse(500, 'internal')));
    const { user } = mount();
    const again = await screen.findByRole('button', { name: 'Try again' });
    server.use(
      http.get('/api/servers', async () => {
        await sent;
        return HttpResponse.json([serverView()]);
      }),
    );
    await user.click(again);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Try again' }).getAttribute('aria-disabled')).toBe(
        'true',
      ),
    );
    expect(screen.getByRole('alert').textContent).toContain('500');
    send();
    expect(await row('Gitea')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps the list when a later refresh fails, and says that it may be old', async () => {
    const { refresh, router } = await failingRefresh(many, '?q=server&page=2');
    const search = screen.getByRole('searchbox', { name: 'Find a server' });
    search.focus();
    await refresh();
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('This list may be out of date');
    expect(alert.textContent).toContain('Server error (500)');
    expect(names()).toEqual(['Server 21', 'Server 22', 'Server 23', 'Server 24']);
    expect(document.activeElement).toBe(search);
    expect(router.state.location.search).toBe('?q=server&page=2');
  });

  it('takes the message away after a refresh that works, and the focus goes to the list', async () => {
    const { refresh, user } = await failingRefresh(many, '?page=2');
    await refresh();
    await screen.findByRole('alert');
    // It fails again: the message and its button stay.
    await user.click(tryAgain());
    await waitFor(() => expect(tryAgain().getAttribute('aria-disabled')).not.toBe('true'));
    expect(document.activeElement).toBe(tryAgain());

    answer(many.slice(0, 22));
    await user.click(tryAgain());
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(names()).toEqual(['Server 21', 'Server 22']);
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('keeps the focus in the list when it refreshes by itself under the button', async () => {
    const { refresh } = await failingRefresh(many, '?page=2');
    await refresh();
    await screen.findByRole('alert');
    tryAgain().focus();
    answer(many);
    await refresh();
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('leaves the focus where it is when the list refreshes by itself', async () => {
    const { refresh } = await failingRefresh(many, '?page=2');
    await refresh();
    await screen.findByRole('alert');
    const search = screen.getByRole('searchbox', { name: 'Find a server' });
    search.focus();
    answer(many);
    await refresh();
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(document.activeElement).toBe(search);
  });

  it('says so above an empty list too', async () => {
    const { refresh } = await failingRefresh([]);
    await refresh();
    expect((await screen.findByRole('alert')).textContent).toContain('may be out of date');
    expect(screen.getByRole('heading', { name: 'No servers yet' })).toBeTruthy();
  });

  it.each([
    ['was empty before', []],
    ['had servers before', many],
  ])('keeps the focus on the page when the list is empty and %s', async (_, before) => {
    const { refresh, user } = await failingRefresh(before, '?page=2');
    await refresh();
    await screen.findByRole('alert');
    answer([]);
    await user.click(tryAgain());
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    const results = screen.getByRole('region', { name: 'Results' });
    expect(within(results).getByRole('heading', { name: 'No servers yet' })).toBeTruthy();
    expect(document.activeElement).toBe(results);
  });

  // A screen reader stays silent when the text of a live region does not change.
  it.each([
    ['a refresh', many],
    ['the first load', undefined],
  ])('announces each failure of %s, and nothing while it tries again', async (_, loaded) => {
    if (loaded) {
      const { refresh } = await failingRefresh(loaded, '?page=2');
      await refresh();
    } else {
      server.use(http.get('/api/servers', () => errorResponse(500, 'internal')));
      mount();
    }
    const alert = await screen.findByRole('alert');
    const button = tryAgain();
    const first = within(alert).getByText('Server error (500)', { exact: false });
    const { sent, send } = hold();
    server.use(
      http.get('/api/servers', async () => {
        await sent;
        return errorResponse(500, 'internal');
      }),
    );
    button.focus();
    fireEvent.click(button);
    await waitFor(() => expect(button.getAttribute('aria-disabled')).toBe('true'));
    expect(first.isConnected).toBe(true);
    send();
    await waitFor(() => expect(button.getAttribute('aria-disabled')).not.toBe('true'));
    const second = within(alert).getByText('Server error (500)', { exact: false });
    expect(second === first).toBe(false);
    expect(second.textContent).toBe(first.textContent);
    // The region and the button are the same ones: only the text is new.
    expect(screen.getByRole('alert')).toBe(alert);
    expect(document.activeElement).toBe(button);
  });
});

async function gitea() {
  answer([serverView({ slug: 'git ea' })]);
  const app = mount();
  const found = await row('Gitea');
  return {
    ...app,
    link: within(found).getByRole('link', { name: 'Gitea' }),
    cell: within(found).getByText('Everyone'),
    path: () => app.router.state.location.pathname,
  };
}

describe('opening a server', () => {
  it('the name is a link that also works from the keyboard', async () => {
    const { link, user, path } = await gitea();
    expect(link.getAttribute('href')).toBe('/admin/servers/git%20ea');
    expect(link.getAttribute('title')).toBe('git ea');
    link.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(path()).toBe('/admin/servers/git%20ea'));
  });

  it('a click elsewhere in the row opens the server', async () => {
    const { cell, user, path } = await gitea();
    await user.click(cell);
    await waitFor(() => expect(path()).toBe('/admin/servers/git%20ea'));
  });

  it('a click on the link opens it once', async () => {
    const { link, user, router } = await gitea();
    await user.click(link);
    await screen.findByText('The page of a server');
    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe('/admin/servers');
  });

  it.each([{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }, { altKey: true }])(
    'leaves a click with %o to the browser',
    async (modifier) => {
      const { link, cell, path } = await gitea();
      const click = createEvent.click(link, modifier);
      let handled: boolean | undefined;
      // The last listener: what the page did with the click. jsdom cannot open a link itself.
      const last = (e: Event) => {
        handled = e.defaultPrevented;
        e.preventDefault();
      };
      window.addEventListener('click', last, { once: true });
      fireEvent(link, click);
      expect(handled).toBe(false);
      fireEvent.click(cell, modifier);
      expect(path()).toBe('/admin/servers');
    },
  );

  it('ignores the other mouse buttons', async () => {
    const { cell, path } = await gitea();
    fireEvent.click(cell, { button: 1 });
    expect(path()).toBe('/admin/servers');
  });

  it('ignores the click that ends a selection of text', async () => {
    const { cell, user, path } = await gitea();
    await user.pointer([
      { keys: '[MouseLeft>]', target: cell, offset: 0 },
      { target: cell, offset: 4 },
      { keys: '[/MouseLeft]', target: cell, offset: 4 },
    ]);
    expect(window.getSelection()?.toString()).toBe('Ever');
    expect(path()).toBe('/admin/servers');
  });
});
