// Scenario 16: Home, the page after a sign-in. An agent is connected from it with a new token,
// which is shown once and works at /mcp, and a service is signed in to with a personal token.
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  reloadDocument,
  homeReady,
  openPage,
  findService,
} from './fixtures.ts';

const h = strings.home;
const a = strings.connectAgent;
const t = strings.tokens;
const c = strings.connections;

test('an agent connected from Home works at /mcp and stands in the diagram, without its token', async ({
  page,
  request,
  guard,
}) => {
  const { plain } = await getStacks();
  const base = plain.baseURL;
  const server = await control.registerServer('plain', 'none', { tools: ['alpha'] });
  const person = await newPerson('plain', 'Agent Owner', false);
  await signInWith(page, person.link);

  // Before: no agent, and the page says so.
  await expect(page.getByRole('heading', { level: 1, name: h.headlines.firstAgent })).toBeVisible();
  const agents = page.getByRole('list', { name: h.agentList });
  await expect(agents.getByRole('listitem')).toHaveCount(1); // the row that connects one

  await agents.getByRole('button', { name: a.title }).click();
  const dialog = page.getByRole('dialog', { name: a.title });
  // Without a token first: the command of an agent that signs in through the browser.
  const command = dialog.getByRole('textbox', { name: t.connectCommand });
  const withoutToken = `claude mcp add --transport http mcp-registry ${base}/mcp`;
  await expect(command).toHaveValue(withoutToken);
  await dialog.getByRole('button', { name: a.useToken }).click();
  await dialog.getByRole('textbox', { name: t.name }).fill('home-agent');
  await dialog.getByRole('button', { name: t.submit }).click();

  // Shown once: in the command, for Codex in a variable, and for another agent in the header.
  await expect(dialog.getByText(t.shownOnce)).toBeVisible();
  const shown = await command.inputValue();
  const token = /Bearer (sk_[A-Za-z0-9_-]{41,})"$/.exec(shown)?.[1] ?? '';
  // The answer that created it is the one response allowed to carry it.
  guard.secret(token, 'the token', { page, method: 'POST', path: '/api/tokens' });
  expect(shown === `${withoutToken} --header "Authorization: Bearer ${token}"`).toBe(true);
  await dialog.getByRole('radio', { name: a.agents.codex }).click();
  const variable = await dialog.getByRole('textbox', { name: a.variable }).inputValue();
  expect(variable === `export MCP_REGISTRY_TOKEN=${token}`).toBe(true);
  await expect(command).toHaveValue(
    `codex mcp add mcp-registry --url ${base}/mcp --bearer-token-env-var MCP_REGISTRY_TOKEN`,
  );
  await dialog.getByRole('radio', { name: a.agents.other }).click();
  await expect(dialog.getByRole('textbox', { name: a.address })).toHaveValue(`${base}/mcp`);
  const header = await dialog.getByRole('textbox', { name: a.header }).inputValue();
  expect(header === `Authorization: Bearer ${token}`).toBe(true);

  // With it the agent calls a tool; with a wrong one it does not.
  const call = (bearer: string) =>
    request.post(`${base}/mcp`, {
      headers: {
        Authorization: `Bearer ${bearer}`,
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
      },
      data: {
        jsonrpc: '2.0',
        id: 1,
        method: 'tools/call',
        params: {
          name: 'call_tool',
          arguments: { tool: `${server.slug}.alpha`, arguments: { text: 'from Home' } },
        },
      },
    });
  expect((await call(`${token}x`)).status()).toBe(401);
  expect(await control.upstreamCalls(server.slug)).toHaveLength(0);
  expect((await call(token)).status()).toBe(200);
  expect((await control.upstreamCalls(server.slug)).map(({ tool }) => tool)).toEqual(['alpha']);

  await dialog.getByRole('button', { name: t.done }).click();
  await expect(dialog).toBeHidden();
  const agent = agents.getByRole('listitem').filter({ hasText: 'home-agent' });
  await expect(agent).toBeVisible();
  await expect(agents.getByRole('listitem')).toHaveCount(2);
  const nowhere = async (label: string) => {
    await guard.secretGone(page, token, label);
    expect(page.url().includes(token), `${label} is in the address`).toBe(false);
  };
  await nowhere('the token');

  // Also when everything comes from the server again.
  await reloadDocument(page);
  await homeReady(page);
  await expect(agent).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: h.headlines.firstAgent })).toHaveCount(
    0,
  );
  await nowhere('the token after a reload');
});

test('a service signed in to from Home with a personal token is connected there and in Tools', async ({
  page,
  guard,
}) => {
  // Home shows six services: those that need a sign-in first, each group by its slug.
  const slug = `a-${Math.random().toString(36).slice(2, 8)}`;
  const server = await control.registerServer('plain', 'pat_user', { slug });
  const person = await newPerson('plain', 'Token Giver', false);
  await signInWith(page, person.link);

  const { states } = strings.catalog;
  const row = page
    .getByRole('list', { name: h.serviceList })
    .getByRole('listitem')
    .filter({ has: page.getByText(server.name, { exact: true }) });
  await expect(row.getByText(states.missing)).toBeVisible();
  await row.getByRole('button', { name: c.connectAria(server.name) }).click();
  const dialog = page.getByRole('dialog', { name: c.dialog.tokenTitle(server.name) });
  const secret = `e2e-personal-${Math.random().toString(36).slice(2)}`;
  guard.secret(secret, 'the personal token');
  await dialog.getByLabel(c.dialog.token(server.name)).fill(secret);
  await dialog.getByRole('button', { name: c.connect, exact: true }).click();
  await expect(page.getByText(c.tokenSaved(server.name))).toBeVisible();
  await expect(dialog).toBeHidden();

  // It stays in sight, connected, and has nothing to press any more.
  await expect(row.getByText(states.ready, { exact: true })).toBeVisible();
  await expect(row.getByRole('button')).toHaveCount(0);
  await guard.secretGone(page, secret, 'the personal token');

  await openPage(page, strings.nav.tools);
  const service = await findService(page, server);
  await expect(service.getByText(states.ready, { exact: true })).toBeVisible();
});
