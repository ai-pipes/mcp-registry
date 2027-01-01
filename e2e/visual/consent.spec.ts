import type { Page } from '@playwright/test';
import {
  ADMIN,
  ASKS,
  ASKS_FROM_COMPUTER,
  ASKS_FROM_SITE,
  MEMBER,
} from '../../apps/web/visual/data.ts';
import { PARTS } from './artifact.ts';
import {
  broken,
  comeBack,
  expect,
  expectNoOverflow,
  LOOKS,
  lost,
  refused,
  rest,
  send,
  test,
  TWO_LOOKS,
  type Api,
} from './page.ts';

// The page on which a person lets an agent in, and that of a sign-in the gateway could not start.
const CONSENT = '/consent?request=example';
const ERROR = '/consent/error?code=invalid_client';

const asked = (view: typeof ASKS): Api => ({
  'GET /api/auth/me': send(MEMBER),
  'POST /api/oauth/authorization': send(view),
});
const unanswered = (answer: Api[string]): Api => ({
  ...asked(ASKS),
  'POST /api/oauth/authorization': answer,
});

const title = (page: Page, name: string) =>
  expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
const shown = (page: Page, text: string | RegExp) =>
  expect(page.getByText(text).first()).toBeVisible();

interface State {
  name: string;
  path?: string;
  api: Api;
  /** To the state, from the opened page; `api` may be changed on the way. */
  reach: (page: Page, api: Api) => Promise<void>;
}

const MAIN: State[] = [
  {
    name: 'consent',
    api: asked(ASKS),
    reach: async (page) => {
      await title(page, 'Cursor wants to connect');
      await shown(page, 'Nobody checked this name');
    },
  },
  {
    name: 'consent-error',
    path: ERROR,
    api: { 'GET /api/auth/me': refused(401, 'unauthenticated') },
    reach: (page) => title(page, 'The agent could not connect'),
  },
];

const OTHERS: State[] = [
  {
    name: 'consent-site',
    api: asked(ASKS_FROM_SITE),
    reach: (page) => shown(page, /^The name comes from a page on/),
  },
  {
    name: 'consent-computer',
    api: asked(ASKS_FROM_COMPUTER),
    reach: (page) => shown(page, 'Did you start this yourself?'),
  },
  {
    name: 'consent-changed',
    api: asked(ASKS),
    reach: async (page, api) => {
      await shown(page, MEMBER.name);
      api['GET /api/auth/me'] = send(ADMIN);
      await comeBack(page);
      await shown(page, 'The account changed');
      await shown(page, ADMIN.name);
    },
  },
  {
    name: 'consent-unsure',
    api: { ...asked(ASKS), 'POST /api/oauth/authorization/decision': lost },
    reach: async (page) => {
      await page.getByRole('button', { name: 'Allow' }).click();
      await shown(page, 'Your answer may not have gone through');
      await expect(page.getByRole('button', { name: 'Allow', exact: true })).toBeEnabled();
    },
  },
  {
    name: 'consent-closed',
    api: unanswered(refused(404, 'not_found')),
    reach: (page) => title(page, 'This request is no longer open'),
  },
  {
    name: 'consent-not-loaded',
    api: unanswered(broken),
    reach: (page) => expect(page.getByRole('button', { name: 'Try again' })).toBeVisible(),
  },
];

for (const [states, looks] of [
  [MAIN, LOOKS],
  [OTHERS, TWO_LOOKS],
] as const) {
  for (const { name, path = CONSENT, api: answers, reach } of states) {
    for (const { theme, width, look } of looks) {
      test(`${name}, ${look}`, async ({ page, visual }) => {
        const api = { ...answers };
        await visual.open(path, { theme, width, api });
        await reach(page, api);
        await rest(page);
        await visual.expectPicture(`${name}-${look}`, { fullPage: true });
      });
    }
  }
}

test('an agent with long names: nothing scrolls sideways', async ({ page, visual }) => {
  const host = `${'a-long-name-of-a-host.'.repeat(4)}example.com`;
  const api = asked({
    ...ASKS,
    clientName: 'AnAgentWithALongName'.repeat(4),
    clientUri: `https://${host}/${'path'.repeat(20)}`,
    redirectHost: `${host}:33418`,
  });
  await visual.open(CONSENT, { theme: 'light', width: 900, api });
  await shown(page, 'Nobody checked this name');
  await expectNoOverflow(page, PARTS);
});

test('an agent that could not connect: nothing scrolls sideways', async ({ page, visual }) => {
  const api = { 'GET /api/auth/me': send(MEMBER) };
  await visual.open(ERROR, { theme: 'light', width: 900, api });
  await title(page, 'The agent could not connect');
  await expectNoOverflow(page, PARTS);
});
