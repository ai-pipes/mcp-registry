// Scenario 23: the versions of a skill. A publisher makes a second one in the editor; a member who may
// only read opens the history and what changed; an administrator restores the first one, and agents get
// its text at once. Where changes are reviewed the same button only sends a version for review: agents
// get what they had, and its author withdraws it.
import type { Page } from '@playwright/test';
import {
  agentReads,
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

const { artifacts, comparison, editor, history: t, nav } = strings;
const FIRST = 'body';
const SECOND = 'the second wording';

const link = (page: Page, name: string) => page.getByRole('link', { name, exact: true });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

/** The page of a skill, read anew. */
async function openSkill(page: Page, base: string, slug: string) {
  await openDocument(page, `${base}/skills/${slug}`);
  await shellReady(page);
  await expect(page.getByRole('heading', { level: 1, name: slug })).toBeVisible();
}

/** From the page of the skill to its history, as a person goes. */
async function openHistory(page: Page) {
  await link(page, artifacts.page.tabs.history).click();
  await expect(page.getByText(t.tickTwo)).toBeVisible();
}

/** Adds a line to the skill and publishes it as version 2. */
async function publishSecond(page: Page, base: string, slug: string) {
  await openSkill(page, base, slug);
  await link(page, artifacts.actions.edit).click();
  const content = page.getByRole('textbox', { name: editor.editorLabel('SKILL.md') });
  await content.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type(SECOND);
  await page.getByRole('textbox', { name: editor.message }).fill(`Says it better in ${slug}`);
  await button(page, editor.send.publish.button).click();
  await expect(page.getByText(editor.saved(2))).toBeVisible();
  await expect(page.getByText(SECOND)).toBeVisible();
}

/** Asks for version 1 back; the question says what follows. */
async function restoreFirst(page: Page, follows: string) {
  await button(page, t.restoreVersion(1)).click();
  const question = page.getByRole('alertdialog', { name: t.restoreTitle(1) });
  await expect(question.getByText(follows)).toBeVisible();
  await question.getByRole('button', { name: t.restore, exact: true }).click();
  await expect(question).toBeHidden();
}

test('a version is compared and restored, at once or after a review, and agents get what is published', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const group = `local:writers-${suffix}`;
  const open = { folder: `quick-${suffix}`, slug: `quick-skill-${suffix}` };
  const reviewed = { folder: `careful-${suffix}`, slug: `careful-skill-${suffix}` };
  const writers = { kind: 'groups', groups: [group] };
  const author = await newPerson('plain', `Author ${suffix}`, false);
  const reader = await newPerson('plain', `Reader ${suffix}`, false);
  const admin = await newPerson('plain', `Restorer ${suffix}`, true);

  await signInWith(page, admin.link);
  await createGroup(page, group, author.name);
  const policy = (folder: string, rules: object) =>
    send(page, 'PUT', `/api/folders/${folder}/policy`, {
      visibility: { kind: 'all' },
      publishers: writers,
      ...rules,
    });
  const prepare = async ({ folder, slug }: typeof open) => {
    await send(page, 'POST', '/api/folders', { slug: folder, name: folder, description: 'flow' });
    await createSkill(page, folder, slug);
    await policy(folder, { review: 'none' });
  };
  await prepare(open);
  await prepare(reviewed);

  const authorPage = await guard.newPage();
  await signInWith(authorPage, author.link);
  await publishSecond(authorPage, base, open.slug);
  await publishSecond(authorPage, base, reviewed.slug);
  await policy(reviewed.folder, { review: 'required', reviewers: writers });

  const readerPage = await guard.newPage();
  await signInWith(readerPage, reader.link);
  await openPage(readerPage, nav.agents);
  const token = await createToken(readerPage, guard, /^\/api\/tokens$/, 'laptop');
  const agentGets = async (slug: string, which: 'first' | 'second') => {
    const text = await agentReads(request, base, token, slug);
    expect(text).toContain(FIRST);
    expect(text.includes(SECOND)).toBe(which === 'second');
  };

  // Who may only read: what the second version changed, and no way to restore.
  await openSkill(readerPage, base, open.slug);
  await openHistory(readerPage);
  await expect(readerPage.getByText(`Says it better in ${open.slug}`)).toBeVisible();
  await expect(link(readerPage, t.openVersion(1))).toBeVisible();
  // The rules of the folder and the rights in it come in one answer.
  await expect(readerPage.getByText(artifacts.about.atOnce, { exact: true })).toBeVisible();
  await expect(button(readerPage, t.restoreVersion(1))).toHaveCount(0);
  await link(readerPage, t.whatChangedIn(2)).click();
  await expect(
    readerPage.getByRole('heading', { level: 1, name: comparison.published(1, 2) }),
  ).toBeVisible();
  await expect(readerPage.getByText(author.name)).toBeVisible();
  await expect(readerPage.locator('[data-diff-line="add"]')).toContainText([SECOND]);
  await agentGets(open.slug, 'second');

  // At once.
  await openSkill(page, base, open.slug);
  await openHistory(page);
  await restoreFirst(page, t.servedAtOnce);
  await expect(page.getByText(t.restored(3, 1))).toBeVisible();
  const third = page
    .getByRole('listitem')
    .filter({ has: page.getByRole('link', { name: t.openVersion(3), exact: true }) });
  await expect(third.getByText(t.current, { exact: true })).toBeVisible();
  await expect(third.getByText(t.restoredFrom(1))).toBeVisible();
  await agentGets(open.slug, 'first');

  // After a review: it waits, nobody else is told, and agents get what they had.
  await openSkill(authorPage, base, reviewed.slug);
  await openHistory(authorPage);
  await restoreFirst(authorPage, t.isReviewed(reviewed.folder));
  await expect(authorPage.getByText(artifacts.submittedForReview)).toBeVisible();
  await expect(authorPage.getByText(artifacts.pending.newWaits)).toBeVisible();
  await expect(authorPage.getByText(artifacts.pending.restoredFrom(1))).toBeVisible();
  await agentGets(reviewed.slug, 'second');
  await openSkill(readerPage, base, reviewed.slug);
  await expect(readerPage.getByText(artifacts.about.reviewed)).toBeVisible();
  await expect(readerPage.getByText(artifacts.pending.newWaits)).toHaveCount(0);

  // Its author takes it back.
  await button(authorPage, artifacts.pending.withdraw).click();
  const question = authorPage.getByRole('alertdialog', { name: artifacts.pending.withdrawTitle });
  await question.getByRole('button', { name: artifacts.pending.withdraw, exact: true }).click();
  await expect(authorPage.getByText(artifacts.pending.withdrawn)).toBeVisible();
  await expect(authorPage.getByText(artifacts.pending.newWaits)).toHaveCount(0);
  await expect(link(authorPage, t.openVersion(2))).toBeVisible();
  await expect(link(authorPage, t.openVersion(3))).toHaveCount(0);
  await agentGets(reviewed.slug, 'second');
});
