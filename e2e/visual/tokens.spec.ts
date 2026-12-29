import type { Page } from '@playwright/test';
import {
  ADMIN,
  GRANTS,
  MEMBER,
  NEW_TOKEN,
  NOBODY_CALLED,
  SERVICE_ACCOUNT,
  token,
  TOKENS,
} from '../../apps/web/visual/data.ts';
import { expect, expectNoOverflow, LOOKS, send, test, type Api } from './page.ts';

// The dialog that shows a new token once, with the choice of agent, in the three places that open it.
const AGENTS = { claude: 'Claude Code', codex: 'Codex' };
const LAPTOP = token('laptop');
const own: Api = {
  'GET /api/auth/me': send(MEMBER),
  'GET /api/tokens': send(TOKENS),
  'GET /api/oauth/grants': send(GRANTS),
  'POST /api/tokens': send(NEW_TOKEN, 201),
  [`POST /api/tokens/${LAPTOP.id}/rotate`]: send(NEW_TOKEN, 201),
};
const account = `/api/users/${SERVICE_ACCOUNT.id}`;
const ofService: Api = {
  'GET /api/auth/me': send(ADMIN),
  'GET /api/users': send([SERVICE_ACCOUNT]),
  [`GET ${account}/tokens`]: send(TOKENS.slice(1)),
  [`GET ${account}/connections`]: send([]),
  [`GET ${account}/servers`]: send([]),
  'GET /api/groups': send([]),
  'GET /api/calls/summary': send(NOBODY_CALLED),
  [`POST ${account}/tokens`]: send(NEW_TOKEN, 201),
};

const press = (page: Page, name: string) => page.getByRole('button', { name, exact: true }).click();
const create = async (page: Page) => {
  await press(page, 'Create token');
  await page.getByRole('textbox', { name: 'Name' }).fill('laptop');
  await press(page, 'Create');
};
const PLACES = {
  create: { path: '/tokens', api: own, open: create },
  rotate: {
    path: '/tokens',
    api: own,
    open: async (page: Page) => {
      await press(page, 'Rotate token laptop');
      await press(page, 'Rotate');
    },
  },
  service: { path: `/admin/service-accounts/${SERVICE_ACCOUNT.id}`, api: ofService, open: create },
};

/**
 * Draws the whole page anew. After the choice of an agent the browser draws only a part of the
 * dialog, and under load that part has other shades of grey on the edges of round corners.
 */
const redraw = async (page: Page) => {
  await page.evaluate(() =>
    Promise.allSettled(document.getAnimations().map((animation) => animation.finished)),
  );
  // Not `display`: that would start the animation of the dialog again.
  await ['0', ''].reduce(async (before, opacity) => {
    await before;
    await page.evaluate(
      (value) =>
        new Promise((drawn) => {
          document.documentElement.style.opacity = value;
          requestAnimationFrame(() => requestAnimationFrame(drawn));
        }),
      opacity,
    );
  }, Promise.resolve());
};

const shown = async (page: Page, agent: keyof typeof AGENTS) => {
  const dialog = page.getByRole('dialog', { name: 'New token' });
  await expect(dialog.getByText('The token is shown only once')).toBeVisible();
  await dialog.getByRole('radio', { name: AGENTS[agent] }).click();
  await page.mouse.move(0, 0);
  await redraw(page);
};

for (const place of ['create', 'rotate', 'service'] as const) {
  const { path, api, open } = PLACES[place];
  for (const agent of ['claude', 'codex'] as const) {
    // The same dialog everywhere: every look of it once, the other places in one.
    for (const { theme, width, look } of place === 'create' ? LOOKS : LOOKS.slice(0, 2)) {
      test(`a new token: ${place}, ${agent}, ${theme}, ${width}px`, async ({ page, visual }) => {
        await visual.open(path, { theme, width, api });
        await open(page);
        await shown(page, agent);
        await visual.expectPicture(`tokens-${place}-${agent}-${look}`);
      });
    }
  }
}

test('a new token: nothing scrolls sideways', async ({ page, visual }) => {
  await visual.open('/tokens', { theme: 'light', width: 900, api: own });
  await create(page);
  await shown(page, 'codex');
  await expectNoOverflow(page, '[role="dialog"], [role="dialog"] div:not(:has(> input))');
});
