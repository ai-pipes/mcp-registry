// Scenario 7: two tabs edit the access of one server. The tab that was opened before the other saved
// is told that the server was changed meanwhile, whatever it does next:
//   - nothing is written by its save, and the change of the first tab stays;
//   - "Drop my changes" shows what the first tab saved and sends nothing;
//   - "Save over it" writes its own access, and the settings saved meanwhile stay.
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
import type { Page } from '@playwright/test';

const f = strings.form;
const t = strings.servers.page;
const a = strings.accessField;

const radio = (page: Page, name: string) => page.getByRole('radio', { name });
const group = (page: Page, name: string) =>
  page.getByRole('button', { name: f.removeGroup(name), exact: true });
const save = (page: Page) => page.getByRole('button', { name: t.access.save });

async function chooseGroup(page: Page, name: string) {
  await radio(page, t.access.some).click();
  await page.getByRole('combobox', { name: a.groups }).fill(name);
  await page.getByRole('combobox', { name: a.groups }).press('Enter');
  await page.keyboard.press('Escape'); // the open list hides the rest of the page
  await expect(group(page, name)).toBeVisible();
}

for (const branch of ['drop', 'overwrite'] as const) {
  test(`two tabs edit the access of one server: the second is told and may ${branch}`, async ({
    page,
    guard,
  }) => {
    const stacks = await getStacks();
    const server = await control.registerServer('plain', 'none');
    const admin = await newPerson('plain', 'Concurrent Editor', true);
    await signInWith(page, admin.link);
    const second = await guard.newTab(page); // another tab of the same session
    guard.excuseRefusal(
      409,
      new RegExp(`^/api/servers/${server.slug}$`),
      'the save of the second tab over what the first one saved',
      second,
    );

    const url = `${stacks.plain.baseURL}/admin/servers/${server.slug}?tab=access`;
    await openDocument(page, url);
    await shellReady(page);
    await openDocument(second, url);
    await shellReady(second);
    await chooseGroup(second, 'tab-two');

    // Tab one saves an access and a new name.
    await chooseGroup(page, 'tab-one');
    await save(page).click();
    await expect(page.getByText(t.access.saved)).toBeVisible();
    await page.getByRole('link', { name: t.tabs.settings, exact: true }).click();
    await page.getByLabel(f.name, { exact: true }).fill('Name from tab one');
    await page.getByRole('button', { name: t.settings.save }).click();
    await expect(page.getByText(t.settings.saved)).toBeVisible();

    // Tab two is told before or at its save: coming to the front it may read the server again. The
    // bar takes the button away.
    const bar = second.getByRole('alert').filter({ hasText: t.changed.title });
    await second.bringToFront();
    await expect(async () => {
      if (!(await bar.isVisible())) await save(second).click({ timeout: 1_000 });
      await expect(bar).toBeVisible({ timeout: 3_000 });
    }).toPass();
    await expect(bar).toContainText('tab-one');
    await expect(group(second, 'tab-two')).toBeVisible();
    await expect(save(second)).toBeDisabled();
    await reloadDocument(page);
    await shellReady(page);
    await expect(page.getByLabel(f.name, { exact: true })).toHaveValue('Name from tab one');
    await openDocument(page, url);
    await shellReady(page);
    await expect(group(page, 'tab-one')).toBeVisible();

    const [kept, gone] = branch === 'drop' ? ['tab-one', 'tab-two'] : ['tab-two', 'tab-one'];
    await bar.getByRole('button', { name: t.changed[branch] }).click();
    if (branch === 'overwrite') await expect(second.getByText(t.access.saved)).toBeVisible();
    await expect(bar).toBeHidden();
    await expect(group(second, kept)).toBeVisible();
    await expect(group(second, gone)).toHaveCount(0);

    await reloadDocument(page);
    await shellReady(page);
    await expect(group(page, kept)).toBeVisible();
    await expect(group(page, gone)).toHaveCount(0);
    await page.getByRole('link', { name: t.tabs.settings, exact: true }).click();
    await expect(page.getByLabel(f.name, { exact: true })).toHaveValue('Name from tab one');
  });
}
