import type { FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import {
  ANNA,
  closedRules,
  everyone,
  folderWorld,
  givenIn,
  holdFolders,
  isOff,
  openFolder,
  openRules,
  ops,
  skillIn,
  some,
  stale,
  waitingIn,
} from '../../../test/folderWorld.ts';
import { errorResponse } from '../../../test/msw/handlers.ts';
import { artifactKeys } from '@/api/artifacts.ts';

const SEES = 'Who sees it';
const PUBLISHES = 'Who publishes into it';
const APPROVES = 'Who approves changes';
const ALL = 'Everyone who can sign in';
const ALL_WHO_SEE = 'Everyone who sees it';
const SOME = 'Only some groups and people';
const NOBODY = 'Nobody, they go live at once';
const CONFIRM = 'I understand that everyone will see what is in it';
const REPLACES = 'Somebody else changed these rules meanwhile. Saving replaces theirs with yours.';

async function openSheet(button = 'Change the rules') {
  const app = await openFolder();
  const { user, queryClient } = app;
  await user.click(await screen.findByRole('button', { name: button }));
  const sheet = within(await screen.findByRole('dialog', { name: 'Rules of Ops' }));
  const part = (name: string) => within(sheet.getByRole('group', { name }));
  return {
    ...app,
    sheet,
    part,
    pick: (of: string, name: string) => user.click(part(of).getByRole('radio', { name })),
    picked: (of: string) =>
      part(of)
        .getAllByRole('radio')
        .filter((r) => r.getAttribute('aria-checked') === 'true')
        .map((r) => r.closest('label')?.textContent),
    save: () => sheet.getByRole('button', { name: 'Save the rules' }),
    /** Everything is asked again, as when the person comes back to the tab. */
    again: () => act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.folders })),
  };
}

async function refused(refuse: Response) {
  const users = { ...some(), users: [ANNA] };
  const world = folderWorld(ops({ ...closedRules, publishers: users }), { refuse });
  const opened = await openSheet();
  await opened.pick(APPROVES, NOBODY);
  await opened.user.click(opened.save());
  await waitFor(() => expect(world.sent).toHaveLength(1));
  return opened;
}

const closed = () =>
  waitFor(() => expect(screen.queryByRole('dialog', { name: 'Rules of Ops' })).toBeNull());

const NONE = { active: 0, archived: 0 };
const EMPTY = { skill: NONE, subagent: NONE };
const FIVE = { skill: { active: 5, archived: 0 }, subagent: NONE };
const CONFIRM_EMPTY = 'I understand that everyone will see this folder';
const TICK_GONE = 'What is in this folder has changed meanwhile, so the tick is gone.';

