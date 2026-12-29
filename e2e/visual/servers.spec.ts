import type { Route } from '@playwright/test';
import { CHECKED_TOOLS, SERVERS } from '../../apps/web/visual/data.ts';
import { expect, LOOKS, send, test, type Api } from './page.ts';

const PATH = '/admin/servers';
const answer = (json: unknown, status = 200): Api => ({
  'GET /api/servers': (route: Route) => route.fulfill({ status, json }),
});

for (const { theme, width, look } of LOOKS) {
  test(`servers, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: answer(SERVERS) });
    await expect(page.getByText('1–20 of 24')).toBeVisible();
    await visual.expectPicture(`servers-${look}`, { fullPage: true });
  });
}

const STATES: { name: string; search?: string; api: Api; shows: string }[] = [
  // Never answered.
  { name: 'loading', api: { 'GET /api/servers': () => {} }, shows: 'Loading…' },
  {
    name: 'error',
    api: answer({ error: { code: 'internal', message: 'internal' } }, 500),
    shows: 'Try again',
  },
  { name: 'nothing', search: '?q=zzz', api: answer(SERVERS), shows: 'Nothing found' },
  { name: 'empty', api: answer([]), shows: 'No servers yet' },
];

for (const { name, search = '', api, shows } of STATES) {
  test(`servers, ${name}`, async ({ page, visual }) => {
    await visual.open(PATH + search, { theme: 'light', width: 1280, api });
    await expect(page.getByText(shows, { exact: true })).toBeVisible();
    await visual.expectPicture(`servers-${name}-light-1280`, { fullPage: true });
  });
}

for (const { theme, width, look } of LOOKS) {
  test(`a server: what the content checks found in its tools, ${theme}, ${width}px`, async ({
    page,
    visual,
  }) => {
    const [server] = SERVERS;
    const path = `/api/servers/${server!.slug}`;
    await visual.open(`${PATH}/${server!.slug}`, {
      theme,
      width,
      api: {
        [`GET ${path}`]: send(server),
        [`GET ${path}/tools`]: send(CHECKED_TOOLS),
        'GET /api/groups/known': send([]),
        'GET /api/users': send([]),
      },
    });
    // On a phone the table scrolls sideways by itself, and the findings are not on the screen at first.
    await page.getByText('tells the agent not to ask for approval').scrollIntoViewIfNeeded();
    await visual.expectPicture(`servers-findings-${look}`);
  });
}

test('servers: nothing scrolls sideways on a phone', async ({ page, visual }) => {
  await visual.open(PATH, { theme: 'light', width: 390, api: answer(SERVERS) });
  await expect(page.getByText('1–20 of 24')).toBeVisible();
  // The table's own container would hide a wide row from the page.
  const tooWide = await page
    .locator('html, [data-slot="table-container"]')
    .evaluateAll((all) => all.map((e) => e.scrollWidth - e.clientWidth));
  expect(tooWide).toEqual([0, 0]);
});

test('servers: the focus after Clear is seen by who uses the keyboard, not after a click', async ({
  page,
  visual,
}) => {
  await visual.open(`${PATH}?q=git`, { theme: 'light', width: 1280, api: answer(SERVERS) });
  const filters = page.getByRole('group', { name: 'Search and filters' });
  const outline = () => filters.evaluate((element) => getComputedStyle(element).outlineStyle);
  const clear = page.getByRole('button', { name: 'Clear' });
  await page.getByRole('searchbox').focus();
  await clear.click();
  await expect(filters).toBeFocused();
  expect(await outline()).toBe('none');

  await page.getByRole('searchbox').fill('git');
  await clear.focus();
  await page.keyboard.press('Enter');
  await expect(filters).toBeFocused();
  expect(await outline()).toBe('solid');
});
