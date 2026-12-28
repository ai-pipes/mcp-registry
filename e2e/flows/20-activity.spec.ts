// Scenario 20: the logs of Activity. An administrator finds a call of a service account by its name
// and the time, a record with its code and request ID, and the refused sign-in of somebody else.
import type { Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  callTool,
  control,
  createToken,
  getStacks,
  leave,
  newPerson,
  openDocument,
  openPage,
  signInWith,
} from './fixtures.ts';

const { nav, audit, calls, log, login, serviceAccounts: sa } = strings;

const rows = (page: Page) => page.getByRole('row').filter({ has: page.getByRole('cell') });

/** One of the filters above a log that have a search. */
async function choose(page: Page, filter: string, search: string, choice: string) {
  await page.getByRole('combobox', { name: filter, exact: true }).click();
  await page.getByRole('combobox', { name: log.search }).fill(search);
  await page.getByRole('option', { name: choice, exact: true }).click();
}

/** What a field for a date and a time takes: the minute it was so many minutes ago, here. */
function minutesAgo(minutes: number): string {
  const at = new Date(Date.now() - minutes * 60_000);
  return new Date(at.getTime() - at.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

test('an administrator finds a call of a service account by its name and the time', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).oidc.baseURL;
  const server = await control.registerServer('oidc', 'none', { tools: ['alpha', 'beta'] });
  const admin = await newPerson('oidc', 'Lena Logs', true);
  await signInWith(page, admin.link);

  const bot = `Bot ${Math.random().toString(36).slice(2, 8)}`;
  await openPage(page, nav.serviceAccounts);
  await page.getByRole('button', { name: sa.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(sa.name).fill(bot);
  await dialog.getByRole('button', { name: sa.submit }).click();
  await page.waitForURL(/\/admin\/service-accounts\/[0-9a-f-]+$/);
  await expect(dialog).toBeHidden();
  const ofBot = await createToken(page, guard, /^\/api\/users\/[0-9a-f-]+\/tokens$/, 'nightly');
  await openDocument(page, `${base}/tokens`);
  const own = await createToken(page, guard, /^\/api\/tokens$/, 'laptop');
  expect((await callTool(request, base, ofBot, `${server.slug}.alpha`)).status()).toBe(200);
  expect((await callTool(request, base, own, `${server.slug}.beta`)).status()).toBe(200);

  await openPage(page, nav.calls);
  const ofServer = rows(page).filter({ hasText: server.name });
  await expect(ofServer).toHaveCount(2);
  await choose(page, calls.columns.who, bot, bot);
  await expect(rows(page)).toHaveCount(1);
  await expect(ofServer.getByRole('cell', { name: bot, exact: true })).toBeVisible();
  await expect(ofServer.getByRole('cell', { name: 'alpha', exact: true })).toBeVisible();
  await expect(ofServer.getByText(calls.outcome['ok']!)).toBeVisible();

  // It is of the last hour: not of the time to come, and not of the time before.
  await page.getByRole('combobox', { name: log.time, exact: true }).click();
  await page.getByRole('option', { name: log.chooseDates }).click();
  const from = page.getByLabel(log.from, { exact: true });
  await from.fill(minutesAgo(-60));
  await from.press('Enter');
  await expect(page.getByText(log.nothingFound)).toBeVisible();
  await from.fill(minutesAgo(60));
  await from.press('Enter');
  await expect(rows(page)).toHaveCount(1);
  await from.fill(minutesAgo(180));
  await from.press('Enter');
  const to = page.getByLabel(log.to, { exact: true });
  await to.fill(minutesAgo(60));
  await to.press('Enter');
  await expect(page).toHaveURL(/[?&]to=/);
  await expect(page.getByText(log.nothingFound)).toBeVisible();
  await page.getByRole('button', { name: log.clearFilters }).click();
  await expect(page).toHaveURL(`${base}/admin/calls`);
  await expect(ofServer).toHaveCount(2);
});

test('an administrator opens a record, and finds the refused sign-in of somebody else', async ({
  page,
  guard,
}) => {
  const base = (await getStacks()).oidc.baseURL;
  const server = await control.registerServer('oidc', 'none', { tools: ['alpha'] });
  const sub = `stranger-${Math.random().toString(36).slice(2, 8)}`;
  await control.nextLogin({
    sub,
    name: 'Stranger',
    email: 'stranger@example.test',
    groups: ['strangers'],
  });
  const strange = await guard.newPage();
  await openDocument(strange, `${base}/catalog`);
  await leave(strange, () => strange.getByRole('link', { name: login.submit }).click());
  await expect(strange.getByText(login.errors['not_allowed']!)).toBeVisible();

  const admin = await newPerson('oidc', 'Rita Records', true);
  await signInWith(page, admin.link);
  await openPage(page, nav.audit);
  const record = page.getByRole('dialog');
  const added = audit.actions['server.create'];
  await rows(page).filter({ hasText: server.name }).getByRole('button', { name: added }).click();
  await expect(record.getByRole('heading', { name: added })).toBeVisible();
  await expect(record.getByText('server.create', { exact: true })).toBeVisible();
  await expect(record.getByText(server.slug, { exact: true })).toBeVisible();
  await expect(record.getByText(/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(record).toBeHidden();

  // Among the sign-ins the newest that was refused: nobody the gateway knows, but the record says who.
  await choose(page, audit.columns.what, audit.groups.signIns, audit.groups.signIns);
  await expect(page).toHaveURL(`${base}/admin/audit?action=signIns`);
  const refused = rows(page).filter({ hasText: audit.actions['auth.login_failed'] }).first();
  await expect(refused.getByRole('cell', { name: audit.unknownActor })).toBeVisible();
  // The records are there, and the server that was added a moment ago is not among them.
  await expect(rows(page).filter({ hasText: server.name })).toHaveCount(0);
  await refused.getByRole('button', { name: audit.actions['auth.login_failed'] }).click();
  await expect(record.getByText('auth.login_failed', { exact: true })).toBeVisible();
  await expect(record.getByRole('group', { name: audit.record.details })).toContainText(sub);
});
