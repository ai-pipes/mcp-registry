import type { Page } from '@playwright/test';
import {
  ADMIN,
  ARCHIVED_SKILLS,
  GIVEN_OUT,
  LIBRARY,
  PEOPLE_AND_BOTS,
  PERSON,
  AISHA,
  RULED_FOLDERS,
  WAITING_REVIEWS,
} from '../../apps/web/visual/data.ts';
import { broken, comeBack, expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// The page of a folder with its rules, the panel that changes them, and a new folder.
const LIGHT = { theme: 'light', width: 1280 } as const;

const PARTS =
  'html, body, #root, #root > *, #root > * > *, section, header, aside, li, form, [role="group"], [role="region"], [role="alert"]';
const WINDOW =
  '[role="dialog"], [role="dialog"] > div, [role="dialog"] form, [role="dialog"] form > *, [role="dialog"] fieldset > *';

type FolderView = (typeof RULED_FOLDERS)[number];

const api: Api = {
  'GET /api/auth/me': send(ADMIN),
  'GET /api/folders': send(RULED_FOLDERS),
  'GET /api/users': send(PEOPLE_AND_BOTS),
  'GET /api/groups/known': send(['developers', 'platform', 'support']),
  'GET /api/baselines': send(GIVEN_OUT),
  'GET /api/reviews': send(WAITING_REVIEWS),
  'GET /api/artifacts/skill': (route) => {
    const active = new URL(route.request().url()).searchParams.get('status') !== 'archived';
    return route.fulfill({ json: { artifacts: active ? LIBRARY : ARCHIVED_SKILLS } });
  },
};

const ENGINEERING = '/admin/folders/engineering';
const change = (slug: string, rest: Partial<FolderView>): Api => ({
  'GET /api/folders': send(RULED_FOLDERS.map((f) => (f.slug === slug ? { ...f, ...rest } : f))),
});
const rulesOf = RULED_FOLDERS.find(({ slug }) => slug === 'engineering')!.policy!;

/** Every part of the page has come. */
const shown = async (page: Page, text: string) => {
  await expect(page.getByText(text).first()).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
  await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0);
};

async function openRules(page: Page, name = 'Engineering') {
  await shown(page, 'Who approves changes');
  await page.getByRole('button', { name: 'Change the rules' }).click();
  const sheet = page.getByRole('dialog', { name: `Rules of ${name}` });
  await expect(sheet).toBeVisible();
  return sheet;
}

