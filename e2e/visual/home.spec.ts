import type { Page } from '@playwright/test';
import {
  ADMIN,
  EXPIRING,
  FAILING,
  GRANTS,
  HOME_SERVICES,
  HOME_SIGN_INS,
  manySkills,
  MEMBER,
  NEVER_CALLED,
  NEW_TOKEN,
  NO_CALLS,
  REVIEWED_FOLDERS,
  reviews,
  SKILL_SET,
  token,
  TOKENS,
  USAGE,
  USAGE_WITHOUT_FAILURES,
  WORKING_SERVERS,
} from '../../apps/web/visual/data.ts';
import {
  broken,
  comeBack,
  expect,
  expectNoOverflow,
  LOOKS,
  overflow,
  send,
  silent,
  test,
  type Api,
} from './page.ts';

const PATH = '/';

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
  'GET /api/usage': send(USAGE_WITHOUT_FAILURES),
};
/** More of everything than the page lists. */
const many: Api = {
  ...all,
  'GET /api/tokens': send([
    ...TOKENS,
    ...Array.from({ length: 6 }, (_, i) =>
      token(`old-laptop-${i + 1}`, { expiresAt: `2026-12-${26 + (i % 5)}T10:00:00Z` }),
    ),
  ]),
  'GET /api/reviews': send(reviews(7)),
  'GET /api/skill-set': send(manySkills(7)),
};
const noAgents: Api = { 'GET /api/oauth/grants': send([]), 'GET /api/tokens': send([]) };

/** An administrator, whose Home also asks what is wrong with the gateway: nothing is. */
const administrator: Api = {
  ...all,
  'GET /api/auth/me': send(ADMIN),
  'GET /api/servers': send(WORKING_SERVERS),
  'GET /api/calls/failing': send([]),
  'GET /api/users/expiring-tokens': send([]),
};
/** One server whose calls fail and two tokens. */
const withProblems: Api = {
  ...administrator,
  'GET /api/calls/failing': send(FAILING),
  'GET /api/users/expiring-tokens': send(EXPIRING),
};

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

const withNewToken: Api = { ...all, 'POST /api/tokens': send(NEW_TOKEN, 201) };
const createToken = async (page: Page, agent: string) => {
  const dialog = agentDialog(page);
  await dialog.getByRole('radio', { name: agent }).click();
  await dialog.getByRole('button', { name: 'My agent has no browser, use a token' }).click();
  await dialog.getByRole('textbox', { name: 'Name' }).fill('laptop');
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(dialog.getByText('The token is shown only once')).toBeVisible();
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

  test(`home, nothing waits, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: calm });
    await loaded(page, 'Everything works');
    await visual.expectPicture(`home-calm-${look}`, { fullPage: true });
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

  test(`Codex with a new token, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: withNewToken });
    await ordinary(page);
    await connectAgent(page);
    await createToken(page, 'Codex');
    await visual.expectPicture(`home-agent-token-${look}`);
  });
}

for (const agent of ['Codex', 'Another agent']) {
  const name = agent === 'Codex' ? 'codex' : 'other';
  test(`${agent} that signs in through the browser`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width: 1280, api: all });
    await ordinary(page);
    await connectAgent(page);
    await agentDialog(page).getByRole('radio', { name: agent }).click();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`home-agent-${name}-light-1280`);
  });
}

