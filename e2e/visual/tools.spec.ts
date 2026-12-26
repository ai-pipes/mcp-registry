import type { Locator, Page, Route } from '@playwright/test';
import { SERVICES, SIGN_INS } from '../../apps/web/visual/data.ts';
import { expect, LOOKS, overflow, test, type Api } from './page.ts';

const PATH = '/catalog';
const send =
  (json: unknown, status = 200) =>
  (route: Route) =>
    route.fulfill({ status, json });
const broken = send({ error: { code: 'internal', message: 'internal' } }, 500);

const answer = (catalog: Api[string], connections: Api[string]): Api => ({
  'GET /api/catalog': catalog,
  'GET /api/connections': connections,
});
const all = answer(send(SERVICES), send(SIGN_INS));

const listed = (page: Page) => expect(page.getByText('1–10 of 12')).toBeVisible();
const press = async (page: Page, name: string) => {
  await page.getByRole('button', { name, exact: true }).click();
  await page.mouse.move(0, 0);
};
const openTools = async (page: Page) => {
  await press(page, '24 tools, GitLab');
  await expect(page.getByText('1–10 of 24')).toBeVisible();
};

for (const { theme, width, look } of LOOKS) {
  test(`tools, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await openTools(page);
    await visual.expectPicture(`tools-${look}`, { fullPage: true });
  });

  test(`the sign-in through a service, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await press(page, 'Sign in again to Confluence');
    await expect(page.getByRole('dialog', { name: 'Sign in to Confluence again' })).toBeVisible();
    await visual.expectPicture(`tools-sign-in-${look}`);
  });

  test(`the sign-in with a token, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await listed(page);
    await press(page, 'Connect Jira');
    await expect(page.getByRole('dialog', { name: 'Connect Jira' })).toBeVisible();
    await expect(page.getByLabel('Your Jira token')).toBeFocused();
    await visual.expectPicture(`tools-token-${look}`);
  });
}

// Never answered.
const silent = () => {};

const STATES: { name: string; search?: string; api: Api; shows: string }[] = [
  { name: 'loading', api: answer(silent, silent), shows: 'Loading…' },
  { name: 'error', api: answer(broken, broken), shows: 'Your sign-ins could not be loaded' },
  {
    name: 'no-sign-ins',
    api: answer(send(SERVICES), broken),
    shows: 'Your sign-ins could not be loaded',
  },
  { name: 'nothing', search: '?q=zzz', api: all, shows: 'Nothing found' },
  { name: 'empty', api: answer(send([]), send([])), shows: 'No services yet' },
];

for (const { name, search = '', api, shows } of STATES) {
  test(`tools, ${name}`, async ({ page, visual }) => {
    await visual.open(PATH + search, { theme: 'light', width: 1280, api });
    await expect(page.getByText(shows, { exact: true })).toBeVisible();
    if (name === 'error') await expect(page.getByRole('alert')).toHaveCount(2);
    await visual.expectPicture(`tools-${name}-light-1280`, { fullPage: true });
  });
}

for (const width of [320, 390, 768, 900]) {
  test(`tools: nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await listed(page);
    await openTools(page);
    // A card cuts what is too wide for it, so the page alone would not tell.
    expect(await overflow(page, 'html, article')).toEqual(Array.from({ length: 11 }, () => 0));
  });
}

/**
 * What stands under the name of each service, line by line, and how far from the left edge of the
 * card's text (the monogram's) each line starts: at its icon or its first letter, not at a button.
 */
const actionLines = (page: Page) =>
  page.locator('article > div:first-child').evaluateAll((heads) =>
    heads.map((head) => {
      const edge = head.querySelector('[aria-hidden]')!.getBoundingClientRect().left;
      const lines: { middle: number; labels: string[]; indent: number }[] = [];
      for (const item of head.lastElementChild!.children) {
        const { top, bottom } = item.getBoundingClientRect();
        const middle = (top + bottom) / 2;
        const line = lines.at(-1);
        if (line && Math.abs(line.middle - middle) < 2) {
          line.labels.push(item.textContent);
          continue;
        }
        const label = document.createRange();
        label.selectNodeContents(item);
        const indent = Math.round(label.getBoundingClientRect().left - edge);
        lines.push({ middle, labels: [item.textContent], indent });
      }
      return lines.map(({ labels, indent }) => ({ labels, indent }));
    }),
  );
const lines = (...groups: string[][]) => groups.map((labels) => ({ labels, indent: 0 }));

