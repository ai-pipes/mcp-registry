import type { Page } from '@playwright/test';
import { GRANTS, MEMBER, TOKENS } from '../../apps/web/visual/data.ts';
import { PARTS } from './artifact.ts';
import {
  comeBack,
  expect,
  expectNoOverflow,
  LOOKS,
  refused,
  rest,
  send,
  silent,
  test,
  TWO_LOOKS,
  type Api,
} from './page.ts';

// The page in the place of any other for who is signed out, and that of a one-time link.
const LINK = '/login#link=example';

const nobody = refused(401, 'unauthenticated');
const ways = (oidc: boolean, links: boolean): Api => ({
  'GET /api/auth/methods': send({ oidc, links }),
});
const provider: Api = { 'GET /api/auth/me': nobody, ...ways(true, true) };
const linksOnly: Api = { 'GET /api/auth/me': nobody, ...ways(false, true) };
const signedIn: Api = { 'GET /api/auth/me': send(MEMBER), ...ways(true, true) };

const title = (page: Page, name: string) =>
  expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
const sso = (page: Page) =>
  expect(page.getByRole('link', { name: 'Sign in with SSO' })).toBeVisible();

interface State {
  name: string;
  path: string;
  api: Api;
  /** To the state, from the opened page; `api` may be changed on the way. */
  reach: (page: Page, api: Api) => Promise<void>;
}

const MAIN: State[] = [
  { name: 'signin', path: '/', api: provider, reach: sso },
  {
    name: 'link',
    path: LINK,
    api: provider,
    reach: async (page) => {
      await title(page, 'Sign in with a one-time link?');
      await expect(page.getByRole('button', { name: 'Cancel' })).toBeVisible();
    },
  },
];

const OTHERS: State[] = [
  {
    name: 'signin-loading',
    path: '/',
    api: { 'GET /api/auth/me': nobody, 'GET /api/auth/methods': silent },
    reach: (page) => expect(page.locator('main[aria-busy="true"]')).toBeVisible(),
  },
  {
    name: 'signin-command',
    path: '/',
    api: linksOnly,
    reach: (page) => expect(page.getByText('mcp-registry login-link <sub>')).toBeVisible(),
  },
  {
    name: 'signin-nobody',
    path: '/',
    api: { ...linksOnly, ...ways(false, false) },
    reach: (page) => expect(page.getByText('Nobody can sign in now.')).toBeVisible(),
  },
  {
    name: 'signin-ended',
    path: '/tokens',
    api: {
      ...signedIn,
      'GET /api/tokens': send(TOKENS),
      'GET /api/oauth/grants': send(GRANTS),
    },
    reach: async (page, api) => {
      await expect(page.getByRole('row', { name: /laptop/ })).toBeVisible();
      for (const asked of ['auth/me', 'tokens', 'oauth/grants']) api[`GET /api/${asked}`] = nobody;
      await comeBack(page);
      await expect(page.getByText(/^Your session ended\./)).toBeVisible();
      await sso(page);
    },
  },
  {
    name: 'signin-refused',
    path: '/?loginError=not_allowed',
    api: provider,
    reach: async (page) => {
      await expect(page.getByText('You could not sign in')).toBeVisible();
      await sso(page);
    },
  },
  {
    name: 'link-signed-in',
    path: LINK,
    api: signedIn,
    reach: async (page) => {
      await expect(page.getByText(/^You are signed in as/)).toBeVisible();
      await expect(page.getByRole('button', { name: 'Stay signed in' })).toBeVisible();
    },
  },
  {
    name: 'link-off',
    path: LINK,
    api: { ...provider, ...ways(true, false) },
    reach: (page) => title(page, 'Sign-in links are turned off'),
  },
];

for (const [states, looks] of [
  [MAIN, LOOKS],
  [OTHERS, TWO_LOOKS],
] as const) {
  for (const { name, path, api: answers, reach } of states) {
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

test('the sign-in page: nothing scrolls sideways', async ({ page, visual }) => {
  await visual.open('/?loginError=forbidden', { theme: 'light', width: 900, api: linksOnly });
  await expect(page.getByText('mcp-registry login-link <sub>')).toBeVisible();
  await expectNoOverflow(page, PARTS);
});

test('a one-time link: nothing scrolls sideways', async ({ page, visual }) => {
  const api = {
    ...signedIn,
    'GET /api/auth/me': send({ ...MEMBER, name: 'Maximiliana'.repeat(5) }),
  };
  await visual.open(LINK, { theme: 'light', width: 900, api });
  await expect(page.getByText(/^You are signed in as/)).toBeVisible();
  await expectNoOverflow(page, PARTS);
});