// Both themes, on a desktop and on a phone.
for (const { theme, width, look } of LOOKS) {
  test(`the page of a folder, ${look}`, async ({ page, visual }) => {
    await visual.open(ENGINEERING, { theme, width, api });
    await shown(page, '1 of them reaches nobody');
    await visual.expectPicture(`folder-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });

  test(`the rules of a folder, ${look}`, async ({ page, visual }) => {
    // The whole panel.
    await visual.open(ENGINEERING, { theme, width, height: 1640, api });
    const sheet = await openRules(page);
    await expect(sheet.getByText('3 skills of this folder are given out.')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`folder-rules-${look}`);
    await expectNoOverflow(page, WINDOW);
  });

  test(`a new folder, ${look}`, async ({ page, visual }) => {
    await visual.open('/admin/folders/new', { theme, width, api });
    await shown(page, 'A new folder is open to everyone.');
    await visual.expectPicture(`folder-new-${look}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

for (const { name, slug, text, more } of [
  {
    name: 'open-publishers',
    slug: 'support',
    text: 'Everyone who sees this folder can publish into it',
  },
  { name: 'no-rules', slug: 'general', text: 'This folder has no rules yet' },
  { name: 'archived', slug: 'legacy-playbooks', text: 'This folder is archived' },
  {
    name: 'no-names',
    slug: 'engineering',
    text: '2 people',
    more: {
      ...change('engineering', {
        policy: {
          ...rulesOf,
          reviewers: { kind: 'groups', groups: ['platform'], users: [PERSON.id, AISHA.id] },
        },
      }),
      'GET /api/users': broken,
    },
  },
  { name: 'not-found', slug: 'nothing-here', text: 'Folder not found' },
  {
    name: 'failed',
    slug: 'engineering',
    text: 'The folder could not be loaded',
    more: { 'GET /api/folders': broken },
  },
  {
    name: 'use-failed',
    slug: 'engineering',
    text: 'This could not be loaded',
    more: { 'GET /api/baselines': broken, 'GET /api/reviews': broken },
  },
] satisfies { name: string; slug: string; text: string; more?: Api }[]) {
  test(`the page of a folder: ${name}`, async ({ page, visual }) => {
    await visual.open(`/admin/folders/${slug}`, { ...LIGHT, api: { ...api, ...more } });
    await shown(page, text);
    await visual.expectPicture(`folder-${name}-light-1280`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

test('rules that open a folder to everyone', async ({ page, visual }) => {
  await visual.open(ENGINEERING, { ...LIGHT, height: 1500, api });
  const sheet = await openRules(page);
  await sheet.getByRole('radio', { name: 'Everyone who can sign in' }).click();
  await expect(sheet.getByText('Everyone will see what is in it', { exact: true })).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('folder-rules-open-light-1280');
  await expectNoOverflow(page, WINDOW);
});

test('rules without the review that a version waits for', async ({ page, visual }) => {
  await visual.open(ENGINEERING, { ...LIGHT, height: 1500, api });
  const sheet = await openRules(page);
  await sheet.getByRole('radio', { name: 'Nobody, they go live at once' }).click();
  await expect(sheet.getByText('1 version waits for review here.')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('folder-rules-waiting-light-1280');
  await expectNoOverflow(page, WINDOW);
});

test('rules with nobody named', async ({ page, visual }) => {
  await visual.open('/admin/folders/analytics', { ...LIGHT, height: 1200, api });
  const sheet = await openRules(page, 'Analytics');
  await sheet
    .getByRole('group', { name: 'Who sees it' })
    .getByRole('radio', { name: 'Only some groups and people' })
    .click();
  await sheet.getByRole('button', { name: 'Save the rules' }).click();
  await expect(sheet.getByText('Choose at least one group or person')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('folder-rules-nobody-light-1280');
  await expectNoOverflow(page, WINDOW);
});

test('rules that somebody else has changed meanwhile', async ({ page, visual }) => {
  let folders = api['GET /api/folders']!;
  await visual.open(ENGINEERING, {
    ...LIGHT,
    height: 1640,
    api: { ...api, 'GET /api/folders': (route) => folders(route) },
  });
  const sheet = await openRules(page);
  await sheet
    .getByRole('group', { name: 'Who publishes into it' })
    .getByRole('radio', { name: 'Everyone who sees it' })
    .click();
  folders = change('engineering', {
    policy: { ...rulesOf, visibility: { kind: 'groups', groups: ['developers'] } },
  })['GET /api/folders']!;
  await comeBack(page);
  await expect(sheet.getByText('Saving replaces theirs with yours.')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('folder-rules-changed-light-1280');
  await expectNoOverflow(page, WINDOW);
});

for (const { name, button, role, says } of [
  {
    name: 'rules-remove',
    button: 'Remove the rules',
    role: 'alertdialog',
    says: 'Everyone who can sign in then sees the folder',
  },
  { name: 'edit', button: 'Edit', role: 'dialog', says: 'cannot be changed' },
  { name: 'archive', button: 'Archive', role: 'alertdialog', says: 'are archived with it' },
] as const) {
  test(`a question about a folder: ${name}`, async ({ page, visual }) => {
    await visual.open(ENGINEERING, { ...LIGHT, api });
    await shown(page, '1 of them reaches nobody');
    await page.getByRole('button', { name: button, exact: true }).click();
    await expect(page.getByRole(role).getByText(says)).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`folder-${name}-light-1280`);
  });
}

test('a new folder with a slug that is taken', async ({ page, visual }) => {
  await visual.open('/admin/folders/new', {
    ...LIGHT,
    api: {
      ...api,
      'POST /api/folders': send(
        { error: { code: 'exists', message: 'folder "engineering" already exists' } },
        409,
      ),
    },
  });
  await page.getByRole('textbox', { name: 'Name' }).fill('Engineering team');
  await page.getByRole('textbox', { name: 'Slug' }).fill('engineering');
  await page.getByRole('textbox', { name: 'Description' }).fill('How we build and release');
  await page.getByRole('button', { name: 'Create the folder' }).click();
  await shown(page, 'A folder with this slug already exists');
  await page.mouse.move(0, 0);
  await visual.expectPicture('folder-new-taken-light-1280', { fullPage: true });
  await expectNoOverflow(page, PARTS);
});
