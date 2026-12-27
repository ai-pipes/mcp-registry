// Scenario 1: the first start without OIDC and signing in with the link from the log.
// The person it signs in is the admin with sub `local-admin`; the UI shows its name, which the
// server gives as "Admin" (the sub is not displayed anywhere).
// Precondition: this stack's first-start link is fresh and unused, so no earlier flow may sign the
// first admin in (none does: the other flows make their own people), and this flow must run once
// per stack. If the link is already spent the flow says so instead of failing somewhere obscure.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  openDocument,
  openPage,
  openAccount,
  homeReady,
  closeAccount,
} from './fixtures.ts';

test('the first-start link opens a confirmation, sends nothing until the click, and signs the first admin in', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const link = await control.firstStartLink('plain');
  guard.secret(link.split('#link=')[1] ?? '', 'the first-start link code');
  expect(link.startsWith(`${base}/login#link=ll_`)).toBe(true);

  const sent: string[] = [];
  page.on('request', (r) => {
    if (new URL(r.url()).pathname === '/api/auth/link') sent.push(r.method());
  });

  // Opening the link only asks. The code is gone from the address bar before anything is sent.
  await openDocument(page, link);
  await expect(
    page.getByRole('heading', { level: 1, name: strings.login.linkTitle }),
  ).toBeVisible();
  // As booleans: a failure must not print the code.
  await expect
    .poll(() => page.url() === `${base}/login`, 'the address is the one of the login page alone')
    .toBe(true);
  const hash = await page.evaluate(() => window.location.hash);
  expect(hash === '', 'the address has no hash').toBe(true);
  expect(sent).toEqual([]);

  // Negative control: declining sends nothing either and leaves the visitor signed out.
  await page.getByRole('button', { name: strings.login.linkCancel }).click();
  await expect(page.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
  // The sign-in page asks which methods exist; without OIDC it then shows the link instructions.
  await expect(page.getByText(strings.login.localHint)).toBeVisible();
  expect(sent).toEqual([]);

  // The same link, opened again, still works: declining did not spend it.
  await openDocument(page, link);
  await expect(
    page.getByRole('heading', { level: 1, name: strings.login.linkTitle }),
  ).toBeVisible();
  expect(sent).toEqual([]);
  guard.excuseRefusal(
    401,
    /^\/api\/auth\/link$/,
    'a link that was already used (reported below)',
    page,
  );
  await page.getByRole('button', { name: strings.login.switchConfirm }).click();

  // Signed in: the shell names the person and the role.
  const home = page.getByRole('group', { name: strings.home.title, exact: true });
  const spent = page.getByText(strings.login.errors['invalid_link']!);
  await home.or(spent).waitFor();
  if (await spent.isVisible()) {
    throw new Error(
      'the first-start link was already used or has expired: this flow needs the fresh link of a stack whose first admin has not signed in yet',
    );
  }
  await homeReady(page);
  await expect(page).toHaveURL(`${base}/`);
  expect(sent).toEqual(['POST']);
  const account = await openAccount(page);
  await expect(account.getByText('Admin', { exact: true })).toBeVisible();
  await expect(account.getByText(strings.nav.roleAdmin, { exact: true })).toBeVisible();
  await closeAccount(page);
  await openPage(page, strings.nav.servers);
  await expect(page.getByRole('heading', { level: 1, name: strings.servers.title })).toBeVisible();

  // Negative control: a link is good once. The same link in another browser is refused, with the
  // text of the sign-in page, and signs nobody in.
  const page2 = await guard.newPage();
  guard.excuseRefusal(
    401,
    /^\/api\/auth\/link$/,
    'the refused second use of a one-time link',
    page2,
  );
  await openDocument(page2, link);
  await expect(
    page2.getByRole('heading', { level: 1, name: strings.login.linkTitle }),
  ).toBeVisible();
  await page2.getByRole('button', { name: strings.login.switchConfirm }).click();
  await expect(page2.getByText(strings.login.errors['invalid_link']!)).toBeVisible();
  await expect(page2.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
});
