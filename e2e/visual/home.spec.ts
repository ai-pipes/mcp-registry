import type { Page, Route } from '@playwright/test';
import {
  ADMIN,
  GRANTS,
  HOME_SERVICES,
  HOME_SIGN_INS,
  MEMBER,
  REVIEWED_FOLDERS,
  reviews,
  SKILL_SET,
  token,
  TOKENS,
} from '../../apps/web/visual/data.ts';
import { expect, LOOKS, overflow, test, type Api } from './page.ts';

const PATH = '/';
const send =
  (json: unknown, status = 200) =>
  (route: Route) =>
    route.fulfill({ status, json });
const broken = send({ error: { code: 'internal', message: 'internal' } }, 500);
// Never answered.
const silent = () => {};

/** A person who reviews in one folder. */
const all: Api = {
  'GET /api/auth/me': send(MEMBER),
  'GET /api/catalog': send(HOME_SERVICES),
  'GET /api/connections': send(HOME_SIGN_INS),
  'GET /api/oauth/grants': send(GRANTS),
  'GET /api/tokens': send(TOKENS),
  'GET /api/skill-set': send(SKILL_SET),
  'GET /api/folders': send(REVIEWED_FOLDERS),
  'GET /api/reviews': send(reviews(1)),
};
const nothingWaits: Api = {
  'GET /api/skill-set': send([]),
  'GET /api/reviews': send([]),
};
const noAgents: Api = { 'GET /api/oauth/grants': send([]), 'GET /api/tokens': send([]) };

const title = (page: Page, name: string) =>
  expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
/** Every part has its answer. */
const loaded = async (page: Page, name: string) => {
  await title(page, name);
  await expect(page.getByText('Loading…')).toHaveCount(0);
};
const ordinary = (page: Page) => loaded(page, '3 services need your sign-in');

const agentDialog = (page: Page) => page.getByRole('dialog', { name: 'Connect an agent' });
const connectAgent = async (page: Page) => {
  await page.getByRole('button', { name: 'Connect an agent' }).click();
  await expect(agentDialog(page)).toBeVisible();
  await page.mouse.move(0, 0);
};

