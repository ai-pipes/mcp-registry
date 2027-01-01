import type { Page } from '@playwright/test';
import {
  ADMIN,
  ALL_HIDDEN,
  CONTEXT7,
  GITLAB,
  GITLAB_TOOLS,
  GITLAB_WAITS,
  GRAFANA,
  GRAFANA_WITHOUT_KEY,
  GROUPS_KNOWN,
  JIRA,
  JIRA_TOOLS,
  PEOPLE_AND_BOTS,
  PERSON,
  serversOf,
} from '../../apps/web/visual/data.ts';
import { LIGHT, PARTS, PHONE } from './artifact.ts';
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

type ServerView = typeof GITLAB;
type AdminTool = (typeof JIRA_TOOLS)[number];

// The page of one server in every state, and the page that adds one.
const TRIED = '2026-12-23T21:40:00Z';
const ADD = '/admin/servers/new';
const KEY = 'typed-key';
const ME = { ...ADMIN, userId: PERSON.id };

const pathOf = ({ slug }: ServerView) => `/api/servers/${slug}`;
const page = (server: ServerView, tab?: 'access' | 'settings') =>
  `/admin/servers/${server.slug}${tab ? `?tab=${tab}` : ''}`;
const refused = (status: number, code: string, message: string) =>
  send({ error: { code, message } }, status);

const PICKERS: Api = {
  'GET /api/users': send(PEOPLE_AND_BOTS),
  'GET /api/groups': send([]),
  'GET /api/groups/known': send(GROUPS_KNOWN),
};
/** A save on the page makes the menu's connections and the list out of date; nothing here shows them. */
const world = (server: ServerView, tools: AdminTool[] = [], more: Api = {}): Api => ({
  ...PICKERS,
  [`GET ${pathOf(server)}`]: send(server),
  [`GET ${pathOf(server)}/tools`]: send(tools),
  ...more,
});

const GRAFANA_TOOLS = GITLAB_TOOLS.slice(0, GRAFANA.toolCount);

const button = (on: Page, name: string) => on.getByRole('button', { name, exact: true });
const field = (on: Page, name: string) => on.getByLabel(name, { exact: true });
const choose = (on: Page, name: string) => on.getByRole('radio', { name }).click();
const shown = (on: Page, text: string) => expect(on.getByText(text).first()).toBeVisible();
async function pickGroup(on: Page, name: string) {
  const groups = on.getByRole('combobox', { name: 'Groups' });
  await groups.fill(name);
  await groups.press('Enter');
  await expect(button(on, `Remove group ${name}`)).toBeVisible();
  await expect(on.getByRole('listbox')).toHaveCount(0);
}

/** The picture of the whole page with nothing under the pointer, and that all of it fits. */
async function drawn(
  on: Page,
  visual: { expectPicture: (name: string, options?: { fullPage: boolean }) => Promise<void> },
  name: string,
  fullPage = true,
) {
  await on.mouse.move(0, 0);
  if (fullPage) {
    // A bar that sticks to the edge of the screen would be drawn over the middle of a longer page.
    const size = await on.evaluate(() => ({
      width: window.innerWidth,
      height: Math.max(window.innerHeight, document.documentElement.scrollHeight),
    }));
    await on.setViewportSize(size);
    await on.evaluate(() => window.scrollTo(0, 0));
  }
  await visual.expectPicture(name, { fullPage });
  await expectNoOverflow(on, PARTS);
}

const BOTH = [
  { ...LIGHT, look: 'light-1280' },
  { ...PHONE, look: 'dark-390' },
];

