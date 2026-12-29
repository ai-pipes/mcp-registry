import type { Page, Route } from '@playwright/test';
import {
  ACCESS,
  ADMIN,
  API_DESIGN,
  CHANGED_FILES,
  CLEAN,
  clickhouse,
  CODE_REVIEW,
  CODE_REVIEW_LATER,
  CODE_REVIEW_WITH_FINDINGS,
  CODE_REVIEWER,
  FILE_TEXT,
  FIRST_WAITS,
  FTP_UPLOAD,
  LARGE_CHANGES,
  LIBRARY_CHOICES,
  LIBRARY_SET,
  MANUAL_RELEASE,
  MANY_FOUND,
  MEMBER,
  PEOPLE_AND_BOTS,
  RELEASE_NOTES,
  SAME_CONTENT,
  SECRETS,
  TWO_FOUND,
  UNPUBLISHED,
  VERSIONS,
  WAITING_CHANGES,
  withRules,
} from '../../apps/web/visual/data.ts';
import { broken, expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// The page of a skill or subagent, its history, the comparison of two versions and the review.
const LIGHT = { theme: 'light', width: 1280 } as const;
const PHONE = { theme: 'dark', width: 390 } as const;

// The page, its cards and bars, and what a long word could push out of its place.
const PARTS =
  'html, body, #root, #root > *, #root > * > *, section, header, aside, li, [role="group"], [role="region"], [role="alert"]';

const reads = { canPublish: false, canReview: false } as const;
const ENGINEERING = 'engineering';
/** The folder of most skills here, for who may only read, and for who may publish or review. */
const READ_ONLY = withRules(ENGINEERING, reads);
const AT_ONCE = withRules(ENGINEERING, { canPublish: true });
const REVIEWED = withRules(ENGINEERING, { review: 'required', canPublish: true, canReview: true });

const NO_CHOICES = { skills: [], folders: [], hidden: [] };
const onlyAdded = (slug: string) => ({ ...NO_CHOICES, skills: [slug] });

type Artifact = typeof CODE_REVIEW;

interface World {
  view: Artifact;
  me?: typeof MEMBER;
  folders?: typeof READ_ONLY;
  /** What the person has added; it is what their agents get. */
  added?: string;
  more?: Api;
}

/** What the pages of one skill or subagent ask for; a member asks for no access. */
function world({ view, me = MEMBER, folders = READ_ONLY, added, more = {} }: World): Api {
  const path = `/api/artifacts/${view.kind}/${view.slug}`;
  const set = LIBRARY_SET.filter(({ slug }) => slug === added).map((entry) =>
    Object.assign({}, entry, { required: false }),
  );
  return {
    'GET /api/auth/me': send(me),
    'GET /api/folders': send(folders),
    [`GET ${path}`]: send(view),
    [`GET ${path}/checks`]: send(CLEAN),
    [`GET ${path}/file`]: (route) => {
      const asked = new URL(route.request().url()).searchParams.get('path');
      const body = asked === view.entry?.path ? view.entry?.content : FILE_TEXT;
      return route.fulfill({ contentType: 'text/plain', body: body ?? '' });
    },
    ...(view.kind === 'skill' && {
      'GET /api/skill-set': send(set),
      'GET /api/skill-set/choices': send(added === undefined ? NO_CHOICES : onlyAdded(added)),
    }),
    ...(me.role === 'admin' && {
      [`GET ${path}/access`]: send({
        ...ACCESS,
        status: view.status,
        published: view.version !== null,
        folder: { ...ACCESS.folder, ...view.folder },
      }),
      'GET /api/users': send(PEOPLE_AND_BOTS),
    }),
    ...more,
  };
}

const SKILL = '/skills/code-review';
const API = '/api/artifacts/skill/code-review';
const HISTORY: Api = { [`GET ${API}/history`]: send(VERSIONS) };
const OLD: Api = { [`GET ${API}/versions/21`]: send(VERSIONS[3]) };
const compared = (answer: Api[string]): Api => ({
  [`GET ${API}/versions/24`]: send(VERSIONS[0]),
  [`GET ${API}/diff`]: answer,
});
const FROM_20 = `${SKILL}/diff?from=20&to=24`;

const member: World = { view: CODE_REVIEW, added: 'code-review' };
const admin: World = { ...member, me: ADMIN, folders: REVIEWED };
const publisher: World = { ...member, folders: AT_ONCE };

const requested: World = {
  view: clickhouse('u2', 'Daniel Okafor'),
  folders: withRules('analytics', { review: 'required', canPublish: true, canReview: false }),
};
const reviewer: World = {
  view: requested.view,
  me: ADMIN,
  folders: withRules('analytics', { review: 'required', canPublish: true, canReview: true }),
};
const CLICKHOUSE = '/skills/clickhouse-guide';
const waitingDiff: Api = {
  'GET /api/artifacts/skill/clickhouse-guide/diff': send(WAITING_CHANGES),
};

/** Every part of the page has come. */
const shown = async (page: Page, text: string) => {
  await expect(page.getByText(text, { exact: true }).first()).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
  await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0);
};