for (const { theme, width, look } of LOOKS) {
  test(`home, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: all });
    await ordinary(page);
    const services = page.getByRole('list', { name: 'Your services' });
    const states = ['Connected', 'Works right away', 'Sign-in expired', 'Not connected'];
    await Promise.all(
      states.map((state) =>
        expect(services.getByText(state, { exact: true }).first()).toBeVisible(),
      ),
    );
    await expect(page.getByText('Token “nightly-reports” expires in 9 days')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Review deploy-docker' })).toBeVisible();
    await visual.expectPicture(`home-${look}`, { fullPage: true });
  });

  test(`an agent that signs in through the browser, ${theme}, ${width}px`, async ({
    page,
    visual,
  }) => {
    await visual.open(PATH, { theme, width, api: all });
    await ordinary(page);
    await connectAgent(page);
    await visual.expectPicture(`home-agent-${look}`);
  });

  test(`an agent with a new token, ${theme}, ${width}px`, async ({ page, visual }) => {
    const { id, prefix, expiresAt } = token('ci');
    const created = { id, prefix, expiresAt, token: 'sk_example-only-this-is-not-a-real-token' };
    const api = { ...all, 'POST /api/tokens': send(created, 201) };
    await visual.open(PATH, { theme, width, api });
    await ordinary(page);
    await connectAgent(page);
    const dialog = agentDialog(page);
    await dialog.getByRole('radio', { name: 'Another agent' }).click();
    await dialog.getByRole('button', { name: 'My agent has no browser, use a token' }).click();
    await dialog.getByRole('textbox', { name: 'Name' }).fill('ci');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByText('The token is shown only once')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`home-agent-token-${look}`);
  });
}

const STATES: { name: string; api: Api; shows: string; alerts?: number }[] = [
  {
    name: 'first',
    api: { ...all, ...nothingWaits, ...noAgents },
    shows: 'Connect your first agent',
  },
  {
    name: 'no-services',
    api: {
      ...all,
      ...nothingWaits,
      ...noAgents,
      'GET /api/auth/me': send(ADMIN),
      'GET /api/catalog': send([]),
      'GET /api/connections': send([]),
    },
    shows: 'Add the first server',
  },
  {
    name: 'errors',
    api: { ...all, 'GET /api/connections': broken, 'GET /api/skill-set': broken },
    shows: 'Home',
    alerts: 2,
  },
];

for (const { name, api, shows, alerts = 0 } of STATES) {
  test(`home, ${name}`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width: 1280, api });
    await expect(page.getByRole('alert')).toHaveCount(alerts);
    await loaded(page, shows);
    await visual.expectPicture(`home-${name}-light-1280`, { fullPage: true });
  });
}

test('home, loading', async ({ page, visual }) => {
  const parts = Object.keys(all).filter((request) => request !== 'GET /api/auth/me');
  const api = { ...all, ...Object.fromEntries(parts.map((request) => [request, silent])) };
  await visual.open(PATH, { theme: 'light', width: 1280, api });
  await title(page, 'Home');
  // The agents, the services, the skills and what waits.
  await expect(page.getByText('Loading…')).toHaveCount(4);
  await visual.expectPicture('home-loading-light-1280', { fullPage: true });
});

const own = (name: string) => token(name, { lastUsedAt: '2026-12-24T21:15:00Z' });
const fiveAgents = ['one', 'two', 'three', 'four', 'five'].map(own);
/** The rows beside the lines; the row that connects an agent is one of the left ones. */
const MIXES: { name: string; api: Api; shows: string; left: number; right: number }[] = [
  {
    name: '5 agents and 6 services',
    api: all,
    shows: '3 services need your sign-in',
    left: 6,
    right: 6,
  },
  {
    name: 'no agents and 6 services',
    api: { ...all, ...noAgents },
    shows: 'Connect your first agent',
    left: 1,
    right: 6,
  },
  {
    name: '5 agents and 1 service',
    api: {
      ...all,
      'GET /api/oauth/grants': send([]),
      'GET /api/tokens': send(fiveAgents),
      'GET /api/catalog': send(HOME_SERVICES.slice(0, 1)),
      'GET /api/connections': send(HOME_SIGN_INS.slice(0, 1)),
    },
    shows: 'Your agents can use everything',
    left: 6,
    right: 1,
  },
];

/**
 * How far each line is from where it should end: at its row, from the edge of the row and from its
 * middle; at the gateway, from the middle of it. One item for each line.
 */
const lineEnds = (page: Page) =>
  page.locator('svg[data-slot="lines"]').evaluateAll((drawings) =>
    drawings.map((svg, i) => {
      const left = i === 0;
      const column = (left ? svg.previousElementSibling : svg.nextElementSibling)!;
      const rows = [...column.querySelectorAll('li')];
      const hub = (left ? svg.nextElementSibling : svg.previousElementSibling)!;
      const { top, bottom } = hub.getBoundingClientRect();
      const paths = [...svg.querySelectorAll('path')];
      return {
        rows: rows.length,
        lines: paths.map((path, n) => {
          const toScreen = path.getScreenCTM()!;
          const start = path.getPointAtLength(0).matrixTransform(toScreen);
          const end = path.getPointAtLength(path.getTotalLength()).matrixTransform(toScreen);
          const box = rows[n]!.getBoundingClientRect();
          return [
            Math.abs(start.x - (left ? box.right : box.left)),
            Math.abs(start.y - (box.top + box.bottom) / 2),
            Math.abs(end.y - (top + bottom) / 2),
          ];
        }),
      };
    }),
  );

for (const { name, api, shows, left, right } of MIXES) {
  for (const width of [900, 980, 1280]) {
    test(`home: the lines meet the middle of their rows, ${name}, ${width}px`, async ({
      page,
      visual,
    }) => {
      await visual.open(PATH, { theme: 'light', width, api });
      await loaded(page, shows);
      await page.evaluate(() => document.fonts.ready);
      const sides = await lineEnds(page);
      expect(sides.map(({ rows, lines }) => [rows, lines.length])).toEqual([
        [left, left],
        [right, right],
      ]);
      // Half of the line's own width.
      for (const { lines } of sides) expect(Math.max(...lines.flat())).toBeLessThan(0.9);
    });
  }
}

for (const width of [320, 390, 768, 900, 980]) {
  test(`home: nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await ordinary(page);
    // The page, its parts and every row of them.
    const sizes = await overflow(page, 'html, section, section li');
    expect(sizes.length).toBeGreaterThan(20);
    expect(sizes).toEqual(sizes.map(() => 0));
  });
}
