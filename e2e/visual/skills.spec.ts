import type { Page, Route } from '@playwright/test';
import {
  ADMIN,
  ARCHIVED_FOLDERS,
  ARCHIVED_SKILLS,
  FOLDERS_OF_MEMBER,
  FOUND_SKILLS,
  GIVEN_OUT,
  LIBRARY,
  LIBRARY_CHOICES,
  LIBRARY_FOLDERS,
  LIBRARY_SET,
  MEMBER,
  PEOPLE_AND_BOTS,
  SUBAGENTS,
} from '../../apps/web/visual/data.ts';
import {
  broken,
  comeBack,
  expect,
  expectNoOverflow,
  LOOKS,
  send,
  silent,
  test,
  type Api,
} from './page.ts';

// The library (skills, subagents, folders, the person's own skills), and Team skills.
const TEAM = '/admin/baselines';
const LIGHT = { theme: 'light', width: 1280 } as const;
const PHONE = { theme: 'dark', width: 390 } as const;

const asked = (route: Route) => new URL(route.request().url()).searchParams;

/** A list as the server pages it: a search is one page, the rest come 20 at a time. */
const listOf =
  (active: typeof LIBRARY, archived: typeof LIBRARY = []) =>
  (route: Route) => {
    const params = asked(route);
    if (params.has('q')) return route.fulfill({ json: { artifacts: FOUND_SKILLS } });
    const status = params.get('status') ?? 'active';
    const items = [
      ...(status === 'archived' ? [] : active),
      ...(status === 'active' ? [] : archived),
    ].toSorted((a, b) => a.slug.localeCompare(b.slug));
    const folder = params.get('folder');
    const inFolder = folder ? items.filter((item) => item.folder.slug === folder) : items;
    const at = Number(params.get('cursor') ?? 0);
    const next = at + Number(params.get('limit') ?? 20);
    return route.fulfill({
      json: {
        artifacts: inFolder.slice(at, next),
        ...(next < inFolder.length && { nextCursor: String(next) }),
      },
    });
  };

/** The folders by their state. */
const foldersOf = (active: typeof LIBRARY_FOLDERS) => (route: Route) => {
  const status = asked(route).get('status');
  return route.fulfill({
    json: [
      ...(status === 'archived' ? [] : active),
      ...(status === 'active' ? [] : ARCHIVED_FOLDERS),
    ],
  });
};

const folders: Api = { 'GET /api/folders': foldersOf(LIBRARY_FOLDERS) };
const skills: Api = { 'GET /api/artifacts/skill': listOf(LIBRARY, ARCHIVED_SKILLS) };
const mine: Api = {
  'GET /api/skill-set': send(LIBRARY_SET),
  'GET /api/skill-set/choices': send(LIBRARY_CHOICES),
};
const nothingChosen = send({ skills: [], folders: [], hidden: [] });

const skillApi: Api = { ...folders, ...skills, ...mine };
const folderApi: Api = { ...folders, ...mine, 'GET /api/auth/me': send(ADMIN) };
const teamApi: Api = { ...folders, ...skills, 'GET /api/baselines': send(GIVEN_OUT) };
const GIVEN = '8 skills';

/** Every list: its answers, what it shows with them, and the request it cannot do without. */
const LISTS = [
  {
    list: 'skills',
    path: '/skills',
    api: skillApi,
    count: '20 skills shown',
    main: 'GET /api/artifacts/skill',
    none: { 'GET /api/artifacts/skill': send({ artifacts: [] }) },
    empty: 'No skills yet',
    nothing: 'folder=general',
  },
  {
    list: 'subagents',
    path: '/subagents',
    api: { ...folders, 'GET /api/artifacts/subagent': listOf(SUBAGENTS) },
    count: '4 subagents',
    main: 'GET /api/artifacts/subagent',
    none: { 'GET /api/artifacts/subagent': send({ artifacts: [] }) },
    empty: 'No subagents yet',
    nothing: 'status=archived',
  },
  {
    list: 'folders',
    path: '/folders',
    api: folderApi,
    count: '6 folders',
    main: 'GET /api/folders',
    none: { 'GET /api/folders': send([]) },
    empty: 'No folders',
    nothing: 'q=nobody',
  },
  {
    list: 'my-skills',
    path: '/my-skills',
    api: { ...folders, ...mine },
    count: '8 skills',
    main: 'GET /api/skill-set',
    none: { 'GET /api/skill-set': send([]), 'GET /api/skill-set/choices': nothingChosen },
    empty: 'Your agents get no skills by themselves',
    nothing: 'q=nobody',
  },
  {
    list: 'team-skills',
    path: TEAM,
    api: teamApi,
    count: GIVEN,
    main: 'GET /api/baselines',
    none: { 'GET /api/baselines': send([]) },
    empty: 'No skill is given out yet',
    nothing: 'q=nobody',
  },
];

