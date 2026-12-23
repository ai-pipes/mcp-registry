// Scenario 15: an admin narrows a folder to one group, reads on a skill who sees it and why, checks
// two people, is warned about a baseline that misses a group, and moves the skill to an open folder
// only after confirming that everyone will see it. The people's own pages agree at every step.
import type { Page } from '@playwright/test';
import { expect, getStacks, newPerson, shellReady, signInWith, strings, test } from './fixtures.ts';

const t = strings.artifactAccess;
const a = strings.accessField;
const label = strings.folders.audience;

/**
 * The page has read what it asked for. The guard scans every answer, so a page must not be left for
 * another while one is still being read.
 */
const settled = (page: Page) => page.waitForLoadState('networkidle');

/** Whether `who` can open the skill's page; hidden, it answers like one that does not exist. */
async function skillShows(who: Page, base: string, slug: string, shown: boolean) {
  await who.goto(`${base}/skills/${slug}`);
  await shellReady(who);
  const heading = who.getByRole('heading', { level: 1, name: slug });
  if (shown) {
    await expect(heading).toBeVisible();
    await settled(who);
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

/** One JSON request of the page's own session; the answer's `id`, where it has one. */
const send = (page: Page, method: string, path: string, body: object): Promise<string> =>
  page.evaluate(
    async (r) => {
      const res = await fetch(r.path, {
        method: r.method,
        body: JSON.stringify(r.body),
        headers: { 'content-type': 'application/json' },
      });
      const text = await res.text();
      if (!res.ok) throw new Error(`${r.method} ${r.path}: ${res.status} ${text}`);
      const made: { id?: string } = text === '' ? {} : JSON.parse(text);
      return made.id ?? '';
    },
    { method, path, body },
  );

/** The folders, the group with its member and the skill, made by the admin's own session. */
async function prepare(page: Page, names: Names, member: string) {
  const userId = await page.evaluate(async (name) => {
    const people: { id: string; name: string }[] = await (await fetch('/api/users')).json();
    return people.find((p) => p.name === name)?.id;
  }, member);
  const group = await send(page, 'POST', '/api/groups', { name: names.group });
  await send(page, 'PUT', `/api/groups/${group}/members`, { userIds: [userId] });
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
  await page.evaluate(
    async ({ slug, folder }) => {
      const form = new FormData();
      form.set('slug', slug);
      form.set('folder', folder);
      const md = `---\nname: ${slug}\ndescription: a flow skill\n---\nbody\n`;
      form.append('SKILL.md', new Blob([md]), 'SKILL.md');
      const res = await fetch('/api/artifacts/skill', { method: 'POST', body: form });
      const text = await res.text();
      if (!res.ok) throw new Error(`the skill: ${res.status} ${text}`);
    },
    { slug: names.slug, folder: names.closed },
  );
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

  // The folder is narrowed: the form warns that its publishers are still everyone.
  await page.goto(`${base}/admin/folders/${names.closed}`);
  await shellReady(page);
  const visibility = page.getByRole('group', { name: strings.policy.visibility });
  await visibility.getByRole('radio', { name: a.groupsOnly }).click();
  await expect(page.getByText(strings.policy.openPublishers)).toBeVisible();
  await visibility.getByRole('combobox', { name: a.groups }).fill(names.group);
  await page.getByRole('option', { name: names.group, exact: true }).click();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: strings.policy.save }).click();
  await expect(page.getByText(strings.policy.saved)).toBeVisible();

  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  await skillShows(memberPage, base, names.slug, true);
  await expect(memberPage.getByRole('region', { name: t.title })).toHaveCount(0);

  // The member may publish there: the list and the form of a new skill say who will see it. The
  // open folder says the opposite, and the choice is what the form shows.
  await memberPage.goto(`${base}/folders`);
  await expect(
    memberPage.getByRole('row', { name: new RegExp(names.closed) }).getByText(label.restricted),
  ).toBeVisible();
  await expect(
    memberPage.getByRole('row', { name: new RegExp(names.open) }).getByText(label.everyone),
  ).toBeVisible();
  await settled(memberPage);
  await memberPage.goto(`${base}/skills/new`);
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

  // The skill explains the same, person by person.
  await page.goto(`${base}/skills/${names.slug}`);
  await shellReady(page);
  const panel = page.getByRole('region', { name: t.title });
  await expect(panel.getByText(t.groups(names.group))).toBeVisible();
  const check = async (name: string, verdict: string) => {
    await panel.getByRole('combobox', { name: t.check }).fill(name);
    await page.getByRole('option', { name: new RegExp(name) }).click();
    await page.keyboard.press('Escape');
    await expect(panel.getByText(verdict)).toBeVisible();
  };
  await check(member.name, t.sees(member.name, t.reasons.group(names.group)));
  await check(outsider.name, t.denied.folder(outsider.name, names.closed));

  // The move opens it to everyone: not without the separate confirmation.
  await page.getByRole('button', { name: strings.artifacts.actions.move, exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('combobox', { name: strings.artifacts.actions.moveFolder }).click();
  await page
    .getByRole('option', { name: `${names.open} — ${label.everyone}`, exact: true })
    .click();
  await expect(dialog.getByText(t.move.opensTitle)).toBeVisible();
  const move = dialog.getByRole('button', { name: strings.artifacts.actions.move, exact: true });
  await expect(move).toBeDisabled();
  await dialog.getByRole('checkbox', { name: t.move.confirm('skill') }).click();
  await move.click();
  await expect(dialog).toBeHidden();
  await expect(panel.getByText(t.fromDefault(names.open))).toBeVisible();
  await skillShows(outsiderPage, base, names.slug, true);
});