// Both themes, on a desktop and on a phone.
for (const { name, path, of, text } of [
  { name: 'skill', path: SKILL, of: member, text: 'Content checks found nothing' },
  { name: 'skill-admin', path: SKILL, of: admin, text: 'Check a person' },
  {
    name: 'subagent',
    path: '/subagents/code-reviewer',
    of: { view: CODE_REVIEWER, folders: AT_ONCE },
    text: 'Content checks found nothing',
  },
  {
    name: 'skill-old',
    path: `${SKILL}?version=21`,
    of: { ...publisher, more: OLD },
    text: 'Restore it',
  },
  {
    name: 'skill-history',
    path: `${SKILL}/history`,
    of: { ...publisher, more: HISTORY },
    text: '1–20 of 24',
  },
  {
    name: 'skill-diff',
    path: FROM_20,
    of: { ...member, more: compared(send(CHANGED_FILES)) },
    text: '1 file added, 2 files changed, 1 file removed, 2 files did not change',
  },
]) {
  for (const { theme, width, look } of LOOKS) {
    test(`${name}, ${look}`, async ({ page, visual }) => {
      await visual.open(path, { theme, width, api: world(of) });
      await shown(page, text);
      await visual.expectPicture(`${name}-${look}`, { fullPage: true });
      await expectNoOverflow(page, PARTS);
    });
  }
}

interface State extends World {
  name: string;
  path: string;
  text: string;
  look?: typeof LIGHT | typeof PHONE;
}

const failing = (path: string): Api => ({ [`GET ${path}`]: broken });
const missing = send({ error: { code: 'not_found', message: 'not found' } }, 404);

