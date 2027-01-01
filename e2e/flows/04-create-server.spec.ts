// Scenario 4: a server without a sign-in is added in three steps; its tools appear on its page and in
// the catalog, for the administrator only until it is opened to others.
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
  findService,
  openTools,
} from './fixtures.ts';

const f = strings.form;
const a = strings.servers.add;

test('a server added in three steps shows its tools on its page and in the catalog', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  // A fake upstream with two tools. The server the control API registers on it is only the means
  // to get one; the flow below creates a second server, through the page, on the same upstream.
  const upstream = await control.registerServer('plain', 'none', { tools: ['alpha', 'beta'] });
  const slug = `form-${Math.random().toString(36).slice(2, 8)}`;
  const formName = `Form Created ${slug}`; // unique, so the flow can be repeated on one stack
  const admin = await newPerson('plain', 'Server Author', true);
  await signInWith(page, admin.link);

  // Before: the catalog has the registered server and nothing of the new one.
  await openPage(page, strings.nav.tools);
  await findService(page, upstream);
  await page.getByRole('searchbox', { name: strings.catalog.search }).fill(slug);
  await expect(page.getByText(strings.catalog.nothingFound)).toBeVisible();
  await expect(page.getByText(slug)).toHaveCount(0);

  await openDocument(page, `${base}/admin/servers`);
  await shellReady(page);
  await page.getByRole('link', { name: strings.servers.create }).click();
  await expect(page.getByRole('heading', { level: 1, name: strings.servers.create })).toBeVisible();
  await page.getByLabel(f.url, { exact: true }).fill(upstream.url);
  await page.getByLabel(f.name, { exact: true }).fill(formName);
  // The prefix follows the name until it is written by hand.
  await expect(page.getByLabel(f.slug, { exact: true })).toHaveValue(`form-created-${slug}`);
  await page.getByLabel(f.slug, { exact: true }).fill(slug);
  await page.getByLabel(f.description, { exact: true }).fill('Made on the page');
  await page.getByRole('button', { name: a.next }).click();

  const signIn = strings.servers.list.signIn;
  await expect(page.getByRole('radio', { name: signIn.oauth_user })).toBeChecked();
  await page.getByRole('radio', { name: signIn.none }).click();
  await page.getByRole('button', { name: a.next }).click();

  await expect(page.getByRole('radio', { name: a.me })).toBeChecked();
  await page.getByRole('button', { name: a.submit }).click();

  // The server page: created, synced, with both tools.
  await expect(page.getByText(a.added(formName))).toBeVisible();
  await expect(page).toHaveURL(`${base}/admin/servers/${slug}`);
  await expect(page.getByRole('heading', { level: 1, name: new RegExp(formName) })).toBeVisible();
  const tools = page.getByRole('table');
  await expect(tools.getByRole('row', { name: /alpha/ })).toBeVisible();
  await expect(tools.getByRole('row', { name: /beta/ })).toBeVisible();
  await expect(page.getByText(strings.servers.page.updateFailed)).toHaveCount(0);

  // Nobody but the administrators can use it so far.
  const member = await newPerson('plain', 'Server Reader', false);
  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  const theirs = await memberPage.context().request.get(`${base}/api/catalog`);
  expect(theirs.status()).toBe(200);
  expect(await theirs.text()).not.toContain(slug);

  // The list of servers: the new one with 2 tools. Searched for: the list has pages.
  await openDocument(page, `${base}/admin/servers?q=${slug}`);
  await shellReady(page);
  const row = page.getByRole('row', { name: new RegExp(formName) });
  await expect(row.getByText(strings.servers.list.signIn.none)).toBeVisible();
  await expect(row.getByRole('cell', { name: '2', exact: true })).toBeVisible();

  // The catalog: the service with its refs.
  await openDocument(page, `${base}/catalog`);
  await shellReady(page);
  // The search narrows the catalog to this server, so what follows is about it only.
  await openTools(await findService(page, { slug, name: formName }), 2);
  await expect(page.getByText(`${slug}.alpha`, { exact: true })).toBeVisible();
  await expect(page.getByText(`${slug}.beta`, { exact: true })).toBeVisible();
  await expect(page.getByText(upstream.name)).toHaveCount(0); // the other server is filtered out
});