for (const { theme, width, look } of LOOKS) {
  test(`the tools of a server, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GITLAB), { theme, width, api: world(GITLAB, GITLAB_TOOLS) });
    await shown(on, '1–20 of 48');
    await drawn(on, visual, `server-tools-${look}`);
  });

  test(`who can use a server, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(JIRA, 'access'), { theme, width, api: world(JIRA, JIRA_TOOLS) });
    await shown(on, '2 tools have their own access');
    await shown(on, PERSON.name);
    await drawn(on, visual, `server-access-${look}`);
  });

  test(`the settings of a server with OAuth, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GITLAB, 'settings'), { theme, width, api: world(GITLAB, GITLAB_TOOLS) });
    await shown(on, 'The settings are saved.');
    await drawn(on, visual, `server-settings-oauth-${look}`);
  });
}

const fresh = (server: ServerView, rest: Partial<ServerView>): ServerView => ({
  ...server,
  ...rest,
});
const notFound = refused(404, 'not_found', 'server not found');

/** What the page says without a press. */
const STATES: {
  name: string;
  /** Without it on a desktop only. */
  phone?: boolean;
  server: ServerView;
  tools?: AdminTool[];
  tab?: 'access' | 'settings';
  search?: string;
  more?: Api;
  shows: string;
}[] = [
  {
    name: 'tools-own-access',
    phone: true,
    server: JIRA,
    tools: JIRA_TOOLS,
    shows: 'Some tools have their own access',
  },
  {
    name: 'tools-nothing',
    server: GITLAB,
    tools: GITLAB_TOOLS,
    search: '?q=zzz',
    shows: 'Nothing found',
  },
  {
    name: 'tools-none',
    server: fresh(CONTEXT7, { toolCount: 0 }),
    shows: 'The last update worked and brought none.',
  },
  {
    name: 'tools-hidden',
    server: fresh(JIRA, { toolCount: 0, newTools: 'hide' }),
    tools: ALL_HIDDEN,
    shows: 'Agents see none of these tools',
  },
  {
    name: 'tools-failed',
    server: GITLAB,
    more: { [`GET ${pathOf(GITLAB)}/tools`]: broken },
    shows: 'The tools could not be loaded',
  },
  {
    name: 'off',
    phone: true,
    server: fresh(JIRA, { status: 'disabled' }),
    tools: JIRA_TOOLS,
    shows: 'This server is turned off',
  },
  {
    name: 'sign-in',
    phone: true,
    server: GITLAB_WAITS,
    shows: 'Sign in to GitLab to load its tools',
  },
  {
    name: 'failed-key',
    phone: true,
    server: GRAFANA_WITHOUT_KEY,
    shows: 'This server needs a key',
  },
  {
    // The address was changed without the new key, and the tools are still the earlier ones.
    name: 'needs-key',
    phone: true,
    server: fresh(GRAFANA, { secretSet: false }),
    tools: GRAFANA_TOOLS,
    shows: 'This server needs a key',
  },
  {
    name: 'failed',
    server: fresh(JIRA, { lastSyncAt: TRIED, lastSyncError: 'Upstream did not respond in time' }),
    tools: JIRA_TOOLS,
    shows: 'Agents keep the tools of the last successful update.',
  },
  {
    name: 'loading',
    server: GITLAB,
    more: { [`GET ${pathOf(GITLAB)}`]: silent },
    shows: 'Loading…',
  },
  {
    name: 'not-found',
    server: GITLAB,
    more: { [`GET ${pathOf(GITLAB)}`]: notFound, [`GET ${pathOf(GITLAB)}/tools`]: notFound },
    shows: 'Server not found',
  },
  {
    name: 'not-loaded',
    server: GITLAB,
    more: { [`GET ${pathOf(GITLAB)}`]: broken },
    shows: 'This server could not be loaded',
  },
  {
    name: 'access-everyone',
    server: fresh(JIRA, { access: { kind: 'all' } }),
    tab: 'access',
    shows: 'Check one person',
  },
  {
    name: 'settings-key',
    phone: true,
    server: GRAFANA,
    tools: GRAFANA_TOOLS,
    tab: 'settings',
    shows: 'The settings are saved.',
  },
  {
    name: 'settings-token',
    server: JIRA,
    tools: JIRA_TOOLS,
    tab: 'settings',
    shows: 'The settings are saved.',
  },
  {
    name: 'settings-none',
    server: CONTEXT7,
    tools: GITLAB_TOOLS.slice(0, 2),
    tab: 'settings',
    shows: 'The settings are saved.',
  },
];

for (const { name, phone, server, tools, tab, search = '', more, shows } of STATES) {
  for (const { theme, width, look } of phone ? BOTH : BOTH.slice(0, 1)) {
    test(`a server: ${name}, ${look}`, async ({ page: on, visual }) => {
      await visual.open(page(server, tab) + search, {
        theme,
        width,
        api: world(server, tools, more),
      });
      await expect(on.getByText(shows).first()).toBeAttached();
      await on.mouse.move(0, 0);
      await visual.expectPicture(`server-${name}-${look}`, { fullPage: true });
      // The pages without a server have too few parts to measure.
      if (!['loading', 'not-found', 'not-loaded'].includes(name)) await expectNoOverflow(on, PARTS);
    });
  }
}

test('a server whose refresh failed', async ({ page: on, visual }) => {
  let down = false;
  await visual.open(page(JIRA), {
    ...LIGHT,
    api: world(JIRA, JIRA_TOOLS, {
      [`GET ${pathOf(JIRA)}`]: (route) => (down ? broken : send(JIRA))(route),
    }),
  });
  await shown(on, '5 tools');
  down = true;
  await comeBack(on);
  await shown(on, 'This page may be out of date');
  await drawn(on, visual, 'server-stale-light-1280');
});

test('a change of many tools that went through in part', async ({ page: on, visual }) => {
  const many = Array.from({ length: 501 }, (_, i) => {
    const tool = GITLAB_TOOLS[i % GITLAB_TOOLS.length]!;
    return { ...tool, name: `${tool.name}_${String(i + 1).padStart(3, '0')}` };
  });
  let times = 0;
  let now = many;
  await visual.open(page(GITLAB), {
    ...LIGHT,
    api: world(fresh(GITLAB, { toolCount: 501 }), many, {
      [`GET ${pathOf(GITLAB)}/tools`]: (route) => send(now)(route),
      [`PUT ${pathOf(GITLAB)}/tools/hidden`]: (route) => {
        times += 1;
        if (times > 1) return broken(route);
        now = many.map((tool, i) => (i < 500 ? Object.assign({}, tool, { hidden: true }) : tool));
        return route.fulfill({ status: 204 });
      },
    }),
  });
  await on.getByRole('checkbox', { name: 'Select this page' }).click();
  await button(on, 'Select all 501 found').click();
  await button(on, 'Hide').click();
  await shown(on, '500 of 501 tools were changed');
  await drawn(on, visual, 'server-tools-partly-light-1280');
});

for (const { theme, width, look } of BOTH) {
  test(`tools that are selected, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GITLAB), { theme, width, api: world(GITLAB, GITLAB_TOOLS) });
    await on.getByRole('checkbox', { name: 'Select this page' }).click();
    await shown(on, '20 selected');
    // On a phone the bar stays in sight: the picture is of the screen, further down.
    const phone = width === PHONE.width;
    if (phone) {
      await on.getByText('list_issues', { exact: true }).scrollIntoViewIfNeeded();
      await on.evaluate(() => window.scrollBy(0, 200));
    }
    await drawn(on, visual, `server-tools-selected-${look}`, !phone);
  });

  test(`who can use a tool, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(JIRA), { theme, width, api: world(JIRA, JIRA_TOOLS) });
    await on.getByRole('checkbox', { name: 'Select get_issue' }).click();
    await button(on, 'Who can use them').click();
    await expect(on.getByRole('dialog')).toBeVisible();
    await drawn(on, visual, `server-tool-access-${look}`, false);
  });

  test(`who can use tools with different access, a group the server is not open to, ${look}`, async ({
    page: on,
    visual,
  }) => {
    await visual.open(page(JIRA), { theme, width, height: 1100, api: world(JIRA, JIRA_TOOLS) });
    await on.getByRole('checkbox', { name: 'Select get_issue' }).click();
    await on.getByRole('checkbox', { name: 'Select delete_issue' }).click();
    await button(on, 'Who can use them').click();
    await choose(on, 'Only some groups and people');
    await pickGroup(on, 'analytics');
    await shown(on, 'The server is not open to analytics.');
    await drawn(on, visual, `server-tool-access-mixed-${look}`, false);
  });

  test(`a group in which the gateway knows nobody, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(JIRA, 'access'), { theme, width, api: world(JIRA, JIRA_TOOLS) });
    await shown(on, PERSON.name);
    await pickGroup(on, 'develpers');
    await shown(on, 'The gateway knows nobody in “develpers” whose account is turned on.');
    // With the focus in the field an emulated browser draws the edges of the sign next to it its own way.
    await on.getByRole('combobox', { name: 'Groups' }).blur();
    await drawn(on, visual, `server-access-unknown-${look}`);
  });

  test(`the access that somebody else has changed, ${look}`, async ({ page: on, visual }) => {
    let now = JIRA;
    await visual.open(page(JIRA, 'access'), {
      theme,
      width,
      api: world(JIRA, JIRA_TOOLS, { [`GET ${pathOf(JIRA)}`]: (route) => send(now)(route) }),
    });
    await shown(on, PERSON.name);
    await pickGroup(on, 'support');
    now = fresh(JIRA, { version: 8, access: { kind: 'groups', groups: ['analytics', 'design'] } });
    await comeBack(on);
    await shown(on, 'Someone else changed this server meanwhile');
    await drawn(on, visual, `server-access-changed-${look}`);
  });

  test(`settings that change where the key goes, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GRAFANA, 'settings'), {
      theme,
      width,
      api: world(GRAFANA, GRAFANA_TOOLS),
    });
    await field(on, 'Address').fill('https://grafana.example.net/mcp');
    await shown(on, 'saving clears the key');
    await drawn(on, visual, `server-settings-clears-${look}`);
  });

  test(`settings with something unsaved, in the middle of the page, ${look}`, async ({
    page: on,
    visual,
  }) => {
    await visual.open(page(GITLAB, 'settings'), { theme, width, api: world(GITLAB, GITLAB_TOOLS) });
    await field(on, 'Name').fill('GitLab of the company');
    await field(on, 'Scopes').scrollIntoViewIfNeeded();
    await field(on, 'Scopes').focus();
    await shown(on, 'You have unsaved changes.');
    await drawn(on, visual, `server-settings-unsaved-${look}`, false);
  });

  test(`settings that are saved without their key, ${look}`, async ({ page: on, visual }) => {
    const moved = fresh(GRAFANA, {
      version: 8,
      url: 'https://grafana.example.net/mcp',
      secretSet: false,
    });
    let now = GRAFANA;
    await visual.open(page(GRAFANA, 'settings'), {
      theme,
      width,
      api: world(GRAFANA, GRAFANA_TOOLS, {
        'GET /api/servers': send([GRAFANA]),
        [`GET ${pathOf(GRAFANA)}`]: (route) => send(now)(route),
        [`PUT ${pathOf(GRAFANA)}`]: (route) => {
          now = moved;
          return send(moved)(route);
        },
        [`PUT ${pathOf(GRAFANA)}/secret`]: refused(
          422,
          'invalid_server',
          'secret must be at most 4096 characters',
        ),
      }),
    });
    await field(on, 'Address').fill(moved.url);
    await field(on, 'Key').fill(KEY);
    await button(on, 'Save settings').click();
    await shown(on, 'Enter it again and save.');
    await drawn(on, visual, `server-settings-half-${look}`);
  });

  test(`a key that is held back because the address was moved, ${look}`, async ({
    page: on,
    visual,
  }) => {
    let now = GRAFANA;
    await visual.open(page(GRAFANA, 'settings'), {
      theme,
      width,
      api: world(GRAFANA, GRAFANA_TOOLS, {
        'GET /api/servers': send([GRAFANA]),
        [`GET ${pathOf(GRAFANA)}`]: (route) => send(now)(route),
        [`PUT ${pathOf(GRAFANA)}`]: (route) => {
          const saved = fresh(GRAFANA, { version: 8, name: 'Grafana Cloud' });
          now = fresh(saved, {
            version: 9,
            url: 'https://grafana.example.net/mcp',
            secretSet: false,
          });
          return send(saved)(route);
        },
      }),
    });
    await field(on, 'Name').fill('Grafana Cloud');
    await field(on, 'Key').fill(KEY);
    await button(on, 'Save settings').click();
    await shown(on, 'Somebody else changed where the key goes');
    await expect(field(on, 'Key')).toBeFocused();
    await expect(field(on, 'Address')).toHaveValue('https://grafana.example.net/mcp');
    await expect(button(on, 'Save settings')).toBeDisabled();
    await drawn(on, visual, `server-settings-key-held-${look}`);
  });

  test(`settings with errors, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GITLAB, 'settings'), { theme, width, api: world(GITLAB, GITLAB_TOOLS) });
    await field(on, 'Name').fill('');
    await field(on, 'Client ID').fill('');
    await field(on, 'Token address').fill('gitlab.example.com');
    await field(on, 'Calls a day for each person').fill('many');
    await field(on, 'Stop waiting for a call after, seconds').fill('900');
    await button(on, 'How the token is sent').click();
    await field(on, 'Header').fill('');
    await button(on, 'Save settings').click();
    await expect(field(on, 'Name')).toBeFocused();
    await drawn(on, visual, `server-settings-errors-${look}`);
  });

  test(`settings that somebody else has changed, ${look}`, async ({ page: on, visual }) => {
    let now = GRAFANA;
    await visual.open(page(GRAFANA, 'settings'), {
      theme,
      width,
      api: world(GRAFANA, GRAFANA_TOOLS, {
        [`GET ${pathOf(GRAFANA)}`]: (route) => send(now)(route),
      }),
    });
    await field(on, 'Name').fill('Grafana Cloud');
    now = fresh(GRAFANA, { version: 8, name: 'Grafana of the team', dailyLimit: 200 });
    await comeBack(on);
    await shown(on, 'Someone else changed this server meanwhile');
    await drawn(on, visual, `server-settings-changed-${look}`);
  });

  test(`the question before a server is turned off, ${look}`, async ({ page: on, visual }) => {
    await visual.open(page(GRAFANA, 'settings'), {
      theme,
      width,
      api: world(GRAFANA, GRAFANA_TOOLS),
    });
    await button(on, 'Turn off').click();
    await shown(on, 'Turn off Grafana?');
    await drawn(on, visual, `server-turn-off-${look}`, false);
  });
}