const STATES: State[] = [
  // What the agents of the person get.
  { name: 'add', view: API_DESIGN, path: '/skills/api-design', text: 'Add' },
  {
    ...member,
    name: 'required',
    path: SKILL,
    text: 'You also added it',
    more: {
      'GET /api/skill-set': send(LIBRARY_SET),
      'GET /api/skill-set/choices': send(LIBRARY_CHOICES),
    },
  },
  // Its files.
  { ...member, name: 'file', path: `${SKILL}?file=scripts%2Fcheck.sh`, text: 'Copy the text' },
  {
    ...member,
    name: 'binary',
    path: `${SKILL}?file=assets%2Fflow.png`,
    text: 'This file is binary and cannot be shown.',
  },
  // The content checks.
  {
    name: 'findings',
    view: SECRETS,
    folders: withRules('security', reads),
    path: '/skills/secrets-handling',
    text: 'secret',
    more: { 'GET /api/artifacts/skill/secrets-handling/checks': send(TWO_FOUND) },
  },
  {
    ...member,
    name: 'findings-many',
    view: CODE_REVIEW_WITH_FINDINGS,
    path: SKILL,
    text: 'Show all 7 findings',
    more: { [`GET ${API}/checks`]: send(MANY_FOUND) },
  },
  {
    name: 'checks-failed',
    view: API_DESIGN,
    path: '/skills/api-design',
    text: 'The content checks did not run: Server error (500). Try again. Read the content before you trust it.',
    more: failing('/api/artifacts/skill/api-design/checks'),
  },
  // A version that waits.
  { ...reviewer, name: 'waiting-reviewer', path: CLICKHOUSE, text: 'Review' },
  { ...requested, name: 'waiting-author', path: CLICKHOUSE, text: 'Withdraw' },
  { ...requested, name: 'waiting-author', path: CLICKHOUSE, text: 'Withdraw', look: PHONE },
  {
    name: 'waiting-first',
    view: FIRST_WAITS,
    me: ADMIN,
    folders: withRules('support', { review: 'required', canReview: true }),
    path: '/skills/oncall-handover',
    text: 'Read it',
  },
  {
    name: 'unpublished',
    view: UNPUBLISHED,
    folders: withRules('security', { canPublish: true }),
    path: '/skills/contract-summary',
    text: 'Nothing is published yet',
  },
  // In an archive.
  {
    name: 'archived',
    view: MANUAL_RELEASE,
    me: ADMIN,
    folders: REVIEWED,
    path: '/skills/manual-release',
    text: 'Check a person',
  },
  {
    name: 'archived-added',
    view: MANUAL_RELEASE,
    added: 'manual-release',
    path: '/skills/manual-release',
    text: 'You added it',
  },
  {
    name: 'folder-archived',
    view: FTP_UPLOAD,
    folders: withRules('legacy-playbooks', reads),
    path: '/skills/ftp-upload',
    text: 'The folder Legacy playbooks is archived: agents do not get what is in it.',
  },
  // From elsewhere.
  {
    name: 'imported',
    view: RELEASE_NOTES,
    path: '/skills/release-notes',
    text: 'Imported from',
  },
  // What is not there, or did not come.
  {
    ...member,
    name: 'no-version',
    path: `${SKILL}?version=99`,
    text: 'No such version',
    more: { [`GET ${API}/versions/99`]: missing },
  },
  {
    ...member,
    name: 'not-found',
    path: SKILL,
    text: 'Skill not found',
    more: { [`GET ${API}`]: missing },
  },
  { ...member, name: 'failed', path: SKILL, text: 'Try again', more: failing(API) },
  {
    name: 'set-failed',
    view: API_DESIGN,
    path: '/skills/api-design',
    text: 'Try again',
    more: failing('/api/skill-set'),
  },
  {
    ...member,
    name: 'rights-failed',
    path: SKILL,
    text: 'What you may do here could not be loaded',
    more: failing('/api/folders'),
  },
  {
    ...member,
    name: 'file-failed',
    path: `${SKILL}?file=scripts%2Fcheck.sh`,
    text: 'The file could not be loaded',
    more: failing(`${API}/file`),
  },
  // The history.
  {
    ...publisher,
    name: 'history-nothing',
    path: `${SKILL}/history?q=kubernetes`,
    text: 'Nothing found',
    more: HISTORY,
  },
  {
    ...member,
    name: 'history-failed',
    path: `${SKILL}/history`,
    text: 'The history could not be loaded',
    more: failing(`${API}/history`),
  },
  // The comparison.
  {
    ...reviewer,
    name: 'diff-waiting',
    path: `${CLICKHOUSE}/diff?from=3&to=pending`,
    text: 'What the waiting version changes',
    more: waitingDiff,
  },
  {
    ...member,
    name: 'diff-large',
    path: FROM_20,
    text: 'The changes are too large to show here.',
    more: compared(send(LARGE_CHANGES)),
  },
  {
    ...member,
    name: 'diff-same',
    path: FROM_20,
    text: 'These versions have the same content.',
    more: compared(send(SAME_CONTENT)),
  },
  {
    ...member,
    name: 'diff-nothing-waits',
    path: `${SKILL}/diff?from=24&to=pending`,
    text: 'Nothing waits for review now',
  },
  {
    ...member,
    name: 'diff-failed',
    path: FROM_20,
    text: 'The changes could not be loaded',
    more: compared(broken),
  },
];