// The page, and what a long name could push out of its place.
const PARTS = 'html, main, [role="region"], [role="region"] li, [data-slot="table-cell"]';

/** Every part of the list has its answer. */
const shown = async (page: Page, count: string) => {
  await expect(page.getByText(count, { exact: true })).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
};

for (const { theme, width, look } of LOOKS) {
  for (const { list, path, api, count } of LISTS) {
    test(`the list: ${list}, ${theme}, ${width}px`, async ({ page, visual }) => {
      await visual.open(path, { theme, width, api });
      await shown(page, count);
      await visual.expectPicture(`${list}-${look}`, { fullPage: true });
    });
  }
}

for (const { list, path, api, main, none, empty, nothing } of LISTS) {
  for (const { name, search = '', answers, shows } of [
    { name: 'loading', answers: { ...api, [main]: silent }, shows: 'Loading…' },
    { name: 'error', answers: { ...api, [main]: broken }, shows: 'Try again' },
    { name: 'empty', answers: { ...api, ...none }, shows: empty },
    { name: 'nothing', search: `?${nothing}`, answers: api, shows: 'Nothing found' },
  ]) {
    test(`the list: ${list}, ${name}`, async ({ page, visual }) => {
      await visual.open(path + search, { ...LIGHT, api: answers });
      await expect(page.getByText(shows, { exact: true })).toBeVisible();
      await visual.expectPicture(`${list}-${name}-light-1280`, { fullPage: true });
    });
  }
}

for (const width of [1280, 390]) {
  test(`a search for a skill, ${width}px`, async ({ page, visual }) => {
    await visual.open('/skills?q=write+a+query&status=archived', {
      theme: 'light',
      width,
      api: skillApi,
    });
    await expect(page.getByText('3 skills found, the best match first.')).toBeVisible();
    await expect(page.getByText('Your agents get it')).toHaveCount(1);
    await visual.expectPicture(`skills-search-light-${width}`, { fullPage: true });
  });

  test(`the folders of a member, ${width}px`, async ({ page, visual }) => {
    await visual.open('/folders', {
      theme: 'light',
      width,
      api: {
        ...folderApi,
        'GET /api/auth/me': send(MEMBER),
        'GET /api/folders': foldersOf(FOLDERS_OF_MEMBER),
      },
    });
    await shown(page, '6 folders');
    await visual.expectPicture(`folders-member-light-${width}`, { fullPage: true });
  });
}

for (const [agent, name, { theme, width }] of [
  ['codex', 'Codex', LIGHT],
  ['codex', 'Codex', PHONE],
  ['opencode', 'OpenCode', LIGHT],
  ['cursor', 'Cursor', LIGHT],
  ['other', 'Another agent', LIGHT],
  ['other', 'Another agent', PHONE],
] as const) {
  test(`how to install a subagent for ${name}, ${theme}, ${width}px`, async ({ page, visual }) => {
    const api = { ...folders, 'GET /api/artifacts/subagent': listOf(SUBAGENTS) };
    await visual.open('/subagents', { theme, width, api });
    await shown(page, '4 subagents');
    const choice = page.getByRole('radio', { name, exact: true });
    await choice.click();
    await expect(choice).toBeChecked();
    // There is no command for another agent.
    const command = page.locator('code');
    if (agent === 'other') await expect(command).toHaveCount(0);
    else await expect(command).toContainText(`-a ${agent}`);
    await page.mouse.move(0, 0);
    await visual.expectPicture(`subagents-${agent}-${theme}-${width}`, { fullPage: true });
    // Last, as it changes the width.
    await expectNoOverflow(page, PARTS);
  });
}

