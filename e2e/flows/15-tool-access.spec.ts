// Scenario 15: an administrator picks tools of a server and gives them to one person: the rule
// survives a reload, that person's catalog keeps the tools and another member's loses them.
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

const t = strings.tools;

test('a tool given to one person leaves the catalog of everyone else', async ({ page, guard }) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const server = await control.registerServer('plain', 'none', {
    tools: ['issue_list', 'issue_drop', 'repo_drop'],
  });
  const admin = await newPerson('plain', 'Rule Maker', true);
  const named = await newPerson('plain', 'Rule Named', false);
  const other = await newPerson('plain', 'Rule Other', false);
  await signInWith(page, admin.link);
  const namedPage = await guard.newPage();
  await signInWith(namedPage, named.link);
  const otherPage = await guard.newPage();
  await signInWith(otherPage, other.link);

  await openDocument(page, `${base}/admin/servers/${server.slug}`);
  await shellReady(page);
  await page.getByRole('searchbox', { name: t.search }).fill('drop');
  await page.getByRole('checkbox', { name: t.selectAll }).click();
  await expect(page.getByText(t.selected(2))).toBeVisible();
  await page.getByRole('button', { name: t.editAccess }).click();
  const dialog = page.getByRole('dialog', { name: t.accessTitle(2) });
  await dialog.getByRole('radio', { name: t.accessSome }).click();
  await dialog.getByRole('combobox', { name: strings.accessField.people }).fill('Rule Named');
  await page.getByRole('option', { name: /Rule Named/ }).click();
  // Picking closes the list; the dialog stays.
  await dialog.getByRole('button', { name: strings.common.save }).click();
  await expect(page.getByText(t.accessSaved)).toBeVisible();
  await expect(dialog).toBeHidden();

  await reloadDocument(page);
  await shellReady(page);
  await expect(page.getByRole('row', { name: /issue_drop/ })).toContainText(t.people(1));
  // The address keeps the search: the tool without a rule is there again once it is cleared.
  await expect(page.getByRole('searchbox', { name: t.search })).toHaveValue('drop');
  await expect(page.getByRole('row', { name: /issue_list/ })).toHaveCount(0);
  await page.getByRole('searchbox', { name: t.search }).fill('');
  await expect(page.getByRole('row', { name: /issue_list/ })).toContainText(t.accessInherit);

  const sees = async (person: typeof page, all: number, tool: string, times: number) => {
    await openDocument(person, `${base}/catalog`);
    await shellReady(person);
    await openTools(await findService(person, server), all);
    await expect(person.getByText(`${server.slug}.${tool}`, { exact: true })).toHaveCount(times);
  };
  await sees(namedPage, 3, 'issue_drop', 1);
  await sees(namedPage, 3, 'repo_drop', 1);
  await sees(otherPage, 1, 'issue_list', 1);
  await sees(otherPage, 1, 'issue_drop', 0);
  await sees(otherPage, 1, 'repo_drop', 0);
});
