import type {
  AccessInput,
  ArtifactAccess,
  ArtifactView,
  Baseline,
  FolderPolicy,
  PersonAccess,
} from '@mcp/contracts';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import {
  artifactAccess,
  artifactView,
  baseline,
  folderView,
  userSummary,
  versionView,
} from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { RuleRows, Who } from './RuleRows.tsx';

const ANNA = '11111111-1111-4111-8111-111111111111';
const BOB = '22222222-2222-4222-8222-222222222222';
const PAGE = '/skills/deploy-docker';
const ACCESS = `${PAGE}/access`;
const PEOPLE = [
  { id: ANNA, name: 'Anna' },
  { id: BOB, name: 'Bob' },
];

const platform: ArtifactAccess = artifactAccess({
  folder: {
    slug: 'platform',
    name: 'Platform',
    status: 'active',
    ownPolicy: true,
    policy: {
      visibility: { kind: 'groups', groups: ['platform', 'local:oncall'], users: [ANNA] },
      publishers: { kind: 'all' },
      review: 'required',
      reviewers: { kind: 'groups', groups: ['leads'] },
    },
  },
  baseline: {
    mode: 'required',
    access: { kind: 'groups', groups: ['backend', 'platform'], users: [BOB] },
    unreached: { everyone: false, groups: ['backend'], people: [{ id: BOB, name: 'Bob' }] },
  },
  people: PEOPLE,
});
const archivedFolder: ArtifactAccess = {
  ...platform,
  folder: { ...platform.folder, status: 'archived' },
};

const given: PersonAccess['baseline'] = {
  mode: 'required',
  reasons: [{ kind: 'group', group: 'platform' }],
  gets: true,
};
const anna: PersonAccess = {
  id: ANNA,
  name: 'Anna',
  kind: 'person',
  managed: false,
  lastLoginAt: '2026-12-20T09:00:00.000Z',
  sees: true,
  denied: null,
  reasons: [{ kind: 'named' }, { kind: 'group', group: 'platform' }],
  baseline: given,
};
const bob: PersonAccess = {
  ...anna,
  id: BOB,
  name: 'Bob',
  sees: false,
  denied: 'folder',
  reasons: [],
  baseline: null,
};

const draft = artifactView({ version: null, current: null, entry: null });

/** Serves the page; `person` answers a check. Records the query of every request to the access route. */
function setup(
  access: ArtifactAccess,
  person: PersonAccess | ((id: string) => PersonAccess | Promise<PersonAccess>) = anna,
  view: ArtifactView = artifactView(),
) {
  const queries: string[] = [];
  server.use(
    ...artifactPageHandlers(),
    http.get('/api/users', () =>
      HttpResponse.json([
        userSummary({ id: ANNA, name: 'Anna', email: 'anna@example.com' }),
        userSummary({ id: BOB, name: 'Bob', sub: 'bob' }),
      ]),
    ),
    http.get('/api/baselines', () => HttpResponse.json([])),
    http.get('/api/artifacts/:kind/deploy-docker', () => HttpResponse.json(view)),
    http.get('/api/artifacts/:kind/deploy-docker/history', () =>
      HttpResponse.json([versionView()]),
    ),
    http.get('/api/artifacts/:kind/deploy-docker/access', async ({ request }) => {
      const url = new URL(request.url);
      queries.push(url.search);
      const id = url.searchParams.get('user');
      if (id === null) return HttpResponse.json(access);
      return HttpResponse.json({
        ...access,
        person: typeof person === 'function' ? await person(id) : person,
      });
    }),
  );
  return queries;
}

const open = (route = ACCESS) => renderWithApp(routes, { route });
const region = async (name: string) => within(await screen.findByRole('region', { name }));
const rules = () => region('Who can see this');
const checking = () => region('Check a person');
const givenOut = () => region('Given out');
const field = (name = /sees this skill, and why$/) => screen.findByRole('combobox', { name });
/** The text of a row of the rules. */
const row = (inside: ReturnType<typeof within>, label: string) =>
  inside.getByText(label).closest('li')?.textContent;
const tab = (name: string) => screen.queryByRole('link', { name });
const failAccess = (when: 'rules' | 'person', status = 500, message = 'internal') =>
  http.get('/api/artifacts/:kind/deploy-docker/access', ({ request }) =>
    new URL(request.url).searchParams.has('user') === (when === 'person')
      ? errorResponse(status, status === 404 ? 'not_found' : 'forbidden', message)
      : undefined,
  );