// The gateway says it by the access in `SERVERS`.
for (const { user, can, size } of [
  { user: PERSON, can: true, size: BOTH[0]! },
  {
    user: PEOPLE_AND_BOTS.find(({ name }) => name === 'Chloe Dubois')!,
    can: false,
    size: BOTH[1]!,
  },
]) {
  test(`whether ${user.name} can use a server, ${size.look}`, async ({ page: on, visual }) => {
    await visual.open(`${page(GITLAB, 'access')}&user=${user.id}`, {
      theme: size.theme,
      width: size.width,
      api: world(GITLAB, GITLAB_TOOLS, {
        [`GET /api/users/${user.id}/servers`]: send(serversOf(user)),
      }),
    });
    await shown(on, can ? 'Can use it' : 'Cannot use it');
    await drawn(on, visual, `server-person-${can ? 'can' : 'cannot'}-${size.look}`);
  });
}

// --- adding

interface Opened {
  theme: 'light' | 'dark';
  width: number;
}
type Visual = { open: (path: string, options: Opened & { api: Api }) => Promise<void> };

async function toSignIn(on: Page, visual: Visual, { theme, width }: Opened, more: Api = {}) {
  await visual.open(ADD, {
    theme,
    width,
    api: { ...PICKERS, 'GET /api/auth/me': send(ME), 'GET /api/servers': send([]), ...more },
  });
  await field(on, 'Address').fill('https://mcp.youtrack.example.com/mcp');
  await field(on, 'Name').fill('YouTrack');
  await field(on, 'Description').fill('Issues and boards');
  await button(on, 'Continue').click();
  await shown(on, 'How do people sign in to it?');
}

