import type { Page } from '@playwright/test';
import {
  GRANTS,
  MEMBER,
  token,
  TOKENS,
  TOKENS_TO_RENEW,
  TOKENS_WITH_OLD,
} from '../../apps/web/visual/data.ts';
import { PARTS } from './artifact.ts';
import {
  broken,
  expect,
  expectNoOverflow,
  LOOKS,
  lost,
  refused,
  rest,
  send,
  silent,
  test,
  TWO_LOOKS,
  type Api,
} from './page.ts';

// My agents, and its dialogs up to the value of a token (tokens.spec.ts has those that show it).
const PATH = '/tokens';
const usual: Api = {
  'GET /api/auth/me': send(MEMBER),
  'GET /api/tokens': send(TOKENS),
  'GET /api/oauth/grants': send(GRANTS),
};

const press = (page: Page, name: string) => page.getByRole('button', { name, exact: true }).click();
const shown = (page: Page, text: string | RegExp) =>
  expect(page.getByText(text).first()).toBeVisible();
const row = (page: Page, name: RegExp) => expect(page.getByRole('row', { name })).toBeVisible();
/** Both lists are there. */
async function opened(page: Page) {
  await row(page, /^Cursor/);
  await row(page, /^laptop/);
}

interface State {
  name: string;
  api: Api;
  reach: (page: Page) => Promise<void>;
  /** A dialog is drawn on the screen, not on the whole page. */
  dialog?: boolean;
}

const MAIN: State[] = [
  {
    name: 'agents',
    api: usual,
    reach: async (page) => {
      await opened(page);
      await shown(page, 'Token “nightly-reports” expires on');
    },
  },
];

const OTHERS: State[] = [
  {
    name: 'agents-several-expire',
    api: { ...usual, 'GET /api/tokens': send(TOKENS_TO_RENEW) },
    reach: async (page) => {
      await opened(page);
      await shown(page, '2 tokens expire within 14 days');
    },
  },
  {
    name: 'agents-old-tokens',
    api: { ...usual, 'GET /api/tokens': send(TOKENS_WITH_OLD) },
    reach: async (page) => {
      await opened(page);
      await press(page, 'Show 2 old tokens');
      await row(page, /^old-laptop/);
    },
  },
  {
    name: 'agents-nothing',
    api: { ...usual, 'GET /api/tokens': send([]), 'GET /api/oauth/grants': send([]) },
    reach: async (page) => {
      await shown(page, 'No tokens yet.');
      await shown(page, /^None\. Choose/);
    },
  },
  {
    name: 'agents-loading',
    api: { ...usual, 'GET /api/tokens': silent, 'GET /api/oauth/grants': silent },
    reach: (page) => shown(page, 'Signed in through the browser'),
  },
  {
    name: 'agents-part-failed',
    api: { ...usual, 'GET /api/oauth/grants': broken },
    reach: async (page) => {
      await row(page, /^laptop/);
      await shown(page, 'These agents could not be loaded');
    },
  },
  {
    name: 'agents-browser-off',
    api: { ...usual, 'GET /api/oauth/grants': refused(404, 'not_found') },
    reach: async (page) => {
      await row(page, /^laptop/);
      await expect(page.getByText('Signed in through the browser')).toHaveCount(0);
    },
  },
  {
    name: 'token-errors',
    dialog: true,
    api: usual,
    reach: async (page) => {
      await opened(page);
      await press(page, 'Create a token');
      await page.getByRole('textbox', { name: 'Works for, days' }).fill('soon');
      await press(page, 'Create');
      await shown(page, 'Enter a name');
      await shown(page, 'Enter a whole number of days, 1 or more');
    },
  },
  {
    name: 'token-unanswered',
    dialog: true,
    api: { ...usual, 'POST /api/tokens': lost },
    reach: async (page) => {
      await opened(page);
      await press(page, 'Create a token');
      await page.getByRole('textbox', { name: 'Name' }).fill('desktop');
      await press(page, 'Create');
      await shown(page, 'The gateway did not answer');
      await expect(page.getByRole('button', { name: 'Create', exact: true })).toBeEnabled();
    },
  },
  {
    name: 'token-renew',
    dialog: true,
    api: usual,
    reach: async (page) => {
      await opened(page);
      // That of the bar.
      await page.getByRole('button', { name: 'Renew token nightly-reports' }).first().click();
      await expect(
        page.getByRole('dialog', { name: 'Renew token “nightly-reports”?' }),
      ).toBeVisible();
    },
  },
];

for (const [states, looks] of [
  [MAIN, LOOKS],
  [OTHERS, TWO_LOOKS],
] as const) {
  for (const { name, api, reach, dialog = false } of states) {
    for (const { theme, width, look } of looks) {
      test(`${name}, ${look}`, async ({ page, visual }) => {
        await visual.open(PATH, { theme, width, api });
        await reach(page);
        await rest(page);
        await visual.expectPicture(`${name}-${look}`, { fullPage: !dialog });
      });
    }
  }
}

test('My agents: nothing scrolls sideways', async ({ page, visual }) => {
  const long = 'a-name-without-a-place-to-break'.replaceAll('-', '').repeat(3);
  const api: Api = {
    ...usual,
    'GET /api/tokens': send([
      ...TOKENS_WITH_OLD.slice(1),
      token(long, { expiresAt: '2027-01-04T10:00:00Z' }),
    ]),
    'GET /api/oauth/grants': send([...GRANTS, { ...GRANTS[0], id: 'g3', clientName: long }]),
  };
  await visual.open(PATH, { theme: 'light', width: 900, api });
  await opened(page);
  await press(page, 'Show 2 old tokens');
  await shown(page, `Token “${long}” expires on`);
  await expectNoOverflow(page, `${PARTS}, table, td`);
});
