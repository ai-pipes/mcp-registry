// Scenario 13: an admin makes a local group, adds a member to it and opens a server to that group
// alone; the member sees the server in the catalog, another member does not, until the admin names
// that person in the server's access. With the group deleted, its member loses the server.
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
  openPage,
} from './fixtures.ts';
import type { Page } from '@playwright/test';

const f = strings.form;
const a = strings.accessField;
const access = strings.servers.page.access;
const g = strings.groups;

/** Whether `who`'s catalog lists the server, read after narrowing it to the slug. */
async function catalogShows(who: Page, base: string, slug: string, name: string, shown: boolean) {
  await openDocument(who, `${base}/catalog`);
  await shellReady(who);
  await who.getByRole('searchbox', { name: strings.catalog.search }).fill(slug);
  if (shown) {
    await expect(who.getByText(name)).toBeVisible();
    return;
  }
  // The catalog was read (not still loading) and the server is not in it.
  const none = who.getByText(strings.catalog.nothingFound).or(who.getByText(strings.catalog.empty));
  await expect(none).toBeVisible();
  await expect(who.getByText(name)).toHaveCount(0);
}

test('a server open to a local group is in the catalog of its member, and of a person named in its access', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const group = `local:flow-${suffix}`;
  const server = await control.registerServer('plain', 'none', { tools: ['alpha'] });
  const member = await newPerson('plain', `Group Member ${suffix}`, false);
  const outsider = await newPerson('plain', `Named Person ${suffix}`, false);
  const admin = await newPerson('plain', 'Group Keeper', true);
  await signInWith(page, admin.link);

  // The group, from the menu.
  await openPage(page, strings.nav.groups);
  await expect(page.getByRole('heading', { level: 1, name: g.title })).toBeVisible();
  await page.getByRole('button', { name: g.create }).click();
  const create = page.getByRole('dialog', { name: g.createTitle });
  await create.getByLabel(g.name).fill(group);
  await create.getByRole('button', { name: g.submit }).click();
  await expect(page.getByText(g.createdToast)).toBeVisible();
  await expect(create).toBeHidden();

  // Its member, picked by name.
  const row = page.getByRole('row', { name: new RegExp(group) });
  await expect(row.getByText(strings.users.noGroups, { exact: true })).toBeVisible();
  await row.getByRole('link', { name: group }).click();
  const panel = page.getByRole('dialog', { name: group });
  await expect(panel.getByText(g.noServer)).toBeVisible();
  await panel.getByRole('combobox', { name: g.members }).fill(member.name);
  await page.getByRole('option', { name: new RegExp(member.name) }).click();
  await panel.getByRole('button', { name: g.saveMembers }).click();
  await expect(page.getByText(g.membersSavedToast)).toBeVisible();
  await expect(panel).toBeHidden();
  await expect(row.getByRole('cell', { name: '1', exact: true })).toBeVisible();

  // The server, open to the group alone.
  await openDocument(page, `${base}/admin/servers/${server.slug}?tab=access`);
  await shellReady(page);
  await page.getByRole('radio', { name: access.some }).click();
  await page.getByRole('combobox', { name: a.groups }).fill(group);
  await page.getByRole('option', { name: group, exact: true }).click();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: access.save }).click();
  await expect(page.getByText(access.saved)).toBeVisible();

  // The member sees it; the other member does not.
  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  await catalogShows(memberPage, base, server.slug, server.name, true);
  const outsiderPage = await guard.newPage();
  await signInWith(outsiderPage, outsider.link);
  await catalogShows(outsiderPage, base, server.slug, server.name, false);

  // Named in the access, the other member sees it too; the group is kept.
  await reloadDocument(page);
  await shellReady(page);
  await expect(page.getByRole('button', { name: f.removeGroup(group) })).toBeVisible();
  await page.getByRole('combobox', { name: a.people }).fill(outsider.name);
  await page.getByRole('option', { name: new RegExp(outsider.name) }).click();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: access.save }).click();
  await expect(page.getByText(access.saved)).toBeVisible();
  await catalogShows(outsiderPage, base, server.slug, server.name, true);
  await catalogShows(memberPage, base, server.slug, server.name, true);

  // The group, by its address, says which server names it; so does the question before it goes.
  await openDocument(page, `${base}/admin/groups?group=${encodeURIComponent(group)}`);
  await expect(panel.getByRole('link', { name: server.name })).toBeVisible();
  await expect(panel.getByText(member.name)).toBeVisible();
  await panel.getByRole('button', { name: g.deleteGroup }).click();
  const question = page.getByRole('alertdialog', { name: g.deleteTitle(group) });
  await expect(question.getByText(g.deleteServers([server.name], true))).toBeVisible();
  await question.getByRole('button', { name: g.delete }).click();
  await expect(page.getByText(g.deletedToast)).toBeVisible();
  await expect(panel).toBeHidden();
  await expect(row).toHaveCount(0);
  await catalogShows(memberPage, base, server.slug, server.name, false);
});
