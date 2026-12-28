import type { Page, Route } from '@playwright/test';
import {
  ADMIN,
  connections,
  FOLDERS,
  MEMBER,
  reviews,
  SERVERS,
  SKILL_SET,
  SKILLS,
} from '../../apps/web/visual/data.ts';
import { expect, LOOKS, overflow, test, THEMES, type Api } from './page.ts';

// The app itself, so its menu too (`/shell` in apps/web/visual/main.tsx).
const SERVERS_PAGE = '/shell/admin/servers';
const LIBRARY_PAGE = '/shell/skills';

const get = (path: string, json: unknown): Api => ({
  [`GET ${path}`]: (route: Route) => route.fulfill({ json }),
});

/** What the list of skills asks for. */
const library: Api = {
  ...get('/api/artifacts/skill', { artifacts: SKILLS }),
  ...get('/api/skill-set', SKILL_SET),
  ...get('/api/skill-set/choices', { skills: [], folders: [], hidden: [] }),
};

const administrator = (waiting = 2): Api => ({
  ...get('/api/auth/me', ADMIN),
  ...get('/api/connections', connections(waiting)),
  ...get('/api/reviews', reviews(waiting)),
  ...get('/api/servers', SERVERS),
  ...get('/api/folders', FOLDERS),
  ...library,
  ...get('/api/version', { version: '3.1.0' }),
});

/** Reviews nothing: without a stub, a request for the reviews fails the test. */
const member: Api = {
  ...get('/api/auth/me', MEMBER),
  ...get('/api/connections', connections(2)),
  ...get('/api/folders', FOLDERS),
  ...library,
};

const serversShown = (page: Page) => expect(page.getByText('1–20 of 24')).toBeVisible();
const skillsShown = (page: Page) =>
  expect(page.getByRole('link', { name: 'release-notes' })).toBeVisible();
const bar = (page: Page) => page.getByRole('banner');

for (const { theme, width, look } of LOOKS) {
  test(`an administrator in Manage, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(SERVERS_PAGE, { theme, width, api: administrator() });
    await serversShown(page);
    await visual.expectPicture(`shell-servers-${look}`);
  });

  test(`a member in the library, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(LIBRARY_PAGE, { theme, width, api: member });
    await skillsShown(page);
    const tools = bar(page).getByRole('link', { name: 'Tools, 2 to sign in again' });
    await expect(tools).toBeVisible({ visible: width >= 980 });
    await visual.expectPicture(`shell-library-${look}`);
  });
}

for (const theme of THEMES) {
  test(`the panel under the name, ${theme}`, async ({ page, visual }) => {
    await visual.open(SERVERS_PAGE, { theme, width: 1280, api: administrator() });
    await serversShown(page);
    await page.getByRole('button', { name: 'Anna Petrova, account' }).click();
    await expect(page.getByRole('dialog').getByText('v3.1.0')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`shell-account-${theme}-1280`);
  });

  test(`the menu of a phone, ${theme}`, async ({ page, visual }) => {
    await visual.open(LIBRARY_PAGE, { theme, width: 390, api: administrator() });
    await skillsShown(page);
    await page.getByRole('button', { name: 'Open menu' }).click();
    const menu = page.getByRole('dialog', { name: 'Menu' });
    await expect(menu.getByRole('link', { name: 'Tools, 2 to sign in again' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Reviews, 2 waiting' })).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`shell-phone-menu-${theme}-390`);
  });
}

for (const width of [768, 900, 980, 1100]) {
  test(`nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(SERVERS_PAGE, { theme: 'light', width, api: administrator() });
    await serversShown(page);
    expect(await overflow(page, 'html, [data-slot="table-container"]')).toEqual([0, 0]);
  });
}

test('the bar holds its widest content at 980px', async ({ page, visual }) => {
  await visual.open(LIBRARY_PAGE, { theme: 'light', width: 980, api: administrator(120) });
  await skillsShown(page);
  await expect(bar(page).getByText('99+', { exact: true })).toHaveCount(2);
  await expect(bar(page).getByRole('button', { name: 'Manage' })).toBeVisible();
  // The page, the bar with the row in it, and the name, which is cut when there is no room.
  const parts =
    'html, [data-slot="top-bar"], [data-slot="top-bar"] > div, [data-slot="top-bar"] > div > a > span';
  expect(await overflow(page, parts)).toEqual([0, 0, 0, 0]);
  const cut = await bar(page).evaluate((header) => {
    const row = header.firstElementChild!.getBoundingClientRect();
    return [...header.querySelectorAll('a, button')]
      .map((e) => ({ name: e.textContent, box: e.getBoundingClientRect() }))
      .filter(({ box }) => box.width > 0 && (box.left < row.left || box.right > row.right))
      .map(({ name }) => name);
  });
  expect(cut).toEqual([]);
});

test('the sections of Manage at 980px', async ({ page, visual }) => {
  await visual.open(SERVERS_PAGE, { theme: 'light', width: 980, api: administrator() });
  await serversShown(page);
  await visual.expectPicture('shell-servers-light-980');
});

test('one pixel narrower the sections and the modes are in the menu', async ({ page, visual }) => {
  await visual.open(LIBRARY_PAGE, { theme: 'light', width: 979, api: administrator(120) });
  await skillsShown(page);
  await expect(bar(page).getByRole('button', { name: 'Open menu' })).toBeVisible();
  await expect(bar(page).getByRole('navigation', { name: 'Navigation' })).toBeHidden();
  await expect(bar(page).getByRole('group', { name: 'Mode' })).toBeHidden();
  expect(await overflow(page, 'html, [data-slot="top-bar"] > div > a > span')).toEqual([0, 0]);
});

test('the focus on the bar does not scroll the page', async ({ page, visual }) => {
  await visual.open(SERVERS_PAGE, { theme: 'light', width: 1280, api: administrator() });
  await serversShown(page);
  await page.evaluate(() => window.scrollTo(0, 600));
  const visit = async (): Promise<{ name: string; scrollY: number }[]> => {
    await page.keyboard.press('Tab');
    const at = await page.evaluate(() => ({
      name: document.activeElement?.closest('[data-slot="top-bar"]')
        ? (document.activeElement.getAttribute('aria-label') ?? document.activeElement.textContent)
        : '',
      scrollY: window.scrollY,
    }));
    return at.name === '' ? [] : [at, ...(await visit())];
  };
  await page.keyboard.press('Tab'); // Skip to content
  const names = [
    'MCP Registry',
    'Overview',
    'Servers',
    'People',
    'Team skills',
    'Activity',
    'My work',
    'Manage',
    'Anna Petrova, account',
  ];
  expect(await visit()).toEqual(names.map((name) => ({ name, scrollY: 600 })));
});
