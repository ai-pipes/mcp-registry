// Connecting through a provider on another site. The session cookie is SameSite=Strict, so the
// browser holds it back when the provider sends the person to the callback; the callback then
// answers with a page of the gateway that opens it once more, and that navigation carries the
// cookie. The ordinary setup here: gateway on localhost, provider on host.docker.internal.
import type { Locator, Page, Request } from '@playwright/test';
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  shellReady,
  signInWith,
  leave,
  backDocument,
  openDocument,
  openPage,
  findService,
  watchReturns,
} from './fixtures.ts';

const c = strings.connections;
const t = strings.catalog;
const CALLBACK = '/api/connections/callback';

/** Deviation connect-any-site: the reference (2.4.0) refuses at once. */
const anySite = process.env['E2E_CONNECT_ANY_SITE'] !== 'false';
const REFERENCE = 'the reference refuses a provider on another site (deviation connect-any-site)';

test('the reference brings the person back unauthenticated', async ({ page, guard }) => {
  test.skip(anySite, 'the image under test connects');
  allowNavigations(guard, page);
  const stack = await plainStack();
  const server = await control.registerServer('plain', 'oauth_user');
  const person = await newPerson('plain', 'Cross Site', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.tools);
  await signInThrough(page, server, stack.providerURL);
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.errors.unauthenticated)).toBeVisible();
  await expect(page).toHaveURL(`${stack.baseURL}/catalog`);
  expect(returns).toEqual(['/connections?error=unauthenticated']);
  await isNotConnected(page, server);
});

type Server = Parameters<typeof findService>[1];

interface Lossy {
  allowLostBody(page: Page, method: string, path: RegExp, why: string): void;
}

/** Both answers are left at once by design: they are listed, and carry no secret of the flow. */
function allowNavigations(guard: Lossy, page: Page) {
  guard.allowLostBody(
    page,
    'POST',
    /^\/api\/(users\/[^/]+\/)?connections\/[^/]+\/start$/,
    'the page navigates to the address the answer carries',
  );
  guard.allowLostBody(
    page,
    'GET',
    /^\/api\/connections\/callback$/,
    'the page opens the callback once more at once',
  );
}

const hasSession = (headers: Record<string, string> | undefined) =>
  headers?.['cookie']?.includes('mcp_session') === true;

/** The callback requests of a page, in order. */
function watchCallbacks(page: Page): Request[] {
  const seen: Request[] = [];
  page.on('request', (r) => {
    if (new URL(r.url()).pathname === CALLBACK) seen.push(r);
  });
  return seen;
}

/** The service in the table on the page of a service account. */
const rowOf = (page: Page, name: string) =>
  page
    .getByRole('region', { name: strings.serviceAccounts.connections })
    .getByRole('row', { name: new RegExp(name) });

async function plainStack() {
  const { plain } = await getStacks();
  expect(plain.baseURL).toMatch(/^http:\/\/localhost:\d+$/);
  expect(plain.providerURL).toMatch(/^http:\/\/host\.docker\.internal:\d+\/authorize$/);
  return plain;
}

/** Presses the button that leaves the page shown and waits for the provider's page. */
async function toProvider(page: Page, button: Locator, providerURL: string | undefined) {
  await leave(page, () => button.click());
  await page.waitForURL((u) => u.href.startsWith(`${providerURL}?`));
}

/** The same from the Tools page: Connect, then "Continue" in the dialog. */
async function signInThrough(page: Page, server: Server, providerURL: string | undefined) {
  const row = await findService(page, server);
  await row.getByRole('button', { name: c.connectAria(server.name) }).click();
  const dialog = page.getByRole('dialog', { name: c.dialog.signInTitle(server.name) });
  const go = dialog.getByRole('button', { name: c.dialog.signIn(server.name) });
  await toProvider(page, go, providerURL);
}

const isConnected = async (page: Page, server: Server) =>
  expect(
    (await findService(page, server)).getByText(t.states.ready, { exact: true }),
  ).toBeVisible();
const isNotConnected = async (page: Page, server: Server) =>
  expect((await findService(page, server)).getByText(t.states.missing)).toBeVisible();

/** The addresses of this site in the tab's history. */
const historyOf = (page: Page) =>
  page.evaluate(() => window.navigation.entries().map((e) => e.url ?? ''));

