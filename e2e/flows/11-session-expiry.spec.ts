// Scenario 11: a session that has expired (moved past the idle limit in the database) ends at the
// next action with the sign-in page, not with an error.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  openPage,
} from './fixtures.ts';

test('an expired session shows the sign-in page at the next action', async ({ page, guard }) => {
  const stacks = await getStacks();
  guard.excuseRefusal(
    401,
    /^\/api\/(catalog|connections)$/,
    'the two requests the next click makes on an expired session',
    page,
  );
  const base = stacks.plain.baseURL;
  const person = await newPerson('plain', 'Idle Person', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.agents);
  await expect(page.getByRole('heading', { level: 1, name: strings.tokens.title })).toBeVisible();

  // Control: another person's session is not touched by the expiry below.
  const other = await newPerson('plain', 'Active Person', false);
  const otherPage = await guard.newPage();
  await signInWith(otherPage, other.link);

  await control.expireSession('plain', person.sub);

  await openPage(page, strings.nav.tools);
  await expect(page.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
  // This stack has no identity provider: a link is the way back, and it leads to Home.
  await expect(page.getByText(strings.login.sessionEnded.link, { exact: true })).toBeVisible();
  await expect(page.getByText(strings.errors.unknown)).toHaveCount(0);
  await expect(page.getByText(strings.login.errorTitle)).toHaveCount(0);
  await expect(page).toHaveURL(`${base}/catalog`); // the same address

  await openPage(otherPage, strings.nav.agents);
  await expect(
    otherPage.getByRole('heading', { level: 1, name: strings.tokens.title }),
  ).toBeVisible();
  // Both answers are in once both lists say that they are empty (the flow ends right after).
  await expect(otherPage.getByText(strings.tokens.own.none)).toBeVisible();
  await expect(otherPage.getByText(strings.oauth.agents.none)).toBeVisible();
});
