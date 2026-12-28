import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { z } from 'zod';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { folderView, skillSetEntry } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const OPS = { slug: 'ops', name: 'Ops' };
const folders = [
  folderView(),
  folderView({ ...OPS }),
  folderView({ slug: 'bare', name: 'Nothing in it' }),
  folderView({ slug: 'old', name: 'Old tools', status: 'archived' }),
];

const entry = (slug: string, rest: Partial<SkillSetEntry> = {}) =>
  skillSetEntry({ slug, name: slug, description: `About ${slug}`, ...rest });
const entries = [
  entry('must', { required: true }),
  entry('mine', { version: 3 }),
  entry('followed', { folder: OPS }),
  entry('given'),
];
const choices: SkillSetChoices = { skills: ['mine'], folders: ['ops'], hidden: ['gone'] };
const Choice = z.object({ skill: z.string().optional(), folder: z.string().optional() });
const NONE: SkillSetChoices = { skills: [], folders: [], hidden: [] };

/** Answers with this set and these choices; `sent` is every change that was asked for. */
function setup(set: SkillSetEntry[] = entries, own: SkillSetChoices = choices) {
  const world = { set, own };
  const sent: unknown[] = [];
  signIn('member');
  server.use(
    foldersHandler(folders),
    http.get('/api/skill-set', () => HttpResponse.json(world.set)),
    http.get('/api/skill-set/choices', () => HttpResponse.json(world.own)),
    http.post('/api/skill-set/:action', async ({ request, params }) => {
      const body = Choice.parse(await request.json());
      sent.push({ [String(params['action'])]: body });
      world.own = {
        ...world.own,
        skills: world.own.skills.filter((slug) => slug !== body.skill),
        folders: world.own.folders.filter((slug) => slug !== body.folder),
      };
      return new HttpResponse(null, { status: 204 });
    }),
    http.put('/api/skill-set/hidden/:slug', async ({ request, params }) => {
      const slug = String(params['slug']);
      const { hidden } = z.object({ hidden: z.boolean() }).parse(await request.json());
      sent.push({ [slug]: { hidden } });
      const others = world.own.hidden.filter((s) => s !== slug);
      world.own = { ...world.own, hidden: hidden ? [...others, slug] : others };
      world.set = hidden ? world.set.filter((e) => e.slug !== slug) : [...world.set, entry(slug)];
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { world, sent };
}

const open = (query = '') => renderWithApp(routes, { route: `/my-skills${query}` });
const results = () => screen.getByRole('region', { name: 'Results' });
const shown = () =>
  within(results())
    .queryAllByRole('listitem')
    .map((li) => within(li).getByRole('link').textContent);
const row = async (name: string) =>
  within(
    (
      await within(await screen.findByRole('region', { name: 'Results' })).findByRole('link', {
        name,
      })
    ).closest('li')!,
  );
const buttons = (scope: Pick<typeof screen, 'queryAllByRole'>) =>
  scope.queryAllByRole('button').map((b) => b.textContent);
const followedFolders = async () =>
  within(await screen.findByRole('region', { name: 'Folders you follow' }));
const removed = async () => within(await screen.findByRole('region', { name: 'Removed by you' }));

describe('the skills', () => {
  it('each says why the agents get it, and only what can be removed has Remove', async () => {
    setup();
    open();
    await screen.findByRole('button', { name: 'Remove mine' });
    const mine = await row('mine');
    expect(mine.getByRole('link').getAttribute('href')).toBe('/skills/mine');
    expect(mine.getByText('About mine')).toBeTruthy();
    expect(mine.getByText('General')).toBeTruthy();
    expect(mine.getByText('Version 3')).toBeTruthy();
    expect(mine.getByText('You added it')).toBeTruthy();
    expect((await row('must')).getByText('Required by an administrator')).toBeTruthy();
    expect((await row('given')).getByText('Given by an administrator')).toBeTruthy();
    expect((await row('followed')).getByText('From Ops')).toBeTruthy();
    expect(buttons(mine)).toEqual(['Remove']);
    expect(buttons(await row('given'))).toEqual(['Remove']);
    expect(buttons(await row('must'))).toEqual([]);
    expect(buttons(await row('followed'))).toEqual([]);
    expect(screen.queryByText('You also added it')).toBeNull();
    expect(screen.getByText('4 skills')).toBeTruthy();
  });

  it('shows every reason there is, and undoes an adding that changes nothing now', async () => {
    const { sent } = setup(
      [entry('both', { folder: OPS, required: true }), entry('must', { required: true })],
      { skills: ['both', 'must'], folders: ['ops'], hidden: [] },
    );
    const { user } = open();
    const both = await row('both');
    expect(both.getByText('Required by an administrator')).toBeTruthy();
    expect(both.getByText('From Ops')).toBeTruthy();
    expect(both.getByText('You also added it')).toBeTruthy();
    expect(buttons(both)).toEqual(['Undo adding']);
    await user.click(screen.getByRole('button', { name: 'Undo adding both' }));
    const why = 'Your agents still get it: an administrator requires it.';
    expect(await screen.findByText(why)).toBeTruthy();
    expect(sent).toEqual([{ unsubscribe: { skill: 'both' } }]);
    expect(both.queryByText('You also added it')).toBeNull();
    expect(document.activeElement).toBe(results());
    expect((await row('must')).getByText('You also added it')).toBeTruthy();
  });

  it('undoes the adding of what comes with a folder', async () => {
    setup([entry('followed', { folder: OPS })], { ...choices, skills: ['followed'] });
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Undo adding followed' }));
    const why = 'Your agents still get it: it is in a folder you follow.';
    expect(await screen.findByText(why)).toBeTruthy();
  });

  it('Remove takes the skill out of the list, and it can be added again', async () => {
    const { sent } = setup();
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Remove given' }));
    const back = await (await removed()).findByRole('button', { name: 'Add again given' });
    expect(shown()).toEqual(['must', 'mine', 'followed']);
    expect(document.activeElement).toBe(results());
    await user.click(back);
    expect(await screen.findByText('Added: your agents get this skill')).toBeTruthy();
    expect((await row('given')).getByText('Given by an administrator')).toBeTruthy();
    expect((await removed()).queryByText('given')).toBeNull();
    expect(sent).toEqual([{ given: { hidden: true } }, { given: { hidden: false } }]);
  });

  it('an empty set that could not be read again says that it was empty', async () => {
    setup([], NONE);
    const { queryClient } = open();
    await screen.findByText('Your agents get no skills by themselves');
    server.use(http.get('/api/skill-set', () => errorResponse(500, 'internal')));
    await act(() => queryClient.invalidateQueries({ queryKey: artifactKeys.skillSet }));
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(within(results()).getByText('The earlier list was empty')).toBeTruthy();
    expect(screen.queryByText('Your agents get no skills by themselves')).toBeNull();
  });

  it('finds by the name and the description, and by the reason', async () => {
    setup();
    const { user, router } = open('?from=given');
    await row('given');
    expect(shown()).toEqual(['given']);
    const choose = async (name: string) => {
      await user.click(screen.getByRole('combobox', { name: 'Where from' }));
      await user.click(await screen.findByRole('option', { name }));
    };
    await choose('Required');
    expect(shown()).toEqual(['must']);
    await choose('Added by you');
    expect(shown()).toEqual(['mine']);
    await choose('From a folder');
    expect(shown()).toEqual(['followed']);
    expect(router.state.location.search).toBe('?from=folder');
    await choose('From anywhere');
    const search = screen.getByRole('searchbox', { name: 'Find one of these skills' });
    await user.type(search, ' ABOUT m');
    expect(shown()).toEqual(['must', 'mine']);
    await user.type(search, 'x');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(shown()).toHaveLength(4);
    expect(document.activeElement).toBe(results());
  });

  it('shows twenty at a time', async () => {
    setup(
      Array.from({ length: 21 }, (_, i) => entry(`s${i}`)),
      NONE,
    );
    open('?page=2');
    await row('s20');
    expect(shown()).toEqual(['s20']);
    expect(screen.getByText('21–21 of 21')).toBeTruthy();
  });

  it('shows the hidden characters of a name, a description and a folder', async () => {
    setup([
      entry('s', {
        name: 'a\u200bb',
        description: 'c\u200bd',
        folder: folderView({ name: 'e\u200bf' }),
      }),
    ]);
    open();
    const link = await screen.findByRole('link', { name: 'aU+200Bb' });
    expect(link.closest('li')!.querySelectorAll('mark')).toHaveLength(3);
  });

  it('an empty set says so and leads to the skills', async () => {
    setup([], NONE);
    open();
    expect(await screen.findByText('Your agents get no skills by themselves')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Browse skills' }).getAttribute('href')).toBe(
      '/skills',
    );
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect((await followedFolders()).getByText('None.')).toBeTruthy();
    expect((await removed()).getByText('Nothing.')).toBeTruthy();
  });
});

async function beforeUnfollow() {
  const { world } = setup([entry('followed', { folder: OPS }), entry('mine')]);
  const app = open();
  // As in the app: a 5xx is asked for again, and that takes seconds.
  app.queryClient.setDefaultOptions({ queries: { retry: 3 } });
  const button = await screen.findByRole('button', { name: 'Unfollow Ops' });
  return { ...app, world, button };
}

function neverGiven() {
  expect(screen.queryByText('Given by an administrator')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Remove followed' })).toBeNull();
}

describe('the folders and what was removed', () => {
  it('names each folder, also one without skills, and marks an archived one', async () => {
    setup(entries, { ...choices, folders: ['bare', 'old', 'ops'] });
    open();
    const panel = await followedFolders();
    const href = async (name: string) =>
      (await panel.findByRole('link', { name })).getAttribute('href');
    expect(await href('Nothing in it')).toBe('/skills?folder=bare');
    expect(await href('Ops')).toBe('/skills?folder=ops');
    expect(await href('Old tools')).toBe('/skills?folder=old&status=archived');
    expect(panel.getAllByText('Archived: nothing comes from it now')).toHaveLength(1);
    expect(buttons(panel)).toEqual(['Unfollow', 'Unfollow', 'Unfollow']);
  });

  it('calls a folder by its slug when the folders do not load', async () => {
    setup(entries, { ...choices, folders: ['bare'] });
    server.use(http.get('/api/folders', () => errorResponse(403, 'forbidden')));
    open();
    const link = await (await followedFolders()).findByRole('link', { name: 'bare' });
    // Whether it is archived is not known.
    expect(link.getAttribute('href')).toBe('/skills?folder=bare&status=all');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('Unfollow stops it and hands the focus to the panel', async () => {
    const { sent } = setup();
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Unfollow Ops' }));
    expect(await screen.findByText('You no longer follow Ops')).toBeTruthy();
    const panel = screen.getByRole('region', { name: 'Folders you follow' });
    expect(within(panel).getByText('None.')).toBeTruthy();
    expect(document.activeElement).toBe(panel);
    expect(sent).toEqual([{ unsubscribe: { folder: 'ops' } }]);
  });

  it('no skill is changed while a folder is', async () => {
    const { sent } = setup();
    let answer!: () => void;
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.post('/api/skill-set/unsubscribe', async () => {
        await held;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Unfollow Ops' }));
    const remove = screen.getByRole('button', { name: 'Remove given' });
    await waitFor(() => expect(remove.getAttribute('aria-disabled')).toBe('true'));
    await user.click(remove);
    answer();
    await screen.findByText('You no longer follow Ops');
    expect(remove.getAttribute('aria-disabled')).not.toBe('true');
    expect(sent).toEqual([]);
  });

  describe('after Unfollow', () => {
    it('the skills of the folder stay as they were until both answers are there', async () => {
      const { user, world, button } = await beforeUnfollow();
      let answer!: () => void;
      const held = new Promise<void>((resolve) => {
        answer = resolve;
      });
      let asked = false;
      server.use(
        http.get('/api/skill-set', async () => {
          asked = true;
          await held;
          return HttpResponse.json(world.set);
        }),
      );
      await user.click(button);
      await waitFor(() => expect(asked).toBe(true));
      // Long enough for the choices, which are not held, to reach the page.
      await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
      expect((await row('followed')).getByText('From Ops')).toBeTruthy();
      neverGiven();
      world.set = [entry('mine')];
      answer();
      await screen.findByText('You no longer follow Ops');
      expect(shown()).toEqual(['mine']);
    });

    it.each([403, 500])('a set refused with %i is not explained by the choices', async (status) => {
      const { user, button } = await beforeUnfollow();
      server.use(http.get('/api/skill-set', () => errorResponse(status, 'internal')));
      await user.click(button);
      await screen.findByText('You no longer follow Ops', {}, { timeout: 900 });
      await screen.findByRole('alert');
      neverGiven();
      expect((await followedFolders()).getByText('None.')).toBeTruthy();
      expect(button.isConnected).toBe(false);
      expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    });

    it('choices refused take the folder out all the same, and nothing is denied', async () => {
      const { user, button } = await beforeUnfollow();
      server.use(http.get('/api/skill-set/choices', () => errorResponse(500, 'internal')));
      await user.click(button);
      await screen.findByText('You no longer follow Ops', {}, { timeout: 900 });
      expect(await screen.findByText('This page may be out of date')).toBeTruthy();
      expect(button.isConnected).toBe(false);
      expect((await followedFolders()).queryByText('None.')).toBeNull();
      neverGiven();
    });

    it('a refusal reads both again', async () => {
      const { user, world, button } = await beforeUnfollow();
      world.set = [entry('mine')];
      world.own = { ...choices, folders: [] };
      server.use(
        http.post('/api/skill-set/unsubscribe', () => errorResponse(404, 'not_found', 'no folder')),
      );
      await user.click(button);
      expect((await screen.findAllByText('no folder')).length).toBeGreaterThan(0);
      expect(shown()).toEqual(['mine']);
      expect((await followedFolders()).getByText('None.')).toBeTruthy();
    });
  });

  it('what was removed and still comes with a folder is not among the removed', async () => {
    setup(entries, { ...choices, hidden: ['followed', 'gone'] });
    open();
    const panel = await removed();
    expect(panel.getAllByRole('link').map((l) => l.getAttribute('href'))).toEqual(['/skills/gone']);
  });
});

describe('when something does not load', () => {
  it('without the choices the skills are there, without reasons and buttons', async () => {
    setup();
    server.use(http.get('/api/skill-set/choices', () => errorResponse(403, 'forbidden', 'no')));
    const { user } = open('?from=given');
    const alert = await screen.findByRole('alert');
    expect(
      within(alert).getByText(
        'Why your agents get these skills could not be loaded, so nothing can be changed here now',
      ),
    ).toBeTruthy();
    expect(within(alert).getByText('no')).toBeTruthy();
    expect(shown()).toEqual(['must', 'mine', 'followed', 'given']);
    expect(buttons(within(results()))).toEqual([]);
    expect(within(results()).queryByText(/administrator|You added|^From/)).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Where from' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Folders you follow' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Removed by you' })).toBeNull();
    server.use(http.get('/api/skill-set/choices', () => HttpResponse.json(choices)));
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('button', { name: 'Remove given' });
    expect(shown()).toEqual(['given']);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('without the set the folders are there and can be unfollowed', async () => {
    setup();
    server.use(http.get('/api/skill-set', () => errorResponse(403, 'forbidden', 'not for you')));
    const { user } = open();
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('Your skills could not be loaded')).toBeTruthy();
    expect(within(alert).getByText('not for you')).toBeTruthy();
    const panel = await followedFolders();
    expect(await panel.findByRole('link', { name: 'Ops' })).toBeTruthy();
    expect(buttons(panel)).toEqual(['Unfollow']);
    // Without the set nobody knows whether it still comes.
    expect(screen.queryByRole('region', { name: 'Removed by you' })).toBeNull();
    expect(screen.queryByText('Your agents get no skills by themselves')).toBeNull();
    server.use(http.get('/api/skill-set', () => HttpResponse.json(entries)));
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await row('mine');
  });

  it('denies nothing by answers that are out of date', async () => {
    const { world } = setup([], { ...NONE, hidden: ['gone'] });
    const { queryClient } = open();
    await screen.findByText('Your agents get no skills by themselves');
    const refresh = () =>
      act(() => queryClient.refetchQueries({ queryKey: artifactKeys.skillSet }));
    server.use(http.get('/api/skill-set', () => errorResponse(500, 'internal')));
    await refresh();
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText('Your agents get no skills by themselves')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Add again gone' })).toBeNull();

    world.own = NONE;
    server.use(
      http.get('/api/skill-set', () => HttpResponse.json(entries)),
      http.get('/api/skill-set/choices', () => HttpResponse.json(NONE)),
    );
    await refresh();
    await (await removed()).findByText('Nothing.');
    server.use(http.get('/api/skill-set/choices', () => errorResponse(500, 'internal')));
    await refresh();
    await screen.findByText('This page may be out of date');
    expect(screen.queryByText('Nothing.')).toBeNull();
    expect(screen.queryByText('None.')).toBeNull();
    expect(shown()).toHaveLength(4);
    // It is what is left when nothing else explains a skill: only the latest answers can tell.
    expect(screen.queryByText('Given by an administrator')).toBeNull();
    expect(within(results()).queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect((await row('must')).getByText('Required by an administrator')).toBeTruthy();
  });

  it('says that the skills load', async () => {
    setup();
    server.use(http.get('/api/skill-set', () => new Promise<never>(() => {})));
    open();
    await waitFor(() => expect(within(results()).getByText('Loading…')).toBeTruthy());
  });
});

const names = (nav: HTMLElement) =>
  within(nav)
    .getAllByRole('link')
    .map((l) => l.textContent);

it('is the last page of Library; Team skills are in the menu of an administrator', async () => {
  setup([], NONE);
  const first = open();
  const pages = await screen.findByRole('navigation', { name: 'Library' });
  await screen.findByText('Your agents get no skills by themselves');
  expect(names(pages)).toEqual(['Skills', 'Subagents', 'Folders', 'My skills']);
  first.unmount();
  signIn('admin');
  server.use(
    http.get('/api/baselines', () => HttpResponse.json([])),
    http.get('/api/artifacts/skill', () => HttpResponse.json({ artifacts: [] })),
  );
  renderWithApp(routes, { route: '/admin/baselines' });
  const adminNav = await screen.findByRole('navigation', { name: 'Navigation' });
  await screen.findByText('No skill is given out yet');
  expect(names(adminNav)).toEqual(['Overview', 'Servers', 'People', 'Team skills', 'Activity']);
  expect(
    within(adminNav).getByRole('link', { name: 'Team skills' }).getAttribute('aria-current'),
  ).toBe('page');
});
