// Scenario 19: Overview, the start page of Manage, and the line about the gateway on an
// administrator's Home. A server that does not answer and a token of a service account that expires
// soon are told there until they are dealt with; a member hears and asks nothing of either. On the
// stack of the identity provider, which has no other server: the numbers are exact.
import type { Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  callTool,
  control,
  getStacks,
  homeReady,
  leaveGuide,
  modeSwitch,
  newPerson,
  openDocument,
  openPage,
  signInWith,
  type Guard,
} from './fixtures.ts';

const o = strings.overview;
const p = o.problems;
const needs = strings.home.needs;
const t = strings.tokens;
const { nav } = strings;

const heading = (page: Page, name: string) =>
  expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
const problems = (page: Page) =>
  page.getByRole('region', { name: p.title, exact: true }).getByRole('listitem');

/**
 * The page has looked for every kind of problem. The server of the other test may be among them, if
 * that test has failed before it turned the server off.
 */
const problemsKnown = (page: Page) =>
  expect(
    page
      .getByRole('heading', { level: 1, name: o.headings.calm, exact: true })
      .or(page.getByRole('heading', { level: 1, name: o.headings.problems(1), exact: true })),
  ).toBeVisible();

/** Creates a token on a page that lists tokens, and returns it once its dialog is closed. */
async function createToken(page: Page, guard: Guard, path: RegExp, name: string, days?: number) {
  await page.getByRole('button', { name: t.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: t.name }).fill(name);
  if (days !== undefined) await dialog.getByLabel(t.days).fill(String(days));
  const answer = page.waitForResponse(
    (r) => r.request().method() === 'POST' && path.test(new URL(r.url()).pathname),
  );
  await dialog.getByRole('button', { name: t.submit }).click();
  const created = new URL((await answer).url()).pathname;
  return closeToken(page, guard, created, name);
}

/** Reads the token a dialog shows once, the answer of `POST path`, and closes the dialog. */
async function closeToken(page: Page, guard: Guard, path: string, name: string) {
  const dialog = page.getByRole('dialog');
  const token = await dialog.getByRole('textbox', { name: t.token, exact: true }).inputValue();
  guard.secret(token, `the token ${name}`, { page, method: 'POST', path });
  await expect(
    page.getByRole('row', { name: new RegExp(name), includeHidden: true }).first(),
  ).toBeVisible();
  await dialog.getByRole('button', { name: t.done }).click();
  await expect(dialog).toBeHidden();
  await guard.secretGone(page, token, `the token ${name}`);
  return token;
}

/** The requests of a page that only an administrator may make, from now on. */
function adminRequests(page: Page): string[] {
  const seen: string[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (/^\/api\/(servers|calls|users|audit|groups)(\/|$)/.test(pathname)) seen.push(pathname);
  });
  return seen;
}

