// Scenario 17: the guide on Home, for a person whose agents have never made a call. An agent signs
// in through the consent page, the person signs in to a service, the agent calls one of its tools;
// the page notices the agent and the call by itself. Also: leaving the guide and going on with it,
// and a token created in it.
import type { Locator, Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  callTool,
  control,
  findService,
  getStacks,
  homeReady,
  leave,
  leaveGuide,
  newPerson,
  openDocument,
  openPage,
  reloadDocument,
  signInWith,
  toolsList,
  type Guard,
} from './fixtures.ts';
import { allowDecisionLoss, authorizeURL, body, pkce, stringAt } from './oauthClient.ts';

const h = strings.home;
const g = h.guide;
const c = strings.connections;

/** The page asks every 5 s while it waits. */
const NOTICED = { timeout: 20_000 };

const guideOf = (page: Page) => page.getByRole('region', { name: g.title, exact: true });
/** The heading of a step, which opens and closes it; its name goes on with what is known of it. */
const step = (page: Page, title: string) =>
  guideOf(page).getByRole('button', { name: new RegExp(`^\\d?${title}`) });
const isOpen = (page: Page, title: string) =>
  expect(step(page, title)).toHaveAttribute('aria-expanded', 'true');
/** What the page tells a screen reader. */
const said = (page: Page) => page.getByTestId('guide-said');

