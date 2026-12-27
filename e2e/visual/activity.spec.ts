import type { Page } from '@playwright/test';
import {
  CALLS,
  CALLS_THAT_FAILED,
  CHANGE_RECORDS,
  FIRST_PAGE_OF_CALLS,
  HARD_CALLS,
  HARD_RECORDS,
  LAST_PAGE_OF_CALLS,
  LOG_USERS,
  RECORDS,
  SERVERS,
} from '../../apps/web/visual/data.ts';
import {
  broken,
  expect,
  expectNoOverflow,
  LOOKS,
  send,
  silent,
  test,
  type Api,
  type THEMES,
} from './page.ts';

// The logs of Activity: /admin/calls and /admin/audit.
const CALL_LOG = '/admin/calls';
const AUDIT = '/admin/audit';

const names: Api = { 'GET /api/users': send(LOG_USERS), 'GET /api/servers': send(SERVERS) };
const callLog = (answer: Api[string]): Api => ({ ...names, 'GET /api/calls': answer });
const audit = (answer: Api[string]): Api => ({ ...names, 'GET /api/audit': answer });

/** The rows are there, with the names of the people and the servers. */
const shown = async (page: Page, rows: number, name: string) => {
  await expect(page.getByText(`${rows} records`, { exact: true })).toBeVisible();
  await expect(page.getByRole('cell').filter({ hasText: name }).first()).toBeVisible();
};

