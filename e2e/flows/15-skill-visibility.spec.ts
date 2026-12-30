// Scenario 15: an admin narrows a folder to one group, reads on the Access page of a skill who sees it
// and why, checks two people, and moves the skill to an open folder only after choosing it and
// confirming that everyone will see it. The people's own pages agree at every step.
import type { Page } from '@playwright/test';
import {
  answersRead,
  createGroup,
  createSkill,
  expect,
  getStacks,
  newPerson,
  send,
  shellReady,
  signInWith,
  strings,
  test,
  openDocument,
  reloadDocument,
} from './fixtures.ts';

const t = strings.artifactAccess;
const a = strings.accessField;
const label = strings.folders.audience;
const f = strings.folderRules;

/** Whether `who` can open the skill's page; hidden, it answers like one that does not exist. */
async function skillShows(who: Page, base: string, slug: string, shown: boolean) {
  await openDocument(who, `${base}/skills/${slug}`);
  await shellReady(who);
  const heading = who.getByRole('heading', { level: 1, name: slug });
  if (shown) {
    await expect(heading).toBeVisible();
    return;
  }
  await expect(who.getByText(strings.artifacts.kinds.skill.notFound)).toBeVisible();
  await expect(heading).toHaveCount(0);
}

/** Picks a folder in the form of a new skill: the option, the value and the line under it agree. */
async function chooseFolder(page: Page, name: string, audience: 'everyone' | 'restricted') {
  const folder = page.getByRole('combobox', { name: strings.editor.folder });
  const option = `${name} — ${label[audience]}`;
  await folder.click();
  await page.getByRole('option', { name: option, exact: true }).click();
  await expect(folder).toContainText(option);
  await expect(page.getByText(strings.editor.folderAudience[audience]('skill'))).toBeVisible();
}

interface Names {
  closed: string;
  open: string;
  slug: string;
  group: string;
}

/** The folders, the group with its member and the skill, made by the admin's own session. */
async function prepare(page: Page, names: Names, member: string) {
  await createGroup(page, names.group, member);
  await send(page, 'POST', '/api/folders', {
    slug: names.closed,
    name: names.closed,
    description: 'flow',
  });
  await send(page, 'POST', '/api/folders', {
    slug: names.open,
    name: names.open,
    description: 'flow',
  });
  await createSkill(page, names.closed, names.slug);
}