test('a server that does not answer is on Overview with its calls, on the Home of an administrator, not of a member', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).oidc.baseURL;
  const broken = await control.registerServer('oidc', 'none', { tools: ['alpha'] });
  const healthy = await control.registerServer('oidc', 'none', { tools: ['alpha'] });
  const admin = await newPerson('oidc', 'Olga Overview', true);
  const asked = adminRequests(page);
  await signInWith(page, admin.link);

  // Manage opens Overview. Nothing is wrong yet.
  await modeSwitch(page).getByRole('button', { name: nav.modes.manage, exact: true }).click();
  await expect(page).toHaveURL(`${base}/admin`);
  await heading(page, o.headings.calm);
  await expect(problems(page)).toHaveCount(0);

  // The agent calls both servers; then one of them answers no more.
  await openDocument(page, `${base}/tokens`);
  const token = await createToken(page, guard, /^\/api\/tokens$/, 'overview-agent');
  const call = async (slug: string, times: number) => {
    if (times === 0) return;
    expect((await callTool(request, base, token, `${slug}.alpha`)).status()).toBe(200);
    await call(slug, times - 1);
  };
  await call(broken.slug, 1);
  await call(healthy.slug, 2);
  await control.stopUpstream(broken.slug);
  await call(broken.slug, 10);

  await openPage(page, nav.overview);
  await heading(page, o.headings.problems(1));
  await expect(problems(page)).toHaveCount(1);
  await expect(problems(page)).toContainText(p.calls(broken.name, 10, 11));
  await expect(problems(page)).toContainText(p.reasons['transport_error']!);

  // The way to the calls: those ten, not the one that worked and not those of the other server.
  await problems(page)
    .getByRole('link', { name: p.seeCallsAria(broken.name), exact: true })
    .click();
  await expect(page).toHaveURL(`${base}/admin/calls?server=${broken.slug}&outcome=transport_error`);
  const calls = page.getByRole('row').filter({ has: page.getByRole('cell') });
  await expect(calls).toHaveCount(10);
  const outcomes = strings.calls.outcome;
  await expect(
    calls
      .filter({ hasText: broken.slug })
      .filter({ hasText: outcomes['transport_error']! })
      .filter({ hasText: 'Olga Overview' }),
  ).toHaveCount(10);
  // Without the filter there are the other three.
  await openPage(page, nav.calls);
  await expect(calls).toHaveCount(13);
  await expect(calls.filter({ hasText: outcomes['ok']! })).toHaveCount(3);

  // Home says how many problems there are, and leads to them.
  await openPage(page, nav.home);
  await homeReady(page);
  const line = page
    .getByRole('region', { name: needs.title, exact: true })
    .getByRole('listitem')
    .filter({ hasText: o.headings.problems(1) });
  await expect(line).toContainText(needs.gatewayHint(1));
  await line.getByRole('link', { name: needs.openOverview }).click();
  await expect(page).toHaveURL(`${base}/admin`);
  await heading(page, o.headings.problems(1));

  // A member who has the same servers hears nothing of it, and their pages do not ask.
  const member = await newPerson('oidc', 'Milan Member', false);
  const memberPage = await guard.newPage();
  const askedByMember = adminRequests(memberPage);
  await signInWith(memberPage, member.link);
  await leaveGuide(memberPage);
  await expect(memberPage.getByText(needs.gatewayHint(1))).toHaveCount(0);
  await expect(memberPage.getByRole('link', { name: needs.openOverview })).toHaveCount(0);
  await openPage(memberPage, nav.tools);
  await heading(memberPage, strings.catalog.title);
  await openPage(memberPage, nav.home);
  await homeReady(memberPage);
  expect(askedByMember).toEqual([]);
  // The same watch does see what an administrator's page asks for.
  expect(asked).toEqual(
    expect.arrayContaining(['/api/servers', '/api/calls/failing', '/api/users/expiring-tokens']),
  );

  // Turned off, the server is no problem any more.
  await openDocument(page, `${base}/admin/servers/${broken.slug}`);
  await page.getByRole('button', { name: strings.servers.disable, exact: true }).click();
  await expect(page.getByRole('button', { name: strings.servers.enable })).toBeVisible();
  await openPage(page, nav.overview);
  await heading(page, o.headings.calm);
  await expect(problems(page)).toHaveCount(0);
});

test('a token of a service account that expires soon is on Overview until it is rotated', async ({
  page,
  guard,
}) => {
  const suffix = Math.random().toString(36).slice(2, 8);
  const bot = `Bot ${suffix}`;
  const name = `deploy-${suffix}`;
  const admin = await newPerson('oidc', 'Tomas Tokens', true);
  await signInWith(page, admin.link);

  const sa = strings.serviceAccounts;
  await openPage(page, nav.users);
  await page.getByRole('button', { name: sa.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(sa.name).fill(bot);
  await dialog.getByRole('button', { name: sa.submit }).click();
  await page.waitForURL(/\/admin\/service-accounts\/[0-9a-f-]+$/);
  const account = page.url();
  await expect(dialog).toBeHidden();
  // One that lasts gives no row.
  await createToken(page, guard, /^\/api\/users\/[0-9a-f-]+\/tokens$/, `lasting-${suffix}`);
  await openPage(page, nav.overview);
  await expect(page.getByRole('region', { name: o.changes.title })).toContainText(bot);
  await problemsKnown(page);
  await expect(problems(page).filter({ hasText: bot })).toHaveCount(0);

  await openDocument(page, account);
  await createToken(page, guard, /^\/api\/users\/[0-9a-f-]+\/tokens$/, name, 5);
  await openPage(page, nav.overview);
  const row = problems(page).filter({ hasText: bot });
  // Five days less the seconds since: four whole ones.
  await expect(row).toContainText(p.tokenExpires(name, bot, 4));
  await expect(row).toHaveCount(1);

  await row.getByRole('link', { name: p.openAccountAria(bot), exact: true }).click();
  await expect(page).toHaveURL(account);
  await page.getByRole('button', { name: t.rotateAria(name) }).click();
  const rotated = page.waitForResponse((r) => r.url().endsWith('/rotate'));
  await dialog.getByRole('button', { name: t.rotateSubmit }).click();
  await expect(dialog.getByText(t.shownOnce)).toBeVisible();
  await closeToken(page, guard, new URL((await rotated).url()).pathname, name);

  // The old one still works for a day, but the new one is there.
  await openPage(page, nav.overview);
  await problemsKnown(page);
  await expect(row).toHaveCount(0);
});