for (const { theme, width, look } of LOOKS) {
  test(`call log, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(CALL_LOG, { theme, width, api: callLog(send(CALLS)) });
    await shown(page, 18, 'Anna Petrova');
    await expect(page.getByRole('cell', { name: 'Kubernetes', exact: true })).toBeVisible();
    await visual.expectPicture(`calls-${look}`, { fullPage: true });
  });

  test(`audit, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(AUDIT, { theme, width, api: audit(send(RECORDS)) });
    await shown(page, 15, 'Anna Petrova');
    await expect(page.getByText('delete_issue (Jira)')).toBeVisible();
    await visual.expectPicture(`audit-${look}`, { fullPage: true });
  });

  test(`a record of the audit log, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(AUDIT, { theme, width, api: audit(send(RECORDS)) });
    await shown(page, 15, 'Anna Petrova');
    await page.getByRole('button', { name: 'Changed who can use a tool' }).click();
    const record = page.getByRole('dialog', { name: 'Changed who can use a tool' });
    await expect(record.getByText('tool.access', { exact: true })).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`audit-record-${look}`);
  });
}

test('call log: what "See calls" of a failing server opens', async ({ page, visual }) => {
  await visual.open(`${CALL_LOG}?server=data-warehouse&outcome=failed&time=24h`, {
    theme: 'light',
    width: 1280,
    api: callLog(send(CALLS_THAT_FAILED)),
  });
  await shown(page, 18, 'Data warehouse');
  await visual.expectPicture('calls-did-not-work-light-1280', { fullPage: true });
});

test('audit: what "All changes" of Overview opens', async ({ page, visual }) => {
  await visual.open(`${AUDIT}?action=changes`, {
    theme: 'light',
    width: 1280,
    api: audit(send(CHANGE_RECORDS)),
  });
  await shown(page, CHANGE_RECORDS.length, 'Anna Petrova');
  await visual.expectPicture('audit-changes-light-1280', { fullPage: true });
});

const wrongDate = async (page: Page) => {
  const to = page.getByLabel('To', { exact: true });
  await to.fill('2026-12-24T08:00');
  await to.blur();
  await expect(page.getByText('Must not be before From')).toBeVisible();
};
for (const { theme, width } of [
  { theme: 'light', width: 1280 },
  { theme: 'dark', width: 390 },
] satisfies { theme: (typeof THEMES)[number]; width: number }[]) {
  test(`call log: an end before the start, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(`${CALL_LOG}?from=2026-12-25T08:00:00Z`, {
      theme,
      width,
      api: callLog(send(CALLS.slice(0, 15))),
    });
    await shown(page, 15, 'Anna Petrova');
    await wrongDate(page);
    await visual.expectPicture(`calls-wrong-date-${theme}-${width}`);
  });

  test(`audit: the choices of What, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(AUDIT, { theme, width, api: audit(send(RECORDS)) });
    await shown(page, 15, 'Anna Petrova');
    await page.getByRole('combobox', { name: 'What' }).click();
    await expect(page.getByRole('option', { name: 'All changes' })).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`audit-what-${theme}-${width}`);
  });
}

test('audit: What is searched by its words', async ({ page, visual }) => {
  await visual.open(AUDIT, { theme: 'light', width: 1280, api: audit(send(RECORDS)) });
  await shown(page, 15, 'Anna Petrova');
  await page.getByRole('combobox', { name: 'What' }).click();
  await page.getByRole('combobox', { name: 'Search' }).fill('token');
  await expect(page.getByRole('option', { name: 'Renewed a token' })).toBeVisible();
  await expect(page.getByRole('option', { name: 'All changes' })).toHaveCount(0);
  await page.mouse.move(0, 0);
  await visual.expectPicture('audit-what-search-light-1280');
});

test('call log, the second page', async ({ page, visual }) => {
  const api = callLog((route) => {
    const older = new URL(route.request().url()).searchParams.has('before');
    return send(older ? LAST_PAGE_OF_CALLS : FIRST_PAGE_OF_CALLS)(route);
  });
  await visual.open(CALL_LOG, { theme: 'light', width: 1280, api });
  await expect(page.getByText('Page 1', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Older' }).click();
  await expect(page.getByText('Page 2', { exact: true })).toBeVisible();
  await expect(page.getByRole('row')).toHaveCount(LAST_PAGE_OF_CALLS.length + 1);
  await page.mouse.move(0, 0);
  await visual.expectPicture('calls-page-2-light-1280', { fullPage: true });
});

test('call log: what is hard to fit', async ({ page, visual }) => {
  await visual.open(CALL_LOG, { theme: 'light', width: 1280, api: callLog(send(HARD_CALLS)) });
  await shown(page, 5, 'Someone who was removed');
  await visual.expectPicture('calls-hard-light-1280', { fullPage: true });
});

test('audit: what is hard to fit', async ({ page, visual }) => {
  await visual.open(AUDIT, { theme: 'light', width: 1280, api: audit(send(HARD_RECORDS)) });
  await shown(page, 4, 'Someone who was removed');
  await visual.expectPicture('audit-hard-light-1280', { fullPage: true });
});

for (const { log, path, api } of [
  { log: 'calls', path: CALL_LOG, api: callLog },
  { log: 'audit', path: AUDIT, api: audit },
]) {
  for (const { name, search = '', answer, shows } of [
    { name: 'loading', answer: silent, shows: 'Loading…' },
    { name: 'error', answer: broken, shows: 'Try again' },
    { name: 'empty', answer: send([]), shows: log === 'calls' ? 'No calls yet' : 'No records yet' },
    { name: 'nothing', search: '?time=24h', answer: send([]), shows: 'Nothing found' },
  ]) {
    test(`${log}, ${name}`, async ({ page, visual }) => {
      await visual.open(path + search, { theme: 'light', width: 1280, api: api(answer) });
      await expect(page.getByText(shows, { exact: true })).toBeVisible();
      await visual.expectPicture(`${log}-${name}-light-1280`, { fullPage: true });
    });
  }
}

for (const { log, path, api, rows } of [
  { log: 'call log', path: CALL_LOG, api: callLog(send(HARD_CALLS)), rows: 5 },
  { log: 'audit', path: AUDIT, api: audit(send(HARD_RECORDS)), rows: 4 },
]) {
  test(`${log}: nothing scrolls sideways`, async ({ page, visual }) => {
    await visual.open(path, { theme: 'light', width: 900, api });
    await shown(page, rows, 'Someone who was removed');
    // The page, the table and its cells.
    await expectNoOverflow(page, 'html, [data-slot="table-container"], [data-slot="table-cell"]');
  });
}

// The error comes when the field is left, so on a press: what is pressed must not go from under it.
for (const width of [1280, 390]) {
  test(`call log, ${width}px: a wrong date moves nothing, and one press clears it`, async ({
    page,
    visual,
  }) => {
    await visual.open(`${CALL_LOG}?from=2026-12-25T08:00:00Z`, {
      theme: 'light',
      width,
      api: callLog(send(CALLS)),
    });
    await shown(page, 18, 'Anna Petrova');
    const row = page.getByRole('row').filter({ hasText: 'list_merge_requests' });
    const to = page.getByLabel('To', { exact: true });
    await to.fill('2026-12-24T08:00');
    await page.getByRole('button', { name: 'Clear' }).hover();
    const before = await row.boundingBox();

    await page.mouse.down();
    await expect(page.getByText('Must not be before From')).toBeVisible();
    expect(await row.boundingBox()).toEqual(before);
    await page.mouse.up();
    await expect(to).toHaveCount(0);
    await expect(page).toHaveURL((url) => url.pathname === CALL_LOG && url.search === '');
  });
}
