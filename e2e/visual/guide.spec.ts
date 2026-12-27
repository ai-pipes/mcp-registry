import type { Page } from '@playwright/test';
import {
  FIRST_CALL,
  FIRST_CALL_FAILED,
  GRANTS,
  HOME_SERVICES,
  HOME_SIGN_INS,
  MEMBER,
  NEVER_CALLED,
  NEW_TOKEN,
  SERVICES,
  SIGN_INS,
  SKILL_SET,
  token,
} from '../../apps/web/visual/data.ts';
import {
  broken,
  comeBack,
  expect,
  expectNoOverflow,
  LOOKS,
  send,
  silent,
  test,
  type Api,
} from './page.ts';

// The guide on Home, for a person whose agents have never made a call.
const PATH = '/';
const signIns = (of: typeof SIGN_INS, status: 'missing' | 'ready') =>
  send(of.map((c) => ({ ...c, status })));
const only = (...slugs: string[]): Api => ({
  'GET /api/catalog': send(SERVICES.filter(({ slug }) => slugs.includes(slug))),
  'GET /api/connections': signIns(
    SIGN_INS.filter(({ server }) => slugs.includes(server)),
    'missing',
  ),
});

const fresh: Api = {
  'GET /api/auth/me': send(MEMBER),
  'GET /api/catalog': send(HOME_SERVICES),
  'GET /api/connections': signIns(HOME_SIGN_INS, 'missing'),
  'GET /api/oauth/grants': send([]),
  'GET /api/tokens': send([]),
  'GET /api/skill-set': send(SKILL_SET),
  'GET /api/folders': send([]),
  'GET /api/usage': send(NEVER_CALLED),
};
const withAgent: Api = { ...fresh, 'GET /api/oauth/grants': send(GRANTS.slice(0, 1)) };
/** GitLab, Figma and Notion are ready, Confluence has expired. */
const someReady: Api = { ...withAgent, 'GET /api/connections': send(HOME_SIGN_INS) };
const allReady: Api = { ...withAgent, 'GET /api/connections': signIns(HOME_SIGN_INS, 'ready') };

const STEPS = {
  agent: 'Connect your agent',
  services: 'Sign in to your services',
  questions: 'Ask your agent something',
};
const header = (page: Page, step: keyof typeof STEPS) =>
  page.getByRole('heading', { level: 2 }).getByRole('button', { name: STEPS[step] });
/** The guide with this step open. */
const opened = async (page: Page, step: keyof typeof STEPS) => {
  await expect(page.getByRole('heading', { level: 1, name: 'Welcome, Daniel' })).toBeVisible();
  await expect(header(page, step)).toHaveAttribute('aria-expanded', 'true');
};
const goTo = async (page: Page, step: keyof typeof STEPS) => {
  await header(page, step).click();
  await opened(page, step);
};
const press = async (page: Page, name: string) => {
  await page.getByRole('button', { name, exact: true }).click();
};

const typeName = async (page: Page) => {
  await press(page, 'My agent has no browser, use a token');
  await page.getByRole('textbox', { name: 'Name' }).fill('laptop');
};
const createToken = async (page: Page, api: Api) => {
  await opened(page, 'agent');
  await typeName(page);
  api['GET /api/tokens'] = send([token('laptop')]);
  await press(page, 'Create');
  await expect(page.getByText('The token is shown only once')).toBeVisible();
  await expect(page.getByText('Waiting for “laptop”')).toBeVisible();
};
const tokenIsUsed = async (page: Page, api: Api) => {
  api['GET /api/tokens'] = send([token('laptop', { lastUsedAt: '2026-12-25T18:16:00Z' })]);
  await comeBack(page);
  await expect(page.getByText('“laptop” is connected.', { exact: true })).toBeVisible();
};
const firstCall = async (page: Page, api: Api, usage = FIRST_CALL) => {
  await goTo(page, 'questions');
  api['GET /api/usage'] = send(usage);
  await comeBack(page);
};
const withNewToken: Api = { ...fresh, 'POST /api/tokens': send(NEW_TOKEN, 201) };

interface State {
  name: string;
  api: Api;
  /** To the state, from the page with its first answers; `api` may be changed on the way. */
  reach: (page: Page, api: Api) => Promise<void>;
}

const MAIN: State[] = [
  { name: 'agent', api: fresh, reach: (page) => opened(page, 'agent') },
  { name: 'token', api: withNewToken, reach: createToken },
  { name: 'services', api: someReady, reach: (page) => opened(page, 'services') },
  { name: 'questions', api: allReady, reach: (page) => opened(page, 'questions') },
  {
    name: 'end',
    api: someReady,
    reach: async (page, api) => {
      await firstCall(page, api);
      await expect(
        page.getByText('Claude Code has made its first call through the gateway, to GitLab.', {
          exact: true,
        }),
      ).toBeVisible();
    },
  },
];