describe('RulesSheet', () => {
  it('begins with the rules there are, and saves a change', async () => {
    const world = folderWorld(ops(closedRules));
    const { user, part, pick, picked, save } = await openSheet();
    expect(picked(SEES)).toEqual([SOME]);
    expect(part(SEES).getByText('eng')).toBeTruthy();
    expect(picked(PUBLISHES)).toEqual([SOME]);
    expect(picked(APPROVES)).toEqual([SOME]);
    expect(part(APPROVES).getByText('qa')).toBeTruthy();
    // Nothing is changed yet.
    expect(isOff(save())).toBe(true);
    await pick(APPROVES, NOBODY);
    expect(part(APPROVES).queryByText('qa')).toBeNull();
    await user.click(save());
    expect(await screen.findByText('Rules saved')).toBeTruthy();
    await closed();
    expect(world.sent).toEqual([
      { visibility: some('eng'), publishers: some('eng'), review: 'none' },
    ]);
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Change the rules' })),
    );
  });

  it('everyone who sees the folder may be the reviewers', async () => {
    const world = folderWorld(ops(closedRules));
    const { user, pick, save } = await openSheet();
    await pick(APPROVES, ALL_WHO_SEE);
    await user.click(save());
    await closed();
    expect(world.sent).toEqual([{ ...closedRules, reviewers: everyone }]);
  });

  it('the rules of a folder without its own can be set as they are', async () => {
    const world = folderWorld(ops());
    const { user, save } = await openSheet('Set the rules');
    expect(isOff(save())).toBe(false);
    await user.click(save());
    await closed();
    expect(world.sent).toEqual([openRules]);
    // The button that opened it is gone: the page has the focus.
    expect(screen.queryByRole('button', { name: 'Set the rules' })).toBeNull();
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  });

  it('a choice is made by its text', async () => {
    folderWorld(ops());
    const { user, part, picked } = await openSheet();
    await user.click(part(APPROVES).getByText(ALL_WHO_SEE));
    expect(picked(APPROVES)).toEqual([ALL_WHO_SEE]);
    await user.click(part(SEES).getByText(SOME));
    expect(picked(SEES)).toEqual([SOME]);
  });

  it('somebody has to be named, and the first field that lacks it has the focus', async () => {
    const world = folderWorld(ops());
    const { user, part, pick, save } = await openSheet();
    await pick(PUBLISHES, SOME);
    await pick(APPROVES, SOME);
    await user.click(save());
    expect(part(PUBLISHES).getByText('Choose at least one group or person')).toBeTruthy();
    expect(part(APPROVES).getByText('Choose at least one group or person')).toBeTruthy();
    expect(document.activeElement).toBe(part(PUBLISHES).getByRole('combobox', { name: 'Groups' }));
    expect(world.sent).toEqual([]);
    // It is no longer about what is there.
    await pick(PUBLISHES, ALL_WHO_SEE);
    expect(part(PUBLISHES).queryByText('Choose at least one group or person')).toBeNull();
    expect(part(APPROVES).getByText('Choose at least one group or person')).toBeTruthy();
  });

  it('a group that is typed and a person that is picked are saved', async () => {
    const world = folderWorld(ops());
    const { user, part, pick, save } = await openSheet();
    await pick(SEES, SOME);
    await user.type(part(SEES).getByRole('combobox', { name: 'Groups' }), 'new-group{Enter}');
    await user.type(part(SEES).getByRole('combobox', { name: 'People' }), 'Anna');
    await user.click(await screen.findByRole('option', { name: /Anna/ }));
    await user.click(save());
    await waitFor(() =>
      expect(world.sent).toEqual([
        { ...openRules, visibility: { ...some('new-group'), users: [ANNA] } },
      ]),
    );
  });

  it('warns while only some see the folder and all of them publish', async () => {
    folderWorld(ops());
    const { sheet, pick } = await openSheet();
    const text = /^Everyone who sees this folder can publish into it/;
    expect(sheet.queryByText(text)).toBeNull();
    await pick(SEES, SOME);
    expect(sheet.getByText(text)).toBeTruthy();
    await pick(PUBLISHES, SOME);
    expect(sheet.queryByText(text)).toBeNull();
  });

  describe('a closed folder is opened to everyone', () => {
    it('only after a tick, which every change of who sees it takes away', async () => {
      const world = folderWorld(ops(closedRules));
      const { user, sheet, pick, save } = await openSheet();
      expect(sheet.queryByRole('checkbox')).toBeNull();
      await pick(SEES, ALL);
      expect(sheet.getByText('Everyone will see what is in it')).toBeTruthy();
      expect(
        sheet.getByText(
          'Now only some groups and people see its 3 skills, 1 subagent and 2 archived items.',
        ),
      ).toBeTruthy();
      expect(isOff(save())).toBe(true);
      await user.click(save());
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      expect(isOff(save())).toBe(false);
      await pick(SEES, SOME);
      await pick(SEES, ALL);
      expect(isOff(save())).toBe(true);
      expect(world.sent).toEqual([]);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      await user.click(save());
      await closed();
      expect(world.sent).toEqual([{ ...closedRules, visibility: everyone }]);
    });

    it('with nothing in it, it does not speak of what is in it', async () => {
      folderWorld(ops(closedRules, { counts: EMPTY }));
      const { sheet, pick } = await openSheet();
      await pick(SEES, ALL);
      expect(sheet.getByText('Everyone will see this folder')).toBeTruthy();
      expect(sheet.getByText(/^Nothing is published in it now\./)).toBeTruthy();
      expect(sheet.getByRole('checkbox', { name: CONFIRM_EMPTY })).toBeTruthy();
    });

    it('what is published after the tick is not opened with it: Save stops, and asks again', async () => {
      const world = folderWorld(ops(closedRules, { counts: EMPTY }));
      const { user, sheet, picked, pick, save } = await openSheet();
      await pick(SEES, ALL);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM_EMPTY }));
      world.folder = ops(closedRules, { counts: FIVE });
      await user.click(save());
      expect(await sheet.findByText(/^What is in this folder has just changed\./)).toBeTruthy();
      expect(world.sent).toEqual([]);
      expect(sheet.getByText('Not saved')).toBeTruthy();
      expect(sheet.queryByText('Error')).toBeNull();
      expect(sheet.getByText(TICK_GONE)).toBeTruthy();
      expect(sheet.getByText('Now only some groups and people see its 5 skills.')).toBeTruthy();
      expect(picked(SEES)).toEqual([ALL]);
      const box = sheet.getByRole('checkbox', { name: CONFIRM });
      expect(box.getAttribute('aria-checked')).toBe('false');
      expect(isOff(save())).toBe(true);
      await user.click(box);
      expect(sheet.queryByText(TICK_GONE)).toBeNull();
      expect(sheet.queryByText('Not saved')).toBeNull();
      await user.click(save());
      await closed();
      expect(world.sent).toHaveLength(1);
    });

    it('a refresh that brings other contents takes the tick away, and says so', async () => {
      const world = folderWorld(ops(closedRules, { counts: EMPTY }));
      const { user, sheet, pick, save, again } = await openSheet();
      await pick(SEES, ALL);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM_EMPTY }));
      world.folder = ops(closedRules, { counts: FIVE });
      await again();
      expect(await sheet.findByText(TICK_GONE)).toBeTruthy();
      expect(isOff(save())).toBe(true);
      // Back to what it was: that is another question too.
      world.folder = ops(closedRules, { counts: EMPTY });
      await again();
      const box = await sheet.findByRole('checkbox', { name: CONFIRM_EMPTY });
      expect(box.getAttribute('aria-checked')).toBe('false');
    });

    it('other contents do not stop a change that opens nothing', async () => {
      const world = folderWorld(ops(closedRules, { counts: EMPTY }));
      const { user, pick, save } = await openSheet();
      await pick(APPROVES, NOBODY);
      world.folder = ops(closedRules, { counts: FIVE });
      await user.click(save());
      await closed();
      expect(world.sent).toHaveLength(1);
    });

    it.each([
      [EMPTY, /^At the last check nothing was published in it\./, /^Nothing is published/],
      [FIVE, 'At the last check only some groups and people saw its 5 skills.', /^Now only some/],
    ])('after a failed refresh it speaks of the last check', async (counts, before, now) => {
      const world = folderWorld(ops(closedRules, { counts }));
      const { sheet, pick, again } = await openSheet();
      await pick(SEES, ALL);
      world.foldersFail = true;
      await again();
      expect(await sheet.findByText(before)).toBeTruthy();
      expect(sheet.queryByText(now)).toBeNull();
    });

    it('one that everyone sees already needs no tick', async () => {
      const world = folderWorld(ops({ ...openRules, publishers: some('eng') }));
      const { user, sheet, pick, save } = await openSheet();
      await pick(PUBLISHES, ALL_WHO_SEE);
      expect(sheet.queryByRole('checkbox')).toBeNull();
      await user.click(save());
      await closed();
      expect(world.sent).toEqual([openRules]);
    });

    it('somebody closes it while the panel is untouched: Save stops, and shows the new rules', async () => {
      const world = folderWorld(ops());
      const { user, sheet, picked, save } = await openSheet('Set the rules');
      await waitFor(() => expect(isOff(save())).toBe(false));
      world.folder = ops(closedRules);
      await user.click(save());
      expect(await sheet.findByText(/^The rules have just changed\./)).toBeTruthy();
      expect(sheet.getByText(/^Somebody else changed these rules.*These are the new/)).toBeTruthy();
      expect(picked(SEES)).toEqual([SOME]);
      expect(world.sent).toEqual([]);
    });

    it('somebody closes it while the panel is changed: Save stops, and asks for the tick', async () => {
      const world = folderWorld(ops());
      const { user, sheet, picked, pick, save } = await openSheet();
      await pick(APPROVES, ALL_WHO_SEE);
      world.folder = ops(closedRules);
      await user.click(save());
      expect(await sheet.findByText(/^The rules have just changed\./)).toBeTruthy();
      expect(sheet.getByText(REPLACES)).toBeTruthy();
      expect(world.sent).toEqual([]);
      // What was chosen is still there.
      expect(picked(APPROVES)).toEqual([ALL_WHO_SEE]);
      expect(isOff(save())).toBe(true);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      await user.click(save());
      await closed();
      expect(world.sent).toHaveLength(1);
    });

    it('when somebody else opens it, the question goes, with its tick', async () => {
      const world = folderWorld(ops(closedRules));
      const { user, sheet, pick, save, again } = await openSheet();
      await pick(SEES, ALL);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      world.folder = ops(openRules);
      await again();
      await waitFor(() => expect(sheet.queryByRole('checkbox')).toBeNull());
      expect(document.activeElement).not.toBe(document.body);
      world.folder = ops(closedRules);
      await again();
      expect(
        (await sheet.findByRole('checkbox', { name: CONFIRM })).getAttribute('aria-checked'),
      ).toBe('false');
      expect(isOff(save())).toBe(true);
    });
  });

  it('the rules that were changed before the panel was opened come into it', async () => {
    const world = folderWorld(ops());
    const { user } = await openFolder();
    world.folder = ops(closedRules);
    await user.click(screen.getByRole('button', { name: 'Change the rules' }));
    const sheet = within(await screen.findByRole('dialog'));
    expect(await sheet.findByText('qa')).toBeTruthy();
    expect(sheet.queryByText(REPLACES)).toBeNull();
  });

  it('a change of somebody else is told over what was changed here', async () => {
    const world = folderWorld(ops(closedRules));
    const { sheet, picked, pick, again } = await openSheet();
    await pick(PUBLISHES, ALL_WHO_SEE);
    world.folder = ops({ ...closedRules, reviewers: some('leads') });
    await again();
    expect(await sheet.findByText(REPLACES)).toBeTruthy();
    expect(picked(PUBLISHES)).toEqual([ALL_WHO_SEE]);
    expect(sheet.queryByText('leads')).toBeNull();
  });

  it('nothing is saved when the rules there are now do not load', async () => {
    const world = folderWorld(ops(closedRules));
    const { user, sheet, picked, pick, save } = await openSheet();
    await pick(APPROVES, NOBODY);
    world.foldersFail = true;
    await user.click(save());
    expect(await sheet.findByText(/^The rules there are now could not/)).toBeTruthy();
    expect(sheet.getByText(/^These rules may be out of date/)).toBeTruthy();
    expect(picked(APPROVES)).toEqual([NOBODY]);
    expect(world.sent).toEqual([]);
    world.foldersFail = false;
    await user.click(save());
    await closed();
    expect(world.sent).toHaveLength(1);
  });

  describe('the revision of the folder', () => {
    it('goes with the rules', async () => {
      const world = folderWorld(ops(closedRules, { revision: 4 }));
      const { user, pick, save } = await openSheet();
      await pick(APPROVES, NOBODY);
      await user.click(save());
      await closed();
      expect(world.asked).toEqual(['?revision=4']);
    });

    it.each<[string, Partial<FolderView>, Partial<FolderView>, string]>([
      [
        'restored it',
        { status: 'archived', revision: 4 },
        { status: 'active', revision: 5 },
        '?revision=5',
      ],
      ['renamed it', { revision: 4 }, { name: 'Operations', revision: 5 }, '?revision=5'],
      ['restored it, and the server tells no revision', { status: 'archived' }, {}, ''],
    ])('nothing is saved over a folder nobody has read: somebody %s', async (_, was, is, asked) => {
      const world = folderWorld(ops(closedRules, was));
      const { user, sheet, pick, save } = await openSheet();
      await pick(SEES, ALL);
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      world.folder = ops(closedRules, is);
      await user.click(save());
      expect(
        await sheet.findByText('This folder has just changed. Look at it before you save.'),
      ).toBeTruthy();
      expect(world.sent).toEqual([]);
      expect(sheet.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
      await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
      await user.click(save());
      await closed();
      expect(world.asked).toEqual([asked]);
    });

    it('is left out when the server gives none', async () => {
      const world = folderWorld(ops(closedRules));
      const { user, pick, save } = await openSheet();
      await pick(APPROVES, NOBODY);
      await user.click(save());
      await closed();
      expect(world.asked).toEqual(['']);
    });

    it.each<[string, () => ReturnType<typeof ops>, string]>([
      [
        'its rules',
        () => ops({ ...closedRules, reviewers: some('leads') }, { revision: 5 }),
        'The rules have just changed. Look at them before you save.',
      ],
      [
        'something else of it',
        () => ops(closedRules, { revision: 5, description: 'Other' }),
        'This folder has just changed. Look at it before you save.',
      ],
    ])(
      'when somebody changes %s at that very moment nothing is saved, and the tick goes',
      async (_, next, says) => {
        const world = folderWorld(ops(closedRules, { revision: 4 }), { refuse: stale() });
        const { user, sheet, picked, pick, save } = await openSheet();
        await pick(SEES, ALL);
        await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
        const put = () => world.sent.length;
        // Between the check and the write.
        Object.defineProperty(world, 'folder', {
          configurable: true,
          get: () => (put() > 0 ? next() : ops(closedRules, { revision: 4 })),
        });
        await user.click(save());
        expect(await sheet.findByText(says)).toBeTruthy();
        expect(sheet.getByText('Not saved')).toBeTruthy();
        expect(sheet.queryByText('Error')).toBeNull();
        expect(sheet.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
        expect(isOff(save())).toBe(true);
        // What was chosen is still there, and can be saved over what is there now.
        expect(picked(SEES)).toEqual([ALL]);
        Object.defineProperty(world, 'folder', { value: next(), writable: true });
        world.refuse = undefined;
        await user.click(sheet.getByRole('checkbox', { name: CONFIRM }));
        await user.click(save());
        await closed();
        expect(world.asked).toEqual(['?revision=4', '?revision=5']);
      },
    );
  });

  it('nothing is saved when the page was left meanwhile', async () => {
    const world = folderWorld(ops());
    const { user, router, save } = await openSheet('Set the rules');
    await waitFor(() => expect(isOff(save())).toBe(false));
    const go = holdFolders(world);
    await user.click(save());
    await act(() => router.navigate('/folders'));
    go();
    expect(await screen.findByRole('link', { name: 'Ops' })).toBeTruthy();
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(world.sent).toEqual([]);
  });

  describe('what is given out', () => {
    const NOTE = /given out/;

    it('counts it as the page does, while only some see the folder', async () => {
      folderWorld(ops(closedRules), {
        baselines: ['a', 'b', 'draft', 'gone']
          .map((s) => givenIn(s))
          .concat(givenIn('c', 'general')),
        skills: [skillIn('a'), skillIn('b'), skillIn('draft', { version: null })],
      });
      const { sheet, pick } = await openSheet();
      expect(
        await sheet.findByText(
          '4 skills of this folder are given out. Those who do not see the folder do not get them.',
        ),
      ).toBeTruthy();
      await pick(SEES, ALL);
      expect(sheet.queryByText(NOTE)).toBeNull();
    });

    it('says nothing when nothing is', async () => {
      folderWorld(ops(closedRules), { baselines: [givenIn('c', 'general')] });
      const { sheet } = await openSheet();
      await waitFor(() => expect(sheet.queryByText(NOTE)).toBeNull());
    });

    it.each([{ baselines: null }])(
      'when that is not known, it says so with an if',
      async (more) => {
        folderWorld(ops(closedRules), more);
        const { sheet } = await openSheet();
        expect(await sheet.findByText(/^If skills of this folder are given out,/)).toBeTruthy();
      },
    );
  });

  describe('the review is taken off', () => {
    const NOTE = /only an administrator can approve/;

    it.each([
      [
        [waitingIn('a')],
        /^1 version waits for review here\. Without a review only an administrator can approve it,.* Archived items may have waiting versions too\.$/,
      ],
      [
        [waitingIn('a'), waitingIn('b'), waitingIn('c', { slug: 'general', name: 'General' })],
        /^2 versions wait for review here\. .* can approve them,/,
      ],
      [null, /^If a version waits for review here, only an administrator can approve it/],
    ])('with versions that wait', async (reviews, text) => {
      folderWorld(ops(closedRules), { reviews });
      const { sheet, pick } = await openSheet();
      expect(sheet.queryByText(NOTE)).toBeNull();
      await pick(APPROVES, NOBODY);
      expect(await sheet.findByText(text)).toBeTruthy();
    });

    it.each([
      {},
      { status: 'archived' as const, counts: EMPTY },
      { counts: { skill: { ...NONE, active: 1 }, subagent: NONE } },
    ])('none that can be reviewed is not none', async (rest) => {
      folderWorld(ops(closedRules, rest));
      const { sheet, pick } = await openSheet();
      await pick(APPROVES, NOBODY);
      expect(await sheet.findByText(/^If a version waits for review here/)).toBeTruthy();
    });

    it('where there was none, nothing is taken off', async () => {
      folderWorld(ops({ ...closedRules, review: 'none' }), { reviews: [waitingIn('a')] });
      const { sheet, picked } = await openSheet();
      expect(picked(APPROVES)).toEqual([NOBODY]);
      expect(sheet.queryByText(NOTE)).toBeNull();
    });
  });

  describe('a refusal keeps what was entered', () => {
    it('about a person, under the people of those rules', async () => {
      const { part, picked } = await refused(
        errorResponse(422, 'invalid_access', `unknown user ${ANNA}`),
      );
      const people = part(PUBLISHES).getByRole('combobox', { name: 'People' });
      await waitFor(() => expect(people.getAttribute('aria-invalid')).toBe('true'));
      expect(part(PUBLISHES).getByText(`unknown user ${ANNA}`)).toBeTruthy();
      expect(part(SEES).queryByText(`unknown user ${ANNA}`)).toBeNull();
      expect(picked(APPROVES)).toEqual([NOBODY]);
    });

    it('about a group, under the groups of those rules', async () => {
      const { part } = await refused(
        errorResponse(422, 'invalid_request', 'visibility.groups.0: must be 1-200 characters'),
      );
      expect(await part(SEES).findByText('must be 1-200 characters')).toBeTruthy();
    });

    it('any other, over the buttons', async () => {
      const { sheet, picked } = await refused(
        errorResponse(403, 'forbidden', 'only administrators can change folder policies'),
      );
      expect(await sheet.findByText('only administrators can change folder policies')).toBeTruthy();
      expect(picked(APPROVES)).toEqual([NOBODY]);
    });
  });

  it('leaving the page with changes asks first', async () => {
    folderWorld(ops(closedRules));
    const { user, pick, picked, router } = await openSheet();
    await pick(APPROVES, NOBODY);
    act(() => void router.navigate('/folders'));
    const question = within(await screen.findByRole('alertdialog'));
    expect(question.getByText('Leave without saving?')).toBeTruthy();
    await user.click(question.getByRole('button', { name: 'Cancel' }));
    expect(router.state.location.pathname).toBe('/admin/folders/ops');
    expect(picked(APPROVES)).toEqual([NOBODY]);
  });

  it('the answers about who sees a skill are asked again after it', async () => {
    folderWorld(ops(closedRules));
    const { user, pick, save, queryClient } = await openSheet();
    const key = artifactKeys.access('skill', 'a', {});
    queryClient.setQueryData(key, {});
    await pick(APPROVES, NOBODY);
    await user.click(save());
    await closed();
    expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true);
  });
});