test('a provider on another site connects, and the code stays neither in the history nor in a Referer', async ({
  page,
  guard,
}) => {
  test.skip(!anySite, REFERENCE);
  allowNavigations(guard, page);
  const stack = await plainStack();
  const server = await control.registerServer('plain', 'oauth_user');
  const person = await newPerson('plain', 'Cross Site', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.tools);
  const callbacks = watchCallbacks(page);
  await signInThrough(page, server, stack.providerURL);
  const providerPage = page.url();
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Approve' }).click();

  await expect(page.getByText(c.connected(server.name))).toBeVisible();
  await expect(page).toHaveURL(`${stack.baseURL}/catalog`);
  expect(returns).toEqual([`/connections?connected=${server.slug}`]);
  await isConnected(page, server);

  // The cookie did not come with the provider's navigation and came with the gateway's own.
  expect(callbacks).toHaveLength(2);
  const [first, second] = await Promise.all(callbacks.map((r) => r.allHeaders()));
  // As booleans: a failure must not print the cookies.
  expect(hasSession(first), 'the first request carries the session').toBe(false);
  expect(hasSession(second), 'the second request carries the session').toBe(true);
  expect(second?.['referer']).toBeUndefined();
  expect(new URL(callbacks[1]!.url()).searchParams.get('resumed')).toBe('1');
  const session = (await page.context().cookies()).find((k) => k.name.endsWith('mcp_session'));
  expect(session?.sameSite).toBe('Strict');

  // Neither pass is left in the history: Back is the provider's page.
  const passes = (await historyOf(page)).filter((url) => url.includes(CALLBACK));
  expect(passes.length, 'callbacks in the history').toBe(0);
  await backDocument(page);
  expect(page.url()).toBe(providerPage);
});

test('a refusal at the provider is told as one', async ({ page, guard }) => {
  test.skip(!anySite, REFERENCE);
  allowNavigations(guard, page);
  const stack = await plainStack();
  const server = await control.registerServer('plain', 'oauth_user');
  const person = await newPerson('plain', 'Refuser', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.tools);
  await signInThrough(page, server, stack.providerURL);
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Deny' }).click();

  await expect(page.getByText(c.errors.denied)).toBeVisible();
  await expect(page).toHaveURL(`${stack.baseURL}/catalog`);
  expect(returns).toEqual(['/connections?error=denied']);
  await isNotConnected(page, server);
});

test('two tabs connect two servers, finished in the other order', async ({ page, guard }) => {
  test.skip(!anySite, REFERENCE);
  const stack = await plainStack();
  const one = await control.registerServer('plain', 'oauth_user');
  const two = await control.registerServer('plain', 'oauth_user');
  const person = await newPerson('plain', 'Two Tabs', false);
  await signInWith(page, person.link);
  const other = await guard.newTab(page);
  await Promise.all(
    [page, other].map(async (p) => {
      allowNavigations(guard, p);
      await openDocument(p, `${stack.baseURL}/connections`);
      await shellReady(p);
    }),
  );
  await signInThrough(page, one, stack.providerURL);
  await signInThrough(other, two, stack.providerURL);
  await other.getByRole('link', { name: 'Approve' }).click();
  await expect(other.getByText(c.connected(two.name))).toBeVisible();
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(one.name))).toBeVisible();
  await isConnected(page, one);
  await isConnected(page, two);
});

test('signed out in the meantime: the sign-in page, after one more try, and nothing connected', async ({
  page,
  guard,
}) => {
  test.skip(!anySite, REFERENCE);
  allowNavigations(guard, page);
  const stack = await plainStack();
  const server = await control.registerServer('plain', 'oauth_user');
  const person = await newPerson('plain', 'Signed Out', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.tools);
  await signInThrough(page, server, stack.providerURL);
  const callbacks = watchCallbacks(page);
  await page.context().clearCookies();
  guard.excuseRefusal(401, /^\/api\/auth\/me$/, 'nobody is signed in any more', page);
  await page.getByRole('link', { name: 'Approve' }).click();

  await page.waitForURL((u) => u.origin === stack.baseURL && u.pathname === '/connections');
  await expect(page.getByRole('heading', { name: strings.login.title })).toBeVisible();
  expect(callbacks).toHaveLength(2);
  expect(page.url().includes('code='), 'the address has the code').toBe(false);
  expect(page.url().includes('state='), 'the address has the state').toBe(false);

  await signInWith(page, await control.loginLink('plain', person.sub));
  await openPage(page, strings.nav.tools);
  await isNotConnected(page, server);
});

test('an admin connects a service account through a provider on another site', async ({
  page,
  guard,
}) => {
  test.skip(!anySite, REFERENCE);
  allowNavigations(guard, page);
  const stack = await plainStack();
  const server = await control.registerServer('plain', 'oauth_user');
  const admin = await newPerson('plain', 'Bot Keeper', true);
  await signInWith(page, admin.link);
  const sa = strings.serviceAccounts;
  await openDocument(page, `${stack.baseURL}/admin/service-accounts`);
  await shellReady(page);
  await page.getByRole('button', { name: sa.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(sa.name).fill(`Bot ${server.name}`);
  await dialog.getByRole('button', { name: sa.submit }).click();
  await page.waitForURL(/\/admin\/service-accounts\/[0-9a-f-]+$/);
  const account = page.url();

  const connect = rowOf(page, server.name).getByRole('button', {
    name: c.connectAria(server.name),
  });
  await toProvider(page, connect, stack.providerURL);
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(server.name))).toBeVisible();
  await expect(page).toHaveURL(account);
  await expect(rowOf(page, server.name).getByText(c.status.ready, { exact: true })).toBeVisible();
  // The account is the one connected, not the admin.
  await openPage(page, strings.nav.tools);
  await isNotConnected(page, server);
});