// Two commands, and one with the token in it.
for (const { theme, width, look } of [LOOKS[0]!, LOOKS.at(-1)!]) {
  test(`OpenCode that signs in through the browser, ${theme}, ${width}px`, async ({
    page,
    visual,
  }) => {
    await visual.open(PATH, { theme, width, api: all });
    await ordinary(page);
    await connectAgent(page);
    await agentDialog(page).getByRole('radio', { name: 'OpenCode' }).click();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`home-agent-opencode-${look}`);
  });

  test(`OpenCode with a new token, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: withNewToken });
    await ordinary(page);
    await connectAgent(page);
    await createToken(page, 'OpenCode');
    await visual.expectPicture(`home-agent-token-opencode-${look}`);
  });
}

test('another agent with a new token', async ({ page, visual }) => {
  await visual.open(PATH, { theme: 'light', width: 1280, api: withNewToken });
  await ordinary(page);
  await connectAgent(page);
  await createToken(page, 'Another agent');
  await visual.expectPicture('home-agent-token-other-light-1280');
});

const STATES: { name: string; api: Api; shows: string; alerts?: number }[] = [
  { name: 'many', api: many, shows: '15 things need you' },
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
      ...administrator,
      ...calm,
      ...noAgents,
      'GET /api/auth/me': send(ADMIN),
      'GET /api/servers': send([]),
      'GET /api/skill-set': send([]),
      'GET /api/usage': send(NO_CALLS),
      'GET /api/catalog': send([]),
      'GET /api/connections': send([]),
    },
    shows: 'Add a server',
  },
  {
    // A member can only wait for the administrator.
    name: 'no-services-member',
    api: {
      ...calm,
      'GET /api/usage': send(NO_CALLS),
      'GET /api/catalog': send([]),
      'GET /api/connections': send([]),
    },
    shows: 'No services yet',
  },
  {
    name: 'not-connected',
    api: {
      ...calm,
      'GET /api/catalog': send(HOME_SERVICES.filter(({ slug }) => slug === 'jira')),
      'GET /api/connections': send(HOME_SIGN_INS.filter(({ server }) => server === 'jira')),
      'GET /api/usage': send(NO_CALLS),
    },
    shows: 'No service connected',
  },
  {
    // The numbers are there; which services were used most is not known.
    name: 'part-failed',
    api: { ...all, 'GET /api/catalog': broken },
    shows: 'Home',
    alerts: 1,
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

test('home, the guide was left', async ({ page, visual }) => {
  const api = { ...calm, ...noAgents, 'GET /api/usage': send(NEVER_CALLED) };
  await visual.open(PATH, { theme: 'light', width: 1280, api });
  await page.getByRole('button', { name: 'Skip the guide' }).click();
  await loaded(page, 'No agent connected yet');
  await page.mouse.move(0, 0);
  await visual.expectPicture('home-guide-left-light-1280', { fullPage: true });
});

test('home, out of date', async ({ page, visual }) => {
  const api = { ...all };
  await visual.open(PATH, { theme: 'light', width: 1280, api });
  await ordinary(page);
  for (const request of Object.keys(api)) if (request !== 'GET /api/auth/me') api[request] = broken;
  await comeBack(page);
  await expect(page.getByText('Your calls may be out of date')).toBeVisible();
  await loaded(page, 'Home');
  await expect(page.getByText(/may be out of date/)).toHaveCount(7);
  await visual.expectPicture('home-stale-light-1280', { fullPage: true });
});

test('home, loading', async ({ page, visual }) => {
  const parts = Object.keys(all).filter((request) => request !== 'GET /api/auth/me');
  const api = { ...all, ...Object.fromEntries(parts.map((request) => [request, silent])) };
  await visual.open(PATH, { theme: 'light', width: 1280, api });
  await title(page, 'Home');
  // The week, the agents and the skills.
  await expect(page.getByText('Loading…')).toHaveCount(3);
  await visual.expectPicture('home-loading-light-1280', { fullPage: true });
});

for (const width of [320, 360, 390, 768, 820, 900, 1100]) {
  test(`home: nothing scrolls sideways at ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width, api: many });
    await loaded(page, '15 things need you');
    // The page, its parts and every row of them.
    const sizes = await overflow(page, 'html, section, section li');
    expect(sizes.length).toBeGreaterThan(15);
    expect(sizes).toEqual(sizes.map(() => 0));
  });
}

for (const { theme, width, look } of LOOKS.filter(({ look: l }) => l !== 'dark-390')) {
  test(`home of an administrator with problems in the gateway, ${look}`, async ({
    page,
    visual,
  }) => {
    await visual.open(PATH, { theme, width, api: withProblems });
    await loaded(page, '4 things need you');
    await expect(page.getByText('3 problems in the gateway')).toBeVisible();
    await visual.expectPicture(`home-gateway-${look}`, { fullPage: true });
  });
}

test('home of an administrator with problems in the gateway: nothing scrolls sideways', async ({
  page,
  visual,
}) => {
  await visual.open(PATH, { theme: 'light', width: 900, api: withProblems });
  await loaded(page, '4 things need you');
  await expect(page.getByText('3 problems in the gateway')).toBeVisible();
  await expectNoOverflow(page, 'html, section, section li');
});

test('the dialog of an agent: nothing scrolls sideways', async ({ page, visual }) => {
  const parts = 'html, [role="dialog"], [role="dialog"] div:not(:has(> input))';
  await visual.open(PATH, { theme: 'light', width: 900, api: withNewToken });
  await ordinary(page);
  await connectAgent(page);
  await expectNoOverflow(page, parts);
  await createToken(page, 'Codex');
  await expectNoOverflow(page, parts);
});
