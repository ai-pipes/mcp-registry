// Scenario 18: a sign-in at the service's own page that begins on Home ends there, also when it is
// refused: in the guide at its second step, and on the ordinary Home. From Tools it is 08-connect.
import type { Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  homeReady,
  leave,
  leaveGuide,
  newPerson,
  openDocument,
  shellReady,
  signInWith,
  watchReturns,
  type Guard,
} from './fixtures.ts';

const h = strings.home;
const g = h.guide;
const c = strings.connections;
const { settings } = strings.servers.page;
const { signInAgainAria, states } = strings.catalog;

const allowStart = (guard: Guard, page: Page) =>
  guard.allowLostBody(
    page,
    'POST',
    /^\/api\/connections\/[^/]+\/start$/,
    'the page navigates to the address the answer carries',
  );

/** Presses the button of a service and goes on to the page of its provider. */
async function toProvider(page: Page, button: string, name: string, title: string) {
  const { samesite } = await getStacks();
  await page.getByRole('button', { name: button }).click();
  const dialog = page.getByRole('dialog', { name: title });
  await leave(page, () => dialog.getByRole('button', { name: c.dialog.signIn(name) }).click());
  await page.waitForURL((u) => u.href.startsWith(`${samesite.providerURL}?`));
}

/** The guide lists six services, by their slugs. */
const newService = () =>
  control.registerServer('samesite', 'oauth_user', {
    slug: `a-return-${Math.random().toString(36).slice(2, 8)}`,
  });

test('a sign-in from the guide comes back to its second step, refused or not', async ({
  page,
  guard,
}) => {
  allowStart(guard, page);
  const base = (await getStacks()).samesite.baseURL;
  const { slug, name } = await newService();
  const person = await newPerson('samesite', 'Gina Guide', false);
  await signInWith(page, person.link);
  const guide = page.getByRole('region', { name: g.title, exact: true });
  const services = guide.getByRole('button', { name: new RegExp(`^\\d?${g.services.title}`) });
  await services.click();
  const connect = () => toProvider(page, c.connectAria(name), name, c.dialog.signInTitle(name));

  await connect();
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Deny' }).click();
  await expect(page.getByRole('alert')).toContainText(c.errors.denied);
  await expect(page).toHaveURL(`${base}/`); // the query string is cleared
  await expect(services).toHaveAttribute('aria-expanded', 'true');

  await connect();
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(name))).toBeVisible();
  await expect(page).toHaveURL(`${base}/`);
  expect(returns).toEqual(['/connections?error=denied', `/connections?connected=${slug}`]);
  await expect(services).toHaveAttribute('aria-expanded', 'true');
  const row = guide
    .getByRole('list', { name: g.services.title })
    .getByRole('listitem')
    .filter({ hasText: name });
  await expect(row.getByText(states.ready, { exact: true })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('"Sign in again" on Home comes back to Home', async ({ page, guard }) => {
  allowStart(guard, page);
  const base = (await getStacks()).samesite.baseURL;
  const { slug, name } = await newService();
  const person = await newPerson('samesite', 'Hugo Home', false);
  await signInWith(page, person.link);
  const guide = page.getByRole('region', { name: g.title, exact: true });
  await guide.getByRole('button', { name: new RegExp(`^\\d?${g.services.title}`) }).click();
  await toProvider(page, c.connectAria(name), name, c.dialog.signInTitle(name));
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(name))).toBeVisible();
  await leaveGuide(page);

  // An administrator changes where people sign in to the service: every sign-in there is over.
  const admin = await newPerson('samesite', 'Ada Admin', true);
  const adminPage = await guard.newPage();
  await signInWith(adminPage, admin.link);
  await openDocument(adminPage, `${base}/admin/servers/${slug}?tab=settings`);
  await shellReady(adminPage);
  const authorizeUrl = adminPage.getByLabel(strings.form.authorizeUrl, { exact: true });
  await authorizeUrl.fill(`${await authorizeUrl.inputValue()}?changed=1`);
  await adminPage.getByRole('button', { name: settings.save }).click();
  await expect(adminPage.getByText(settings.saved)).toBeVisible();

  await openDocument(page, `${base}/`);
  await homeReady(page);
  const needs = page.getByRole('region', { name: h.needs.title });
  const again = () =>
    toProvider(page, signInAgainAria(name), name, c.dialog.signInAgainTitle(name));
  await expect(needs.getByRole('button', { name: signInAgainAria(name) })).toBeVisible();
  await again();
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Deny' }).click();
  await expect(page.getByRole('alert')).toContainText(c.errors.denied);
  await expect(page).toHaveURL(`${base}/`);
  await again();
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(name))).toBeVisible();
  await expect(page).toHaveURL(`${base}/`);
  expect(returns).toEqual(['/connections?error=denied', `/connections?connected=${slug}`]);
  await expect(page.getByRole('heading', { level: 1, name: h.headings.noAgentYet })).toBeVisible();
  await expect(page.getByRole('button', { name: signInAgainAria(name) })).toHaveCount(0);
});