for (const width of [320, 390]) {
  test(`tools: the actions stand in steady lines at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await listed(page);
    expect(await actionLines(page)).toEqual([
      lines(['Connected', 'Sign in again'], ['Disconnect', '24 tools']),
      lines(['Not connected', 'Connect'], ['5 tools']),
      lines(['Sign-in expired', 'Sign in again'], ['Disconnect', '4 tools']),
      lines(['Works right away', '3 tools']),
      lines(['Connected', 'Replace the token'], ['Disconnect', '1 tool']),
      lines(['Sign-in expired', 'Sign in again'], ['Disconnect', '2 tools']),
      lines(['Not connected', 'Connect'], ['1204 tools']),
      lines(['Works right away', 'No tools']),
      lines(['Not connected', 'Connect'], ['3 tools']),
      lines(['Works right away', '2 tools']),
    ]);
  });

  test(`tools: the longest labels keep to two lines at ${width}px`, async ({ page, visual }) => {
    const own = SIGN_INS.find((s) => s.server.startsWith('customer-support'));
    const ready = { ...own, authKind: 'pat_user', status: 'ready' };
    const api = answer(send(SERVICES), send([ready]));
    await visual.open(`${PATH}?q=section_12`, { theme: 'light', width, api });
    await expect(page.getByText('16 of 1204 tools')).toBeVisible();
    expect(await actionLines(page)).toEqual([
      lines(['Connected', 'Replace the token'], ['Disconnect', '16 of 1204 tools']),
    ]);
    expect(await overflow(page, 'html, article')).toEqual([0, 0]);
  });
}

/** How far the focus ring of a button reaches, and the room to the nearest edge that cuts it. */
const ringAndRoom = (button: Locator) =>
  button.evaluate((element) => {
    const { outlineStyle, outlineWidth, outlineOffset } = getComputedStyle(element);
    const own = element.getBoundingClientRect();
    const card = element.closest('article')!.getBoundingClientRect();
    return {
      ring: outlineStyle === 'none' ? 0 : parseFloat(outlineWidth) + parseFloat(outlineOffset),
      // Inside the card's border of one pixel.
      room: Math.min(
        own.left - card.left - 1,
        card.right - 1 - own.right,
        card.bottom - 1 - own.bottom,
      ),
    };
  });

for (const width of [320, 390]) {
  test(`tools: without the sign-ins the lines start at the edge at ${width}px`, async ({
    page,
    visual,
  }) => {
    const api = answer(send(SERVICES), broken);
    await visual.open(PATH, { theme: 'light', width, api });
    await listed(page);
    expect(await actionLines(page)).toEqual([
      lines(['24 tools']),
      lines(['5 tools']),
      lines(['4 tools']),
      lines(['3 tools']),
      lines(['1 tool']),
      lines(['2 tools']),
      lines(['1204 tools']),
      lines(['No tools']),
      lines(['3 tools']),
      lines(['2 tools']),
    ]);
    expect(await overflow(page, 'html, article')).toEqual(Array.from({ length: 11 }, () => 0));
  });

  test(`tools: without the tools the actions stand in steady lines at ${width}px`, async ({
    page,
    visual,
  }) => {
    const api = answer(broken, send(SIGN_INS));
    await visual.open(PATH, { theme: 'light', width, api });
    await expect(page.getByRole('article')).toHaveCount(8);
    expect(await actionLines(page)).toEqual([
      lines(['Connected', 'Sign in again'], ['Disconnect']),
      lines(['Not connected', 'Connect']),
      lines(['Sign-in expired', 'Sign in again'], ['Disconnect']),
      lines(['Connected', 'Replace the token'], ['Disconnect']),
      lines(['Sign-in expired', 'Sign in again'], ['Disconnect']),
      lines(['Not connected', 'Connect']),
      lines(['Not connected', 'Connect']),
      lines(['Connected', 'Sign in again'], ['Disconnect']),
    ]);
    expect(await overflow(page, 'html, article')).toEqual(Array.from({ length: 9 }, () => 0));
  });

  test(`tools: the card does not cut a button of the second line at ${width}px`, async ({
    page,
    visual,
  }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await listed(page);
    const gitlab = page.getByRole('article', { name: 'GitLab' });
    // As the keyboard does: the focus ring is not drawn after a click.
    await gitlab.getByRole('button', { name: 'Sign in again to GitLab' }).focus();
    const checkNext = async (name: string) => {
      await page.keyboard.press('Tab');
      const button = gitlab.getByRole('button', { name, exact: true });
      await expect(button).toBeFocused();
      const { ring, room } = await ringAndRoom(button);
      expect(ring).toBeGreaterThan(0);
      expect(room).toBeGreaterThanOrEqual(ring);
    };
    await checkNext('Disconnect GitLab');
    await checkNext('24 tools, GitLab');
  });
}

for (const width of [390, 1280]) {
  test(`tools: the monogram stands at the top at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await listed(page);
    const tops = await page
      .locator('article')
      .evaluateAll((cards) =>
        cards.map(
          (card) =>
            card.querySelector('[aria-hidden]')!.getBoundingClientRect().top -
            card.getBoundingClientRect().top,
        ),
      );
    // The border and the padding of the card.
    expect(tops).toEqual(tops.map(() => 15));
  });
}
