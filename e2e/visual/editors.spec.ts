import type { Page } from '@playwright/test';
import {
  clickhouse,
  CODE_REVIEW,
  CODE_REVIEW_LATER,
  CODE_REVIEWER,
  LIBRARY,
  REJECTED,
  REJECTED_TEXT,
  withRules,
} from '../../apps/web/visual/data.ts';
import {
  AT_ONCE,
  LIGHT,
  PARTS,
  PHONE,
  SENT_FOR_REVIEW,
  shown,
  world,
  type World,
} from './artifact.ts';
import { expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// The pages on which a skill or a subagent is written, and what is said above the text.
const API = '/api/artifacts/skill/code-review';
const EDIT = '/skills/code-review/edit';
const published: World = { view: CODE_REVIEW, folders: AT_ONCE };
const rejected: World = {
  view: REJECTED,
  folders: SENT_FOR_REVIEW,
  more: { [`GET ${API}/diff`]: send(REJECTED_TEXT) },
};
const conflicting = (later: World['view']): Api => {
  let sent = false;
  return {
    [`GET ${API}`]: (route) => send(sent ? later : CODE_REVIEW)(route),
    [`PUT ${API}`]: (route) => {
      sent = true;
      const error = { code: 'version_conflict', message: 'the current version is 25' };
      return send({ error }, 409)(route);
    },
  };
};

const text = (page: Page, file: string) =>
  page.getByRole('textbox', { name: `Contents of ${file}` });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

/** Types at the end of the file that is open. */
async function typeInto(page: Page, file: string, words: string) {
  await text(page, file).click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type(words);
}

/** The text of an element as it is broken into lines. */
const linesOf = (element: Element) => {
  const lines = new Map<number, string>();
  const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const node = walker.currentNode;
    for (let i = 0; i < node.textContent!.length; i += 1) {
      const range = document.createRange();
      range.setStart(node, i);
      range.setEnd(node, i + 1);
      const top = Math.round(range.getBoundingClientRect().top);
      lines.set(top, (lines.get(top) ?? '') + node.textContent![i]!);
    }
  }
  return [...lines.values()];
};

/** A change, a new file, and what is said about them. */
async function change(page: Page) {
  await typeInto(page, 'SKILL.md', '\nSay thank you.');
  await button(page, 'New file').click();
  await page.getByRole('textbox', { name: 'Path' }).fill('references/browsers.md');
  await button(page, 'Add the file').click();
  await typeInto(page, 'references/browsers.md', '# Browsers');
  await button(page, 'SKILL.md Changed').click();
  await page.getByRole('textbox', { name: 'What changed' }).fill('Which browsers we test');
}

/** How far the numbers of the lines are from their lines, and their column from the end of the editor. */
const outOfPlace = (page: Page) =>
  page.locator('.cm-editor').evaluate((editor) => {
    const last = (selector: string) => [...editor.querySelectorAll(selector)].at(-1)!;
    const [number, line, column, end] = [
      last('.cm-lineNumbers .cm-gutterElement'),
      last('.cm-line'),
      last('.cm-gutters'),
      editor,
    ].map((element) => element.getBoundingClientRect().bottom);
    return {
      numbers: Math.abs(Math.round(number! - line!)),
      column: Math.abs(Math.round(column! - end!)),
    };
  });

/** The picture of the page with nothing under the pointer, and that all of it fits. */
async function drawn(
  page: Page,
  visual: { expectPicture: (name: string, options: { fullPage: boolean }) => Promise<void> },
  name: string,
) {
  await page.mouse.move(0, 0);
  // Lines that have not been on the screen are not measured, and the picture has the whole page.
  await page.locator('.cm-editor').scrollIntoViewIfNeeded();
  await expect.poll(() => outOfPlace(page)).toEqual({ numbers: 0, column: 0 });
  await page.evaluate(() => window.scrollTo(0, 0));
  await visual.expectPicture(name, { fullPage: true });
  await expectNoOverflow(page, PARTS);
}

