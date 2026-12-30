import type { Page } from '@playwright/test';
import {
  accessIn,
  ADMIN,
  AISHA,
  BEN,
  BRANCH_NAMES,
  checked,
  CLEAN,
  clickhouse,
  CODE_REVIEWER,
  COHORT_QUERY,
  DEPLOY_BOT,
  FIRST_WAITS,
  INCIDENT_REPORT,
  MANUAL_RELEASE,
  MEMBER,
  OWN_BRANCH_NAMES,
  PEOPLE_AND_BOTS,
  PERSON,
  REFUSED,
  ruledAs,
  RULED_FOLDERS,
} from '../../apps/web/visual/data.ts';
import { broken, expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// Who can see a skill and why, and the window that moves it to another folder.
const LIGHT = { theme: 'light', width: 1280 } as const;

const PARTS =
  'html, body, #root, #root > *, #root > * > *, section, header, aside, li, [role="group"], [role="region"], [role="alert"]';
const WINDOW =
  '[role="dialog"], [role="dialog"] > div, [role="dialog"] > div > *, [data-slot="table-container"], [role="dialog"] li, [role="dialog"] [role="alert"]';

type Artifact = typeof BRANCH_NAMES;
type FolderView = (typeof RULED_FOLDERS)[number];
type UserSummary = typeof PERSON;
type Given = ReturnType<typeof accessIn>['baseline'];

const groups = (...names: string[]) => ({ kind: 'groups' as const, groups: names });
const REACHES = { everyone: false, groups: [], people: [] };
/** What an administrator gives out. */
const toDevelopers: Given = {
  mode: 'default',
  access: groups('developers'),
  unreached: REACHES,
};
const toOncall: Given = { ...toDevelopers, access: groups('local:oncall') };
const beyond: Given = {
  mode: 'required',
  access: { ...groups('support', 'sales'), users: [BEN.id] },
  unreached: { everyone: false, groups: ['sales'], people: [{ id: BEN.id, name: BEN.name }] },
};

interface World {
  view: Artifact;
  me?: typeof ADMIN;
  folders?: FolderView[];
  given?: Given;
  person?: ReturnType<typeof checked>;
  /** Whom the gift does not reach in the folder of a move. */
  unreachedThere?: NonNullable<Given>['unreached'];
  more?: Api;
}

function world(of: World): Api {
  const { view, me = ADMIN, folders = RULED_FOLDERS, given = null, person, more = {} } = of;
  const { kind, slug } = view;
  const path = `/api/artifacts/${kind}/${slug}`;
  const baselines = given
    ? [{ skill: slug, folder: view.folder.slug, access: given.access, mode: given.mode }]
    : [];
  return {
    'GET /api/auth/me': send(me),
    'GET /api/folders': send(folders),
    [`GET ${path}`]: send(view),
    [`GET ${path}/checks`]: send(CLEAN),
    [`GET ${path}/file`]: (route) =>
      route.fulfill({ contentType: 'text/plain', body: view.entry?.content ?? '' }),
    ...(kind === 'skill' && {
      'GET /api/skill-set': send([]),
      'GET /api/skill-set/choices': send({ skills: [], folders: [], hidden: [] }),
    }),
    ...(me.role === 'admin' && {
      'GET /api/users': send(PEOPLE_AND_BOTS),
      'GET /api/baselines': send(baselines),
      [`GET ${path}/access`]: (route) => {
        const params = new URL(route.request().url()).searchParams;
        const to = params.get('folder');
        return route.fulfill({
          json: accessIn(
            to ?? view.folder.slug,
            {
              status: view.status,
              published: view.version !== null,
              baseline:
                given && to !== null && of.unreachedThere
                  ? { ...given, unreached: of.unreachedThere }
                  : given,
              ...(params.has('user') && person && { person }),
            },
            folders,
          ),
        });
      },
    }),
    ...more,
  };
}

/** Every part of the page has come. */
const shown = async (page: Page, text: string) => {
  await expect(page.getByText(text).first()).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
  await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0);
};

const pageOf = ({ kind, slug }: Artifact, user?: UserSummary) =>
  `/${kind}s/${slug}/access${user ? `?user=${user.id}` : ''}`;

const gets = (...reasons: NonNullable<ReturnType<typeof checked>['baseline']>['reasons']) => ({
  mode: 'default' as const,
  reasons,
  gets: true,
});
const seen: World = {
  view: BRANCH_NAMES,
  given: toDevelopers,
  person: checked(PERSON, {
    reasons: [{ kind: 'group', group: 'developers' }],
    baseline: gets({ kind: 'group', group: 'developers' }),
  }),
};

