// Scenario 21: why a person cannot use a server. Their page says it, an administrator adds them to the
// group that opens the server, the page says that they can and through what, and their agent agrees.
import type { Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  agentHas,
  control,
  createToken,
  getStacks,
  newPerson,
  openPage,
  signInWith,
} from './fixtures.ts';

const { nav, users: u, groups: g, accessField: a } = strings;
const { tabs, access } = strings.servers.page;

/** The person's page, found in the list of people by their name. */
async function openPerson(page: Page, name: string) {
  await openPage(page, nav.users);
  await page.getByRole('searchbox', { name: u.search }).fill(name);
  await page.getByRole('link', { name, exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
}

test('the page of a person says why they cannot use a server, and what their agent sees once they can', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const group = `local:people-${suffix}`;
  const server = await control.registerServer('plain', 'none', { tools: ['alpha', 'beta'] });
  const open = await control.registerServer('plain', 'none', { tools: ['alpha'] });
  const admin = await newPerson('plain', 'People Keeper', true);
  const person = await newPerson('plain', `Asking Person ${suffix}`, false);

  // Their agent.
  const personPage = await guard.newPage();
  await signInWith(personPage, person.link);
  await openPage(personPage, nav.agents);
  const token = await createToken(personPage, guard, /^\/api\/tokens$/, 'laptop');

  // A server for a group in which nobody is.
  await signInWith(page, admin.link);
  await openPage(page, nav.groups);
  await page.getByRole('button', { name: g.create }).click();
  const create = page.getByRole('dialog', { name: g.createTitle });
  await create.getByLabel(g.name).fill(group);
  await create.getByRole('button', { name: g.submit }).click();
  await expect(create).toBeHidden();
  await openPage(page, nav.servers);
  await page.getByRole('searchbox', { name: strings.servers.list.search }).fill(server.slug);
  await page.getByRole('link', { name: server.name, exact: true }).click();
  await page.getByRole('link', { name: tabs.access, exact: true }).click();
  await page.getByRole('radio', { name: access.some }).click();
  await page.getByRole('combobox', { name: a.groups }).fill(group);
  await page.getByRole('option', { name: group, exact: true }).click();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: access.save }).click();
  await expect(page.getByText(access.saved)).toBeVisible();

  // Cannot, and why; the other server they can use, as their agent does.
  await openPerson(page, person.name);
  const servers = page.getByRole('region', { name: u.servers.title, exact: true });
  const row = async (of: typeof server) => {
    await servers.getByRole('searchbox').fill(of.slug);
    return servers.getByRole('row').filter({ hasText: of.name });
  };
  const closed = await row(server);
  await expect(closed).toContainText(u.servers.cannot);
  await expect(closed).toContainText(u.why.notIn([group]));
  const others = await row(open);
  await expect(others).toContainText(u.servers.can);
  await expect(others).toContainText(u.why.everyone);
  const seen = (slug: string) => agentHas(request, base, token, slug);
  expect(await seen(open.slug)).toBe(true);
  expect(await seen(server.slug)).toBe(false);

  // Into the group.
  await openPage(page, nav.groups);
  await page.getByRole('searchbox', { name: g.search }).fill(group);
  await page.getByRole('link', { name: group, exact: true }).click();
  const panel = page.getByRole('dialog', { name: group });
  await expect(panel.getByRole('link', { name: server.name })).toBeVisible();
  await panel.getByRole('combobox', { name: g.members }).fill(person.name);
  await page.getByRole('option', { name: new RegExp(person.name) }).click();
  await panel.getByRole('button', { name: g.saveMembers }).click();
  await expect(panel).toBeHidden();

  // Can, through it, with both tools; and so says the gateway to the agent.
  await openPerson(page, person.name);
  const opened = await row(server);
  await expect(opened).toContainText(u.why.through([group], false));
  await expect(opened).toContainText(u.servers.can);
  await expect(opened.getByRole('cell', { name: '2', exact: true })).toBeVisible();
  await expect(
    page.getByRole('group', { name: u.groupsPanel.gateway }).getByRole('link', { name: group }),
  ).toBeVisible();
  expect(await seen(server.slug)).toBe(true);
  expect(await seen(open.slug)).toBe(true);
});