for (const { theme, width, look } of LOOKS) {
  test(`a new skill for a folder with a review, ${look}`, async ({ page, visual }) => {
    await visual.open('/skills/new', {
      theme,
      width,
      api: world({
        ...published,
        folders: withRules('engineering', {
          review: 'required',
          canPublish: true,
          canReview: false,
          audience: 'restricted',
        }),
      }),
    });
    await page.getByRole('textbox', { name: 'Name', exact: true }).fill('browser-tests');
    await page.getByRole('combobox', { name: 'Folder' }).click();
    await page.getByRole('option', { name: /^Engineering/ }).click();
    await shown(page, 'A reviewer approves it first.');
    await drawn(page, visual, `editor-new-${look}`);
  });

  test(`the files of a skill, ${look}`, async ({ page, visual }) => {
    await visual.open(EDIT, { theme, width, api: world(published) });
    await expect(text(page, 'SKILL.md')).toBeVisible();
    await change(page);
    // A path goes on a new line after a folder, not in the middle of a name that would fit.
    const name = page.getByRole('button', { name: 'references/naming.md', exact: true });
    expect(await name.evaluate(linesOf)).not.toContain('d');
    await shown(page, 'Agents can get it at once.');
    await drawn(page, visual, `editor-${look}`);
  });

  test(`the form of a subagent, ${look}`, async ({ page, visual }) => {
    await visual.open('/subagents/code-reviewer/edit', {
      theme,
      width,
      api: world({
        view: CODE_REVIEWER,
        folders: AT_ONCE,
        more: { 'GET /api/artifacts/skill': send({ artifacts: LIBRARY }) },
      }),
    });
    await shown(page, 'Only the chosen ones');
    await shown(page, 'It can be installed at once.');
    await drawn(page, visual, `subagent-editor-${look}`);
  });
}

for (const { theme, width } of [LIGHT, PHONE]) {
  const look = `${theme}-${width}`;

  test(`somebody has published meanwhile, ${look}`, async ({ page, visual }) => {
    await visual.open(EDIT, {
      theme,
      width,
      api: world({ ...published, more: conflicting(CODE_REVIEW_LATER) }),
    });
    await typeInto(page, 'SKILL.md', '\nSay thank you.');
    await button(page, 'Publish').click();
    await shown(page, 'Version 25 was published while you were editing');
    await drawn(page, visual, `editor-conflict-${look}`);
  });

  test(`a version waits, ${look}`, async ({ page, visual }) => {
    await visual.open('/skills/clickhouse-guide/edit', {
      theme,
      width,
      api: world({
        view: clickhouse('u2', 'Daniel Okafor'),
        folders: withRules('analytics', { review: 'required', canPublish: true, canReview: false }),
      }),
    });
    await shown(page, 'Continue from it');
    await drawn(page, visual, `editor-waiting-${look}`);
  });

  test(`going on from a rejected version, ${look}`, async ({ page, visual }) => {
    await visual.open(`${EDIT}?from=rejected`, { theme, width, api: world(rejected) });
    await expect(text(page, 'SKILL.md')).toContainText('the browsers that we test');
    await drawn(page, visual, `editor-rejected-${look}`);
  });

  // As many as there can be without a conflict.
  test(`every bar above a rejected version, ${look}`, async ({ page, visual }) => {
    const { id, files } = REJECTED.rejected!;
    const draft = {
      user: 'u2',
      slug: 'code-review',
      baseVersion: 24,
      message: 'Which browsers we test',
      files: files.map(({ path, size }) =>
        path === 'SKILL.md'
          ? { path, kind: 'text', text: CODE_REVIEW.entry!.content, size }
          : { path, kind: 'kept', size },
      ),
      reupload: ['assets/matrix.png'],
      from: { kind: 'rejected', versionId: id, baseVersion: 24 },
    };
    await page.addInitScript(
      (stored) => sessionStorage.setItem('draft:skill:code-review', stored),
      JSON.stringify(draft),
    );
    await visual.open(EDIT, { theme, width, api: world(rejected) });
    await shown(page, 'Your unsent changes are back.');
    await shown(page, 'Upload these files again');
    await drawn(page, visual, `editor-bars-${look}`);
  });

  test(`a new file that is there already, ${look}`, async ({ page, visual }) => {
    await visual.open(EDIT, { theme, width, api: world(published) });
    await button(page, 'New file').click();
    await page.getByRole('textbox', { name: 'Path' }).fill('scripts/check.sh');
    await button(page, 'Add the file').click();
    await expect(page.getByRole('alert')).toHaveText('A file with this path already exists');
    await page.mouse.move(0, 0);
    await visual.expectPicture(`editor-new-file-${look}`);
  });

  test(`the text of a subagent, ${look}`, async ({ page, visual }) => {
    await visual.open('/subagents/code-reviewer/edit', {
      theme,
      width,
      api: world({
        view: CODE_REVIEWER,
        folders: AT_ONCE,
        more: { 'GET /api/artifacts/skill': send({ artifacts: LIBRARY }) },
      }),
    });
    await page.getByRole('tab', { name: 'SUBAGENT.md' }).click();
    await expect(text(page, 'SUBAGENT.md')).toBeVisible();
    await shown(page, 'It can be installed at once.');
    await drawn(page, visual, `subagent-editor-text-${look}`);
  });
}
