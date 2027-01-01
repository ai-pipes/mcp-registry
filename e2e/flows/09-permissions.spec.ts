// Scenario 9: a member has no administration; an admin sees the call log and the audit, with
// the records of what was just done.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  shellReady,
  openDocument,
  openPage,
  modeSwitch,
} from './fixtures.ts';

const { nav } = strings;
/** Everything the menu has only in Manage. */
const adminLinks = [
  nav.overview,
  nav.servers,
  nav.people,
  nav.users,
  nav.serviceAccounts,
  nav.groups,
  nav.teamSkills,
  nav.activity,
  nav.calls,
  nav.audit,
];

test('a member sees no administration and is denied /admin/calls and /admin/audit', async ({
  page,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const member = await newPerson('plain', 'Plain Member', false);
  await signInWith(page, member.link);

  const noAdministration = async () => {
    await expect(modeSwitch(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: nav.modes.manage })).toHaveCount(0);
    await Promise.all(
      adminLinks.map((name) => expect(page.getByRole('link', { name })).toHaveCount(0)),
    );
  };
  await openPage(page, nav.tools);
  await expect(page.getByRole('heading', { level: 1, name: strings.catalog.title })).toBeVisible();
  await noAdministration();
  // The address services and agents send people to.
  await openDocument(page, `${base}/connections`);
  await expect(page.getByRole('heading', { level: 1, name: strings.catalog.title })).toBeVisible();
  await expect(page).toHaveURL((url) => url.pathname === '/catalog');
  await noAdministration();
  await openPage(page, nav.agents);
  await expect(page.getByRole('heading', { level: 1, name: strings.tokens.title })).toBeVisible();
  await noAdministration();

  const denied = async (path: string) => {
    await openDocument(page, `${base}${path}`);
    await shellReady(page);
    await expect(page.getByText(strings.access.forbidden)).toBeVisible();
    await expect(page.getByText(strings.access.forbiddenHint)).toBeVisible();
    await noAdministration();
  };
  await denied('/admin');
  await denied('/admin/calls');
  await denied('/admin/audit');
  await denied('/admin/servers');
  await denied('/admin/users');
  await denied('/admin/service-accounts');
  // Nothing of the log or the audit is on a denied page.
  await expect(page.getByRole('table')).toHaveCount(0);
});

test('an admin sees the menu, the call log with a call just made, and the audit of their own action', async ({
  page,
  guard,
  request,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const server = await control.registerServer('plain', 'none', { tools: ['alpha', 'beta'] });
  const admin = await newPerson('plain', 'Log Reader', true);
  await signInWith(page, admin.link);

  await expect(
    modeSwitch(page).getByRole('button', { name: nav.modes.manage, exact: true }),
  ).toBeVisible();
  const opens = async (label: string, title: string) => {
    await openPage(page, label);
    await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
  };
  await opens(nav.servers, strings.servers.title);
  await opens(nav.users, strings.users.title);
  await opens(nav.serviceAccounts, strings.serviceAccounts.title);
  await opens(nav.teamSkills, strings.teamSkills.title);
  await opens(nav.calls, strings.calls.title);
  await opens(nav.audit, strings.audit.title);

  // A call through /mcp with a token made in the UI.
  await openDocument(page, `${base}/tokens`);
  await shellReady(page);
  await page.getByRole('button', { name: strings.tokens.own.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: strings.tokens.name }).fill('caller');
  await dialog.getByRole('button', { name: strings.tokens.submit }).click();
  const token = await dialog.getByRole('textbox', { name: strings.tokens.token }).inputValue();
  guard.secret(token, 'the token of the call', { page, method: 'POST', path: '/api/tokens' });
  // The dialog ignores Done while the token list is still being refreshed behind it (a UI quirk,
  // see the report): wait for the new row, which proves the refresh is done, then close.
  await expect(page.getByRole('row', { name: /caller/, includeHidden: true })).toBeVisible();
  await dialog.getByRole('button', { name: strings.tokens.done }).click();
  await expect(dialog).toBeHidden(); // closed and gone from the DOM before it is searched
  await guard.secretGone(page, token, 'the token of the call');
  const called = await request.post(`${base}/mcp`, {
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    },
    data: {
      jsonrpc: '2.0',
      id: 1,
      method: 'tools/call',
      params: {
        name: 'call_tool',
        arguments: { tool: `${server.slug}.alpha`, arguments: { text: 'from the flow' } },
      },
    },
  });
  expect(called.status()).toBe(200);
  const seen = await control.upstreamCalls(server.slug);
  expect(seen.map((c) => c.tool)).toEqual(['alpha']);

  // An admin action to find in the audit: hiding a tool.
  await openDocument(page, `${base}/admin/servers/${server.slug}`);
  await shellReady(page);
  await page.getByRole('switch', { name: strings.tools.seenAria('beta') }).click();
  await expect(page.getByText(strings.tools.hiddenSaved)).toBeVisible();

  await openPage(page, strings.nav.calls);
  await expect(page.getByRole('heading', { level: 1, name: strings.calls.title })).toBeVisible();
  const call = page.getByRole('row', { name: new RegExp(server.slug) });
  await expect(call.getByRole('cell', { name: 'Log Reader' })).toBeVisible();
  await expect(call.getByRole('cell', { name: 'alpha', exact: true })).toBeVisible();
  await expect(call.getByText(strings.calls.outcome['ok']!)).toBeVisible();

  await openPage(page, strings.nav.audit);
  await expect(page.getByRole('heading', { level: 1, name: strings.audit.title })).toBeVisible();
  // The page shows rows. WHICH rows it shows first is not asserted here: the image's audit list
  // is ordered by the text form of the id, so past about a hundred rows the newest are not on the
  // first page. The specific records are read from the audit table through the control API.
  await expect(page.getByRole('cell').first()).toBeVisible();
  // Filtered to this admin and the action: exactly the hiding of the tool, written in the
  // admin's web session.
  await page.getByRole('combobox', { name: strings.audit.columns.who }).click();
  await page.getByRole('option', { name: 'Log Reader' }).click();
  await expect(page).toHaveURL(/[?&]actor=/);
  await page.getByRole('combobox', { name: strings.audit.columns.what }).click();
  await page.getByRole('combobox', { name: strings.log.search }).fill('tool.hide');
  await page.getByRole('option', { name: strings.audit.actions['tool.hide'] }).click();
  await expect(page).toHaveURL(/[?&]action=tool\.hide/);
  const hidRow = page.getByRole('row', { name: /beta/ });
  await expect(hidRow.getByText(strings.audit.actions['tool.hide'])).toBeVisible();
  await expect(hidRow.getByText(strings.audit.via.session)).toBeVisible();
  await expect(page.getByRole('row')).toHaveCount(2); // the header and that one record
  const hid = await control.audit('plain', { actor: admin.sub, action: 'tool.hide' });
  expect(hid.map((r) => r.target)).toEqual([`${server.slug}.beta`]);
  // The same trail names who registered the server: the control API's admin, not this person.
  const created = await control.audit('plain', { action: 'server.create' });
  expect(created.find((r) => r.target === server.slug)?.actorSub).toBe('e2e-control');
});
