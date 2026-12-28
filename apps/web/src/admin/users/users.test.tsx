import type { UserSummary } from '@mcp/contracts';
import { act, createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { formatDateTime, formatShortDateTime } from '@/lib/format.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { UsersPage } from './UsersPage.tsx';

const at = '2026-12-23T21:40:00Z';
const answer = (users: UserSummary[]) =>
  server.use(http.get('/api/users', () => HttpResponse.json(users)));
const localGroup = (name: string, ...ids: string[]) => ({
  id: name,
  name,
  members: ids.map((id) => ({ id, name: id, kind: 'person' })),
  createdAt: at,
});
const answerGroups = (...groups: ReturnType<typeof localGroup>[]) =>
  server.use(http.get('/api/groups', () => HttpResponse.json(groups)));

const anna = userSummary({
  id: 'u1',
  name: 'Anna',
  email: 'anna@example.com',
  sub: 'idp|77',
  role: 'admin',
  groups: ['mcp-admins'],
  lastLoginAt: at,
});
const boris = userSummary({ id: 'u2', name: 'Boris', sub: '00u1boris', groups: ['mcp-users'] });
const clara = userSummary({ id: 'u3', name: 'Clara', sub: 'clara', directoryManaged: true });
const bot = userSummary({ id: 's1', name: 'CI Bot', sub: 'svc-ci-bot', kind: 'service' });
/** `Person 01` to `Person 24`; the last two are turned off. */
const many = Array.from({ length: 24 }, (_, i) => {
  const n = String(i + 1).padStart(2, '0');
  return userSummary({ id: `p${n}`, name: `Person ${n}`, sub: `sub-${n}`, disabled: i >= 22 });
});

function mount(search = '') {
  return renderWithApp(
    [
      { path: '/admin/users', element: <UsersPage /> },
      { path: '/admin/users/:id', element: <p>The page of a person</p> },
    ],
    { route: `/admin/users${search}` },
  );
}

const row = (name: string) => screen.findByRole('row', { name: new RegExp(name) });
const cells = async (name: string) =>
  within(await row(name))
    .getAllByRole('cell')
    .map((c) => c.textContent);
const state = async (name: string) => (await cells(name))[1];
const names = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) => within(r).getByRole('link').textContent);
const search = () => screen.getByRole('searchbox', { name: 'Find by name, email or ID' });
const filter = (name: string) => screen.getByRole('combobox', { name });

async function choose(user: ReturnType<typeof mount>['user'], name: string, option: string) {
  await user.click(filter(name));
  await user.click(await screen.findByRole('option', { name: option }));
}

/** An answer that waits for `send`. */
function hold() {
  let send!: () => void;
  const sent = new Promise<void>((resolve) => {
    send = resolve;
  });
  return { sent, send };
}