test('an admin sees who can see a skill and confirms a move that opens it to everyone', async ({
  page,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const names = {
    closed: `closed-${suffix}`,
    open: `open-${suffix}`,
    slug: `flow-skill-${suffix}`,
    group: `local:vis-${suffix}`,
  };
  const member = await newPerson('plain', `Inside ${suffix}`, false);
  const outsider = await newPerson('plain', `Outside ${suffix}`, false);
  const admin = await newPerson('plain', `Visibility Admin ${suffix}`, true);
  await signInWith(page, admin.link);
  await prepare(page, names, member.name);

  // The folder is narrowed: the panel warns that its publishers are still everyone.
  await openDocument(page, `${base}/admin/folders/${names.closed}`);
  await shellReady(page);
  await page.getByRole('button', { name: f.set }).click();
  const sheet = page.getByRole('dialog', { name: f.titleOf(names.closed) });
  const visibility = sheet.getByRole('group', { name: t.rules.sees });
  await visibility.getByRole('radio', { name: f.onlySome }).click();
  await expect(sheet.getByText(f.openPublishers)).toBeVisible();
  await visibility.getByRole('combobox', { name: a.groups }).fill(names.group);
  await page.getByRole('option', { name: names.group, exact: true }).click();
  await sheet.getByRole('button', { name: f.save }).click();
  await expect(page.getByText(f.saved)).toBeVisible();
  await expect(sheet).toBeHidden();
  const rules = page.getByRole('region', { name: f.title });
  await expect(rules.getByText(t.rules.groupsOf([names.group]))).toBeVisible();

  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  await skillShows(memberPage, base, names.slug, true);
  const tabs = memberPage.getByRole('navigation', { name: strings.artifacts.page.tabs.label });
  await expect(tabs.getByRole('link', { name: strings.artifacts.page.tabs.history })).toBeVisible();
  await expect(tabs.getByRole('link', { name: strings.artifacts.page.tabs.access })).toHaveCount(0);

  // The address of that page is no way in, and nothing is asked for on the way.
  await openDocument(memberPage, `${base}/skills/${names.slug}/access`);
  await expect(memberPage.getByText(strings.access.forbidden)).toBeVisible();

  // The member may publish there: the list and the form of a new skill say who will see it. The
  // open folder says the opposite, and the choice is what the form shows.
  await openDocument(memberPage, `${base}/folders`);
  const inList = (name: string) =>
    memberPage
      .getByRole('listitem')
      .filter({ has: memberPage.getByRole('link', { name, exact: true }) });
  await expect(inList(names.closed).getByText(strings.folders.list.seenBySome)).toBeVisible();
  await expect(inList(names.open).getByText(strings.folders.list.seenByEveryone)).toBeVisible();
  await openDocument(memberPage, `${base}/skills/new`);
  await chooseFolder(memberPage, names.closed, 'restricted');
  await chooseFolder(memberPage, names.open, 'everyone');

  const outsiderPage = await guard.newPage();
  guard.excuseRefusal(
    404,
    new RegExp(`^/api/artifacts/skill/${names.slug}`),
    'the outsider opens a skill of a folder they do not see',
    outsiderPage,
  );
  await signInWith(outsiderPage, outsider.link);
  await skillShows(outsiderPage, base, names.slug, false);

  // The skill explains the same, person by person, and the address keeps who was asked about.
  await skillShows(page, base, names.slug, true);
  await page
    .getByRole('navigation', { name: strings.artifacts.page.tabs.label })
    .getByRole('link', { name: strings.artifacts.page.tabs.access })
    .click();
  const panel = page.getByRole('region', { name: t.title });
  await expect(panel.getByText(t.rules.groupsOf([names.group]))).toBeVisible();
  const checking = page.getByRole('region', { name: t.check });
  const check = async (name: string, verdict: string, why: string) => {
    await checking.getByRole('combobox', { name: t.checkField('skill') }).fill(name);
    await page.getByRole('option', { name: new RegExp(name) }).click();
    await expect(checking.getByText(verdict, { exact: true })).toBeVisible();
    await expect(checking.getByText(why)).toBeVisible();
  };
  await check(member.name, t.sees, t.reasons.groups([names.group]));
  await check(outsider.name, t.seesNot, t.denied.folder(names.closed));
  await expect(page).toHaveURL(/\/access\?user=[0-9a-f-]{36}$/);
  await reloadDocument(page);
  await expect(checking.getByText(t.denied.folder(names.closed))).toBeVisible();

  // The move opens it to everyone: not without the separate confirmation.
  await page.getByRole('button', { name: strings.artifacts.actions.move, exact: true }).click();
  const dialog = page.getByRole('dialog');
  const move = dialog.getByRole('button', { name: strings.artifacts.actions.move, exact: true });
  await expect(move).toBeDisabled();
  await dialog
    .getByRole('combobox', { name: strings.artifacts.actions.moveFolder(names.closed) })
    .click();
  await page
    .getByRole('option', { name: `${names.open} — ${label.everyone}`, exact: true })
    .click();
  await expect(dialog.getByText(t.move.opensTitle)).toBeVisible();
  await expect(move).toBeDisabled();
  await dialog.getByRole('checkbox', { name: t.move.confirm('skill') }).click();
  await move.click();
  await expect(dialog).toBeHidden();
  await expect(panel.getByText(t.fromDefault(names.open))).toBeVisible();
  await expect(checking.getByText(t.sees, { exact: true })).toBeVisible();
  await skillShows(outsiderPage, base, names.slug, true);
  // The page asks for more once its heading is there: those answers are scanned before the end.
  await answersRead(outsiderPage);
});
