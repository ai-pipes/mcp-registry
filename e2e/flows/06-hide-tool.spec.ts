// Scenario 6: the "Agents see it" switch, turned off, hides a tool for good: it survives a reload and
// disappears from a member's catalog (and comes back when switched on).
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
  reloadDocument,
  findService,
  openTools,
} from './fixtures.ts';

test('a hidden tool stays hidden after a reload and leaves the member catalog', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const server = await control.registerServer('plain', 'none', { tools: ['alpha', 'beta'] });
  const admin = await newPerson('plain', 'Tool Hider', true);
  const member = await newPerson('plain', 'Tool Seeker', false);
  await signInWith(page, admin.link);
  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);

  const memberSees = async (tool: string, count: number) => {
    await openDocument(memberPage, `${base}/catalog`);
    await shellReady(memberPage);
    await openTools(await findService(memberPage, server), count);
    return memberPage.getByText(`${server.slug}.${tool}`, { exact: true });
  };
  // Before: the member sees both.
  await expect(await memberSees('alpha', 2)).toBeVisible();
  await expect(await memberSees('beta', 2)).toBeVisible();

  await openDocument(page, `${base}/admin/servers/${server.slug}`);
  await shellReady(page);
  const beta = page.getByRole('switch', { name: strings.tools.seenAria('beta') });
  const alpha = page.getByRole('switch', { name: strings.tools.seenAria('alpha') });
  await expect(beta).toBeChecked();
  await beta.click();
  await expect(page.getByText(strings.tools.hiddenSaved)).toBeVisible();
  await expect(beta).not.toBeChecked();
  await expect(alpha).toBeChecked();

  // After a reload the switch is still off, for that tool only.
  await reloadDocument(page);
  await shellReady(page);
  await expect(
    page.getByRole('switch', { name: strings.tools.seenAria('beta') }),
  ).not.toBeChecked();
  await expect(page.getByRole('switch', { name: strings.tools.seenAria('alpha') })).toBeChecked();

  // The member's catalog lost the hidden tool and kept the other one.
  await expect(await memberSees('alpha', 1)).toBeVisible();
  await expect(await memberSees('beta', 1)).toHaveCount(0);
  // The admin's own tool list still shows it (that is where it is switched back on).
  await expect(page.getByRole('row', { name: /beta/ })).toBeVisible();

  // Switched on, it returns.
  await page.getByRole('switch', { name: strings.tools.seenAria('beta') }).click();
  await expect(page.getByRole('switch', { name: strings.tools.seenAria('beta') })).toBeChecked();
  await expect(await memberSees('beta', 2)).toBeVisible();
});
