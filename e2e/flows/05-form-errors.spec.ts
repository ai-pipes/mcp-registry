// Scenario 5: a prefix that cannot be one is refused on its step; a prefix that is taken and a bad
// header name are refused by the server at the end: each time the page goes back to the step with the
// field, the error is under it, and nothing is created.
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
} from './fixtures.ts';

const f = strings.form;

const a = strings.servers.add;

// The text of the domain rule (catalog/domain), which the UI shows as the server wrote it.
const HEADER_REFUSED = 'header name may contain letters, digits and dashes';
const KEY = 'a-secret-value';

test('a bad or taken prefix and a bad header name are shown under their own fields and create nothing', async ({
  page,
  guard,
}) => {
  const stacks = await getStacks();
  guard.excuseRefusal(409, /^\/api\/servers$/, 'the refusal of the taken prefix', page);
  guard.excuseRefusal(422, /^\/api\/servers$/, 'the refusal of the bad header name', page);
  const base = stacks.plain.baseURL;
  const upstream = await control.registerServer('plain', 'none');
  const suffix = Math.random().toString(36).slice(2, 8);
  const formName = `Never Created ${suffix}`; // unique, so the flow can be repeated on one stack
  const admin = await newPerson('plain', 'Form Breaker', true);
  await signInWith(page, admin.link);
  await openDocument(page, `${base}/admin/servers/new`);
  await shellReady(page);

  const field = (label: string) => page.getByLabel(label, { exact: true });
  const go = (name: string) => page.getByRole('button', { name, exact: true }).click();
  const heading = (title: string) => page.getByRole('heading', { level: 2, name: title });
  const slug = field(f.slug);
  const header = field(f.header);
  // The text of the error shown for a field: what its aria-describedby points to, first entry.
  const errorOf = async (of: typeof slug) => {
    await expect(of).toHaveAttribute('aria-invalid', 'true');
    await expect(of).toBeFocused();
    const id = (await of.getAttribute('aria-describedby'))?.split(' ')[0];
    return id === undefined ? null : page.locator(`[id="${id}"]`).innerText();
  };

  await field(f.url).fill(upstream.url);
  await field(f.name).fill(formName);
  await slug.fill('Bad Slug!');
  await go(a.next);
  expect(await errorOf(slug)).toBe(f.slugInvalid);
  await expect(field(f.name)).not.toHaveAttribute('aria-invalid');
  await expect(field(f.url)).not.toHaveAttribute('aria-invalid');

  // The prefix of another server, and a header name only the server judges.
  await slug.fill(upstream.slug);
  await go(a.next);
  await page.getByRole('radio', { name: strings.servers.list.signIn.shared_secret }).click();
  await field(f.sharedKey.label).fill(KEY);
  await go(f.sent.key.title);
  await header.fill('Bad Header!');
  await go(a.next);
  await go(a.submit);

  // Which of the two the server refuses first is its own matter: the header, before it looks for others.
  await expect(heading(a.titles.signIn)).toBeVisible();
  expect(await errorOf(header)).toBe(HEADER_REFUSED);
  await expect(field(f.template)).not.toHaveAttribute('aria-invalid');
  await expect(page).toHaveURL(`${base}/admin/servers/new`);
  // The key that was sent is gone from its field, and the page says so.
  await expect(field(f.sharedKey.label)).toHaveValue('');
  await expect(page.getByText(a.secretGone.shared)).toBeVisible();

  await header.fill('X-Api-Key');
  await field(f.sharedKey.label).fill(KEY);
  await go(a.next);
  await go(a.submit);
  await expect(heading(a.titles.address)).toBeVisible();
  expect(await errorOf(slug)).toBe(f.slugTaken);

  // Negative control: with both fixed the same page creates the server.
  await slug.fill(`never-${suffix}`);
  await go(a.next);
  await field(f.sharedKey.label).fill(KEY);
  await go(a.next);
  await go(a.submit);
  await expect(page.getByText(a.added(formName))).toBeVisible();
  // The page of the new server shows its name once the server's answer is in; wait for that before
  // navigating on, so the answer is consumed (a navigation drops an unfinished body).
  await expect(page.getByRole('heading', { level: 1, name: new RegExp(formName) })).toBeVisible();
  // Searched for: the list has pages.
  await openDocument(page, `${base}/admin/servers?q=${encodeURIComponent(formName)}`);
  await shellReady(page);
  await expect(page.getByRole('row', { name: new RegExp(formName) })).toHaveCount(1);
});
