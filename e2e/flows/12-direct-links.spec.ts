// Scenario 12: a page reload on a deep link serves the app; an unknown API path does not.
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
  reloadDocument,
} from './fixtures.ts';

test('a reload on /admin/servers/new and /connections serves the app, /api/unknown does not', async ({
  page,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const admin = await newPerson('plain', 'Deep Linker', true);
  await signInWith(page, admin.link);

  await openDocument(page, `${base}/admin/servers/new`);
  await shellReady(page);
  await expect(page.getByRole('heading', { level: 1, name: strings.servers.create })).toBeVisible();
  await shellReady(page);
  await reloadDocument(page);
  await shellReady(page);
  await expect(page.getByRole('heading', { level: 1, name: strings.servers.create })).toBeVisible();
  await shellReady(page);
  await expect(page).toHaveURL(`${base}/admin/servers/new`);

  // The address agents give for a sign-in leads to the services that wait for one.
  await control.registerServer('plain', 'oauth_user');
  const toolsShown = async () => {
    await shellReady(page);
    await expect(
      page.getByRole('heading', { level: 1, name: strings.catalog.title }),
    ).toBeVisible();
    await expect(page.getByRole('article').first()).toBeVisible();
    await expect(page).toHaveURL(`${base}/catalog?show=need`);
  };
  await openDocument(page, `${base}/connections`);
  await toolsShown();
  await reloadDocument(page);
  await toolsShown();
  // The server gives the app at the old address each time, not only at the first one.
  await openDocument(page, `${base}/connections`);
  await toolsShown();

  // An unknown page is the app's own "not found"; an unknown API path is a JSON 404, not the app.
  await openDocument(page, `${base}/no-such-page`);
  await shellReady(page);
  await expect(page.getByText(strings.access.notFound)).toBeVisible();
  const unknown = await page.request.get(`${base}/api/unknown`);
  expect(unknown.status()).toBe(404);
  expect(unknown.headers()['content-type']).toContain('application/json');
  expect(await unknown.text()).not.toContain('<div id="root">');
});

test('a signed-out reload on a deep link shows the sign-in page at the same address', async ({
  page,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  await openDocument(page, `${base}/admin/servers/new`);
  await expect(page.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
  await reloadDocument(page);
  await expect(page.getByRole('heading', { level: 1, name: strings.login.title })).toBeVisible();
  await expect(page.getByText(strings.login.sessionEnded.nobody)).toHaveCount(0); // none has
  await expect(page).toHaveURL(`${base}/admin/servers/new`);
});
