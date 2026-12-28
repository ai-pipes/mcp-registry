import type { LocalGroup, PersonServers, UserSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServersPanel } from './ServersPanel.tsx';

type PersonServer = PersonServers[number];

const can = (name: string, over: Partial<PersonServer> = {}): PersonServer => ({
  slug: name.toLowerCase(),
  name,
  status: 'active',
  access: { kind: 'groups', groups: ['developers'] },
  allowed: true,
  reasons: [{ kind: 'group', group: 'developers' }],
  tools: 5,
  toolCount: 5,
  ...over,
});
const cannot = (name: string, over: Partial<PersonServer> = {}) =>
  can(name, {
    access: { kind: 'groups', groups: ['analytics'] },
    allowed: false,
    reasons: [],
    tools: 0,
    ...over,
  });
const SERVERS = [
  can('GitLab'),
  can('Jira', { tools: 4, access: { kind: 'all' }, reasons: [{ kind: 'everyone' }] }),
  cannot('Notion'),
  can('Old', { status: 'disabled', allowed: false, tools: 0 }),
];
const PATH = '/api/users/u1/servers';
const answer = (servers: PersonServers) =>
  server.use(http.get(PATH, () => HttpResponse.json(servers)));
const answerGroups = (groups: LocalGroup[]) =>
  server.use(http.get('/api/groups', () => HttpResponse.json(groups)));
const LOCAL: LocalGroup = {
  id: 'g1',
  name: 'local:ops',
  members: [{ id: 'u1', name: 'Anna', kind: 'person' }],
  createdAt: '2026-12-01T10:00:00Z',
};

function open(user: Partial<UserSummary> = {}, servers: PersonServers = SERVERS, known = true) {
  answer(servers);
  answerGroups([]);
  return renderWithApp(<ServersPanel user={userSummary(user)} known={known} />);
}
const fail = () => server.use(http.get(PATH, () => errorResponse(500, 'internal')));
const refetch = ({ queryClient }: ReturnType<typeof open>) =>
  act(() => queryClient.refetchQueries({ queryKey: queryKeys.userServers('u1') }));

const row = (name: string) => screen.findByRole('row', { name: new RegExp(name) });
const cells = async (name: string) =>
  within(await row(name))
    .getAllByRole('cell')
    .map((c) => c.textContent);
const names = () => screen.getAllByRole('link').map((link) => link.textContent);
const headers = () => screen.getAllByRole('columnheader').map((h) => h.textContent);
const status = () => screen.getByRole('status').textContent;
async function choose(user: ReturnType<typeof open>['user'], option: string) {
  await user.click(await screen.findByRole('combobox'));
  await user.click(await screen.findByRole('option', { name: option }));
}

describe('ServersPanel', () => {
  it('writes large numbers of tools as the rest of the page does', async () => {
    open({}, [
      can('Big', { tools: 1204, toolCount: 1204 }),
      can('Part', { tools: 1000, toolCount: 1204 }),
    ]);
    expect((await cells('Big')).at(-1)).toBe('1,204');
    expect((await cells('Part')).at(-1)).toBe('1,000 of 1,204');
  });

  it('tells of every server whether they can use it, why, and how many tools', async () => {
    open();
    expect(await screen.findByText('Can use 2 of 4')).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Servers' })).toBeTruthy();
    expect(headers()).toEqual(['Server', 'Access', 'Why', 'Tools']);
    expect(await cells('GitLab')).toEqual(['GIGitLab', 'Can use', 'Through group developers', '5']);
    expect(await cells('Jira')).toEqual(['JIJira', 'Can use', 'Open to everyone', '4 of 5']);
    expect(await cells('Notion')).toEqual(['NONotion', 'Cannot use', 'Not in analytics', '']);
    expect(await cells('Old')).toEqual(['OLOld', 'Cannot use', 'The server is turned off', '']);
    expect(screen.getByRole('link', { name: 'GitLab' }).getAttribute('href')).toBe(
      '/admin/servers/gitlab',
    );
  });

  it.each<[string, Partial<UserSummary>, string, string]>([
    [
      'refused',
      { accessSuspendedAt: 'x' },
      'With access back',
      'None now. With access back: 2 of 4',
    ],
    ['off', { disabled: true }, 'With access back', 'None now. With access back: 2 of 4'],
    [
      'blocked',
      { directoryManaged: true, blocked: true, disabled: true },
      'With access back',
      'None now. With access back: 2 of 4',
    ],
    [
      'a service account that is off',
      { kind: 'service', disabled: true },
      'Once turned on',
      'None now. Once turned on: 2 of 4',
    ],
  ])('says that who is %s uses nothing now', async (_, user, column, count) => {
    open(user);
    expect(await screen.findByText(count)).toBeTruthy();
    // The rows speak of then, not of now: the column says so, and on a phone each card.
    expect(headers()[1]).toBe(column);
    const access = within(await row('GitLab')).getAllByRole('cell')[1];
    expect(access?.textContent).toBe('Can use');
    expect(access?.dataset['label']).toBe(column);
  });

  it('filters by what they can use and searches, without the address', async () => {
    const { user, router } = open();
    await choose(user, 'Cannot use');
    await waitFor(() => expect(names()).toEqual(['Notion', 'Old']));
    expect(status()).toBe('2 servers');
    await user.type(screen.getByRole('searchbox', { name: 'Find a server' }), 'NOT');
    expect(names()).toEqual(['Notion']);
    await user.type(screen.getByRole('searchbox'), 'x');
    expect(screen.getByText('Nothing found')).toBeTruthy();
    expect(status()).toBe('0 servers');
    // The count is of all servers, whatever is searched.
    expect(screen.getByText('Can use 2 of 4')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(names()).toHaveLength(4);
    await choose(user, 'Can use');
    await waitFor(() => expect(names()).toEqual(['GitLab', 'Jira']));
    expect(router.state.location.search).toBe('');
  });

  it('shows ten on a page, and the first page of what is searched', async () => {
    const { user } = open(
      {},
      Array.from({ length: 24 }, (_, i) => can(`Server ${i + 1}`)),
    );
    expect(await screen.findByText('1–10 of 24')).toBeTruthy();
    expect(names()).toHaveLength(10);
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(names()).toHaveLength(4);
    await user.type(screen.getByRole('searchbox'), 'server');
    expect(status()).toBe('1–10 of 24');
  });

  it('says that there are no servers', async () => {
    open({}, []);
    expect(await screen.findByText('No servers yet')).toBeTruthy();
    expect(screen.queryByText(/Can use/)).toBeNull();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  it('says that the servers could not be loaded, and tries again', async () => {
    const { user } = open();
    fail();
    await screen.findByText('What this account can use could not be loaded');
    expect(screen.queryByRole('table')).toBeNull();
    answer(SERVERS);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Can use 2 of 4')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Servers' }));
  });

  it('shows hidden characters of a name and of a group', async () => {
    open({}, [cannot('Je\u200Bnkins', { access: { kind: 'groups', groups: ['a\u200Bb'] } })]);
    expect((await cells('Je')).slice(0, 3).join()).toBe(
      'JEJeU+200Bnkins,Cannot use,Not in aU+200Bb',
    );
  });
});