test('the archived skills', async ({ page, visual }) => {
  await visual.open('/skills?status=archived', { ...LIGHT, api: skillApi });
  await shown(page, '4 skills');
  await visual.expectPicture('skills-archived-light-1280', { fullPage: true });
});

test('the skills, when what the agents get does not come', async ({ page, visual }) => {
  await visual.open('/skills', {
    ...LIGHT,
    api: { ...skillApi, 'GET /api/skill-set': broken },
  });
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
  await visual.expectPicture('skills-set-failed-light-1280');
});

for (const { theme, width } of [LIGHT, PHONE]) {
  const look = `${theme}-${width}`;

  test(`a folder to restore, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open('/folders?status=archived', { theme, width, api: folderApi });
    await page.getByRole('button', { name: 'Restore Legacy playbooks' }).click();
    const question = page.getByRole('alertdialog');
    await expect(question.getByText('What was in it stays archived')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`folders-restore-${look}`);
  });

  test(`giving out a skill, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(TEAM, {
      theme,
      width,
      api: {
        ...teamApi,
        'GET /api/users': send(PEOPLE_AND_BOTS),
        'GET /api/groups/known': send(['design', 'developers', 'sales']),
        'POST /api/baselines/design-tokens/check': send({
          folder: LIBRARY_FOLDERS[1],
          unreached: { everyone: false, groups: ['developers'], people: [] },
        }),
      },
    });
    await shown(page, GIVEN);
    await page.getByRole('button', { name: 'Give out a skill' }).click();
    const sheet = page.getByRole('dialog', { name: 'Give out a skill' });
    await sheet.getByRole('combobox', { name: 'Skill' }).fill('design-tokens');
    await page.getByRole('option', { name: 'design-tokens' }).click();
    // With nobody named yet.
    await sheet.getByRole('button', { name: 'Give out', exact: true }).click();
    const nobody = sheet.getByText('Choose at least one group or person');
    await expect(nobody).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`team-skills-give-error-${look}`);
    await sheet.getByRole('combobox', { name: 'Groups' }).fill('developers');
    await page.getByRole('option', { name: 'developers', exact: true }).click();
    await expect(sheet.getByText('is not visible to the group developers')).toBeVisible();
    await expect(nobody).toHaveCount(0);
    await page.mouse.move(0, 0);
    await visual.expectPicture(`team-skills-give-warning-${look}`);
  });

  test(`somebody else has changed who gets a skill, ${theme}, ${width}px`, async ({
    page,
    visual,
  }) => {
    let given = send(GIVEN_OUT);
    await visual.open(TEAM, {
      theme,
      width,
      api: {
        ...teamApi,
        'GET /api/baselines': (route) => given(route),
        'GET /api/users': send(PEOPLE_AND_BOTS),
        'GET /api/groups/known': send(['design', 'developers', 'sales']),
        'POST /api/baselines/branch-names/check': send({
          folder: LIBRARY_FOLDERS[2],
          unreached: { everyone: false, groups: [], people: [] },
        }),
      },
    });
    await shown(page, GIVEN);
    await page.getByRole('button', { name: 'Change who gets branch-names' }).click();
    const sheet = page.getByRole('dialog', { name: 'Who gets branch-names' });
    await sheet.getByRole('radio', { name: 'No, it is required' }).click();
    given = send([
      ...GIVEN_OUT.filter(({ skill }) => skill !== 'branch-names'),
      { skill: 'branch-names', folder: 'engineering', access: { kind: 'all' }, mode: 'default' },
    ]);
    await comeBack(page);
    await expect(sheet.getByText('Somebody else has changed')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`team-skills-changed-${look}`);
  });
}

test('a skill to give out no more', async ({ page, visual }) => {
  await visual.open(TEAM, { ...LIGHT, api: teamApi });
  await shown(page, GIVEN);
  await page.getByRole('button', { name: 'Stop giving branch-names' }).click();
  await expect(page.getByRole('alertdialog').getByText('It stays in Library.')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('team-skills-stop-light-1280');
});

for (const { list, path, api, count } of LISTS) {
  test(`the list: ${list}: nothing scrolls sideways`, async ({ page, visual }) => {
    await visual.open(path, { theme: 'light', width: 900, api });
    await shown(page, count);
    await expectNoOverflow(page, PARTS);
  });
}