async function toAccess(on: Page) {
  await choose(on, 'A shared key');
  await field(on, 'Key').fill(KEY);
  await button(on, 'Continue').click();
  await shown(on, 'Only me and other administrators, for now');
}

for (const look of LOOKS) {
  test(`adding a server: how people sign in, ${look.look}`, async ({ page: on, visual }) => {
    await toSignIn(on, visual, look);
    await drawn(on, visual, `server-add-sign-in-${look.look}`);
  });

  test(`adding a server: who can use it, ${look.look}`, async ({ page: on, visual }) => {
    await toSignIn(on, visual, look);
    await toAccess(on);
    await drawn(on, visual, `server-add-access-${look.look}`);
  });
}

for (const look of BOTH) {
  test(`adding a server: where it is, ${look.look}`, async ({ page: on, visual }) => {
    await visual.open(ADD, {
      theme: look.theme,
      width: look.width,
      api: { ...PICKERS, 'GET /api/auth/me': send(ME), 'GET /api/servers': send([]) },
    });
    await field(on, 'Name').fill('YouTrack');
    await drawn(on, visual, `server-add-address-${look.look}`);
  });

  test(`adding a server: errors, ${look.look}`, async ({ page: on, visual }) => {
    await visual.open(ADD, {
      theme: look.theme,
      width: look.width,
      api: { ...PICKERS, 'GET /api/auth/me': send(ME), 'GET /api/servers': send([]) },
    });
    await field(on, 'Address').fill('mcp.example.com');
    await field(on, 'Prefix').fill('My Server');
    await button(on, 'Continue').click();
    await expect(field(on, 'Address')).toBeFocused();
    await drawn(on, visual, `server-add-errors-${look.look}`);
  });

  test(`adding a server: it is being added, ${look.look}`, async ({ page: on, visual }) => {
    await toSignIn(on, visual, look, { 'POST /api/servers': silent });
    await toAccess(on);
    await button(on, 'Add the server').click();
    await shown(on, 'This can take a minute.');
    await drawn(on, visual, `server-adding-${look.look}`);
  });

  test(`adding a server: refused, and its key is gone, ${look.look}`, async ({
    page: on,
    visual,
  }) => {
    await toSignIn(on, visual, look, {
      'POST /api/servers': refused(409, 'server_exists', 'server "youtrack" already exists'),
    });
    await toAccess(on);
    await button(on, 'Add the server').click();
    await shown(on, 'Another server has this prefix');
    await drawn(on, visual, `server-add-refused-${look.look}`);
  });
}

