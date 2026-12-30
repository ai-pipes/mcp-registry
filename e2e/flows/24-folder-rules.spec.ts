// Scenario 24: the rules of a folder. An administrator makes a folder and lands on its page, closes it
// for a group and has its changes reviewed; the first version of a member's skill waits. Taking the
// review off says what becomes of that version, and an administrator can still approve it. The folder
// is opened to everyone only after a separate tick, and somebody from outside sees the skill then.
import type { Page } from '@playwright/test';
import {
  answersRead,
  createGroup,
  createSkill,
  expect,
  getStacks,
  newPerson,
  openDocument,
  openPage,
  shellReady,
  signInWith,
  strings,
  test,
} from './fixtures.ts';

const { nav, folders: f, folderRules: t, reviews } = strings;
const { rules } = strings.artifactAccess;

test('an administrator closes a folder, has its changes reviewed, and opens it only after a tick', async ({
  page,
  guard,
}) => {
  const base = (await getStacks()).plain.baseURL;
  const suffix = Math.random().toString(36).slice(2, 8);
  const folder = `rules-${suffix}`;
  const skill = `ruled-skill-${suffix}`;
  const group = `local:rules-${suffix}`;
  const member = await newPerson('plain', `Ruled Member ${suffix}`, false);
  const outsider = await newPerson('plain', `Ruled Outsider ${suffix}`, false);
  const admin = await newPerson('plain', `Rule Maker ${suffix}`, true);
  await signInWith(page, admin.link);
  await createGroup(page, group, member.name);

  // A new folder opens its own page, which says that it is open.
  await openPage(page, nav.folders);
  await page.getByRole('link', { name: f.new, exact: true }).click();
  await page.getByRole('textbox', { name: f.fields.name }).fill(folder);
  await page.getByRole('textbox', { name: f.fields.slug }).fill(folder);
  await page.getByRole('textbox', { name: f.fields.description }).fill('flow');
  await page.getByRole('button', { name: f.create }).click();
  await expect(page.getByRole('heading', { level: 1, name: folder })).toBeVisible();
  await expect(page).toHaveURL(`${base}/admin/folders/${folder}`);
  await expect(page.getByText(t.none)).toBeVisible();

  // Closed for the group, and reviewed by it.
  const sheet = page.getByRole('dialog', { name: t.titleOf(folder) });
  const question = (name: string) => sheet.getByRole('group', { name });
  const save = sheet.getByRole('button', { name: t.save });
  const onlyGroup = async (name: string) => {
    await question(name).getByRole('radio', { name: t.onlySome }).click();
    await question(name).getByRole('combobox', { name: strings.accessField.groups }).fill(group);
    await page.getByRole('option', { name: group, exact: true }).click();
  };
  const saved = async () => {
    await save.click();
    await expect(sheet).toBeHidden();
  };
  await page.getByRole('button', { name: t.set }).click();
  await onlyGroup(rules.sees);
  await onlyGroup(rules.approves);
  await saved();
  const panel = page.getByRole('region', { name: t.title });
  // Who sees it and who approves; everyone who sees it still publishes.
  await expect(panel.getByText(rules.groupsOf([group]), { exact: true })).toHaveCount(2);
  await expect(panel.getByText(t.openPublishers)).toBeVisible();
  await expect(page.getByText(t.none)).toHaveCount(0);

  // The member's skill waits: its page says so, and so does the one of the folder.
  const memberPage = await guard.newPage();
  await signInWith(memberPage, member.link);
  await createSkill(memberPage, folder, skill);
  await openDocument(memberPage, `${base}/skills/${skill}`);
  await shellReady(memberPage);
  await expect(
    memberPage.getByRole('button', { name: strings.artifacts.pending.withdraw }),
  ).toBeVisible();
  const openFolder = async () => {
    await openDocument(page, `${base}/admin/folders/${folder}`);
    await shellReady(page);
  };
  await openFolder();
  const use = page.getByRole('region', { name: f.use.title });
  await expect(use.getByRole('link', { name: f.use.versions(1) })).toBeVisible();

  const outsiderPage = await guard.newPage();
  guard.excuseRefusal(
    404,
    new RegExp(`^/api/artifacts/skill/${skill}`),
    'the outsider opens a skill of a folder they do not see',
    outsiderPage,
  );
  await signInWith(outsiderPage, outsider.link);
  const outsiderSees = async (who: Page, shown: boolean) => {
    await openDocument(who, `${base}/skills/${skill}`);
    await shellReady(who);
    await expect(
      shown
        ? who.getByRole('heading', { level: 1, name: skill })
        : who.getByText(strings.artifacts.kinds.skill.notFound),
    ).toBeVisible();
  };
  await outsiderSees(outsiderPage, false);

  // Without the review only an administrator can approve what waits, and can.
  await page.getByRole('button', { name: t.change }).click();
  await expect(sheet.getByText(t.waiting(1))).toHaveCount(0);
  await question(rules.approves).getByRole('radio', { name: rules.nobody }).click();
  await expect(sheet.getByText(t.waiting(1))).toBeVisible();
  await saved();
  await expect(panel.getByText(rules.nobody)).toBeVisible();
  await use.getByRole('link', { name: f.use.versions(1) }).click();
  await page.getByRole('link', { name: skill }).click();
  // A fault of that page, older than this flow: when it no longer asks, this goes with it.
  guard.excuseRefusal(
    404,
    new RegExp(`^/api/artifacts/skill/${skill}/(checks|diff)$`),
    'the page of the review asks again for the waiting version, which is approved by then',
    page,
  );
  await page.getByRole('button', { name: reviews.approve, exact: true }).click();
  await expect(page.getByText(reviews.approved(1))).toBeVisible();
  await outsiderSees(outsiderPage, false);

  // Open to everyone: not without the tick.
  await openFolder();
  await expect(use.getByText(f.use.none, { exact: true })).toBeVisible();
  await expect(use.getByText(f.use.noneWaits)).toBeVisible();
  await page.getByRole('button', { name: t.change }).click();
  await question(rules.sees).getByRole('radio', { name: rules.canSignIn }).click();
  await expect(sheet.getByText(t.opens.with(1, 0, 0))).toBeVisible();
  await expect(save).toBeDisabled();
  await sheet.getByRole('checkbox', { name: t.confirm }).click();
  await saved();
  await expect(panel.getByText(rules.canSignIn)).toBeVisible();
  await outsiderSees(outsiderPage, true);
  // The page asks for more once its heading is there: those answers are scanned before the end.
  await answersRead(outsiderPage);
});
