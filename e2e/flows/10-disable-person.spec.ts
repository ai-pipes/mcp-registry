// Scenario 10: an admin disables a person; that person's open tab shows the sign-in page at its
// next action, and they cannot come back with a new link.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  shellReady,
  openDocument,
  openPage,
} from './fixtures.ts';

test('disabling a person ends the session of their open tab at its next action', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  guard.excuseRefusal(
    401,
    /^\/api\/(catalog|connections)$/,
    "the two requests the disabled person's next click makes",
    page,
  );
  const base = stacks.plain.baseURL;
  const victim = await newPerson(
    'plain',
    `Soon Disabled ${Math.random().toString(36).slice(2, 7)}`,
    false,
  );
  const admin = await newPerson('plain', 'Disabling Admin', true);
  await signInWith(page, victim.link);
  await openPage(page, strings.nav.agents);
  await expect(page.getByRole('heading', { level: 1, name: strings.tokens.title })).toBeVisible();

  // Control: before the disabling, the next action works.
  await openPage(page, strings.nav.tools);
  await expect(page.getByRole('heading', { level: 1, name: strings.catalog.title })).toBeVisible();
  await openPage(page, strings.nav.agents);
  await expect(page.getByRole('heading', { level: 1, name: strings.tokens.title })).toBeVisible();

  // The admin disables them in the UI.
  const adminPage = await guard.newPage();
  await signInWith(adminPage, admin.link);
  await openDocument(adminPage, `${base}/admin/users`);
  await shellReady(adminPage);
  const { turnOff, states } = strings.users;
  await adminPage.getByRole('link', { name: victim.name }).click();
  await expect(adminPage.getByRole('heading', { level: 1, name: victim.name })).toBeVisible();
  await adminPage.getByRole('button', { name: turnOff.off }).click();
  await adminPage.getByRole('alertdialog').getByRole('button', { name: turnOff.off }).click();
  await expect(adminPage.getByText(turnOff.offToast)).toBeVisible();
  await expect(adminPage.getByRole('button', { name: turnOff.on })).toBeVisible();
  await openPage(adminPage, strings.nav.users);
  const row = adminPage.getByRole('row', { name: new RegExp(victim.name) });
  await expect(row.getByText(states.off, { exact: true })).toBeVisible();

  // The open tab: the next action leads to the sign-in page.
  await openPage(page, strings.nav.tools);
  await expect(page.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
  await expect(page.getByRole('banner')).toHaveCount(0);

  // No way back with a new link, and the admin carries on.
  await expect(control.loginLink('plain', victim.sub)).rejects.toThrow(/login-link/);
  await openPage(adminPage, strings.nav.tools);
  await expect(
    adminPage.getByRole('heading', { level: 1, name: strings.catalog.title }),
  ).toBeVisible();
});