// A person who is checked: both themes, on a desktop and on a phone.
for (const { theme, width, look } of LOOKS) {
  test(`who can see a skill, ${look}`, async ({ page, visual }) => {
    await visual.open(pageOf(BRANCH_NAMES, PERSON), { theme, width, api: world(seen) });
    await shown(page, 'An administrator gives it to them');
    await shown(page, 'Those of them who see it get it without asking');
    await visual.expectPicture(`access-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

interface State extends World {
  name: string;
  /** The person of the address. */
  user?: UserSummary;
  text: string;
}

const STATES: State[] = [
  { name: 'open', view: COHORT_QUERY, text: 'To nobody.' },
  { name: 'unreached', view: INCIDENT_REPORT, given: beyond, text: 'is not visible to Ben Carter' },
  { name: 'subagent', view: CODE_REVIEWER, text: 'Who approves changes' },
  {
    name: 'unpublished',
    view: FIRST_WAITS,
    folders: ruledAs('support', { review: 'required', reviewers: groups('support') }),
    given: toOncall,
    text: 'Nobody gets it yet',
  },
  { name: 'archived', view: MANUAL_RELEASE, given: toDevelopers, text: 'Nobody gets it now' },
  {
    name: 'not-given',
    view: COHORT_QUERY,
    given: toDevelopers,
    user: AISHA,
    person: checked(AISHA, { reasons: [{ kind: 'everyone' }] }),
    text: 'They can still add it themselves.',
  },
  {
    name: 'closed',
    view: BRANCH_NAMES,
    given: toDevelopers,
    user: AISHA,
    person: checked(AISHA, { sees: false, denied: 'folder' }),
    text: 'The folder Engineering is not open to them.',
  },
  {
    name: 'given-closed',
    view: INCIDENT_REPORT,
    given: beyond,
    user: BEN,
    person: checked(BEN, {
      sees: false,
      denied: 'folder',
      baseline: { mode: 'required', reasons: [{ kind: 'named' }], gets: false },
    }),
    text: 'Given to them, but they do not get it',
  },
  {
    name: 'refused',
    view: COHORT_QUERY,
    user: REFUSED,
    person: checked(REFUSED, {
      sees: false,
      denied: 'suspended',
      reasons: [{ kind: 'everyone' }],
    }),
    text: 'The identity provider refused the last sign-in.',
  },
  {
    name: 'service',
    view: BRANCH_NAMES,
    given: toDevelopers,
    user: DEPLOY_BOT,
    person: checked(DEPLOY_BOT, {
      reasons: [
        { kind: 'group', group: 'developers' },
        { kind: 'group', group: 'platform' },
      ],
      baseline: gets({ kind: 'group', group: 'developers' }),
    }),
    text: 'The groups of a service account are kept here.',
  },
  {
    name: 'failed',
    view: BRANCH_NAMES,
    text: 'Who can see this could not be loaded',
    more: { 'GET /api/artifacts/skill/branch-names/access': broken },
  },
];

for (const { name, user, text, ...of } of STATES) {
  test(`who can see a skill: ${name}`, async ({ page, visual }) => {
    await visual.open(pageOf(of.view, user), { ...LIGHT, api: world(of) });
    await shown(page, text);
    await visual.expectPicture(`access-${name}-light-1280`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

test('the answer about a person that did not come', async ({ page, visual }) => {
  const api = world(seen);
  const path = 'GET /api/artifacts/skill/branch-names/access';
  const answer = api[path]!;
  api[path] = (route) => (route.request().url().includes('user=') ? broken : answer)(route);
  await visual.open(pageOf(BRANCH_NAMES, PERSON), { ...LIGHT, api });
  await shown(page, 'The answer about Daniel Okafor could not be loaded');
  await visual.expectPicture('access-person-failed-light-1280', { fullPage: true });
  await expectNoOverflow(page, PARTS);
});

// The window of a move, over the page as it is seen.
async function openMove(page: Page, to?: string) {
  await page.getByRole('button', { name: 'Move', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('status')).toHaveCount(0);
  if (to !== undefined) {
    await dialog.getByRole('combobox').click();
    await page.getByRole('option', { name: new RegExp(`^${to}`) }).click();
  }
  return dialog;
}

const moved: World = {
  view: BRANCH_NAMES,
  given: toDevelopers,
  unreachedThere: { everyone: false, groups: ['developers'], people: [] },
};
for (const { theme, width, look } of LOOKS) {
  test(`a move to other groups, ${look}`, async ({ page, visual }) => {
    // On a phone the page is 1113px high. In a lower window it may be scrolled behind the dialog, and
    // the picture is not the same every time.
    await visual.open('/skills/branch-names', { theme, width, height: 1200, api: world(moved) });
    const dialog = await openMove(page, 'Support');
    await expect(dialog.getByText('is not visible to the group developers')).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Move' })).toBeEnabled();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`move-${look}`);
    await expectNoOverflow(page, WINDOW);
  });
}

/** What a member is told of the folders: no rules, and who sees them only where they publish. */
function asMember(all: FolderView, rest: Partial<FolderView> | undefined): FolderView {
  const { policy, ownPolicy: _, ...folder } = { ...all, canPublish: false, canReview: false };
  if (!rest) return folder;
  const audience = policy?.visibility.kind === 'all' ? 'everyone' : 'restricted';
  return { ...folder, canPublish: true, audience, ...rest };
}
const forMember = (publishes: Record<string, Partial<FolderView>>) =>
  RULED_FOLDERS.map((folder) => asMember(folder, publishes[folder.slug]));

interface MoveState extends World {
  name: string;
  to?: string;
  text: string;
}
const MOVES: MoveState[] = [
  { ...moved, name: 'not-chosen', text: 'Choose a folder…' },
  {
    name: 'not-all',
    view: COHORT_QUERY,
    to: 'Support',
    text: 'Everyone outside these groups and people stops seeing it, except administrators.',
  },
  { name: 'everyone', view: BRANCH_NAMES, to: 'Analytics', text: 'Everyone will see it' },
  {
    name: 'waiting',
    view: clickhouse(BEN.id, BEN.name),
    folders: ruledAs('analytics', { review: 'required', reviewers: groups('analysts') }),
    to: 'Engineering',
    text: 'The version that waits for review goes with it',
  },
  {
    name: 'member',
    view: OWN_BRANCH_NAMES,
    me: MEMBER,
    folders: forMember({
      engineering: {},
      support: {},
      security: {},
      analytics: { review: 'required', canReview: true },
    }),
    to: 'Support',
    text: 'Not offered: Analytics, because',
  },
  {
    name: 'nowhere',
    view: OWN_BRANCH_NAMES,
    me: MEMBER,
    folders: forMember({ engineering: {}, security: {} }),
    text: 'There is no other folder you can move this into.',
  },
  {
    name: 'failed',
    view: COHORT_QUERY,
    to: 'Support',
    text: 'What the move changes could not be loaded, so it cannot be moved now',
    more: { 'GET /api/artifacts/skill/cohort-query/access': broken },
  },
];
for (const { name, to, text, ...of } of MOVES) {
  test(`a move: ${name}`, async ({ page, visual }) => {
    await visual.open(`/skills/${of.view.slug}`, { ...LIGHT, height: 1000, api: world(of) });
    const dialog = await openMove(page, to);
    await expect(dialog.getByText(text).first()).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`move-${name}-light-1280`);
    await expectNoOverflow(page, WINDOW);
  });
}

test('a move to a folder that was opened to everyone meanwhile', async ({ page, visual }) => {
  const before: World = { view: BRANCH_NAMES };
  let now = world(before);
  const api = Object.fromEntries(
    Object.keys(now).map((path): [string, Api[string]] => [path, (route) => now[path]!(route)]),
  );
  await visual.open('/skills/branch-names', { ...LIGHT, height: 1100, api });
  const dialog = await openMove(page, 'Support');
  const move = dialog.getByRole('button', { name: 'Move' });
  await expect(move).toBeEnabled();
  now = world({ ...before, folders: ruledAs('support', { visibility: { kind: 'all' } }) });
  await move.click();
  await expect(dialog.getByText('What the move changes is not the same any more')).toBeVisible();
  await expect(dialog.getByRole('checkbox')).not.toBeChecked();
  await page.mouse.move(0, 0);
  await visual.expectPicture('move-changed-light-1280');
  await expectNoOverflow(page, WINDOW);
});

test('a move that the server refuses', async ({ page, visual }) => {
  const refusal = { code: 'archived', message: 'folder "support" is archived' };
  await visual.open('/skills/cohort-query', {
    ...LIGHT,
    height: 1000,
    api: world({
      view: COHORT_QUERY,
      more: { 'POST /api/artifacts/skill/cohort-query/move': send({ error: refusal }, 409) },
    }),
  });
  const dialog = await openMove(page, 'Support');
  await dialog.getByRole('button', { name: 'Move' }).click();
  await expect(dialog.getByText(refusal.message)).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('move-refused-light-1280');
  await expectNoOverflow(page, WINDOW);
});
