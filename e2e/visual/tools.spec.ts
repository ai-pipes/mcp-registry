import type { Page, Route } from '@playwright/test';
import { SERVICES, SIGN_INS } from '../../apps/web/visual/data.ts';
import { expect, LOOKS, overflow, test, type Api } from './page.ts';

const PATH = '/catalog';
const send =
  (json: unknown, status = 200) =>
  (route: Route) =>
    route.fulfill({ status, json });
const broken = send({ error: { code: 'internal', message: 'internal' } }, 500);

const answer = (catalog: Api[string], connections: Api[string]): Api => ({
  'GET /api/catalog': catalog,
  'GET /api/connections': connections,
});
const all = answer(send(SERVICES), send(SIGN_INS));

const listed = (page: Page) => expect(page.getByText('1–10 of 12')).toBeVisible();
const press = async (page: Page, name: string) => {
  await page.getByRole('button', { name, exact: true }).click();
  await page.mouse.move(0, 0);
};
const openTools = async (page: Page) => {
  await press(page, '24 tools, GitLab');
  await expect(page.getByText('1–10 of 24')).toBeVisible();
};

for (const { theme, width, look } of LOOKS) {
  test(`tools, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await openTools(page);
    await visual.expectPicture(`tools-${look}`, { fullPage: true });
  });

  test(`the sign-in through a service, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await press(page, 'Sign in again to Confluence');
    await expect(page.getByRole('dialog', { name: 'Sign in to Confluence again' })).toBeVisible();
    await visual.expectPicture(`tools-sign-in-${look}`);
  });

  test(`the sign-in with a token, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await press(page, 'Connect Jira');
    await expect(page.getByRole('dialog', { name: 'Connect Jira' })).toBeVisible();
    await expect(page.getByLabel('Your Jira token')).toBeFocused();
    await visual.expectPicture(`tools-token-${look}`);
  });
}

// Never answered.
const silent = () => {};

const STATES: { name: string; search?: string; api: Api; shows: string }[] = [
  { name: 'loading', api: answer(silent, silent), shows: 'Loading…' },
  { name: 'error', api: answer(broken, broken), shows: 'Your sign-ins could not be loaded' },
  {
    name: 'no-sign-ins',
    api: answer(send(SERVICES), broken),
    shows: 'Your sign-ins could not be loaded',
  },
  { name: 'nothing', search: '?q=zzz', api: all, shows: 'Nothing found' },
  { name: 'empty', api: answer(send([]), send([])), shows: 'No services yet' },
];

for (const { name, search = '', api, shows } of STATES) {
  test(`tools, ${name}`, async ({ page, visual }) => {
    await visual.open(PATH + search, { theme: 'light', width: 1280, api });
    await expect(page.getByText(shows, { exact: true })).toBeVisible();
    if (name === 'error') await expect(page.getByRole('alert')).toHaveCount(2);
    await visual.expectPicture(`tools-${name}-light-1280`, { fullPage: true });
  });
}

for (const width of [390, 768, 900]) {
  test(`tools: nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await listed(page);
    await openTools(page);
    // A card cuts what is too wide for it, so the page alone would not tell.
    expect(await overflow(page, 'html, article')).toEqual(Array.from({ length: 11 }, () => 0));
  });
}
