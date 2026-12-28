import type { ArtifactAccess, PersonAccess, UserSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactAccess, artifactView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const ANNA = '11111111-1111-4111-8111-111111111111';
const BOB = '22222222-2222-4222-8222-222222222222';
const user = (id: string, name: string): UserSummary => ({
  id,
  name,
  email: null,
  role: 'member',
  groups: [],
  disabled: false,
  createdAt: '2026-10-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
  kind: 'person',
  sub: name.toLowerCase(),
});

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
  people: [
    { id: ANNA, name: 'Anna' },
    { id: BOB, name: 'Bob' },
  ],
});

const anna: PersonAccess = {
  id: ANNA,
  name: 'Anna',
  kind: 'person',
  managed: false,
  lastLoginAt: '2026-12-20T09:00:00.000Z',
  sees: true,
  denied: null,
  reasons: [{ kind: 'named' }, { kind: 'group', group: 'platform' }],
  baseline: { mode: 'required', reasons: [{ kind: 'group', group: 'platform' }], gets: true },
};

/** Serves the page; `person` answers a check. Records every query of the access route. */
function setup(access: ArtifactAccess, person?: PersonAccess, view = artifactView()) {
  const queries: string[] = [];
  server.use(
    ...artifactPageHandlers(),
    http.get('/api/users', () => HttpResponse.json([user(ANNA, 'Anna'), user(BOB, 'Bob')])),
    http.get('/api/artifacts/:kind/deploy-docker', () => HttpResponse.json(view)),
    http.get('/api/artifacts/:kind/deploy-docker/access', ({ request }) => {
      const url = new URL(request.url);
      queries.push(url.search);
      return HttpResponse.json(
        url.searchParams.has('user') && person ? { ...access, person } : access,
      );
    }),
  );
  return queries;
}

const panel = () => screen.findByRole('region', { name: 'Who can see this' });
const open = (route = '/skills/deploy-docker') => renderWithApp(routes, { route });

async function check(person: PersonAccess, access = platform) {
  signIn('admin');
  const queries = setup(access, person);
  const { user: actor } = open();
  const region = within(await panel());
  await actor.click(await region.findByRole('combobox', { name: 'Check a person' }));
  await actor.click(await screen.findByRole('option', { name: /Anna/ }));
  await waitFor(() => expect(queries).toContain(`?user=${ANNA}`));
  return region;
}

describe('AccessPanel', () => {
  it('a member sees no panel and their page does not ask', async () => {
    signIn('member');
    const queries = setup(platform);
    open();
    expect(await screen.findByRole('link', { name: 'Edit' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Who can see this' })).toBeNull();
    expect(queries).toEqual([]);
  });

  it('names the audience, where it comes from and whom the baseline does not reach', async () => {
    signIn('admin');
    setup(platform);
    open();
    const region = within(await panel());
    expect(await region.findByText('Groups: platform, local:oncall. People: Anna')).toBeTruthy();
    expect(region.getByText('Everyone who sees the folder')).toBeTruthy();
    expect(region.getByText('Required. Groups: leads')).toBeTruthy();
    expect(region.getByText('Required. Groups: backend, platform. People: Bob')).toBeTruthy();
    expect(region.getByText(/Set by the policy of the folder “Platform”/)).toBeTruthy();
    expect(region.getByRole('link', { name: 'Folder policy' }).getAttribute('href')).toBe(
      '/admin/folders/platform',
    );
    expect(
      region.getByText(
        'The folder “Platform” is not visible to the group backend: its members will not get the skill, unless they see the folder for another reason.',
      ),
    ).toBeTruthy();
    expect(region.getByText(/is not visible to Bob: they will not get the skill/)).toBeTruthy();
  });

  it('a folder without a policy is open, and a draft in an archived folder says so', async () => {
    signIn('admin');
    const base = artifactAccess();
    setup(
      { ...base, published: false, folder: { ...base.folder, status: 'archived' } },
      undefined,
      artifactView({ version: null, current: null, entry: null }),
    );
    open();
    const region = within(await panel());
    expect(await region.findByText(/has no policy of its own, so it is open/)).toBeTruthy();
    expect(region.getByText(/The folder is archived/)).toBeTruthy();
    expect(region.getByText(/Nothing is published yet/)).toBeTruthy();
    expect(region.getByText('None')).toBeTruthy();
  });

  it('a subagent has the panel without a baseline', async () => {
    signIn('admin');
    setup(artifactAccess({ status: 'archived' }), undefined, artifactView({ kind: 'subagent' }));
    open('/subagents/deploy-docker');
    const region = within(await panel());
    expect(await region.findByText('Can publish')).toBeTruthy();
    expect(region.getByText(/It is archived/)).toBeTruthy();
    expect(region.queryByText('Baseline')).toBeNull();
  });

  it('a refusal shows the server text', async () => {
    signIn('admin');
    setup(platform);
    server.use(
      http.get('/api/artifacts/:kind/deploy-docker/access', () =>
        errorResponse(403, 'forbidden', 'admin only'),
      ),
    );
    open();
    expect(await within(await panel()).findByText('admin only')).toBeTruthy();
  });

  it('checks a person: why they see it, their baseline and how old their groups are', async () => {
    const region = await check(anna);
    expect(
      await region.findByText('Anna sees it: named in the folder policy, group platform.'),
    ).toBeTruthy();
    expect(
      region.getByText('The baseline gives them the skill, required: group platform.'),
    ).toBeTruthy();
    expect(
      region.getByText(
        /^Last sign-in: Dec 20, 2026.*\. A sign-in through your identity provider updates their groups\.$/,
      ),
    ).toBeTruthy();
  });

  it.each<[string, Partial<PersonAccess>, RegExp[]]>([
    [
      'outside the folder',
      {
        denied: 'folder',
        reasons: [],
        lastLoginAt: null,
        baseline: { ...anna.baseline!, gets: false },
      },
      [
        /does not see it: the folder “Platform” is not visible to them/,
        /names them, but they do not get the skill/,
        /never signed in/,
      ],
    ],
    [
      'disabled',
      { denied: 'disabled', baseline: null },
      [/account is disabled/, /does not name them/],
    ],
    [
      'whose sign-in was refused',
      { denied: 'suspended' },
      [
        /refused their last sign-in\. Their tokens and sessions are refused until they sign in again/,
      ],
    ],
    [
      // Once the provider sends the groups, no sign-in of theirs brings the access back.
      'whom the provider manages and gives no access',
      { denied: 'suspended', managed: true },
      [
        /last gave them no access.*until the login group is restored there\. If the provider does not send groups, they also have to sign in again/,
      ],
    ],
    ['a draft', { denied: 'unpublished' }, [/neither its author nor a reviewer/]],
    [
      'managed by the provider',
      {
        managed: true,
        baseline: { mode: 'default', reasons: [{ kind: 'everyone' }], gets: true },
      },
      [/only its groups count/, /by default: for everyone\. They may have hidden it/],
    ],
  ])('a person %s', async (_name, change, texts) => {
    const region = await check({ ...anna, ...change, sees: change.denied === undefined });
    await region.findByRole('status');
    for (const text of texts) expect(region.getByText(text)).toBeTruthy();
  });

  it('a service account has no note about sign-ins', async () => {
    const region = await check({ ...anna, kind: 'service', lastLoginAt: null });
    expect(await region.findByText(/Anna sees it/)).toBeTruthy();
    expect(region.queryByText(/signed in/)).toBeNull();
  });
});