describe('ServersPanel after a refresh that failed', () => {
  it('keeps what they could use and denies nothing', async () => {
    const view = open();
    await screen.findByText('Can use 2 of 4');
    fail();
    await refetch(view);
    await screen.findByText('What this account can use may be out of date');
    expect(screen.queryByText(/of 4/, { selector: 'span' })).toBeNull();
    expect(await cells('GitLab')).toEqual(['GIGitLab', 'Can use', 'Through group developers', '5']);
    expect(await cells('Notion')).toEqual(['NONotion', 'Not known', '—', '']);
    expect(await cells('Old')).toEqual(['OLOld', 'Not known', '—', '']);
  });

  it('cannot tell what they cannot use', async () => {
    const view = open();
    await choose(view.user, 'Cannot use');
    await waitFor(() => expect(names()).toHaveLength(2));
    fail();
    await refetch(view);
    expect(await screen.findByText('Cannot tell which those are', { selector: 'p' })).toBeTruthy();
    expect(status()).toBe('Cannot tell which those are');
    expect(screen.queryByText('Nothing found')).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('does not say that nothing is found', async () => {
    const view = open();
    await view.user.type(await screen.findByRole('searchbox'), 'zzz');
    expect(screen.getByText('Nothing found')).toBeTruthy();
    fail();
    await refetch(view);
    expect(
      await screen.findByText('Nothing found in the earlier list', { selector: 'p' }),
    ).toBeTruthy();
    expect(status()).toBe('Nothing found in the earlier list');
  });

  it('does not say that there are no servers', async () => {
    const view = open({}, []);
    await screen.findByText('No servers yet');
    fail();
    await refetch(view);
    expect(await screen.findByText('The earlier list was empty')).toBeTruthy();
    expect(screen.queryByText('No servers yet')).toBeNull();
  });
});

describe('ServersPanel and what it does not know of the account', () => {
  const byGroup = cannot('Vault', { access: { kind: 'groups', groups: ['local:ops'] } });

  it('makes no count when the account may have changed', async () => {
    open({ disabled: true }, SERVERS, false);
    expect(await cells('GitLab')).toEqual(['GIGitLab', 'Can use', 'Through group developers', '5']);
    expect(screen.queryByText(/None now/)).toBeNull();
    expect(screen.queryByText(/2 of 4/)).toBeNull();
    // Whether the provider manages them now decides why.
    expect((await cells('Notion'))[2]).toBe('Its access does not let them in');
  });

  it('says why a group of the gateway does not help whom the provider manages', async () => {
    answer([byGroup]);
    answerGroups([LOCAL]);
    renderWithApp(<ServersPanel user={userSummary({ directoryManaged: true })} known />);
    await waitFor(async () =>
      expect((await cells('Vault'))[2]).toBe(
        'Only groups from the identity provider count for this person',
      ),
    );
  });

  it('does not say "not in" a group of the gateway when these are not known', async () => {
    const view = open({ directoryManaged: true }, [byGroup, cannot('Notion')]);
    await waitFor(async () => expect((await cells('Vault'))[2]).toBe('Not in local:ops'));
    server.use(http.get('/api/groups', () => errorResponse(500, 'internal')));
    await act(() => view.queryClient.refetchQueries({ queryKey: queryKeys.groups, exact: true }));
    await waitFor(async () =>
      expect((await cells('Vault'))[2]).toBe('Its access does not let them in'),
    );
    expect((await cells('Notion'))[2]).toBe('Not in analytics');
  });
});
