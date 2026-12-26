// Scenario 8: connecting a service through OAuth in the browser, and disconnecting it, with a
// provider on the gateway's own site: the stack's public address is gateway.compat.test and the
// provider is at idp.compat.test (both mapped to this machine by Chromium's resolver rules), so
// the SameSite=Strict session cookie comes back with the callback itself. A provider on another
// site is 08b-connect-cross-site.spec.ts.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  shellReady,
  leave,
  backDocument,
  reloadDocument,
  openPage,
  findService,
  watchReturns,
} from './fixtures.ts';

const c = strings.connections;
const t = strings.catalog;

test('Connect goes to the provider and back; the toast shows, the query string is gone, Disconnect undoes it', async ({
  page,
  guard,
}) => {
  // The answer to Connect is the provider's address and the page leaves for it at once: its body
  // is lost to that navigation by design (it is listed, and carries no secret).
  guard.allowLostBody(
    page,
    'POST',
    /^\/api\/connections\/[^/]+\/start$/,
    'the page navigates to the address the answer carries',
  );
  const stacks = await getStacks();
  const base = stacks.samesite.baseURL;
  expect(base).toMatch(/^http:\/\/gateway\.compat\.test:\d+$/);
  expect(stacks.samesite.providerURL).toMatch(/^http:\/\/idp\.compat\.test:\d+\/authorize$/);
  const server = await control.registerServer('samesite', 'oauth_user');
  const person = await newPerson('samesite', 'Connector', false);
  await signInWith(page, person.link);

  await openPage(page, strings.nav.tools);
  const row = await findService(page, server);
  await expect(row.getByText(t.states.missing)).toBeVisible();
  await expect(row.getByRole('button', { name: c.disconnectAria(server.name) })).toHaveCount(0);

  // The button explains first; "Continue" leaves for the provider, whose page asks for consent.
  const toProvider = async () => {
    await row.getByRole('button', { name: c.connectAria(server.name) }).click();
    const dialog = page.getByRole('dialog', { name: c.dialog.signInTitle(server.name) });
    await leave(page, () =>
      dialog.getByRole('button', { name: c.dialog.signIn(server.name) }).click(),
    );
    await page.waitForURL((u) => u.href.startsWith(`${stacks.samesite.providerURL}?`));
  };
  await toProvider();

  // Back without an answer: nothing is stuck, and the same way leads there again.
  await backDocument(page);
  await expect(page).toHaveURL(`${base}/catalog?q=${server.slug}`);
  await expect(row.getByText(t.states.missing)).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await toProvider();

  // Approving sends the person back to the gateway, on a navigation the provider's site started.
  const returns = watchReturns(page);
  await page.getByRole('link', { name: 'Approve' }).click();
  await expect(page.getByText(c.connected(server.name))).toBeVisible();
  await expect(page).toHaveURL(`${base}/catalog`); // the query string is cleared
  expect(returns).toEqual([`/connections?connected=${server.slug}`]);
  await expect(page.getByText(c.errorTitle)).toHaveCount(0);
  await findService(page, server);
  await expect(row.getByText(t.states.ready, { exact: true })).toBeVisible();
  await expect(row.getByRole('button', { name: t.signInAgainAria(server.name) })).toBeVisible();

  // A reload shows the same state from the server.
  await reloadDocument(page);
  await shellReady(page);
  await expect(row.getByText(t.states.ready, { exact: true })).toBeVisible();

  // Disconnect asks first, then returns to "Not connected".
  await row.getByRole('button', { name: c.disconnectAria(server.name) }).click();
  const confirm = page.getByRole('alertdialog');
  await expect(confirm.getByText(c.disconnectTitle(server.name))).toBeVisible();
  await confirm.getByRole('button', { name: strings.confirm.cancel }).click();
  await expect(row.getByText(t.states.ready, { exact: true })).toBeVisible();
  await row.getByRole('button', { name: c.disconnectAria(server.name) }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: c.disconnect }).click();
  await expect(page.getByText(c.disconnected(server.name))).toBeVisible();
  await expect(row.getByText(t.states.missing)).toBeVisible();
  await expect(row.getByRole('button', { name: c.connectAria(server.name) })).toBeVisible();
});