const OTHERS: State[] = [
  {
    name: 'agent-codex',
    api: fresh,
    reach: async (page) => {
      await page.getByRole('radio', { name: 'Codex' }).click();
    },
  },
  {
    name: 'agent-other',
    api: fresh,
    reach: async (page) => {
      await page.getByRole('radio', { name: 'Another agent' }).click();
    },
  },
  {
    name: 'form',
    api: fresh,
    reach: async (page) => {
      await typeName(page);
    },
  },
  {
    name: 'creating',
    api: { ...fresh, 'POST /api/tokens': silent },
    reach: async (page) => {
      await typeName(page);
      await press(page, 'Create');
      await goTo(page, 'services');
      await expect(page.getByText('Your token is being created in step 1.')).toBeVisible();
    },
  },
  {
    name: 'token-codex',
    api: withNewToken,
    reach: async (page, api) => {
      await createToken(page, api);
      await page.getByRole('radio', { name: 'Codex' }).click();
    },
  },
  {
    // The agent came with the token, which stays until the person goes on.
    name: 'token-used',
    api: withNewToken,
    reach: async (page, api) => {
      await createToken(page, api);
      await tokenIsUsed(page, api);
    },
  },
  {
    name: 'token-services',
    api: withNewToken,
    reach: async (page, api) => {
      await createToken(page, api);
      await goTo(page, 'services');
    },
  },
  {
    name: 'token-finish',
    api: withNewToken,
    reach: async (page, api) => {
      await createToken(page, api);
      await tokenIsUsed(page, api);
      await firstCall(page, api);
      await expect(page.getByRole('button', { name: 'Finish' })).toBeVisible();
      await expect(header(page, 'agent')).toContainText('“laptop” is connected');
    },
  },
  {
    name: 'check-failed',
    api: fresh,
    reach: async (page, api) => {
      await opened(page, 'agent');
      api['GET /api/tokens'] = broken;
      await comeBack(page);
      await expect(page.getByText(/^The last check did not work/)).toBeVisible();
    },
  },
  {
    // Nobody used the page for ten minutes.
    name: 'stopped',
    api: fresh,
    reach: async (page) => {
      await opened(page, 'agent');
      await page.mouse.move(0, 0);
      await page.clock.fastForward('10:01');
      await expect(page.getByRole('button', { name: 'Check now' })).toBeVisible();
    },
  },
  {
    // The person went on from step 1 before the answer.
    name: 'token-failed',
    api: { ...fresh, 'POST /api/tokens': broken },
    reach: async (page, api) => {
      let refuse!: () => void;
      const asked = new Promise<void>((resolve) => (refuse = resolve));
      api['POST /api/tokens'] = async (route) => {
        await asked;
        await broken(route);
      };
      await typeName(page);
      await press(page, 'Create');
      await goTo(page, 'services');
      refuse();
      await expect(page.getByText(/^Your token could not be created/).last()).toBeVisible();
    },
  },
  {
    name: 'connected',
    api: withAgent,
    reach: async (page) => {
      await opened(page, 'services');
      await goTo(page, 'agent');
    },
  },
  {
    name: 'services-many',
    api: {
      ...withAgent,
      'GET /api/catalog': send(SERVICES),
      'GET /api/connections': signIns(SIGN_INS, 'missing'),
    },
    reach: (page) => opened(page, 'services'),
  },
  {
    name: 'services-none',
    api: { ...withAgent, ...only('grafana', 'clickhouse') },
    reach: async (page) => {
      await opened(page, 'questions');
      await goTo(page, 'services');
    },
  },
  { name: 'questions-no-agent', api: fresh, reach: (page) => goTo(page, 'questions') },
  {
    // No service has a tool that says it only reads.
    name: 'questions-no-reading',
    api: { ...withAgent, ...only('slack') },
    reach: async (page) => {
      await opened(page, 'questions');
      await expect(page.getByText(/^Call one of the Slack tools and tell me/)).toBeVisible();
    },
  },
  {
    name: 'questions-no-service',
    api: { ...withAgent, ...only('jira', 'confluence') },
    reach: (page) => goTo(page, 'questions'),
  },
  {
    name: 'end-failed',
    api: { ...withAgent, ...only('jira', 'grafana') },
    reach: async (page, api) => {
      await firstCall(page, api, FIRST_CALL_FAILED);
      await expect(
        page.getByText(
          'Claude Code has made its first call through the gateway, to Jira. The call did not work: you are not signed in to Jira.',
          { exact: true },
        ),
      ).toBeVisible();
    },
  },
];

const picture = (
  { name, api: from, reach }: State,
  { theme, width, look }: Pick<(typeof LOOKS)[number], 'theme' | 'width' | 'look'>,
) =>
  test(`the guide, ${name}, ${theme}, ${width}px`, async ({ page, visual }) => {
    const api = { ...from };
    await visual.open(PATH, { theme, width, api });
    await reach(page, api);
    await page.mouse.move(0, 0);
    // Animations stand still in a picture, so the dot of a waiting line is always drawn in full.
    await visual.expectPicture(`home-guide-${name}-${look}`, { fullPage: true });
  });

for (const state of MAIN) for (const look of LOOKS) picture(state, look);
for (const state of OTHERS) picture(state, { theme: 'light', width: 1280, look: 'light-1280' });

for (const reducedMotion of ['reduce', 'no-preference'] as const) {
  test(`the dot of a waiting line with the setting "${reducedMotion}"`, async ({
    page,
    visual,
  }) => {
    await page.emulateMedia({ reducedMotion });
    await visual.open(PATH, { theme: 'light', width: 1280, api: fresh });
    const waiting = page.getByRole('status').filter({ hasText: 'This page notices your agent' });
    const dot = waiting.locator('[aria-hidden]');
    await expect(dot).toHaveCSS('animation-name', reducedMotion === 'reduce' ? 'none' : 'pulse');
  });
}

for (const { name, api: from, reach } of [...MAIN, ...OTHERS]) {
  test(`the guide, ${name}: nothing scrolls sideways`, async ({ page, visual }) => {
    const api = { ...from };
    await visual.open(PATH, { theme: 'light', width: 900, api });
    await reach(page, api);
    await expectNoOverflow(page, 'html, section, section li, section code');
  });
}
