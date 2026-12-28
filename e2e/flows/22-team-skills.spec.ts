// Scenario 22: an administrator gives skills out to a group. The member's page says which skills their
// agents get, and what the agent is given over /mcp agrees after every step: given, removed, added
// back, one that cannot be removed, and one that is given out no more.
import type { Page } from '@playwright/test';
import {
  agentSkills,
  createGroup,
  createSkill,
  createToken,
  expect,
  getStacks,
  newPerson,
  openDocument,
  openPage,
  send,
  shellReady,
  signInWith,
  strings,
  test,
} from './fixtures.ts';

const { nav, teamSkills: t, accessField: a } = strings;
const { mine } = strings.artifacts.list;

/** Gives a skill to a group through the window, and leaves the row of the list. */
async function giveOut(page: Page, skill: string, group: string, removal: 'may' | 'cannot') {
  await page.getByRole('button', { name: t.give, exact: true }).click();
  const sheet = page.getByRole('dialog', { name: t.sheet.title });
  await sheet.getByRole('combobox', { name: t.sheet.skill, exact: true }).fill(skill);
  await page.getByRole('option', { name: skill }).click();
  await sheet.getByRole('combobox', { name: a.groups }).fill(group);
  await page.getByRole('option', { name: group, exact: true }).click();
  await sheet.getByRole('radio', { name: t.sheet[removal] }).click();
  await sheet.getByRole('button', { name: t.sheet.give, exact: true }).click();
  await expect(sheet).toBeHidden();
  const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: skill }) });
  await expect(row).toContainText(group);
  await expect(row).toContainText(t.removal[removal]);
}

test('what an administrator gives out is what the page of a member says and their agent gets', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const folder = `team-${suffix}`;
  const group = `local:team-${suffix}`;
  const free = `free-${suffix}`;
  const required = `required-${suffix}`;
  const member = await newPerson('plain', `Team Member ${suffix}`, false);
  const admin = await newPerson('plain', 'Skill Giver', true);

  await signInWith(page, admin.link);
  await createGroup(page, group, member.name);
  await send(page, 'POST', '/api/folders', { slug: folder, name: folder, description: 'flow' });
  await createSkill(page, folder, free);
  await createSkill(page, folder, required);

  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  await openPage(memberPage, nav.tokens);
  const token = await createToken(memberPage, guard, /^\/api\/tokens$/, 'laptop');
  const agentGets = async (...slugs: string[]) =>
    expect(await agentSkills(request, base, token)).toEqual(slugs);
  /** A skill in the member's list of the folder, read anew. */
  const skill = async (slug: string) => {
    await openDocument(memberPage, `${base}/skills?folder=${folder}`);
    await shellReady(memberPage);
    return memberPage
      .getByRole('listitem')
      .filter({ has: memberPage.getByRole('link', { name: slug, exact: true }) });
  };
  const button = (name: string) => memberPage.getByRole('button', { name, exact: true });

  // Nobody gives them anything yet.
  await expect((await skill(free)).getByText(mine.add, { exact: true })).toBeVisible();
  await agentGets();

  // Given out to the group.
  await openPage(page, nav.teamSkills);
  await giveOut(page, free, group, 'may');
  const row = await skill(free);
  await expect(row.getByText(mine.get)).toBeVisible();
  await agentGets(free);

  // The member takes it out, and adds it back.
  await button(mine.removeAria(free)).click();
  await expect(button(mine.addAria(free))).toBeEnabled();
  await expect(row.getByText(mine.get)).toHaveCount(0);
  await agentGets();
  await button(mine.addAria(free)).click();
  await expect(row.getByText(mine.get)).toBeVisible();
  await agentGets(free);

  // One that cannot be removed.
  await giveOut(page, required, group, 'cannot');
  const held = await skill(required);
  await expect(held.getByText(mine.required, { exact: true })).toBeVisible();
  await expect(held.getByRole('button')).toHaveCount(0);
  await agentGets(free, required);
  await openPage(memberPage, nav.mySkills);
  await expect(memberPage.getByText(strings.skillSet.page.reasons.required)).toBeVisible();
  await expect(button(mine.removeAria(free))).toBeVisible();
  await expect(button(mine.removeAria(required))).toHaveCount(0);

  // Given out no more: the member did not add it, so it goes.
  await page.getByRole('button', { name: t.stopAria(free) }).click();
  const question = page.getByRole('alertdialog', { name: t.stopTitle(free) });
  await expect(question.getByText(t.stopDescription)).toBeVisible();
  await question.getByRole('button', { name: t.stop, exact: true }).click();
  await expect(question).toBeHidden();
  await expect((await skill(free)).getByText(mine.add, { exact: true })).toBeVisible();
  await agentGets(required);
});
