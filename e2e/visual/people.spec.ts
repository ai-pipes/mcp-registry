import type { Page } from '@playwright/test';
import {
  ADMIN,
  BLOCKED,
  BOT_OFF,
  CALLS_OF_PEOPLE,
  DEPLOY_BOT,
  EXPIRING,
  LOCAL_GROUPS,
  MANAGED_PERSON,
  OFF,
  OFF_BY_PROVIDER,
  PEOPLE_AND_BOTS,
  PERSON,
  REFUSED,
  SELF,
  SERVERS,
  serversOf,
  SIGN_INS_OF_BOT,
  TOKENS_OF_BOT,
  TOKENS_OF_PERSON,
} from '../../apps/web/visual/data.ts';
import { broken, expect, expectNoOverflow, LOOKS, send, silent, test, type Api } from './page.ts';

// People: the lists of people, service accounts and groups, and the pages of one of each.
const PEOPLE = '/admin/users';
const ACCOUNTS = '/admin/service-accounts';
const GROUPS = '/admin/groups';
const LIGHT = { theme: 'light', width: 1280 } as const;

const users: Api = {
  'GET /api/users': send(PEOPLE_AND_BOTS),
  'GET /api/groups': send(LOCAL_GROUPS),
};
const LISTS = [
  { list: 'people', path: PEOPLE, api: users, count: '1–20 of 24', empty: 'No people yet' },
  {
    list: 'accounts',
    path: ACCOUNTS,
    api: { ...users, 'GET /api/users/expiring-tokens': send(EXPIRING) },
    count: '7 service accounts',
    empty: 'No service accounts yet',
  },
  {
    list: 'groups',
    path: GROUPS,
    api: { ...users, 'GET /api/servers': send(SERVERS) },
    count: '12 groups',
    empty: 'No groups yet',
  },
];
const groupsApi = LISTS[2]!.api;

/** The page of one of them, for an administrator who is `SELF`. */
function one(user: typeof PERSON): { path: string; api: Api } {
  const service = user.kind === 'service';
  const its = `GET /api/users/${user.id}`;
  let tokens = service ? TOKENS_OF_BOT : TOKENS_OF_PERSON;
  // They were revoked with the account.
  if (user.disabled) {
    tokens = tokens.map((t) => ({ ...t, revokedAt: t.revokedAt ?? '2026-12-14T06:00:00Z' }));
  }
  // Without a call in the last seven days no token was used in them.
  if (!CALLS_OF_PEOPLE.callers.some(({ userId }) => userId === user.id)) {
    tokens = tokens.map((t) => ({ ...t, lastUsedAt: t.lastUsedAt && '2026-12-11T15:20:00Z' }));
  }
  return {
    path: `${service ? ACCOUNTS : PEOPLE}/${user.id}`,
    api: {
      ...users,
      'GET /api/auth/me': send(ADMIN),
      'GET /api/calls/summary': send(CALLS_OF_PEOPLE),
      [`${its}/servers`]: send(serversOf(user)),
      [`${its}/tokens`]: send(tokens),
      ...(service && !user.disabled ? { [`${its}/connections`]: send(SIGN_INS_OF_BOT) } : {}),
    },
  };
}

/** Every panel of the page of one of them has its answer. */
const shown = async (page: Page, user: typeof PERSON) => {
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(user.name);
  const servers = page.getByRole('region', { name: 'Servers', exact: true });
  await expect(servers.getByText('1–10 of 24')).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
};

for (const { theme, width, look } of LOOKS) {
  for (const { list, path, api, count } of LISTS) {
    test(`the list: ${list}, ${theme}, ${width}px`, async ({ page, visual }) => {
      await visual.open(path, { theme, width, api });
      await expect(page.getByText(count)).toBeVisible();
      await expect(page.getByText('Loading…')).toHaveCount(0);
      await visual.expectPicture(`${list}-${look}`, { fullPage: true });
    });
  }

  for (const { name, user } of [
    { name: 'person', user: PERSON },
    { name: 'account', user: DEPLOY_BOT },
  ]) {
    test(`the page of one: ${name}, ${theme}, ${width}px`, async ({ page, visual }) => {
      const { path, api } = one(user);
      await visual.open(path, { theme, width, api });
      await shown(page, user);
      await visual.expectPicture(`${name}-${look}`, { fullPage: true });
    });
  }
}

for (const { name, user, width = 1280 } of [
  { name: 'refused', user: REFUSED },
  { name: 'blocked', user: BLOCKED },
  { name: 'off-by-provider', user: OFF_BY_PROVIDER },
  { name: 'off', user: OFF },
  { name: 'off', user: OFF, width: 390 },
  { name: 'self', user: SELF },
]) {
  test(`a person: ${name}, ${width}px`, async ({ page, visual }) => {
    const { path, api } = one(user);
    await visual.open(path, { theme: 'light', width, api });
    await shown(page, user);
    await visual.expectPicture(`person-${name}-light-${width}`, { fullPage: true });
  });
}