test('adding a server: the key that is gone is asked for', async ({ page: on, visual }) => {
  await toSignIn(on, visual, PHONE, {
    'POST /api/servers': refused(422, 'invalid_auth', 'header name Host is reserved'),
  });
  await choose(on, 'A shared key');
  await button(on, 'How the key is sent').click();
  await field(on, 'Header').fill('Host');
  await toAccess(on);
  await button(on, 'Add the server').click();
  await shown(on, 'The key you typed is not kept after an attempt. Enter it again.');
  await drawn(on, visual, 'server-add-key-gone-dark-390');
});

test('adding a server: groups, and the limits', async ({ page: on, visual }) => {
  await toSignIn(on, visual, PHONE);
  await toAccess(on);
  await choose(on, 'Only some groups and people');
  await pickGroup(on, 'develpers');
  await button(on, 'Limits').click();
  await shown(on, 'The gateway knows nobody in “develpers” whose account is turned on.');
  await drawn(on, visual, 'server-add-groups-dark-390');
});

test('adding a server: nobody knows whether it was added', async ({ page: on, visual }) => {
  await toSignIn(on, visual, LIGHT, {
    'POST /api/servers': (route) => route.fulfill({ status: 504, body: 'gateway timeout' }),
    'GET /api/servers/youtrack': broken,
  });
  await toAccess(on);
  await button(on, 'Add the server').click();
  await shown(on, 'It may or may not be added');
  await drawn(on, visual, 'server-add-unconfirmed-light-1280');
});