/** The page with a person in its address, once the answer about them is there. */
async function checked(person: PersonAccess, access = platform) {
  signIn('admin');
  setup(access, person);
  const app = open(`${ACCESS}?user=${person.id}`);
  const part = await checking();
  await part.findByRole('link', { name: `Open ${person.name}` });
  return { ...app, part };
}

describe('who may open the page', () => {
  it('a member gets "Access denied", and nothing is asked for', async () => {
    signIn('member');
    const queries = setup(platform);
    open(`${ACCESS}?user=${ANNA}`);
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(queries).toEqual([]);
  });

  it.each([PAGE, `${PAGE}/history`])('a member has no way to it on %s', async (route) => {
    signIn('member');
    const queries = setup(platform);
    open(route);
    expect(await screen.findByRole('link', { name: 'Edit' })).toBeTruthy();
    expect(tab('History')).toBeTruthy();
    expect(tab('Access')).toBeNull();
    expect(screen.queryByText('Seen by')).toBeNull();
    expect(queries).toEqual([]);
  });

  it.each([PAGE, `${PAGE}/history`])('an administrator has a tab on %s', async (route) => {
    signIn('admin');
    const queries = setup(platform);
    open(route);
    expect((await screen.findByRole('link', { name: 'Access' })).getAttribute('href')).toBe(ACCESS);
    expect(await screen.findByRole('link', { name: 'Edit' })).toBeTruthy();
    expect(queries).toEqual([]);
  });

  it('what is not published has Contents and Access, for an administrator only', async () => {
    signIn('admin');
    setup({ ...platform, published: false }, anna, draft);
    const first = open();
    expect((await screen.findByRole('link', { name: 'Access' })).getAttribute('aria-current')).toBe(
      'page',
    );
    expect(tab('Contents')).toBeTruthy();
    expect(tab('History')).toBeNull();
    first.unmount();
    signIn('member');
    open(PAGE);
    expect(await screen.findByText('Nothing is published yet')).toBeTruthy();
    expect(tab('Contents')).toBeNull();
  });
});

const seenBy = async () => (await screen.findByText('Seen by')).nextElementSibling?.textContent;

describe('"Seen by" in About', () => {
  const visibility: AccessInput = { kind: 'groups', groups: ['dev', 'ops\u200B'], users: [ANNA] };
  const policy: FolderPolicy = { visibility, publishers: { kind: 'all' }, review: 'none' };

  it('names the groups, and leads to the page', async () => {
    signIn('admin');
    setup(platform);
    server.use(...artifactPageHandlers([folderView({ policy })]));
    const { user } = open(PAGE);
    expect(await seenBy()).toBe('Groups dev, opsU+200B, 1 personWho can see this');
    await user.click(screen.getByRole('link', { name: 'Who can see this' }));
    await rules();
    expect(await seenBy()).toBe('Groups dev, opsU+200B, 1 person');
    expect(tab('Who can see this')).toBeNull();
  });

  it.each<[AccessInput, string]>([
    [{ kind: 'all' }, 'Everyone who can sign in'],
    [{ kind: 'groups', groups: ['dev'] }, 'Group dev'],
    [{ kind: 'groups', groups: [], users: [ANNA, BOB] }, '2 people'],
  ])('uses the words of that page', async (access, says) => {
    signIn('admin');
    setup(platform);
    server.use(
      ...artifactPageHandlers([folderView({ policy: { ...policy, visibility: access } })]),
    );
    open();
    expect(await seenBy()).toBe(says);
  });

  it('does not say that a draft is seen by everyone', async () => {
    signIn('admin');
    setup({ ...platform, published: false }, anna, draft);
    server.use(
      ...artifactPageHandlers([folderView({ policy: { ...policy, visibility: { kind: 'all' } } })]),
    );
    open();
    expect(await seenBy()).toBe(
      'Only its authors, the reviewers and administrators until it is published',
    );
  });
});