// Those she cannot use, so that a group of the gateway that opens nothing to her is among them.
test('a person whom the provider manages', async ({ page, visual }) => {
  const { path, api } = one(MANAGED_PERSON);
  await visual.open(path, { ...LIGHT, api });
  await shown(page, MANAGED_PERSON);
  const servers = page.getByRole('region', { name: 'Servers', exact: true });
  await servers.getByRole('combobox').click();
  await page.getByRole('option', { name: 'Cannot use', exact: true }).click();
  await expect(servers.getByText('Only groups from the identity provider count')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('person-managed-light-1280', { fullPage: true });
});

test('a person: the old tokens', async ({ page, visual }) => {
  const { path, api } = one(PERSON);
  await visual.open(path, { ...LIGHT, api });
  await shown(page, PERSON);
  await page.getByRole('button', { name: 'Show 2 old tokens' }).click();
  await expect(page.getByText('old-laptop')).toBeVisible();
  await page.mouse.move(0, 0);
  await visual.expectPicture('person-old-tokens-light-1280', { fullPage: true });
});

test('a service account that is off', async ({ page, visual }) => {
  const { path, api } = one(BOT_OFF);
  await visual.open(path, { ...LIGHT, api });
  await shown(page, BOT_OFF);
  await visual.expectPicture('account-off-light-1280', { fullPage: true });
});

for (const { theme, width } of [LIGHT, { theme: 'dark', width: 390 } as const]) {
  test(`the groups of a service account, refused, ${theme}, ${width}px`, async ({
    page,
    visual,
  }) => {
    const { path, api } = one(DEPLOY_BOT);
    await visual.open(path, {
      theme,
      width,
      api: { ...api, 'GET /api/groups/known': send(['analytics', 'design', 'local:oncall']) },
    });
    await shown(page, DEPLOY_BOT);
    await page.getByRole('button', { name: 'Change', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Groups of deploy-bot' });
    await dialog.getByRole('combobox', { name: 'Groups' }).fill('local:oncall');
    // By its text: while suggestions may open, the rest of the dialog has no roles.
    await dialog.getByText('Save', { exact: true }).click();
    await expect(dialog.getByText('Its members are changed on the Groups page')).toBeVisible();
    await page.mouse.move(0, 0);
    await visual.expectPicture(`account-groups-refused-${theme}-${width}`);
  });
}

for (const width of [1280, 390]) {
  for (const { name, group } of [
    { name: 'gateway', group: 'local:oncall' },
    { name: 'provider', group: 'developers' },
  ]) {
    test(`a group: ${name}, ${width}px`, async ({ page, visual }) => {
      await visual.open(`${GROUPS}?group=${encodeURIComponent(group)}`, {
        theme: 'light',
        width,
        api: groupsApi,
      });
      const panel = page.getByRole('dialog', { name: group });
      await expect(panel.getByRole('link', { name: 'Grafana' })).toBeVisible();
      await expect(panel.getByText('Daniel Okafor')).toBeVisible();
      await visual.expectPicture(`group-${name}-light-${width}`);
    });
  }
}

for (const { list, path, api, empty } of LISTS) {
  const of = (answer: Api[string]): Api => ({ ...api, 'GET /api/users': answer });
  const none = { ...of(send([])), 'GET /api/groups': send([]) };
  for (const { name, search = '', answers, shows } of [
    { name: 'loading', answers: of(silent), shows: 'Loading…' },
    { name: 'error', answers: of(broken), shows: 'Try again' },
    { name: 'empty', answers: none, shows: empty },
    { name: 'nothing', search: '?q=nobody', answers: api, shows: 'Nothing found' },
  ]) {
    test(`the list: ${list}, ${name}`, async ({ page, visual }) => {
      await visual.open(path + search, { ...LIGHT, api: answers });
      await expect(page.getByText(shows, { exact: true })).toBeVisible();
      await visual.expectPicture(`${list}-${name}-light-1280`, { fullPage: true });
    });
  }
}

// The page, its tables and their cells.
const PARTS = 'html, [data-slot="table-container"], [data-slot="table-cell"]';
for (const { list, path, api, count } of LISTS) {
  test(`the list: ${list}: nothing scrolls sideways`, async ({ page, visual }) => {
    await visual.open(path, { theme: 'light', width: 900, api });
    await expect(page.getByText(count)).toBeVisible();
    await expectNoOverflow(page, PARTS);
  });
}
// At 1266px the list of servers is only just wide enough for its widest columns.
for (const { user, width } of [
  { user: PERSON, width: 900 },
  { user: DEPLOY_BOT, width: 900 },
  { user: SELF, width: 1266 },
  { user: REFUSED, width: 1266 },
]) {
  test(`the page of ${user.name}: nothing scrolls sideways at ${width}px`, async ({
    page,
    visual,
  }) => {
    const { path, api } = one(user);
    await visual.open(path, { theme: 'light', width, api });
    await shown(page, user);
    await expectNoOverflow(page, PARTS);
  });
}