/** Signs a person in to a service of the page with a token of their own, which is then nowhere. */
async function giveToken(page: Page, service: Locator, name: string, guard: Guard) {
  await service.getByRole('button', { name: c.connectAria(name) }).click();
  const dialog = page.getByRole('dialog', { name: c.dialog.tokenTitle(name) });
  const secret = `e2e-personal-${Math.random().toString(36).slice(2)}`;
  guard.secret(secret, 'the personal token');
  await dialog.getByLabel(c.dialog.token(name)).fill(secret);
  await dialog.getByRole('button', { name: c.connect, exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(service.getByText(strings.catalog.states.ready, { exact: true })).toBeVisible();
  await guard.secretGone(page, secret, 'the personal token');
}

const usageOf = async (page: Page, base: string) => {
  const res = await page.context().request.get(`${base}/api/usage?tz=UTC`);
  expect(res.status()).toBe(200);
  return body(res);
};

test('a new person goes through the guide to the first call, and nobody else sees that call', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  // The list of the guide has room for six, in the order of the slugs.
  const slug = `a-guide-${Math.random().toString(36).slice(2, 8)}`;
  const server = await control.registerServer('plain', 'pat_user', { slug, tools: ['whoami'] });
  // The gateway learns the tools of such a service with the sign-in of an administrator.
  const admin = await newPerson('plain', 'Ada Admin', true);
  const adminPage = await guard.newPage();
  await signInWith(adminPage, admin.link);
  await openPage(adminPage, strings.nav.tools);
  await giveToken(adminPage, await findService(adminPage, server), server.name, guard);
  await openDocument(adminPage, `${base}/admin/servers/${slug}`);
  await adminPage.getByRole('button', { name: strings.servers.page.update }).click();
  await expect(adminPage.getByText(strings.servers.page.updated(1, 0, 0))).toBeVisible();

  const clientName = `Guide Client ${slug}`;
  const client = await control.oauthClient('plain', clientName);
  const person = await newPerson('plain', 'Nadia New', false);
  await signInWith(page, person.link);
  await expect(page.getByRole('heading', { level: 1, name: g.welcome('Nadia') })).toBeVisible();
  await isOpen(page, g.agent.title);
  const command = `claude mcp add --transport http mcp-registry ${base}/mcp`;
  await expect(guideOf(page).getByText(command, { exact: true })).toBeVisible();
  await expect(guideOf(page).getByText(g.agent.notices)).toBeVisible();

  // The agent opens its sign-in in another tab; the person allows it there.
  const tab = await guard.newTab(page);
  allowDecisionLoss(guard, tab);
  const p = pkce();
  await openDocument(tab, authorizeURL(base, client, p));
  await expect(
    tab.getByRole('heading', { level: 1, name: strings.oauth.consentTitle(clientName) }),
  ).toBeVisible();
  await leave(tab, () => tab.getByRole('button', { name: strings.oauth.allow }).click());
  await tab.waitForURL((u) => u.href.startsWith(`${client.redirectUri}?`));
  const { code } = await control.lastCallback(client.clientId);
  const exchanged = await request.post(`${base}/oauth/token`, {
    form: {
      grant_type: 'authorization_code',
      code,
      redirect_uri: client.redirectUri,
      client_id: client.clientId,
      code_verifier: p.verifier,
      resource: `${base}/mcp`,
    },
  });
  expect(exchanged.status()).toBe(200);
  const access = stringAt(await body(exchanged), 'access_token');
  guard.secret(access, 'the OAuth access token');

  // The guide notices it and goes on to the services.
  const connected = g.agent.connected([clientName]);
  await expect(said(page)).toHaveText(`${connected}. ${g.nowOpen(g.services.title)}`, NOTICED);
  await isOpen(page, g.services.title);
  await expect(step(page, g.agent.title)).toHaveAttribute('aria-expanded', 'false');
  await expect(step(page, g.agent.title)).toContainText(connected);
  await expect(step(page, g.agent.title)).toContainText(g.done);

  // Step 2: a personal token for one service.
  const row = guideOf(page).getByRole('listitem').filter({ hasText: server.name }).last();
  await giveToken(page, row, server.name, guard);
  await guideOf(page).getByRole('button', { name: g.next, exact: true }).click();

  // Step 3: a question about that service first; its tool does not say that it only reads. Looking at
  // the tools is not a call.
  await isOpen(page, g.questions.title);
  await expect(guideOf(page).getByText(g.questions.careful(server.name))).toBeVisible();
  expect((await toolsList(request, base, access)).status()).toBe(200);
  expect(await usageOf(page, base)).toMatchObject({ hasCalls: false });
  await expect(guideOf(page).getByText(g.questions.notices)).toBeVisible();
  expect((await callTool(request, base, access, `${slug}.whoami`)).status()).toBe(200);
  expect((await control.upstreamCalls(slug)).map(({ tool }) => tool)).toEqual(['whoami']);

  // The end, which names the agent and the service.
  const end = page.getByRole('region', { name: g.end.works, exact: true });
  await expect(end.getByRole('heading', { level: 1, name: g.end.works })).toBeVisible(NOTICED);
  await expect(end.getByText(g.end.firstCall(clientName, server.name))).toBeVisible();
  await end.getByRole('button', { name: g.end.home }).click();

  // Home, with the call among those of the service, also when it all comes from the server again.
  const week = page.getByRole('region', { name: strings.week.title });
  const ofService = week.getByRole('link', { name: h.week.usedAria(server.name, 1), exact: true });
  const calls = week.getByRole('paragraph').filter({ hasText: h.week.byAgents(1) });
  const homeHasIt = async () => {
    await homeReady(page);
    await expect(page.getByRole('heading', { level: 1, name: h.headings.calm })).toBeVisible();
    await expect(calls).toHaveText(`1 ${h.week.byAgents(1)}`);
    await expect(ofService).toBeVisible();
    const agents = page.getByRole('region', { name: h.agents.title });
    await expect(agents.getByRole('listitem').filter({ hasText: clientName })).toBeVisible();
    await expect(guideOf(page)).toHaveCount(0);
  };
  await homeHasIt();
  await reloadDocument(page);
  await homeHasIt();
  expect(await usageOf(page, base)).toMatchObject({
    hasCalls: true,
    servers: [{ server: slug, calls: 1, failed: 0, signIn: 0, timeout: 0 }],
  });

  // Another person of the same gateway, to whom the same service is open: a newcomer.
  const other = await newPerson('plain', 'Omar Other', false);
  const otherPage = await guard.newPage();
  await signInWith(otherPage, other.link);
  const theirCatalog = await otherPage.context().request.get(`${base}/api/catalog`);
  expect(await theirCatalog.json()).toContainEqual(expect.objectContaining({ slug }));
  await expect(otherPage.getByRole('heading', { level: 1, name: g.welcome('Omar') })).toBeVisible();
  await leaveGuide(otherPage);
  await expect(
    otherPage.getByRole('heading', { level: 1, name: h.headings.noAgentYet }),
  ).toBeVisible();
  await expect(otherPage.getByRole('region', { name: strings.week.title })).toHaveCount(0);
  await expect(otherPage.getByText(clientName)).toHaveCount(0);
  const theirs = await usageOf(otherPage, base);
  expect(theirs).toMatchObject({ hasCalls: false, servers: [] });
  expect(JSON.stringify(theirs)).not.toMatch(/"(calls|failed)":[1-9]/);
});

test('the guide is left, stays away after a reload, and is gone on with', async ({ page }) => {
  await control.registerServer('plain', 'none');
  const person = await newPerson('plain', 'Sam Skipper', false);
  await signInWith(page, person.link);
  await isOpen(page, g.agent.title);
  await leaveGuide(page);
  await expect(guideOf(page)).toHaveCount(0);

  await reloadDocument(page);
  await homeReady(page);
  await expect(page.getByRole('heading', { level: 1, name: h.headings.noAgentYet })).toBeVisible();
  await expect(guideOf(page)).toHaveCount(0);

  await page.getByRole('button', { name: h.headings.goOn }).click();
  await isOpen(page, g.agent.title);
  // Going on is remembered too.
  await reloadDocument(page);
  await homeReady(page);
  await isOpen(page, g.agent.title);
});

test('a token created in the guide stays until the person dismisses it, and is gone after a reload', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  await control.registerServer('plain', 'none');
  const person = await newPerson('plain', 'Tess Token', false);
  await signInWith(page, person.link);
  const guide = guideOf(page);
  await guide.getByRole('button', { name: strings.connectAgent.useToken }).click();
  await guide.getByRole('textbox', { name: strings.tokens.name }).fill('laptop');
  await guide.getByRole('button', { name: strings.tokens.submit, exact: true }).click();
  await expect(guide.getByText(strings.tokens.shownOnce)).toBeVisible();
  const command = await guide.getByText('claude mcp add').innerText();
  const token = /Bearer (sk_[A-Za-z0-9_-]{41,})"$/.exec(command)?.[1] ?? '';
  // The answer that created it is the one response allowed to carry it.
  guard.secret(token, 'the token', { page, method: 'POST', path: '/api/tokens' });
  // Its words are kept whole on the screen; selected by hand it is the same command.
  const expected = `claude mcp add --transport http mcp-registry ${base}/mcp --header "Authorization: Bearer ${token}"`;
  const selected = await guide.getByText('claude mcp add').evaluate((element) => {
    const selection = window.getSelection()!;
    selection.selectAllChildren(element);
    const text = selection.toString();
    selection.removeAllRanges();
    return text;
  });
  expect(command === expected, 'the command as it is shown').toBe(true);
  expect(selected === expected, 'the command as it is selected').toBe(true);

  // The agent comes with it: the page says so and takes nothing away.
  expect((await toolsList(request, base, token)).status()).toBe(200);
  const connected = g.agent.connected([g.agentName.token('laptop')]);
  await expect(said(page)).toHaveText(`${connected}. ${g.pressNext}`, NOTICED);
  expect((await guide.innerText()).includes(token), 'the token is still shown').toBe(true);
  await expect(page.getByRole('button', { name: g.skip })).toBeDisabled();

  // After a reload the guide knows the agent, and the token is nowhere.
  await reloadDocument(page);
  await homeReady(page);
  await isOpen(page, g.services.title);
  const nowhere = async (label: string) => {
    await guard.secretGone(page, token, label);
    expect(page.url().includes(token), `${label} is in the address`).toBe(false);
  };
  await nowhere('the token after a reload');
  await step(page, g.agent.title).click();
  await expect(guide.getByText(`${connected}.`, { exact: true })).toBeVisible();
  await expect(guide.getByRole('button', { name: g.agent.another })).toBeVisible();
  await nowhere('the token in step 1 after a reload');
});