describe('the rules', () => {
  it('names who sees it, who publishes, who approves and where that comes from', async () => {
    signIn('admin');
    setup(platform);
    open();
    const part = await rules();
    await part.findByText('Who sees it');
    expect(row(part, 'Who sees it')).toBe('Who sees itGroups platform, local:oncallAnna');
    expect(row(part, 'Who publishes new versions')).toBe(
      'Who publishes new versionsEveryone who sees itThey also move and archive it.',
    );
    expect(row(part, 'Who approves changes')).toBe('Who approves changesGroup leads');
    expect(part.getByText(/These are the rules of the folder Platform\./)).toBeTruthy();
    expect(part.getByText(/Administrators see and may do everything\.$/)).toBeTruthy();
    expect(part.getByRole('link', { name: 'Rules of the folder' }).getAttribute('href')).toBe(
      '/admin/folders/platform',
    );
  });

  it('a folder without rules is open; an archived folder and a draft say so', async () => {
    signIn('admin');
    const base = artifactAccess();
    setup(
      { ...base, published: false, folder: { ...base.folder, status: 'archived' } },
      anna,
      draft,
    );
    open();
    const part = await rules();
    expect(await part.findByText(/General has no rules of its own, so it is open/)).toBeTruthy();
    expect(row(part, 'Who sees it')).toContain('Everyone who can sign in');
    expect(part.getByText(/The folder is archived: agents do not get what is in it/)).toBeTruthy();
    expect(part.getByText(/Nothing is published yet: only its authors/)).toBeTruthy();
    expect(row(part, 'Who approves changes')).toContain('Nobody, they go live at once');
  });

  it.each([
    ['skill', { ...platform, status: 'archived' as const }],
    ['folder', archivedFolder],
  ])('of an archived %s nothing is said to be published now', async (_, access) => {
    signIn('admin');
    setup(access);
    open();
    const part = await rules();
    await part.findByText('Who sees it');
    expect(row(part, 'Who publishes new versions')).toContain('until it is restored');
    expect(row(part, 'Who approves changes')).toContain('until it is restored');
  });

  it('a subagent is not given out', async () => {
    signIn('admin');
    setup(artifactAccess({ status: 'archived' }), anna, artifactView({ kind: 'subagent' }));
    open('/subagents/deploy-docker/access');
    const part = await rules();
    expect(await part.findByText(/It is archived: agents do not get it/)).toBeTruthy();
    expect(await field(/sees this subagent, and why$/)).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Given out' })).toBeNull();
  });

  it('hidden characters of a group, a person and the folder are shown', async () => {
    signIn('admin');
    const visibility: AccessInput = { kind: 'groups', groups: ['de\u200Bv'], users: [ANNA] };
    setup({
      ...platform,
      people: [{ id: ANNA, name: 'An\u200Bna' }],
      folder: {
        ...platform.folder,
        name: 'Plat\u200Bform',
        policy: { ...platform.folder.policy, visibility },
      },
    });
    open();
    const part = await rules();
    await part.findByText('Who sees it');
    expect(row(part, 'Who sees it')).toBe('Who sees itGroup deU+200BvAnU+200Bna');
    expect(part.getByText(/These are the rules/).textContent).toContain('PlatU+200Bform');
  });

  it('a refusal shows the text of the server, and a person can still be checked', async () => {
    signIn('admin');
    setup(platform);
    server.use(failAccess('rules', 403, 'admin only'));
    const { user } = open(`${ACCESS}?user=${ANNA}`);
    const part = await rules();
    expect(await part.findByText('Who can see this could not be loaded')).toBeTruthy();
    expect(part.getByText('admin only')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Given out' })).toBeNull();
    expect(await (await checking()).findByText('Sees it')).toBeTruthy();
    setup(platform);
    await user.click(part.getByRole('button', { name: 'Try again' }));
    expect(await part.findByText('Who sees it')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('nothing is denied from an earlier answer', async () => {
    signIn('admin');
    setup(artifactAccess());
    const { queryClient } = open();
    const part = await rules();
    await part.findByText('Nobody, they go live at once');
    expect((await givenOut()).getByText(/^To nobody\./)).toBeTruthy();
    server.use(failAccess('rules', 500));
    await act(() =>
      queryClient.invalidateQueries({
        queryKey: artifactKeys.access('skill', 'deploy-docker', {}),
      }),
    );
    expect(await part.findByText('Who can see this may be out of date')).toBeTruthy();
    expect(row(part, 'Who sees it')).toContain('Everyone who can sign in');
    expect(part.getByText('At the last check: nobody')).toBeTruthy();
    expect(part.queryByText(/has no rules of its own/)).toBeNull();
    expect((await givenOut()).getByText('At the last check: to nobody.')).toBeTruthy();
  });
});

const show = (policy: FolderPolicy) =>
  within(render(<RuleRows of="folder" policy={policy} people={PEOPLE} />).container);

describe('an earlier answer about what nobody gets', () => {
  it.each<[string, ArtifactAccess, string, string]>([
    [
      'an archived skill',
      { ...platform, status: 'archived' },
      'At the last check nobody got it, because it was archived.',
      'At the last check it was archived: agents did not get it.',
    ],
    [
      'an archived folder',
      archivedFolder,
      'At the last check nobody got it, because its folder was archived.',
      'At the last check the folder was archived: agents did not get what was in it.',
    ],
    [
      'a draft',
      { ...platform, published: false },
      'At the last check nobody got it, because nothing was published.',
      'At the last check nothing was published: only its authors, the reviewers and administrators knew about it.',
    ],
    [
      'a draft in an archived folder',
      { ...archivedFolder, published: false },
      'At the last check nobody got it, because its folder was archived.',
      'At the last check the folder was archived: agents did not get what was in it. Nothing was published either: only',
    ],
  ])('%s', async (_name, access, gift, note) => {
    signIn('admin');
    setup(access);
    const { queryClient } = open();
    const part = await rules();
    await part.findByText('Who sees it');
    expect(screen.queryByText(/At the last check/)).toBeNull();
    server.use(failAccess('rules'));
    await act(() =>
      queryClient.invalidateQueries({
        queryKey: artifactKeys.access('skill', 'deploy-docker', {}),
      }),
    );
    expect(await part.findByText('Who can see this may be out of date')).toBeTruthy();
    expect(row(part, 'Who sees it')).toContain(note);
    const giving = await screen.findByRole('region', { name: 'Given out' });
    expect(giving.textContent).toContain(gift);
    expect(giving.textContent).not.toContain('Nobody gets it');
  });
});

describe('the rules in words', () => {
  const all: AccessInput = { kind: 'all' };
  const some: AccessInput = { kind: 'groups', groups: [], users: [ANNA, 'gone'] };

  it('of a folder that everyone sees', () => {
    const rows = show({ visibility: all, publishers: all, review: 'none' });
    expect(row(rows, 'Who sees it')).toBe(
      'Who sees itEveryone who can sign inIt is in the list of folders for everyone.',
    );
    expect(row(rows, 'Who publishes into it')).toBe(
      'Who publishes into itEveryone who sees itThey also move and archive what is in it.',
    );
    expect(row(rows, 'Who approves changes')).toBe(
      'Who approves changesNobody, they go live at once',
    );
  });

  it('of a folder for some, with a review', () => {
    const rows = show({
      visibility: some,
      publishers: some,
      review: 'required',
      reviewers: all,
    });
    expect(row(rows, 'Who sees it')).toBe(
      'Who sees itAnna, goneNobody else sees the folder or what is in it, except administrators.',
    );
    expect(row(rows, 'Who approves changes')).toMatch(
      /^Who approves changesEveryone who sees itA new version waits until one of them approves it\./,
    );
  });

  it.each<['folder' | 'skill' | 'subagent', Partial<FolderPolicy>, string, string]>([
    [
      'folder',
      { review: 'required', reviewers: all },
      'Nothing can be published there until the folder is restored. Then they also move and archive what is in it.',
      'Everyone who sees itNothing can be approved there until the folder is restored.',
    ],
    [
      'folder',
      { review: 'none' },
      'Nothing can be published there until the folder is restored. Then they also move and archive what is in it.',
      'Nobody, they go live at onceNothing goes live there until the folder is restored.',
    ],
    [
      'skill',
      { review: 'required' },
      'Nothing can be published until it is restored. Then they also move and archive it.',
      'Administrators onlyNothing can be approved until it is restored.',
    ],
    [
      'subagent',
      { review: 'none' },
      'Nothing can be published until it is restored. Then they also move and archive it.',
      'Nobody, they go live at onceNothing goes live until it is restored.',
    ],
  ])('of an archived %s nobody is said to act now', (of, rest, publishes, approves) => {
    const policy = { visibility: all, publishers: all, review: 'none' as const, ...rest };
    const view = within(
      render(<RuleRows of={of} policy={policy} people={PEOPLE} archived />).container,
    );
    const label = of === 'folder' ? 'Who publishes into it' : 'Who publishes new versions';
    expect(row(view, label)).toBe(`${label}Everyone who sees it${publishes}`);
    expect(row(view, 'Who approves changes')).toBe(`Who approves changes${approves}`);
  });

  it('an earlier answer does not say that it is archived now', () => {
    const policy: FolderPolicy = { visibility: all, publishers: all, review: 'none' };
    const view = render(
      <RuleRows of="skill" policy={policy} people={PEOPLE} archived known={false} />,
    );
    expect(view.container.textContent).not.toMatch(/restored|They also move/);
  });

  it('without reviewers only an administrator approves', () => {
    const rows = show({ visibility: all, publishers: all, review: 'required' });
    expect(row(rows, 'Who approves changes')).toContain('Administrators only');
  });

  it.each([
    [[ANNA, BOB], '2 people'],
    [[ANNA], '1 person'],
  ])('people whose names did not load are a number', (users, says) => {
    const access: AccessInput = { kind: 'groups', groups: ['dev'], users };
    const view = render(<Who access={access} people={undefined} everyone="All" />);
    expect(view.container.textContent).toBe(`Group dev${says}`);
  });
});

describe('the check of a person', () => {
  it('finds them by email, keeps them in the address and lets go of them', async () => {
    signIn('admin');
    const queries = setup(platform);
    const { user, router } = open();
    const input = await field();
    const entries = router.state.location.key;
    await user.type(input, 'anna@ex');
    await user.click(await screen.findByRole('option', { name: /Anna/ }));
    const part = await checking();
    expect(await part.findByText('Sees it')).toBeTruthy();
    expect(router.state.location.search).toBe(`?user=${ANNA}`);
    expect(router.state.location.key).not.toBe(entries);
    expect(router.state.historyAction).toBe('REPLACE');
    expect(queries).toContain(`?user=${ANNA}`);
    // The list does not stay over the answer.
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
    // Picked once more, they stay.
    await user.type(input, 'anna');
    await user.click(await screen.findByRole('option', { name: /Anna/ }));
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
    expect(router.state.location.search).toBe(`?user=${ANNA}`);
    await user.click(part.getByRole('button', { name: 'Remove Anna' }));
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(part.queryByText('Sees it')).toBeNull();
  });

  it('says why they see it, that it is given to them and how old their groups are', async () => {
    const { part } = await checked(anna);
    expect(part.getByText('Sees it')).toBeTruthy();
    expect(
      part.getByText('Named in the rules of the folder, through the group platform.'),
    ).toBeTruthy();
    expect(part.getByText('An administrator gives it to them')).toBeTruthy();
    expect(part.getByText('Through the group platform. They cannot remove it.')).toBeTruthy();
    expect(
      part.getByText(/^Last successful sign-in: Dec 20, 2026.*updates their groups\.$/),
    ).toBeTruthy();
    expect(part.getByRole('link', { name: 'Open Anna' }).getAttribute('href')).toBe(
      `/admin/users/${ANNA}`,
    );
  });

  it('a service account has a page and groups of its own', async () => {
    const { part } = await checked({ ...anna, kind: 'service', lastLoginAt: null });
    expect(part.getByText('The groups of a service account are kept here.')).toBeTruthy();
    expect(part.queryByText(/sign/)).toBeNull();
    expect(part.getByRole('link', { name: 'Open Anna' }).getAttribute('href')).toBe(
      `/admin/service-accounts/${ANNA}`,
    );
  });

  it.each<[string, Partial<PersonAccess>, RegExp[]]>([
    ['disabled', { denied: 'disabled' }, [/^The account is turned off\.$/]],
    [
      'whose sign-in was refused',
      { denied: 'suspended' },
      [/refused the last sign-in\. Their tokens and sessions do not work until they sign in again/],
    ],
    [
      // Once the provider sends the groups, no sign-in of theirs brings the access back.
      'whom the provider manages and gives no access',
      { denied: 'suspended', managed: true },
      [
        /last gave them no access.*until the login group is restored there\. If the provider does not send groups, they also have to sign in again/,
        /^Only the groups of the identity provider count for them/,
      ],
    ],
    [
      'outside the folder who never signed in',
      { denied: 'folder', reasons: [], lastLoginAt: null },
      [/^The folder Platform is not open to them\.$/, /never signed in/],
    ],
    [
      'who knows nothing of a draft',
      { denied: 'unpublished' },
      [
        /^Nothing is published yet: they did not write it, and no version of it waits for their review\.$/,
      ],
    ],
  ])('a person %s does not see it', async (_name, change, texts) => {
    const { part } = await checked({ ...anna, ...change, sees: false, baseline: null });
    expect(part.getByText('Does not see it')).toBeTruthy();
    for (const text of texts) expect(part.getByText(text)).toBeTruthy();
    expect(part.getByText('No administrator gives it to them')).toBeTruthy();
    expect(part.queryByText(/add it themselves/)).toBeNull();
  });

  it.each<[string, Partial<PersonAccess>, RegExp]>([
    ['an administrator', { reasons: [{ kind: 'admin' }] }, /^Administrator\.$/],
    ['anyone', { reasons: [{ kind: 'everyone' }] }, /^The folder is open to everyone\.$/],
  ])('%s sees it for a reason of their own', async (_name, change, why) => {
    const { part } = await checked({ ...anna, ...change });
    expect(part.getByText(why)).toBeTruthy();
  });

  it('a draft is seen for another reason than its folder', async () => {
    const reasons: PersonAccess['reasons'] = [{ kind: 'everyone' }];
    const { part } = await checked(
      { ...anna, reasons, baseline: null },
      { ...platform, published: false },
    );
    expect(part.getByText('Sees it')).toBeTruthy();
    expect(
      part.getByText('Nothing is published yet: they wrote a version of it or may review it.'),
    ).toBeTruthy();
    expect(part.queryByText(/open to everyone/)).toBeNull();
  });

  it('an administrator sees a draft as one, whatever its folder', async () => {
    const reasons: PersonAccess['reasons'] = [{ kind: 'admin' }, { kind: 'everyone' }];
    const { part } = await checked(
      { ...anna, reasons, baseline: null },
      { ...platform, published: false },
    );
    expect(part.getByText('Administrator.')).toBeTruthy();
    expect(part.queryByText(/wrote a version/)).toBeNull();
  });

  it('given to an administrator, it says that this is why', async () => {
    const reasons: PersonAccess['reasons'] = [{ kind: 'admin' }];
    const { part } = await checked({
      ...anna,
      baseline: { mode: 'required', reasons, gets: true },
    });
    expect(
      part.getByText('Because they are an administrator. They cannot remove it.'),
    ).toBeTruthy();
  });

  it.each<[PersonAccess['reasons'], string]>([
    [[{ kind: 'admin' }, { kind: 'everyone' }], 'To everyone. They cannot remove it.'],
    [
      [{ kind: 'admin' }, { kind: 'group', group: 'platform' }],
      'Through the group platform. They cannot remove it.',
    ],
  ])('given to an administrator who is meant anyway, it says only that', async (reasons, says) => {
    const { part } = await checked({
      ...anna,
      baseline: { mode: 'required', reasons, gets: true },
    });
    expect(part.getByText(says)).toBeTruthy();
  });

  it('a person with an email is found by the sub too', async () => {
    signIn('admin');
    setup(platform);
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          userSummary({ id: ANNA, name: 'Anna', email: 'anna@example.com', sub: 'idp|77' }),
          userSummary({ id: BOB, name: 'Bob', sub: 'bob' }),
        ]),
      ),
    );
    const { user } = open();
    await user.type(await field(), 'idp|77');
    const found = await screen.findAllByRole('option');
    expect(found.map((o) => o.textContent)).toEqual(['Annaanna@example.com']);
  });

  it('given by default, they may have removed it', async () => {
    const reasons: PersonAccess['reasons'] = [{ kind: 'everyone' }];
    const { part } = await checked({ ...anna, baseline: { mode: 'default', reasons, gets: true } });
    expect(part.getByText('An administrator gives it to them')).toBeTruthy();
    expect(part.getByText(/^To everyone\. They may have removed it/)).toBeTruthy();
  });

  it('not given, they can add it', async () => {
    const { part } = await checked({ ...anna, baseline: null });
    expect(part.getByText('No administrator gives it to them')).toBeTruthy();
    expect(part.getByText('They can still add it themselves.')).toBeTruthy();
  });

  it('not given, they cannot add what is archived', async () => {
    const { part } = await checked(
      { ...anna, baseline: null },
      { ...platform, status: 'archived' },
    );
    expect(part.getByText('No administrator gives it to them')).toBeTruthy();
    expect(part.queryByText('They can still add it themselves.')).toBeNull();
  });

  it('given to nobody, nothing is said of it', async () => {
    const { part } = await checked({ ...anna, baseline: null }, { ...platform, baseline: null });
    expect(part.queryByText(/gives it to them/)).toBeNull();
  });

  it.each<[string, Partial<PersonAccess>, ArtifactAccess, string]>([
    ['they do not see it', { sees: false, denied: 'folder' }, platform, 'They do not see it.'],
    ['it is archived', {}, { ...platform, status: 'archived' }, 'It is archived.'],
    ['the folder is archived', {}, archivedFolder, 'Its folder is archived.'],
    ['it is a draft', {}, { ...platform, published: false }, 'Nothing is published yet.'],
  ])('given, but not got: %s', async (_name, change, access, why) => {
    const { part } = await checked(
      { ...anna, ...change, baseline: { ...given, gets: false } },
      access,
    );
    expect(part.getByText('Given to them, but they do not get it')).toBeTruthy();
    expect(part.getByText(why)).toBeTruthy();
  });

  it('the answer about one person is never under the name of another', async () => {
    signIn('admin');
    let answer!: () => void;
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    setup(platform, async (id) => {
      if (id === ANNA) return anna;
      await held;
      return bob;
    });
    const { user } = open(`${ACCESS}?user=${ANNA}`);
    const part = await checking();
    await part.findByText('Sees it');
    await user.type(await field(), 'bob');
    await user.click(await screen.findByRole('option', { name: /Bob/ }));
    expect(await part.findByRole('button', { name: 'Remove Bob' })).toBeTruthy();
    expect(part.queryByRole('button', { name: 'Remove Anna' })).toBeNull();
    expect(part.queryByText('Sees it')).toBeNull();
    expect(part.queryByRole('link')).toBeNull();
    answer();
    expect(await part.findByText('Does not see it')).toBeTruthy();
  });

  it('an answer that failed leaves the rules, and can be asked for again', async () => {
    signIn('admin');
    setup(platform);
    server.use(failAccess('person'));
    const { user } = open(`${ACCESS}?user=${ANNA}`);
    const part = await checking();
    expect(await part.findByText('The answer about Anna could not be loaded')).toBeTruthy();
    expect(await (await rules()).findByText('Who sees it')).toBeTruthy();
    setup(platform);
    await user.click(part.getByRole('button', { name: 'Try again' }));
    expect(await part.findByText('Sees it')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('an earlier answer says that it is one', async () => {
    const { part, queryClient } = await checked({ ...bob, baseline: null });
    server.use(failAccess('person'));
    await act(() =>
      queryClient.invalidateQueries({
        queryKey: artifactKeys.access('skill', 'deploy-docker', { user: BOB }),
      }),
    );
    expect(await part.findByText('The answer about Bob may be out of date')).toBeTruthy();
    expect(part.getByText(/^At the last check, /)).toBeTruthy();
    expect(part.getByText('Does not see it')).toBeTruthy();
  });

  it('an answer from before the page was opened is told as one until the new one is there', async () => {
    let wait: Promise<void> | undefined;
    let person = bob;
    signIn('admin');
    setup(platform, async () => {
      await wait;
      return person;
    });
    const { user } = open(`${ACCESS}?user=${BOB}`);
    let part = await checking();
    expect(await part.findByText('Does not see it')).toBeTruthy();
    expect(part.queryByText(/^At the last check/)).toBeNull();
    await user.click(screen.getByRole('link', { name: 'Contents' }));
    await waitFor(() => expect(screen.queryByText('Check a person')).toBeNull());
    // Somebody lets him in meanwhile.
    person = { ...bob, sees: true, denied: null, reasons: [{ kind: 'named' }] };
    let go!: () => void;
    wait = new Promise((resolve) => {
      go = resolve;
    });
    await user.click(screen.getByRole('link', { name: 'Access' }));
    part = await checking();
    await user.type(await field(), 'bob');
    await user.click(await screen.findByRole('option', { name: /Bob/ }));
    expect(await part.findByText(/^At the last check, /)).toBeTruthy();
    expect(part.getByText('Does not see it')).toBeTruthy();
    go();
    expect(await part.findByText('Sees it')).toBeTruthy();
    expect(part.queryByText(/^At the last check/)).toBeNull();
  });

  it('nobody has the id of the address: the server says so, and the field keeps it', async () => {
    signIn('admin');
    setup(platform);
    server.use(failAccess('person', 404, 'user not found'));
    open(`${ACCESS}?user=nobody`);
    const part = await checking();
    expect(await part.findByText('user not found')).toBeTruthy();
    expect(part.getByRole('button', { name: 'Remove nobody' })).toBeTruthy();
  });

  it('people who did not load are not said to be missing', async () => {
    signIn('admin');
    setup(platform);
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    const { user } = open();
    const part = await checking();
    expect(await part.findByText('The people to choose from could not be loaded')).toBeTruthy();
    await user.type(await field(), 'an');
    expect(await screen.findByText('Not everybody is loaded')).toBeTruthy();
    expect(screen.queryByText('Nobody matches')).toBeNull();
  });
});

describe('given out', () => {
  it('says to whom, whether they may remove it and whom it does not reach', async () => {
    signIn('admin');
    setup(platform);
    open();
    const part = await givenOut();
    expect(part.getByText('Groups backend, platform')).toBeTruthy();
    expect(part.getByText('Bob')).toBeTruthy();
    expect(part.getByText(/get it without asking, and they cannot remove it\.$/)).toBeTruthy();
    expect(
      part.getByText(
        /is not visible to the group backend: its members will not get the skill, unless they see/,
      ),
    ).toBeTruthy();
    expect(part.getByText(/is not visible to Bob: they will not get the skill/)).toBeTruthy();
    expect(part.getByRole('button', { name: 'Change' })).toBeTruthy();
  });

  it('to everyone, of whom not all see it', async () => {
    signIn('admin');
    const unreached = { everyone: true, groups: [], people: [] };
    setup({ ...platform, baseline: { mode: 'default', access: { kind: 'all' }, unreached } });
    open();
    const part = await givenOut();
    expect(part.getByText('Everyone')).toBeTruthy();
    expect(part.getByText(/get it without asking, and they may remove it\.$/)).toBeTruthy();
    expect(part.getByText(/It is given to everyone, but the folder/)).toBeTruthy();
  });

  it.each([
    ['archived', { ...platform, status: 'archived' as const }, /^Nobody gets it now: it is arch/],
    ['in an archived folder', archivedFolder, /^Nobody gets it now: its folder is archived/],
    ['not published', { ...platform, published: false }, /^Nobody gets it yet: nothing is pub/],
  ])('what is %s reaches nobody and cannot be changed here', async (_name, access, says) => {
    signIn('admin');
    setup(access);
    open();
    const part = await givenOut();
    expect(part.getByText(says)).toBeTruthy();
    expect(part.queryByText(/without asking/)).toBeNull();
    expect(part.queryByRole('button')).toBeNull();
  });

  it('is given out here, and the page follows', async () => {
    signIn('admin');
    let access: ArtifactAccess = { ...platform, baseline: null };
    let list: Baseline[] = [];
    setup(access);
    server.use(
      http.get('/api/artifacts/:kind/deploy-docker/access', () => HttpResponse.json(access)),
      http.get('/api/baselines', () => HttpResponse.json(list)),
      http.get('/api/groups/known', () => HttpResponse.json(['dev'])),
      http.post('/api/baselines/deploy-docker/check', () =>
        HttpResponse.json({
          folder: { slug: 'platform', name: 'Platform' },
          unreached: { everyone: false, groups: [], people: [] },
        }),
      ),
      http.put('/api/baselines/deploy-docker', () => {
        const unreached = { everyone: false, groups: [], people: [] };
        access = {
          ...access,
          baseline: { mode: 'default', access: { kind: 'all' }, unreached },
        };
        list = [baseline({ folder: 'platform' })];
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    const part = await givenOut();
    expect(part.getByText(/^To nobody\. People who see it can add it themselves\.$/)).toBeTruthy();
    const give = part.getByRole('button', { name: 'Give it out' });
    await waitFor(() => expect(give.getAttribute('aria-disabled')).not.toBe('true'));
    await user.click(give);
    const sheet = within(await screen.findByRole('dialog'));
    await user.click(sheet.getByRole('radio', { name: /everyone/i }));
    await user.click(sheet.getByRole('button', { name: 'Give out' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(part.getByText('Everyone')).toBeTruthy();
    const change = part.getByRole('button', { name: 'Change' });
    await waitFor(() => expect(document.activeElement).toBe(change));
  });

  it('is not changed while it is not known what is given out', async () => {
    signIn('admin');
    setup(platform);
    server.use(http.get('/api/baselines', () => errorResponse(500, 'internal')));
    const { user } = open();
    const part = await givenOut();
    expect(await part.findByText('It cannot be changed here now')).toBeTruthy();
    const change = () => part.getByRole('button', { name: 'Change' });
    expect(change().getAttribute('aria-disabled')).toBe('true');
    server.use(http.get('/api/baselines', () => HttpResponse.json([])));
    await user.click(part.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(change().getAttribute('aria-disabled')).not.toBe('true'));
  });
});
