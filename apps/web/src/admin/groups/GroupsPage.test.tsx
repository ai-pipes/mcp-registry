import type { LocalGroup, ServerView, UserSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { serverView, userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { GroupsPage } from './GroupsPage.tsx';

const anna = userSummary({ groups: ['developers'] });
const boris = userSummary({ id: 'u2', name: 'Boris', sub: 'boris' });
const bot = userSummary({
  id: 's1',
  name: 'CI Bot',
  sub: 'svc-ci-bot',
  kind: 'service',
  groups: ['bots'],
});
const ops: LocalGroup = {
  id: 'g1',
  name: 'local:ops',
  members: [{ id: 'u1', name: 'Anna', kind: 'person' }],
  createdAt: '2026-12-01T10:00:00Z',
};
const dev: LocalGroup = { ...ops, id: 'g2', name: 'local:dev', members: [] };
const openTo = (slug: string, name: string, ...groups: string[]) =>
  serverView({ slug, name, access: { kind: 'groups', groups } });
const SERVERS = [
  openTo('gitea', 'Gitea', 'local:ops', 'developers'),
  openTo('grafana', 'Grafana', 'local:ops'),
  serverView({ slug: 'wiki', name: 'Wiki' }),
];

interface Answers {
  users?: UserSummary[];
  groups?: LocalGroup[];
  servers?: ServerView[];
}
const PATHS = { users: '/api/users', groups: '/api/groups', servers: '/api/servers' };
type Source = keyof typeof PATHS;
const SOURCES: Source[] = ['users', 'groups', 'servers'];
const answer = (answers: Answers) =>
  server.use(
    ...SOURCES.flatMap((s) =>
      answers[s] ? [http.get(PATHS[s], () => HttpResponse.json(answers[s]))] : [],
    ),
  );
const fail = (...sources: Source[]) =>
  server.use(...sources.map((s) => http.get(PATHS[s], () => errorResponse(500, 'internal'))));

const GOOD = { users: [anna, boris, bot], groups: [ops, dev], servers: SERVERS };
const mount = (search = '', retry = 0) =>
  renderWithApp(
    [
      { path: '/admin/groups', element: <GroupsPage /> },
      { path: '/admin/users/:id', element: <p>The page of a person</p> },
      { path: '/admin/servers/:slug', element: <p>The page of a server</p> },
    ],
    { route: `/admin/groups${search}`, retry },
  );
function open(search = '', answers: Answers = {}) {
  answer({ ...GOOD, ...answers });
  return mount(search);
}
const at = (name: string) => `?group=${encodeURIComponent(name)}`;
const refetch = ({ queryClient }: ReturnType<typeof mount>, ...sources: Source[]) =>
  act(async () => {
    await Promise.all(
      sources.map((s) => queryClient.refetchQueries({ queryKey: queryKeys[s], exact: true })),
    );
  });
/** The names of the rows. While the panel is open the page behind it is hidden. */
const names = () =>
  screen
    .getAllByRole('row', { hidden: true })
    .slice(1)
    .map((r) => within(r).getByRole('link', { hidden: true }).textContent);
const link = (name: string) => screen.findByRole('link', { name });
const row = async (name: string) => (await link(name)).closest('tr')!;
const cells = async (name: string) =>
  within(await row(name))
    .getAllByRole('cell')
    .map((c) => c.textContent);
const panel = (name: string) => screen.findByRole('dialog', { name });
const part = async (name: string, title: string) =>
  within(await within(await panel(name)).findByRole('group', { name: title }));
const servers = (name: string) => part(name, 'Named in the access of');
const count = () => screen.getByRole('status').textContent;
const chips = async (name: string) =>
  within(await panel(name))
    .queryAllByRole('button', { name: /^Remove / })
    .map((b) => b.getAttribute('aria-label'));

const USERS_FAILED = 'The people and service accounts could not be loaded';
const USERS_STALE = 'Who has which group may be out of date';
const LOCAL_FAILED = 'The groups kept by this gateway could not be loaded';
const LOCAL_STALE = 'The groups kept by this gateway may be out of date';
const SERVERS_FAILED = 'The servers could not be loaded';
const SERVERS_STALE = 'Which servers name a group may be out of date';

/** Holds a request until the function it returns is called, then refuses it with a 500. */
function hold(method: 'put' | 'delete', path: string) {
  let send!: () => void;
  const held = new Promise<void>((resolve) => (send = resolve));
  server.use(
    http[method](path, async () => {
      await held;
      return errorResponse(500, 'internal');
    }),
  );
  return send;
}

/** Takes the members of `local:ops`; answers with what was sent. */
function takeMembers(status = 204) {
  const sent: unknown[] = [];
  server.use(
    http.put('/api/groups/g1/members', async ({ request }) => {
      sent.push(await request.json());
      if (status !== 204) return errorResponse(status, 'invalid_input', 'no such user: s1');
      return new HttpResponse(null, { status });
    }),
  );
  return sent;
}
type User = ReturnType<typeof mount>['user'];
async function pick(user: User, name: string) {
  const dialog = within(await panel('local:ops'));
  await user.type(await dialog.findByRole('combobox', { name: 'Members' }), name);
  await user.click(await screen.findByRole('option', { name: new RegExp(name) }));
}
const press = async (user: User, name: string) =>
  user.click(within(await panel('local:ops')).getByRole('button', { name }));
const ask = async ({ user }: ReturnType<typeof mount>, name: string) => {
  await user.click(
    await within(await panel(name)).findByRole('button', { name: 'Delete the group' }),
  );
  return within(await screen.findByRole('alertdialog', { name: `Delete group "${name}"?` }));
};
const MORE = 'Tools, skills and folders may name it too.';
const start = async ({ user }: ReturnType<typeof mount>) => {
  await user.click(await screen.findByRole('button', { name: 'New group' }));
  return screen.findByLabelText('Name');
};

describe('the list of groups', () => {
  it('shows who keeps each group, how many have it and which servers name it', async () => {
    open();
    await screen.findByRole('link', { name: 'bots' });
    await waitFor(async () => expect((await cells('bots'))[3]).toBe('No server'));
    expect(await cells('bots')).toEqual(['bots', 'Set on service accounts', '1', 'No server']);
    expect(await cells('developers')).toEqual(['developers', 'Provider or operator', '1', 'Gitea']);
    expect(await cells('local:dev')).toEqual(['local:dev', 'This gateway', 'None', 'No server']);
    expect(await cells('local:ops')).toEqual(['local:ops', 'This gateway', '1', 'Gitea, Grafana']);
    expect(names()).toEqual(['bots', 'developers', 'local:dev', 'local:ops']);
    expect(count()).toBe('4 groups');
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Group',
      'Kept by',
      'Known members',
      'Named in the access of',
    ]);
  });

  it('does not credit a provider with the groups of the first administrator', async () => {
    const { user, router } = open('', {
      users: [
        userSummary({
          sub: 'local-admin',
          name: 'Local admin',
          role: 'admin',
          groups: ['mcp-admins', 'mcp-users'],
          lastLoginAt: '2026-12-22T10:05:00Z',
        }),
      ],
      groups: [],
      servers: [],
    });
    expect((await cells('mcp-admins')).slice(0, 2)).toEqual(['mcp-admins', 'Provider or operator']);
    await user.click(screen.getByRole('combobox', { name: 'Kept by' }));
    await user.click(await screen.findByRole('option', { name: 'Provider or operator' }));
    expect(router.state.location.search).toBe('?kept=provider');
    expect(names()).toEqual(['mcp-admins', 'mcp-users']);
    await user.click(await link('mcp-admins'));
    const members = await part('mcp-admins', 'Known members');
    expect(members.getByText(/from the operator of the server/)).toBeTruthy();
    expect(screen.queryByText(/your identity provider/i)).toBeNull();
  });

  it('finds a group by its name and by who keeps it, all in the address', async () => {
    const { user, router } = open();
    await user.type(await screen.findByRole('searchbox', { name: 'Find a group' }), 'dev');
    await waitFor(() => expect(names()).toEqual(['developers', 'local:dev']));
    await user.click(screen.getByRole('combobox', { name: 'Kept by' }));
    await user.click(await screen.findByRole('option', { name: 'This gateway' }));
    await waitFor(() => expect(names()).toEqual(['local:dev']));
    expect(router.state.location.search).toBe('?q=dev&kept=gateway');
  });

  it('says that nothing is found, and clears the filters', async () => {
    const { user } = open('?q=nothing');
    expect(await screen.findByRole('heading', { name: 'Nothing found' })).toBeTruthy();
    expect(count()).toBe('0 groups');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(names()).toHaveLength(4));
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('has 20 on a page', async () => {
    const many = Array.from({ length: 21 }, (_, i) => `team-${String(i + 1).padStart(2, '0')}`);
    open('?page=2', { users: [{ ...anna, groups: many }], groups: [] });
    await link('team-21');
    expect(names()).toEqual(['team-21']);
    expect(count()).toBe('21–21 of 21');
  });

  it('shows the hidden characters of a name', async () => {
    open('', { users: [{ ...anna, groups: ['de\u200Bv'] }], groups: [] });
    expect(await link('deU+200Bv')).toBeTruthy();
  });

  it('says so when there is no group', async () => {
    open('', { users: [boris], groups: [] });
    expect(await screen.findByRole('heading', { name: 'No groups yet' })).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });
});

describe('what a request that failed leaves', () => {
  it('without the people: the groups of the gateway with their members', async () => {
    answer(GOOD);
    fail('users');
    mount();
    await screen.findByText(USERS_FAILED);
    expect(await cells('local:ops')).toEqual(['local:ops', 'This gateway', '1', 'Gitea, Grafana']);
    expect((await cells('local:dev'))[2]).toBe('None');
    expect(names()).toEqual(['local:dev', 'local:ops']);
    expect(count()).toBe('2 groups loaded');
  });

  it('without the groups of the gateway: those that people and accounts have', async () => {
    answer(GOOD);
    fail('groups');
    const { user } = mount();
    await screen.findByText(LOCAL_FAILED);
    await link('developers');
    expect(names()).toEqual(['bots', 'developers']);
    expect(count()).toBe('2 groups loaded');
    answer(GOOD);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await link('local:ops');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
  });

  it('without the servers: the groups, and not that no server names them', async () => {
    answer(GOOD);
    fail('servers');
    mount();
    await screen.findByText(SERVERS_FAILED);
    expect((await cells('local:ops'))[3]).toBe('Not known');
    expect((await cells('local:dev'))[3]).toBe('Not known');
    expect(count()).toBe('4 groups');
  });

  it('without people and groups there is no list, and no word that there are none', async () => {
    answer(GOOD);
    fail('users', 'groups');
    mount();
    await screen.findByText(USERS_FAILED);
    await screen.findByText(LOCAL_FAILED);
    expect(screen.queryByText(/No groups/)).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it.each<[Source, Answers, string]>([
    ['users', { users: [boris], groups: [] }, USERS_STALE],
    ['groups', { users: [boris], groups: [] }, LOCAL_STALE],
  ])(
    '%s: an old empty list does not say that there are no groups',
    async (source, answers, stale) => {
      const page = open('', answers);
      await screen.findByText('No groups yet');
      fail(source);
      await refetch(page, source);
      await screen.findByText(stale);
      expect(screen.queryByText('No groups yet')).toBeNull();
      expect(screen.getByRole('heading', { name: 'No groups in what was loaded' })).toBeTruthy();
    },
  );

  it.each<[Source, string]>([
    ['users', USERS_STALE],
    ['groups', LOCAL_STALE],
  ])('%s: an old list does not say that nothing is found', async (source, stale) => {
    const page = open('?q=nothing');
    await screen.findByText('Nothing found');
    fail(source);
    await refetch(page, source);
    await screen.findByText(stale);
    expect(screen.queryByText('Nothing found')).toBeNull();
    expect(count()).toBe('Nothing found in what was loaded');
  });

  it('groups: an old list does not say that a group has no members', async () => {
    const page = open();
    expect((await cells('local:dev'))[2]).toBe('None');
    fail('groups');
    await refetch(page, 'groups');
    await screen.findByText(LOCAL_STALE);
    expect((await cells('local:dev'))[2]).toBe('Not known');
    expect((await cells('local:ops'))[2]).toBe('1');
  });

  it('shows the groups while the servers are on their way, without a word on who names them', async () => {
    open();
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    server.use(
      http.get('/api/servers', async () => {
        await held;
        return HttpResponse.json(SERVERS);
      }),
    );
    expect((await cells('local:dev'))[3]).toBe('');
    send();
    await waitFor(async () => expect((await cells('local:dev'))[3]).toBe('No server'));
  });

  it('does not wait for a second attempt to show the rest', async () => {
    answer(GOOD);
    fail('groups');
    mount('', 1);
    await link('developers');
    expect(count()).toBe('2 groups loaded');
    expect(screen.queryByRole('alert')).toBeNull();
    await screen.findByText(LOCAL_FAILED);
  });

  it('servers: an old list does not say that no server names a group', async () => {
    const page = open();
    await waitFor(async () => expect((await cells('local:dev'))[3]).toBe('No server'));
    fail('servers');
    await refetch(page, 'servers');
    await screen.findByText(SERVERS_STALE);
    expect((await cells('local:dev'))[3]).toBe('Not known');
    expect((await cells('developers'))[3]).toBe('Gitea and maybe others');
  });
});

describe('the panel of a group', () => {
  it('opens from the row beside the filters, and Escape closes it with the focus on the row', async () => {
    const { user, router } = open('?q=local');
    await user.click(await link('local:ops'));
    await panel('local:ops');
    expect(router.state.location.search).toBe('?q=local&group=local%3Aops');
    expect(names()).toEqual(['local:dev', 'local:ops']);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.search).toBe('?q=local');
    expect(document.activeElement).toBe(await link('local:ops'));
  });

  it('opens by a click on the row, and Back closes it with the focus on the row', async () => {
    const { user, router } = open('?kept=gateway');
    await user.click(within(await row('local:dev')).getByText('This gateway'));
    await panel('local:dev');
    await act(() => router.navigate(-1));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.search).toBe('?kept=gateway');
    await waitFor(async () => expect(document.activeElement).toBe(await link('local:dev')));
  });

  it('leaves the focus with the list when the group is not on this page of it', async () => {
    const { user } = open(`${at('local:ops')}&q=bots`);
    await panel('local:ops');
    await user.keyboard('{Escape}');
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' })),
    );
  });

  it.each(['a/b', '100%', 'c#', 'a b&c=d', '+x'])(
    'opens the group %s by its address',
    async (name) => {
      const { user, router } = open('', { users: [{ ...anna, groups: [name] }], groups: [] });
      await user.click(await link(name));
      await panel(name);
      const { search } = router.state.location;
      expect(new URLSearchParams(search).get('group')).toBe(name);
      // And as the page of a person links to it.
      await act(() => router.navigate('/admin/groups'));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      await act(() => router.navigate(`/admin/groups${at(name)}`));
      expect((await part(name, 'Known members')).getByRole('link', { name: 'Anna' })).toBeTruthy();
    },
  );

  it('shows a group from outside the gateway without a way to change it', async () => {
    const { user, router } = open(at('developers'), {
      users: [anna, { ...bot, groups: ['developers'] }],
    });
    const members = await part('developers', 'Known members');
    expect(
      members.getByText(
        'People have it from the identity provider or from the operator of the server. It cannot be changed here.',
      ),
    ).toBeTruthy();
    expect(
      members.getByText('The groups of a service account are changed on its own page.'),
    ).toBeTruthy();
    expect(members.getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      'Anna',
      'CI BotService account',
    ]);
    expect(members.getByRole('link', { name: 'CI Bot' }).getAttribute('href')).toBe(
      '/admin/service-accounts/s1',
    );
    const buttons = within(await panel('developers')).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Close']);
    expect(
      (await servers('developers')).getAllByRole('link').map((a) => a.getAttribute('href')),
    ).toEqual(['/admin/servers/gitea']);
    await user.click(members.getByRole('link', { name: 'Anna' }));
    expect(await screen.findByText('The page of a person')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/admin/users/u1');
  });

  it('says where a group that only service accounts have is changed', async () => {
    open(at('bots'));
    const members = await part('bots', 'Known members');
    expect(
      members.getByText('The groups of a service account are changed on its own page.'),
    ).toBeTruthy();
    expect(members.queryByText(/identity provider/)).toBeNull();
    expect((await servers('bots')).getByText('No server')).toBeTruthy();
  });

  it('shows 10 members at a time', async () => {
    const many = Array.from({ length: 11 }, (_, i) =>
      userSummary({ id: `p${i}`, name: `Person ${i + 10}`, groups: ['all'] }),
    );
    const { user } = open(at('all'), { users: many });
    const members = await part('all', 'Known members');
    expect(members.getAllByRole('listitem')).toHaveLength(10);
    expect(members.getByRole('status').textContent).toBe('1–10 of 11');
    await user.click(members.getByRole('button', { name: 'Next' }));
    expect(members.getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Person 20']);
  });

  it('says that a group of the address is not there', async () => {
    const { user, router } = open(at('gone/%'));
    const dialog = within(await panel('gone/%'));
    expect(await dialog.findByRole('heading', { name: 'Group not found' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(router.state.location.search).toBe(''));
  });

  it.each<[Source, string, string]>([
    ['users', USERS_FAILED, USERS_STALE],
    ['groups', LOCAL_FAILED, LOCAL_STALE],
  ])(
    '%s: without the latest list does not say that a group is not there',
    async (s, failed, stale) => {
      answer(GOOD);
      fail(s);
      const page = mount(at('gone'));
      const dialog = within(await panel('gone'));
      await dialog.findByText(failed);
      expect(dialog.getByRole('heading', { name: 'Not in what was loaded' })).toBeTruthy();
      expect(dialog.queryByText('Group not found')).toBeNull();
      answer(GOOD);
      await refetch(page, s);
      await dialog.findByText('Group not found');
      fail(s);
      await refetch(page, s);
      await dialog.findByText(stale);
      expect(dialog.queryByText('Group not found')).toBeNull();
    },
  );

  it('servers: an old list does not say that no server names the group', async () => {
    const page = open(at('local:dev'));
    await (await servers('local:dev')).findByText('No server');
    fail('servers');
    await refetch(page, 'servers');
    await within(await panel('local:dev')).findByText(SERVERS_STALE);
    const named = await servers('local:dev');
    expect(named.queryByText('No server')).toBeNull();
    expect(named.getByText('Not known')).toBeTruthy();
  });
});

describe('the members of a group of the gateway', () => {
  it('sends the whole list, and what people can use is asked for again', async () => {
    const sent = takeMembers();
    const { user, queryClient, router } = open(at('local:ops'));
    queryClient.setQueryData(queryKeys.userServers('u1'), []);
    await within(await panel('local:ops')).findByText('Anna');
    expect(
      screen.getByText('People whom your identity provider manages get nothing from this group.'),
    ).toBeTruthy();
    await pick(user, 'CI Bot');
    await press(user, 'Save members');
    expect(await screen.findByText('Members saved')).toBeTruthy();
    expect(sent).toEqual([{ userIds: ['u1', 's1'] }]);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.search).toBe('');
    expect(queryClient.getQueryState(queryKeys.userServers('u1'))?.isInvalidated).toBe(true);
  });

  it('leaves out a member that was removed', async () => {
    const sent = takeMembers();
    const { user } = open(at('local:ops'));
    await user.click(
      await within(await panel('local:ops')).findByRole('button', { name: 'Remove Anna' }),
    );
    await press(user, 'Save members');
    await waitFor(() => expect(sent).toEqual([{ userIds: [] }]));
  });

  it('keeps what was picked when the lists come again, also when they fail', async () => {
    const sent = takeMembers();
    const page = open(at('local:ops'));
    await pick(page.user, 'CI Bot');
    answer({ groups: [{ ...ops, members: [] }, dev], users: [anna, boris, bot] });
    await refetch(page, 'groups', 'users', 'servers');
    expect(await chips('local:ops')).toEqual(['Remove Anna', 'Remove CI Bot']);
    fail('groups', 'users', 'servers');
    await refetch(page, 'groups', 'users', 'servers');
    await within(await panel('local:ops')).findByText(LOCAL_STALE);
    expect(await chips('local:ops')).toEqual(['Remove Anna', 'Remove CI Bot']);
    await press(page.user, 'Save members');
    await waitFor(() => expect(sent).toEqual([{ userIds: ['u1', 's1'] }]));
  });

  it('follows the latest members until something is picked', async () => {
    const page = open(at('local:ops'));
    await within(await panel('local:ops')).findByText('Anna');
    const both = [...ops.members, { id: 'u2', name: 'Boris', kind: 'person' as const }];
    answer({ groups: [{ ...ops, members: both }] });
    await refetch(page, 'groups');
    await waitFor(async () =>
      expect(await chips('local:ops')).toEqual(['Remove Anna', 'Remove Boris']),
    );
  });

  it('without the people names the members, and does not say that nobody matches', async () => {
    answer(GOOD);
    fail('users');
    const { user } = mount(at('local:ops'));
    const dialog = within(await panel('local:ops'));
    await dialog.findByText(USERS_FAILED);
    expect(await chips('local:ops')).toEqual(['Remove Anna']);
    await user.type(dialog.getByRole('combobox', { name: 'Members' }), 'x');
    expect(await screen.findByText('Not everybody is loaded')).toBeTruthy();
    expect(screen.queryByText('Nobody matches')).toBeNull();
  });

  it('shows the hidden characters of a member', async () => {
    const name = 'An\u202Ena';
    const { user } = open(at('local:ops'), {
      users: [
        { ...anna, name },
        { ...boris, name: 'Bo\u200Bris' },
      ],
      groups: [{ ...ops, members: [{ id: 'u1', name, kind: 'person' }] }],
    });
    const dialog = within(await panel('local:ops'));
    expect(await dialog.findByText('AnU+202Ena')).toBeTruthy();
    expect(await chips('local:ops')).toEqual(['Remove AnU+202Ena']);
    await user.type(dialog.getByRole('combobox', { name: 'Members' }), 'bor');
    expect(await screen.findByRole('option', { name: /BoU\+200Bris/ })).toBeTruthy();
  });

  it('a refused list (422) is shown under the field, and nothing is lost', async () => {
    takeMembers(422);
    const { user } = open(at('local:ops'));
    await pick(user, 'CI Bot');
    await press(user, 'Save members');
    const field = within(await panel('local:ops')).getByRole('combobox', { name: 'Members' });
    await waitFor(() => expect(field.getAttribute('aria-invalid')).toBe('true'));
    const described = field.getAttribute('aria-describedby')!.split(' ');
    expect(described.map((id) => document.getElementById(id)?.textContent)).toContain(
      'no such user: s1',
    );
    expect(await chips('local:ops')).toEqual(['Remove Anna', 'Remove CI Bot']);
  });

  it('sends nothing until something is picked', async () => {
    const { user } = open(at('local:ops'));
    const save = await within(await panel('local:ops')).findByRole<HTMLButtonElement>('button', {
      name: 'Save members',
    });
    expect(save.disabled).toBe(true);
    await pick(user, 'CI Bot');
    expect(save.disabled).toBe(false);
  });

  it('tells of a save that failed after Back, and lets another group close meanwhile', async () => {
    const answerIt = hold('put', '/api/groups/g1/members');
    const page = open(at('developers'));
    await panel('developers');
    await act(() => page.router.navigate(`/admin/groups${at('local:ops')}`));
    await pick(page.user, 'CI Bot');
    await press(page.user, 'Save members');
    await screen.findByRole('button', { name: 'Saving…' });
    await act(() => page.router.navigate(-1));
    await panel('developers');
    await page.user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'developers' })).toBeNull());
    answerIt();
    expect(
      await screen.findAllByText(/^The members of local:ops were not saved: /),
    ).not.toHaveLength(0);
  });

  it('reopened while it saves, offers nothing until the answer', async () => {
    const answerIt = hold('put', '/api/groups/g1/members');
    const page = open(at('local:ops'));
    await pick(page.user, 'CI Bot');
    await press(page.user, 'Save members');
    await screen.findByRole('button', { name: 'Saving…' });
    await act(() => page.router.navigate('/admin/groups'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await act(() => page.router.navigate(`/admin/groups${at('local:ops')}`));
    await pick(page.user, 'Boris');
    const dialog = within(await panel('local:ops'));
    const states = () =>
      ['Delete the group', 'Cancel', /^Sav/].map(
        (name) => dialog.getByRole<HTMLButtonElement>('button', { name }).disabled,
      );
    expect(states()).toEqual([true, true, true]);
    answerIt();
    await waitFor(() => expect(states()).toEqual([false, false, false]));
  });

  it('tells of a failed save in the panel alone while it is open', async () => {
    takeMembers(500);
    const { user } = open(at('local:ops'));
    await pick(user, 'CI Bot');
    await press(user, 'Save members');
    expect(await within(await panel('local:ops')).findByRole('alert')).toBeTruthy();
    expect(screen.queryByText(/were not saved/)).toBeNull();
  });

  it('tells of a save that fails while the panel goes', async () => {
    const answerIt = hold('put', '/api/groups/g1/members');
    const page = open(at('local:ops'));
    await pick(page.user, 'CI Bot');
    const dialog = await panel('local:ops');
    // The closing animation lasts until the test ends it.
    let finish!: () => void;
    const finished = new Promise<void>((resolve) => (finish = resolve));
    Object.defineProperty(dialog, 'getAnimations', { value: () => [{ finished }] });
    await press(page.user, 'Save members');
    await act(() => page.router.navigate('/admin/groups'));
    answerIt();
    expect(
      await screen.findAllByText(/^The members of local:ops were not saved: /),
    ).not.toHaveLength(0);
    expect(dialog.isConnected).toBe(true);
    finish();
    await waitFor(() => expect(dialog.isConnected).toBe(false));
  });

  it('asks before a link of the panel takes away what was picked', async () => {
    const { user } = open(at('local:ops'));
    await pick(user, 'CI Bot');
    await user.click((await servers('local:ops')).getByRole('link', { name: 'Gitea' }));
    expect(await screen.findByRole('alertdialog', { name: 'Leave without saving?' })).toBeTruthy();
  });

  it('stays open while it saves', async () => {
    let finish!: () => void;
    const held = new Promise<void>((resolve) => (finish = resolve));
    server.use(
      http.put('/api/groups/g1/members', async () => {
        await held;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user, router } = open(at('local:ops'));
    await pick(user, 'CI Bot');
    await press(user, 'Save members');
    await screen.findByRole('button', { name: 'Saving…' });
    await user.keyboard('{Escape}');
    await act(() => Promise.resolve());
    expect(router.state.location.search).toBe(at('local:ops'));
    expect(screen.getByRole('button', { name: 'Saving…' })).toBeTruthy();
    finish();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });
});

describe('deleting a group', () => {
  it('names the servers in the question, then deletes and closes the panel', async () => {
    let deleted = false;
    server.use(
      http.delete('/api/groups/g1', () => {
        deleted = true;
        answer({ groups: [dev] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const page = open(`?kept=gateway&group=local%3Aops`);
    page.queryClient.setQueryData(queryKeys.userServers('u1'), []);
    await (await servers('local:ops')).findByText('Gitea');
    const question = await ask(page, 'local:ops');
    expect(question.getByText('It is named in the access of Gitea, Grafana.')).toBeTruthy();
    expect(question.getByText(MORE)).toBeTruthy();
    expect(deleted).toBe(false);
    await page.user.click(question.getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('Group deleted')).toBeTruthy();
    expect(deleted).toBe(true);
    await waitFor(() => expect(names()).toEqual(['local:dev']));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByText('Group not found')).toBeNull();
    expect(page.router.state.location.search).toBe('?kept=gateway');
    expect(page.queryClient.getQueryState(queryKeys.userServers('u1'))?.isInvalidated).toBe(true);
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' })),
    );
  });

  it('says that no server names it only by the latest list', async () => {
    const page = open(at('local:dev'));
    await (await servers('local:dev')).findByText('No server');
    const question = await ask(page, 'local:dev');
    expect(question.getByText('No server names it.')).toBeTruthy();
    fail('servers');
    await refetch(page, 'servers');
    await waitFor(() => expect(question.queryByText('No server names it.')).toBeNull());
    expect(question.getByText('Which servers name it is not known now.')).toBeTruthy();
    expect(question.getByText(MORE)).toBeTruthy();
  });

  it('without the servers does not say that no server names it', async () => {
    answer(GOOD);
    fail('servers');
    const question = await ask(mount(at('local:ops')), 'local:ops');
    expect(question.queryByText('No server names it.')).toBeNull();
    expect(question.getByText('Which servers name it is not known now.')).toBeTruthy();
  });

  it('by an old list says which servers named it, and that there may be others', async () => {
    const page = open(at('developers'));
    await (await servers('developers')).findByText('Gitea');
    fail('servers');
    await refetch(page, 'servers');
    await act(() => page.router.navigate(`/admin/groups${at('local:ops')}`));
    const question = await ask(page, 'local:ops');
    expect(
      question.getByText('It is named in the access of Gitea, Grafana and maybe others.'),
    ).toBeTruthy();
  });

  it('does not say that the group is not found while the panel goes', async () => {
    server.use(
      http.delete('/api/groups/g1', () => {
        answer({ groups: [dev] });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const page = open(at('local:ops'));
    const dialog = await panel('local:ops');
    const question = await ask(page, 'local:ops');
    // The closing animation lasts until the test ends it.
    let finish!: () => void;
    const finished = new Promise<void>((resolve) => (finish = resolve));
    Object.defineProperty(dialog, 'getAnimations', { value: () => [{ finished }] });
    await page.user.click(question.getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(names()).not.toContain('local:ops'));
    expect(dialog.isConnected).toBe(true);
    expect(dialog.textContent).not.toContain('Group not found');
    finish();
    await waitFor(() => expect(dialog.isConnected).toBe(false));
  });

  it('does not close the panel of another group with a late answer', async () => {
    let finish!: () => void;
    const held = new Promise<void>((resolve) => (finish = resolve));
    server.use(
      http.delete('/api/groups/g2', async () => {
        await held;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const page = open(at('local:dev'));
    const question = await ask(page, 'local:dev');
    await page.user.click(question.getByRole('button', { name: 'Delete' }));
    await act(() => page.router.navigate(`/admin/groups${at('developers')}`));
    await panel('developers');
    finish();
    expect(await screen.findByText('Group deleted')).toBeTruthy();
    expect(await panel('developers')).toBeTruthy();
    expect(page.router.state.location.search).toBe(at('developers'));
  });

  it('tells of a deletion that failed after Back', async () => {
    const answerIt = hold('delete', '/api/groups/g2');
    const page = open(at('local:dev'));
    const question = await ask(page, 'local:dev');
    await page.user.click(question.getByRole('button', { name: 'Delete' }));
    await act(() => page.router.navigate('/admin/groups'));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    answerIt();
    expect(await screen.findAllByText(/^The group local:dev was not deleted: /)).not.toHaveLength(
      0,
    );
  });

  it('keeps the question open with the reason when it is refused', async () => {
    server.use(http.delete('/api/groups/g2', () => errorResponse(500, 'internal')));
    const page = open(at('local:dev'));
    const question = await ask(page, 'local:dev');
    await page.user.click(question.getByRole('button', { name: 'Delete' }));
    expect(await question.findByRole('alert')).toBeTruthy();
    expect(screen.queryByText(/was not deleted/)).toBeNull();
    expect(page.router.state.location.search).toBe(at('local:dev'));
  });
});

describe('a new group', () => {
  it('sends its name', async () => {
    let body: unknown;
    server.use(
      http.post('/api/groups', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ ...ops, id: 'g3', members: [] }, { status: 201 });
      }),
    );
    const page = open('', { groups: [] });
    page.queryClient.setQueryData(queryKeys.userServers('u1'), []);
    await page.user.type(await start(page), ' local:ops ');
    await page.user.click(screen.getByRole('button', { name: 'Create' }));
    expect(await screen.findByText('Group created')).toBeTruthy();
    expect(body).toEqual({ name: 'local:ops' });
    expect(page.queryClient.getQueryState(queryKeys.userServers('u1'))?.isInvalidated).toBe(true);
  });

  it.each([
    [422, 'invalid_input', 'group name must be local:<lowercase-words-with-dashes>'],
    [409, 'group_exists', 'a group named "local:ops" already exists'],
  ])('a refused name (%d) is shown under the field', async (status, code, text) => {
    server.use(http.post('/api/groups', () => errorResponse(status, code, text)));
    const page = open();
    const name = await start(page);
    await page.user.type(name, 'local:ops');
    await page.user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    const describedBy = name.getAttribute('aria-describedby')!.split(' ');
    expect(describedBy.map((id) => document.getElementById(id)?.textContent)).toContain(text);
  });

  it('an empty name is refused before sending', async () => {
    const page = open();
    await start(page);
    await page.user.click(screen.getByRole('button', { name: 'Create' }));
    expect(screen.getByText('Enter a name')).toBeTruthy();
  });
});
