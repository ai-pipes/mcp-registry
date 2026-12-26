import type { Route } from '@playwright/test';
import { SERVERS } from '../../apps/web/visual/data.ts';
import { expect, LOOKS, test, type Api } from './page.ts';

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

test('servers: nothing scrolls sideways on a phone', async ({ page, visual }) => {
  await visual.open(PATH, { theme: 'light', width: 390, api: answer(SERVERS) });
  await expect(page.getByText('1–20 of 24')).toBeVisible();
  // The table's own container would hide a wide row from the page.
  const tooWide = await page
    .locator('html, [data-slot="table-container"]')
    .evaluateAll((all) => all.map((e) => e.scrollWidth - e.clientWidth));
  expect(tooWide).toEqual([0, 0]);
});