for (const { name, path, text, look = LIGHT, ...of } of STATES) {
  const { theme, width } = look;
  test(`a skill: ${name}, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(path, { theme, width, api: world(of) });
    await shown(page, text);
    await visual.expectPicture(`skill-${name}-${theme}-${width}`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

for (const theme of ['light', 'dark'] as const) {
  test(`the review of a version, ${theme}`, async ({ page, visual }) => {
    await visual.open('/reviews/skill/clickhouse-guide', {
      theme,
      width: 1280,
      api: world({
        ...reviewer,
        more: {
          ...waitingDiff,
          'GET /api/artifacts/skill/clickhouse-guide/checks': send(TWO_FOUND),
        },
      }),
    });
    await shown(page, '1 file changed');
    await expect(page.getByText('looks like a GitHub token')).toBeVisible();
    await visual.expectPicture(`review-${theme}-1280`, { fullPage: true });
    await expectNoOverflow(page, PARTS);
  });
}

test('the text of a file where the clipboard cannot be used', async ({ page, visual }) => {
  // As over plain http on another computer.
  await page.addInitScript(() =>
    Object.defineProperty(navigator, 'clipboard', { value: undefined }),
  );
  await visual.open(SKILL, { ...LIGHT, api: world(member) });
  await shown(page, 'Content checks found nothing');
  await page.getByRole('button', { name: 'Copy the text' }).click();
  await expect(page.getByRole('textbox', { name: 'The text of the file' })).toBeFocused();
  await page.mouse.move(0, 0);
  await visual.expectPicture('skill-copy-light-1280', { fullPage: true });
  await expectNoOverflow(page, PARTS);
});

test('a subagent that Codex does not take', async ({ page, visual }) => {
  await visual.open('/subagents/code-reviewer', { ...LIGHT, api: world({ view: CODE_REVIEWER }) });
  await shown(page, 'Content checks found nothing');
  await page.getByRole('radio', { name: 'Codex', exact: true }).click();
  await expect(page.getByText('Codex cannot limit the tools of one agent')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('subagent-codex-light-1280', { fullPage: true });
  await expectNoOverflow(page, PARTS);
});

test('two versions ticked in the history', async ({ page, visual }) => {
  await visual.open(`${SKILL}/history`, {
    ...LIGHT,
    api: world({ ...publisher, more: HISTORY }),
  });
  await shown(page, '1–20 of 24');
  await page.getByRole('checkbox', { name: 'Compare version 24' }).click();
  await page.getByRole('checkbox', { name: 'Compare version 20' }).click();
  await expect(page.getByText('Versions 20 and 24')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('skill-history-ticked-light-1280', { fullPage: true });
  await expectNoOverflow(page, PARTS);
});

// The questions, over the page as it is seen.
/** Who may not review is not told of a version that waits. */
const byReview: World = {
  ...member,
  folders: withRules(ENGINEERING, { review: 'required', canPublish: true, canReview: false }),
};
const replaced: Artifact = {
  ...CODE_REVIEW,
  hasPending: true,
  pending: {
    ...requested.view.pending!,
    name: 'code-review',
    description: CODE_REVIEW.description,
    baseVersion: 24,
    message: 'When a browser test is worth it',
  },
};
for (const { name, of, says } of [
  { name: 'at-once', of: publisher, says: 'Agents get it at once.' },
  { name: 'reviewed', of: byReview, says: 'If another version waits for review' },
  { name: 'replaces', of: { ...admin, view: replaced }, says: 'Daniel Okafor sent for review' },
]) {
  test(`a version to restore: ${name}`, async ({ page, visual }) => {
    await visual.open(`${SKILL}/history`, { ...LIGHT, api: world({ ...of, more: HISTORY }) });
    await shown(page, '1–20 of 24');
    await page.getByRole('button', { name: 'Restore version 22' }).click();
    await expect(page.getByRole('alertdialog').getByText(says)).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`skill-restore-${name}-light-1280`);
  });
}

test('a version to restore, when somebody has published meanwhile', async ({ page, visual }) => {
  let view = CODE_REVIEW;
  const current = (route: Route) => route.fulfill({ json: view });
  await visual.open(`${SKILL}/history`, {
    ...LIGHT,
    api: world({
      ...publisher,
      more: {
        [`GET ${API}`]: current,
        [`GET ${API}/history`]: (route) =>
          route.fulfill({
            json: view === CODE_REVIEW ? VERSIONS : [CODE_REVIEW_LATER.current, ...VERSIONS],
          }),
        [`POST ${API}/restore`]: (route) => {
          view = CODE_REVIEW_LATER;
          return send(
            { error: { code: 'version_conflict', message: 'the current version is 25' } },
            409,
          )(route);
        },
      },
    }),
  });
  await shown(page, '1–20 of 24');
  await page.getByRole('button', { name: 'Restore version 22' }).click();
  const question = page.getByRole('alertdialog');
  await question.getByRole('button', { name: 'Restore', exact: true }).click();
  await expect(question.getByRole('alert')).toContainText('Someone published a newer version');
  await expect(page.getByText('1–20 of 25')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('skill-restore-conflict-light-1280');
});

for (const { name, path, of, says } of [
  { name: 'archive', path: SKILL, of: publisher, says: 'Agents stop getting it' },
  {
    name: 'archive-unpublished',
    path: '/skills/contract-summary',
    of: { view: UNPUBLISHED, folders: withRules('security', { canPublish: true }) },
    says: 'It leaves the list. You can restore it later.',
  },
]) {
  test(`a skill to ${name}`, async ({ page, visual }) => {
    await visual.open(path, { ...LIGHT, api: world(of) });
    await page.getByRole('button', { name: 'Archive', exact: true }).click();
    await expect(page.getByRole('alertdialog').getByText(says)).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`skill-${name}-light-1280`);
  });
}