describe('UsersPage', () => {
  beforeEach(() => answerGroups());

  it('shows each person in a row under the names of the columns', async () => {
    answer([anna, boris, clara]);
    answerGroups(localGroup('local:ops', 'u1'), localGroup('local:qa', 'u3'));
    const { container } = mount();
    expect(await cells('Anna')).toEqual([
      'AAnnaanna@example.com',
      'Active',
      'Administrator',
      'mcp-admins, local:ops',
      formatShortDateTime(at),
    ]);
    expect(await cells('Boris')).toEqual([
      'BBoris00u1boris',
      'Active',
      'Member',
      'mcp-users',
      'Never',
    ]);
    expect((await cells('Clara')).slice(1, 4)).toEqual([
      'ActiveManaged by the provider',
      'Member',
      'local:qa',
    ]);
    expect(screen.getByRole('heading', { level: 1, name: 'People' })).toBeTruthy();
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Name',
      'State',
      'Role',
      'Groups',
      'Last sign-in',
    ]);
    // The subject stands in for a missing email, and tells namesakes apart in the title of the link.
    expect(screen.getByText('00u1boris').closest('[title]')?.getAttribute('title')).toBe(
      'Subject (sub)',
    );
    expect(screen.getByRole('link', { name: 'Anna' }).title).toBe('idp|77');
    expect(container.querySelector('time')?.title).toBe(formatDateTime(at));
    expect(screen.getByRole('status').textContent).toBe('3 people');
  });

  it('names the state of each, the strongest one when several are true', async () => {
    const managed = { directoryManaged: true, disabled: true };
    answer([
      userSummary({ id: 'a', name: 'Ann', accessSuspendedAt: at }),
      userSummary({ id: 'b', name: 'Bob', disabled: true, accessSuspendedAt: at }),
      userSummary({ id: 'c', name: 'Cat', ...managed }),
      userSummary({ id: 'd', name: 'Dan', ...managed, blocked: true }),
    ]);
    mount();
    expect(await state('Ann')).toBe('Access refused');
    expect(await state('Bob')).toBe('Turned off');
    expect(await state('Cat')).toBe('Turned off by the providerManaged by the provider');
    expect(await state('Dan')).toBe('BlockedManaged by the provider');
  });

  it('says why access is refused: no sign-in helps whom the provider manages', async () => {
    answer([
      userSummary({ id: 'a', name: 'Ann', accessSuspendedAt: at }),
      userSummary({ id: 'b', name: 'Bob', accessSuspendedAt: at, directoryManaged: true }),
    ]);
    mount();
    await row('Ann');
    expect(screen.getAllByTitle(/provider/).map((e) => [e.textContent, e.title])).toEqual([
      ['Access refused', expect.stringMatching(/refused until they sign in again\.$/)],
      [
        'Access refused',
        expect.stringMatching(/^The identity provider last gave this person no access:/),
      ],
      ['Managed by the provider', expect.anything()],
    ]);
  });

  it('has no service accounts, nor their groups', async () => {
    answer([boris, { ...bot, groups: ['bots'] }]);
    const { user } = mount();
    await row('Boris');
    expect(names()).toEqual(['Boris']);
    await user.click(filter('Group'));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'Any group',
      'No group',
      'mcp-users',
    ]);
  });

  it('marks the hidden characters of a name, an email and a group', async () => {
    answer([
      userSummary({ name: 'An\u202Ena', email: 'a\u200Bb@example.com', groups: ['de\u202Ev'] }),
    ]);
    const { container } = mount();
    await screen.findByRole('table');
    expect([...container.querySelectorAll('mark')].map((m) => m.textContent)).toEqual([
      'U+202E',
      'U+200B',
      'U+202E',
    ]);
  });

  it('shortens a long list of groups, and finds the person by one it does not name', async () => {
    answer([{ ...anna, groups: ['a', 'b', 'c', 'd', 'hidden'] }, boris]);
    mount('?group=hidden');
    expect((await cells('Anna'))[3]).toBe('a, b, c and 2 more');
    expect(names()).toEqual(['Anna']);
  });

  it('keeps the filters in the address: Back undoes one, Clear all of them', async () => {
    answer([anna, boris, clara]);
    answerGroups(localGroup('local:ops', 'u2'));
    const { user, router } = mount();
    await row('Anna');
    await choose(user, 'Role', 'Member');
    await waitFor(() => expect(names()).toEqual(['Boris', 'Clara']));
    await choose(user, 'Group', 'local:ops');
    await waitFor(() => expect(names()).toEqual(['Boris']));
    expect(router.state.location.search).toBe('?role=member&group=local%3Aops');
    await act(() => router.navigate(-1));
    await waitFor(() => expect(names()).toEqual(['Boris', 'Clara']));
    await choose(user, 'Managed by', 'Your identity provider');
    await waitFor(() => expect(names()).toEqual(['Clara']));
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    await waitFor(() => expect(names()).toEqual(['Anna', 'Boris', 'Clara']));
    expect(router.state.location.search).toBe('');
  });

  it('applies what the address says', async () => {
    answer(many);
    mount('?state=off');
    expect(await screen.findByText('2 people')).toBeTruthy();
    expect(names()).toEqual(['Person 23', 'Person 24']);
  });

  it('finds a person by the email and by the subject, also one that is not shown', async () => {
    answer([anna, boris]);
    const { user } = mount();
    await row('Anna');
    await user.type(search(), 'IDP|7');
    await waitFor(() => expect(names()).toEqual(['Anna']));
    await user.clear(search());
    await user.type(search(), 'anna@');
    await waitFor(() => expect(names()).toEqual(['Anna']));
  });

  it('shows 20 people a page', async () => {
    answer(many);
    const { user } = mount();
    expect(await screen.findByText('1–20 of 24')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByText('21–24 of 24')).toBeTruthy();
    expect(names()).toHaveLength(4);
  });

  it('lists people by name before it cuts the pages, whatever order the server sends', async () => {
    answer(many.toReversed());
    mount();
    await row('Person 01');
    expect(names()).toEqual(many.slice(0, 20).map(({ name }) => name));
  });

  it('says that nothing is found, and keeps the focus in the list after clearing', async () => {
    answer([anna]);
    const { user, router } = mount('?q=zzz');
    expect(await screen.findByRole('heading', { name: 'Nothing found' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('0 people');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await row('Anna');
    expect(router.state.location.search).toBe('');
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('a group of the address that nobody has finds nobody, and stays in view', async () => {
    answer([anna]);
    mount('?group=gone');
    expect(await screen.findByRole('heading', { name: 'Nothing found' })).toBeTruthy();
    expect(filter('Group').textContent).toContain('gone');
  });

  it('a click on the row opens the person, the end of selecting text does not', async () => {
    answer([anna]);
    const { router } = mount();
    const text = within(await row('Anna')).getByText('Administrator');
    window.getSelection()?.selectAllChildren(text);
    fireEvent.click(text);
    expect(router.state.location.pathname).toBe('/admin/users');
    window.getSelection()?.removeAllRanges();
    fireEvent(text, createEvent.click(text, { ctrlKey: true }));
    expect(router.state.location.pathname).toBe('/admin/users');
    fireEvent.click(text);
    expect(await screen.findByText('The page of a person')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/admin/users/u1');
  });

  it('says so while it loads and when there is nobody', async () => {
    const { sent, send } = hold();
    server.use(
      http.get('/api/users', async () => {
        await sent;
        return HttpResponse.json([bot]);
      }),
    );
    mount();
    expect((await screen.findByRole('status')).textContent).toBe('Loading…');
    send();
    expect(await screen.findByRole('heading', { name: 'No people yet' })).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  it('tries again after an error', async () => {
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    const { user } = mount();
    expect(await screen.findByText('The people could not be loaded')).toBeTruthy();
    expect(screen.queryByText('Loading…')).toBeNull();
    answer([anna]);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await row('Anna');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('keeps the list when a later refresh fails, and says that it may be old', async () => {
    answer([anna]);
    const { queryClient } = mount();
    await row('Anna');
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(names()).toEqual(['Anna']);
  });
});

describe('UsersPage without the groups of the gateway', () => {
  beforeEach(() => {
    answer([anna, clara]);
    server.use(http.get('/api/groups', () => errorResponse(500, 'internal')));
  });

  it('shows the people, and does not present their groups as complete', async () => {
    const { user } = mount();
    expect((await cells('Anna'))[3]).toBe('mcp-admins and maybe others');
    expect((await cells('Clara'))[3]).toBe('Not known');
    expect(screen.getByText('The groups kept by this gateway could not be loaded')).toBeTruthy();
    answerGroups(localGroup('local:ops', 'u1'));
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(async () => expect((await cells('Anna'))[3]).toBe('mcp-admins, local:ops'));
    expect((await cells('Clara'))[3]).toBe('None');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each(['-', 'local:ops'])('claims nothing about who is in %s', async (group) => {
    const { user } = mount(`?group=${group}`);
    expect(await screen.findByRole('heading', { name: 'Cannot tell who that is' })).toBeTruthy();
    expect(screen.queryByText('0 people')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(names()).toEqual(['Anna', 'Clara']));
  });

  it('still filters by a group of the provider', async () => {
    mount('?group=mcp-admins');
    await row('Anna');
    expect(names()).toEqual(['Anna']);
  });

  it('does not wait for the next attempt once one has failed', async () => {
    renderWithApp(<UsersPage />, { route: '/admin/users', retry: 3 });
    await row('Anna');
    expect(screen.queryByText('The groups kept by this gateway could not be loaded')).toBeNull();
  });
});

/** The answers came; then `path` fails, and the page asks for it again. */
async function stale(path: '/api/users' | '/api/groups', address = '') {
  const app = mount(address);
  await waitFor(() => expect(screen.queryByText('Loading…')).toBeNull());
  await refuse(app, path);
  return app;
}

async function refuse(app: ReturnType<typeof mount>, path: '/api/users' | '/api/groups') {
  server.use(http.get(path, () => errorResponse(500, 'internal')));
  const queryKey = path === '/api/users' ? queryKeys.users : queryKeys.groups;
  await act(() => app.queryClient.refetchQueries({ queryKey, exact: true }));
  await screen.findByRole('alert');
}

describe('UsersPage after a refresh that failed', () => {
  beforeEach(() => answerGroups());

  it('keeps the groups it had, and does not call them complete', async () => {
    answer([anna, boris, { ...clara, groups: [] }]);
    answerGroups(localGroup('local:ops', 'u1'));
    await stale('/api/groups');
    expect(screen.getByText('The groups kept by this gateway may be out of date')).toBeTruthy();
    expect((await cells('Anna'))[3]).toBe('mcp-admins, local:ops and maybe others');
    expect((await cells('Boris'))[3]).toBe('mcp-users and maybe others');
    expect((await cells('Clara'))[3]).toBe('Not known');
  });

  it('shows who was in a group of the gateway, but not that nobody is', async () => {
    answer([anna, boris]);
    answerGroups(localGroup('local:ops', 'u1'));
    const { router } = await stale('/api/groups', '?group=local:ops');
    expect(names()).toEqual(['Anna']);
    await act(() => router.navigate('/admin/users?group=local:qa'));
    expect(await screen.findByRole('heading', { name: 'Cannot tell who that is' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('Cannot tell who that is');
  });

  it('does not say who has no group', async () => {
    answer([anna, { ...clara, groups: [] }]);
    await stale('/api/groups', '?group=-');
    expect(screen.getByRole('heading', { name: 'Cannot tell who that is' })).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('does not say on an old list of people that somebody has no groups', async () => {
    answer([anna, { ...clara, groups: [] }]);
    const { router } = await stale('/api/users');
    expect((await cells('Anna'))[3]).toBe('mcp-admins and maybe others');
    expect((await cells('Clara'))[3]).toBe('Not known');
    await act(() => router.navigate('/admin/users?group=-'));
    expect(await screen.findByRole('heading', { name: 'Cannot tell who that is' })).toBeTruthy();
    expect(screen.getByText('It takes the latest groups, which could not be loaded.')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('Cannot tell who that is');
  });

  it('does not say that there is nobody', async () => {
    answer([]);
    await stale('/api/users');
    expect(screen.getByText('This list may be out of date')).toBeTruthy();
    expect(screen.queryByText('No people yet')).toBeNull();
    expect(screen.getByRole('heading', { name: 'The earlier list was empty' })).toBeTruthy();
  });

  it('says that only the earlier list had no match, until the people come again', async () => {
    answer([anna]);
    const app = mount('?q=zzz');
    await screen.findByText('Nothing found');
    const status = screen.getByRole('status');
    const region = within(screen.getByRole('region', { name: 'Results' }));
    const clear = region.getByRole('button', { name: 'Clear filters' });
    clear.focus();
    await refuse(app, '/api/users');
    expect(screen.queryByText('Nothing found')).toBeNull();
    const title = 'Nothing found in the earlier list';
    expect(screen.getByRole('heading', { name: title })).toBeTruthy();
    // The same elements: the change is announced, and the focus stays.
    expect(screen.getByRole('status')).toBe(status);
    expect(status.textContent).toBe(title);
    expect(document.activeElement).toBe(clear);
    answer([anna]);
    await app.user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(status.textContent).toBe('0 people');
  });
});
