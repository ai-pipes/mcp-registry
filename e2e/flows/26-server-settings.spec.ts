// Scenario 26: the life of a server on its page. An administrator adds it for themselves only, and a
// member and their agent do not find it; opened to everyone, they do. Its address moves and the new
// key goes with it in one save: the new upstream takes no other, so the member's call proves that it
// came. Turned off after a question, the server is gone for both; turned on, it is back.
import type { Page } from '@playwright/test';
import {
  agentHas,
  callTool,
  control,
  createToken,
  expect,
  findService,
  getStacks,
  newPerson,
  openDocument,
  openPage,
  reloadDocument,
  shellReady,
  signInWith,
  strings,
  test,
} from './fixtures.ts';

const { catalog, form: f, nav } = strings;
const { add, list, page: t } = strings.servers;

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true });
const tab = (page: Page, name: string) => page.getByRole('link', { name, exact: true });

/** The member looks for the server on a fresh Tools page. */
async function looksFor(page: Page, server: { slug: string; name: string }, there: boolean) {
  await reloadDocument(page);
  await shellReady(page);
  if (there) {
    await findService(page, server);
    return;
  }
  // Another service is there, so the answer has come, and this one is not in it.
  const services = page.getByRole('article');
  await page.getByRole('searchbox', { name: catalog.search }).fill('');
  await expect(services.first()).toBeVisible();
  await page.getByRole('searchbox', { name: catalog.search }).fill(server.slug);
  await expect(page.getByText(catalog.nothingFound)).toBeVisible();
  await expect(services).toHaveCount(0);
}

test('a server is added for its administrator, opened to everyone, moved with a new key, turned off and on', async ({
  page,
  request,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const server = { slug: `moved-${suffix}`, name: `Moved ${suffix}` };
  const firstKey = `first-key-${suffix}`;
  // What the control API gives a server of this kind: its upstream answers 401 to anything else.
  const newKey = 'e2e-shared-secret';
  guard.secret(firstKey, 'the first key');
  guard.secret(newKey, 'the new key');
  const before = await control.registerServer('plain', 'none', { tools: ['alpha'] });
  const after = await control.registerServer('plain', 'shared_secret', { tools: ['alpha'] });
  const admin = await newPerson('plain', `Server Keeper ${suffix}`, true);
  const member = await newPerson('plain', `Server User ${suffix}`, false);
  await signInWith(page, admin.link);

  const theirs = await guard.newPage();
  await signInWith(theirs, member.link);
  await openPage(theirs, nav.tokens);
  const agent = await createToken(theirs, guard, /^\/api\/tokens$/, 'laptop');
  await openPage(theirs, nav.tools);
  const agentSees = () => agentHas(request, base, agent, server.slug);

  await openDocument(page, `${base}/admin/servers/new`);
  await shellReady(page);
  await field(page, f.url).fill(before.url);
  await field(page, f.name).fill(server.name);
  await expect(field(page, f.slug)).toHaveValue(server.slug);
  await button(page, add.next).click();
  await page.getByRole('radio', { name: list.signIn.shared_secret }).click();
  await field(page, f.sharedKey.label).fill(firstKey);
  await button(page, add.next).click();
  await expect(page.getByRole('radio', { name: add.me })).toBeChecked();
  await button(page, add.submit).click();
  await expect(page).toHaveURL(`${base}/admin/servers/${server.slug}`);
  await expect(page.getByRole('row', { name: /alpha/ })).toBeVisible();
  await guard.secretGone(page, firstKey, 'the first key');

  await looksFor(theirs, server, false);
  expect(await agentSees()).toBe(false);

  await tab(page, t.tabs.access).click();
  await expect(page.getByRole('radio', { name: t.access.some })).toBeChecked();
  await page.getByRole('radio', { name: t.access.all }).click();
  await button(page, t.access.save).click();
  await expect(page.getByText(t.access.saved)).toBeVisible();
  await looksFor(theirs, server, true);
  expect(await agentSees()).toBe(true);

  // The page says that the key goes with the old address, and not once the new one is typed.
  await tab(page, t.tabs.settings).click();
  await field(page, f.url).fill(after.url);
  await expect(page.getByText(f.sharedKey.cleared)).toBeVisible();
  await field(page, f.sharedKey.label).fill(newKey);
  await expect(page.getByText(f.sharedKey.cleared)).toHaveCount(0);
  await button(page, t.settings.save).click();
  await expect(page.getByText(t.settings.saved)).toBeVisible();
  await expect(page.getByText(t.settings.clean)).toBeVisible();
  await guard.secretGone(page, newKey, 'the new key');
  await button(page, t.update).click();
  await expect(page.getByText(t.updated(0, 0, 0))).toBeVisible();
  await expect(page.getByText(t.updateFailed)).toHaveCount(0);

  const call = async () => {
    const answer = await callTool(request, base, agent, `${server.slug}.alpha`, { text: 'hello' });
    expect(answer.status()).toBe(200);
    return answer.text();
  };
  expect(await call()).not.toContain('"isError":true');
  const calls = await control.upstreamCalls(after.slug);
  expect(calls.map(({ tool }) => tool)).toEqual(['alpha']);
  expect(await control.upstreamCalls(before.slug)).toEqual([]);

  // Turned off after the question, and only then.
  await button(page, t.turnOff).click();
  const question = page.getByRole('alertdialog', { name: t.turnOffQuestion(server.name) });
  await question.getByRole('button', { name: strings.confirm.cancel }).click();
  await expect(question).toBeHidden();
  expect(await agentSees()).toBe(true);
  await button(page, t.turnOff).click();
  await question.getByRole('button', { name: t.turnOff }).click();
  await expect(page.getByText(t.isOff)).toBeVisible();
  await expect(button(page, t.update)).toHaveCount(0);
  await looksFor(theirs, server, false);
  expect(await agentSees()).toBe(false);
  expect(await call()).toContain('"isError":true');

  await button(page, t.turnOn).click();
  await expect(page.getByText(t.isOff)).toHaveCount(0);
  await looksFor(theirs, server, true);
  expect(await agentSees()).toBe(true);
  expect(await call()).not.toContain('"isError":true');
  expect(await control.upstreamCalls(after.slug)).toHaveLength(2);
});
