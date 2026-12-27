import type { Page, Route } from '@playwright/test';
import {
  ADMIN,
  GRANTS,
  HOME_SERVICES,
  HOME_SIGN_INS,
  MEMBER,
  NO_CALLS,
  REVIEWED_FOLDERS,
  reviews,
  SKILL_SET,
  token,
  TOKENS,
  USAGE,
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
  'GET /api/usage': send(USAGE),
};
const calm: Api = {
  ...all,
  'GET /api/connections': send(HOME_SIGN_INS.filter(({ status }) => status === 'ready')),
  'GET /api/tokens': send(TOKENS.slice(1)),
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
const ordinary = (page: Page) => loaded(page, '3 things need you');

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
    await expect(page.getByText('Sign in to Confluence again')).toBeVisible();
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
    name: 'calm',
    api: calm,
    shows: 'Everything works',
  },
  {
    name: 'no-calls',
    api: { ...calm, 'GET /api/usage': send(NO_CALLS) },
    shows: 'Everything works',
  },
  {
    name: 'no-agent',
    api: { ...calm, ...noAgents },
    shows: 'No agent connected',
  },
  {
    name: 'no-services',
    api: {
      ...calm,
      ...noAgents,
      'GET /api/auth/me': send(ADMIN),
      'GET /api/skill-set': send([]),
      'GET /api/usage': send(NO_CALLS),
      'GET /api/catalog': send([]),
      'GET /api/connections': send([]),
    },
    shows: 'Add a server',
  },
  {
    name: 'errors',
    api: { ...all, 'GET /api/connections': broken, 'GET /api/usage': broken },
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
  // The week, the agents and the skills.
  await expect(page.getByText('Loading…')).toHaveCount(3);
  await visual.expectPicture('home-loading-light-1280', { fullPage: true });
});

for (const width of [320, 360, 390, 768, 820, 1100]) {
  test(`home: nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: all });
    await ordinary(page);
    // The page, its parts and every row of them.
    const sizes = await overflow(page, 'html, section, section li');
    expect(sizes.length).toBeGreaterThan(15);
    expect(sizes).toEqual(sizes.map(() => 0));
  });
}
