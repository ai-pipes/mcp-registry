// Scenario 25: a version that is rejected goes back to its author. A member sends a skill to a folder
// with a review, an administrator rejects it with a note, and the member reads the note on the page of
// the skill and goes on from the very text that was sent. What they send then is approved: the page
// shows it, and no word of the rejection is left. The note is the author's alone, also in the answers.
import type { Page } from '@playwright/test';
import {
  createGroup,
  expect,
  getStacks,
  newPerson,
  openDocument,
  openPage,
  reloadDocument,
  send,
  shellReady,
  signInWith,
  strings,
  test,
} from './fixtures.ts';

const { artifacts, editor, nav, reviews } = strings;
const { pending, rejected } = artifacts;
const FIRST = 'Restart the service, then read its log.';
const ADDED = 'Without a clean log, roll back.';
const NOTE = 'Say what to do when the log is not clean.';

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const link = (page: Page, name: string) => page.getByRole('link', { name, exact: true });
const content = (page: Page) => page.getByRole('textbox', { name: editor.editorLabel('SKILL.md') });

/** Types at the end of the text in the editor. */
async function typeLast(page: Page, text: string) {
  await content(page).click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type(text);
}

/** From the queue to the version of the skill, as a reviewer goes. */
async function openReview(page: Page, slug: string) {
  await openPage(page, nav.reviews);
  await page.getByRole('searchbox', { name: reviews.search }).fill(slug);
  await link(page, slug).click();
  await expect(page.getByRole('heading', { level: 1, name: slug })).toBeVisible();
}

test('a rejected skill goes back to its author, who goes on from its text, and is approved', async ({
  page,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const folder = `checked-${suffix}`;
  const slug = `restart-${suffix}`;
  const group = `local:checked-${suffix}`;
  const member = await newPerson('plain', `Returning Author ${suffix}`, false);
  const admin = await newPerson('plain', `Strict Reviewer ${suffix}`, true);
  await signInWith(page, admin.link);
  await createGroup(page, group, member.name);
  await send(page, 'POST', '/api/folders', { slug: folder, name: folder, description: 'flow' });
  await send(page, 'PUT', `/api/folders/${folder}/policy`, {
    visibility: { kind: 'all' },
    publishers: { kind: 'groups', groups: [group] },
    review: 'required',
    // An administrator reviews everywhere.
    reviewers: { kind: 'groups', groups: ['local:nobody'] },
  });

  const whoRejected = rejected.by(admin.name, '').trim();

  // The member sends a new skill: the button says that it is reviewed.
  const author = await guard.newPage();
  await signInWith(author, member.link);
  await openPage(author, nav.skills);
  await link(author, artifacts.kinds.skill.create).click();
  await author.getByRole('textbox', { name: editor.slug, exact: true }).fill(slug);
  await author.getByRole('combobox', { name: editor.folder }).click();
  await author.getByRole('option', { name: new RegExp(`^${folder}`) }).click();
  await expect(author.getByText(editor.folderReview)).toBeVisible();
  await typeLast(author, `\n${FIRST}`);
  await button(author, editor.send.review.button).click();
  await expect(author.getByText(artifacts.submittedForReview)).toBeVisible();
  await expect(author.getByText(pending.nobodyYet)).toBeVisible();

  // The administrator reads it and sends it back with a note.
  await openReview(page, slug);
  await expect(page.locator('[data-diff-line="add"]').filter({ hasText: FIRST })).toBeVisible();
  await page.getByRole('textbox', { name: reviews.decision.noteFor(member.name) }).fill(NOTE);
  await button(page, reviews.reject).click();
  await expect(page.getByText(reviews.rejected)).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: reviews.title })).toBeVisible();

  // Who rejected it still sees the skill, but neither the note nor the text again.
  const administrators = await page.evaluate(async (path) => {
    const res = await fetch(path);
    return { status: res.status, body: await res.text() };
  }, `/api/artifacts/skill/${slug}`);
  expect(administrators.status).toBe(200);
  expect(administrators.body).toContain(slug);
  expect(administrators.body).not.toContain(NOTE);
  expect(administrators.body).not.toContain(FIRST);
  expect(administrators.body).not.toContain('"rejected"');

  // The member reads why, and finds the text as it was sent.
  await openDocument(author, `${base}/skills/${slug}`);
  await shellReady(author);
  await expect(author.getByText(whoRejected)).toBeVisible();
  await expect(author.getByText(NOTE)).toBeVisible();
  await link(author, rejected.again).click();
  await expect(author.getByText(editor.from.rejected)).toBeVisible();
  await expect(content(author)).toContainText(`name: ${slug}`);
  await expect(content(author)).toContainText(FIRST);
  await typeLast(author, `\n${ADDED}`);
  await author.getByRole('textbox', { name: editor.message }).fill('Says when to roll back');
  await button(author, editor.send.review.button).click();
  await expect(author.getByText(artifacts.submittedForReview)).toBeVisible();
  await expect(author.getByText(pending.nobodyYet)).toBeVisible();
  // It has another version now, and the note was about the one before.
  await expect(author.getByText(NOTE)).toHaveCount(0);

  // The queue is still open since the decision before.
  await reloadDocument(page);
  await openReview(page, slug);
  await expect(page.getByText('Says when to roll back')).toBeVisible();
  await expect(page.locator('[data-diff-line="add"]').filter({ hasText: ADDED })).toBeVisible();
  await button(page, reviews.approve).click();
  await expect(page.getByText(reviews.approved(1))).toBeVisible();

  // Published, with both lines and with no bar.
  await openDocument(author, `${base}/skills/${slug}`);
  await shellReady(author);
  await expect(author.getByText(FIRST)).toBeVisible();
  await expect(author.getByText(ADDED)).toBeVisible();
  // The rights in the folder have come: a bar would be here by now.
  await expect(link(author, artifacts.actions.edit)).toBeVisible();
  await expect(author.getByText(whoRejected)).toHaveCount(0);
  await expect(author.getByText(pending.nobodyYet)).toHaveCount(0);
  await expect(link(author, rejected.again)).toHaveCount(0);
});
