import type { ArtifactView, FolderView, SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { SKILL_SET_CHANGE } from '@/skillset/useMySkill.ts';
import { artifactView, folderView, skillSetEntry, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const SLUG = 'deploy-docker';
const PAGE = `/skills/${SLUG}`;
const API = `/api/artifacts/skill/${SLUG}`;
const NONE: SkillSetChoices = { skills: [], folders: [], hidden: [] };
const ADDED = { ...NONE, skills: [SLUG] };
const FOLLOWED = { ...NONE, folders: ['general'] };
const failing = (path: string) => http.get(path, () => errorResponse(500, 'internal'));

interface World {
  view?: ArtifactView;
  folders?: FolderView[];
  choices?: SkillSetChoices;
  set?: SkillSetEntry[];
}

/** The page's answers; a change of the choices is kept, and `set` follows a skill added by the person. */
function setup({ view = artifactView(), folders, choices = NONE, set = [] }: World = {}) {
  const seen: string[] = [];
  const world = { choices, set };
  const change = (skills: string[]) => {
    const given = world.set.filter((e) => e.required || choices.folders.includes(e.folder.slug));
    world.choices = { ...world.choices, skills };
    world.set = given.length > 0 ? given : skills.length > 0 ? [skillSetEntry()] : [];
  };
  server.use(
    http.get('/api/skill-set', () => {
      seen.push('set');
      return HttpResponse.json(world.set);
    }),
    http.get('/api/skill-set/choices', () => HttpResponse.json(world.choices)),
    http.post('/api/skill-set/:action', ({ params }) => {
      seen.push(String(params.action));
      change(params.action === 'subscribe' ? [SLUG] : []);
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(`/api/skill-set/hidden/${SLUG}`, () => {
      seen.push('hide');
      return new HttpResponse(null, { status: 204 });
    }),
    http.get('/api/artifacts/:kind/:slug', () => HttpResponse.json(view)),
    http.get(`${API}/versions/1`, () => HttpResponse.json(versionView())),
    http.get(`${API}/file`, () => new HttpResponse('# Old body\n')),
    http.get(`${API}/access`, () => {
      seen.push('access');
      return errorResponse(500, 'internal');
    }),
    ...artifactPageHandlers(folders),
  );
  return seen;
}

const open = (route = PAGE) => renderWithApp(routes, { route });
const button = (name: string) => screen.queryByRole('button', { name });
/** The rights in the folder have come: "About" tells its rules. */
const rightsCame = () => screen.findByText(/^(Go live at once|Are reviewed first)$/);
const archived = artifactView({ status: 'archived' });
const noop = () => {};
const third = () =>
  HttpResponse.json({ kind: 'skill', slug: SLUG, version: versionView({ number: 3 }) });
const ask = async (user: ReturnType<typeof open>['user']) => {
  await user.click(await screen.findByRole('button', { name: 'Restore it' }));
  return within(await screen.findByRole('alertdialog'));
};

describe('what the agents get, on the page of a skill', () => {
  it('Add makes the agents get it, and Remove takes it away', async () => {
    signIn();
    const seen = setup();
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: `Add ${SLUG}` }));
    expect(await screen.findByText('Your agents get it')).toBeTruthy();
    expect(screen.getByText('Added: your agents get this skill')).toBeTruthy();
    const remove = screen.getByRole('button', { name: `Remove ${SLUG}` });
    expect(document.activeElement).toBe(remove);
    await user.click(remove);
    expect(await screen.findByRole('button', { name: `Add ${SLUG}` })).toBeTruthy();
    expect(seen.filter((s) => s !== 'set')).toEqual(['subscribe', 'unsubscribe']);
  });

  it.each([
    ['Required', { set: [skillSetEntry({ required: true })] }],
    ['From General', { set: [skillSetEntry()], choices: FOLLOWED }],
  ])('%s: there is nothing to add or remove', async (says, world) => {
    signIn();
    setup(world);
    open();
    expect(await screen.findByText(says)).toBeTruthy();
    expect(button(`Add ${SLUG}`)).toBeNull();
    expect(button(`Remove ${SLUG}`)).toBeNull();
    expect(screen.queryByText('You also added it')).toBeNull();
  });

  it.each([
    ['Required', { set: [skillSetEntry({ required: true })], choices: ADDED }],
    ['From General', { set: [skillSetEntry()], choices: { ...FOLLOWED, skills: [SLUG] } }],
  ])('%s: what the person added besides can be undone', async (says, world) => {
    signIn();
    const seen = setup(world);
    const { user } = open();
    expect(await screen.findByText('You also added it')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: `Undo adding ${SLUG}` }));
    await waitFor(() => expect(screen.queryByText('You also added it')).toBeNull());
    expect(screen.getByText(says)).toBeTruthy();
    expect(seen).toContain('unsubscribe');
    expect(seen).not.toContain('hide');
    // The button is gone, the focus is on the page.
    expect(document.activeElement).not.toBe(document.body);
  });

  it.each([
    ['an archived skill', { view: archived }],
    ['a skill in an archived folder', { folders: [folderView({ status: 'archived' })] }],
  ])('%s that the person added can be removed, not added', async (_, world) => {
    signIn();
    setup({ ...world, choices: ADDED });
    const { user } = open();
    expect(await screen.findByText('You added it')).toBeTruthy();
    expect(screen.queryByText('Your agents get it')).toBeNull();
    server.use(http.get('/api/skill-set', () => HttpResponse.json([])));
    await user.click(screen.getByRole('button', { name: `Remove ${SLUG}` }));
    await waitFor(() => expect(screen.queryByText('You added it')).toBeNull());
    await rightsCame();
    expect(button(`Add ${SLUG}`)).toBeNull();
  });

  it.each([
    ['archived', { view: archived }],
    ['in an archived folder', { folders: [folderView({ status: 'archived' })] }],
    ['not published', { view: artifactView({ version: null, current: null, entry: null }) }],
  ])('a skill that is %s is not offered', async (_, world) => {
    signIn();
    setup(world);
    const { queryClient } = open();
    await rightsCame();
    // All that Add rests on has come.
    await waitFor(() => {
      expect(queryClient.getQueryData(artifactKeys.skillSet)).toEqual([]);
      expect(queryClient.getQueryData(artifactKeys.choices)).toBeTruthy();
    });
    await act(async () => {});
    expect(button(`Add ${SLUG}`)).toBeNull();
  });

  it('a set that is out of date offers nothing to add, and can be asked for again', async () => {
    signIn();
    setup();
    const { user, queryClient } = open();
    await screen.findByRole('button', { name: `Add ${SLUG}` });
    server.use(failing('/api/skill-set'));
    void queryClient.invalidateQueries({ queryKey: artifactKeys.skillSet, exact: true });
    const title = 'Whether your agents get it may be out of date, so it cannot be added here now';
    expect(await screen.findByText(title)).toBeTruthy();
    expect(button(`Add ${SLUG}`)).toBeNull();
    server.use(http.get('/api/skill-set', () => HttpResponse.json([])));
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('button', { name: `Add ${SLUG}` })).toBeTruthy();
    expect(screen.queryByText(title)).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('without the set, what the person added can still be removed', async () => {
    signIn();
    setup({ choices: ADDED });
    server.use(failing('/api/skill-set'));
    open();
    expect(await screen.findByText('You added it')).toBeTruthy();
    expect(button(`Remove ${SLUG}`)).toBeTruthy();
    expect(
      await screen.findByText(
        'Whether your agents get it could not be loaded, so it cannot be added here now',
      ),
    ).toBeTruthy();
    expect(screen.queryByText('Your agents get it')).toBeNull();
  });

  it('without the choices nothing can be changed', async () => {
    signIn();
    setup();
    server.use(failing('/api/skill-set/choices'));
    open();
    expect(await screen.findByText(/^Whether your agents get it could not be loaded/)).toBeTruthy();
    expect(button(`Add ${SLUG}`)).toBeNull();
    expect(button(`Remove ${SLUG}`)).toBeNull();
  });

  it('waits while something else changes the set', async () => {
    signIn();
    setup();
    const { queryClient } = open();
    const add = await screen.findByRole('button', { name: `Add ${SLUG}` });
    let finish!: () => void;
    const other = new Promise<void>((resolve) => {
      finish = resolve;
    });
    let running!: Promise<unknown>;
    act(() => {
      running = queryClient
        .getMutationCache()
        .build(queryClient, { mutationKey: SKILL_SET_CHANGE, mutationFn: () => other })
        .execute(undefined);
    });
    await waitFor(() => expect(add.getAttribute('aria-disabled')).toBe('true'));
    finish();
    await running;
    await waitFor(() => expect(add.getAttribute('aria-disabled')).not.toBe('true'));
  });

  it('nobody asks for the set on the page of a subagent', async () => {
    signIn();
    const seen = setup({ view: artifactView({ kind: 'subagent', slug: 'reviewer' }) });
    open('/subagents/reviewer');
    await rightsCame();
    expect(seen).toEqual([]);
    expect(screen.queryByRole('button', { name: /^Add/ })).toBeNull();
  });
});

describe('the bars and "About"', () => {
  it.each([
    [
      'a publisher',
      true,
      /archived: agents do not get what is in it\. Nothing here can be changed/,
    ],
    ['somebody else', false, /archived: agents do not get what is in it\.$/],
  ])('an archived folder, for %s', async (_, canPublish, says) => {
    signIn();
    setup({ folders: [folderView({ status: 'archived', canPublish })] });
    open();
    expect(await screen.findByText(says)).toBeTruthy();
  });

  it('an archived skill', async () => {
    signIn();
    setup({ view: archived });
    open();
    expect(await screen.findByText('This skill is archived: agents do not get it.')).toBeTruthy();
  });

  it('rights that did not load are not taken for none', async () => {
    signIn();
    setup();
    server.use(failing('/api/folders'));
    const { user } = open();
    expect(await screen.findByText('What you may do here could not be loaded')).toBeTruthy();
    expect(button('Archive')).toBeNull();
    expect(screen.queryByText('Changes', { selector: 'dt' })).toBeNull();
    server.use(...artifactPageHandlers());
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('button', { name: 'Archive' })).toBeTruthy();
    expect(screen.queryByText('What you may do here could not be loaded')).toBeNull();
  });

  it.each([
    ['none' as const, 'Go live at once'],
    ['required' as const, 'Are reviewed first'],
  ])('review %s: changes %s; the folder leads to its skills', async (review, says) => {
    signIn();
    setup({ folders: [folderView({ review })] });
    open();
    expect(await screen.findByText(says)).toBeTruthy();
    expect(await screen.findByText('Content checks found nothing')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'General' }).getAttribute('href')).toBe(
      '/skills?folder=general',
    );
    const back = within(screen.getByRole('main')).getByRole('link', { name: 'Skills' });
    expect(back.getAttribute('href')).toBe('/skills');
  });

  it('Contents and History are links, and the open one is named', async () => {
    signIn();
    setup();
    open();
    const tabs = within(await screen.findByRole('navigation', { name: 'Contents and history' }));
    expect(tabs.getByRole('link', { name: 'Contents' }).getAttribute('aria-current')).toBe('page');
    const history = tabs.getByRole('link', { name: 'History' });
    expect(history.getAttribute('aria-current')).toBeNull();
    expect(history.getAttribute('href')).toBe(`${PAGE}/history`);
  });

  it('hidden characters are shown in the name, the description, the folder and the author', async () => {
    signIn();
    const folder = { slug: 'general', name: 'Fold\u200Ber' };
    const current = versionView({
      name: 'na\u200Bme',
      description: 'wo\u200Brds',
      authorName: 'An\u200Bna',
    });
    setup({ view: artifactView({ folder, current }) });
    open();
    expect(await screen.findByRole('heading', { level: 1, name: 'naU+200Bme' })).toBeTruthy();
    for (const text of ['woU+200Brds', 'FoldU+200Ber', 'AnU+200Bna']) {
      expect(document.body.textContent).toContain(text);
    }
  });
});

describe('an old version', () => {
  const view = artifactView({
    version: 2,
    current: versionView({ number: 2 }),
    hasPending: true,
    pending: versionView({ number: null, state: 'pending' }),
  });
  const OLD = `${PAGE}?version=1`;

  it('is only read', async () => {
    signIn('admin');
    const seen = setup({ view });
    open(OLD);
    expect(await screen.findByText('This is version 1')).toBeTruthy();
    expect(await screen.findByText('Agents get version 2.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'What changed since' }).getAttribute('href')).toBe(
      `${PAGE}/diff?from=1&to=2`,
    );
    await screen.findByRole('button', { name: 'Restore it' });
    for (const name of ['Edit', 'History', 'Contents']) {
      expect(screen.queryByRole('link', { name })).toBeNull();
    }
    for (const name of ['Move', 'Archive', `Add ${SLUG}`]) expect(button(name)).toBeNull();
    expect(screen.queryByText(/waits for review/)).toBeNull();
    expect(screen.queryByRole('region', { name: 'Who can see this' })).toBeNull();
    expect(seen).not.toContain('access');
  });

  it('of an archived skill does not say that agents get another one', async () => {
    signIn();
    setup({ view: { ...view, status: 'archived' } });
    open(OLD);
    expect(await screen.findByText('It is archived: agents do not get it.')).toBeTruthy();
    await rightsCame();
    expect(screen.queryByText(/Agents get version/)).toBeNull();
    expect(button('Restore it')).toBeNull();
  });

  it('in an archived folder does not say it either', async () => {
    signIn();
    setup({ view, folders: [folderView({ status: 'archived' })] });
    open(OLD);
    expect(await screen.findByText('Its folder is archived: agents do not get it.')).toBeTruthy();
    expect(button('Restore it')).toBeNull();
  });

  it('is not restored by somebody who may not publish', async () => {
    signIn();
    setup({ view, folders: [folderView({ canPublish: false })] });
    open(OLD);
    await screen.findByText('Agents get version 2.');
    expect(button('Restore it')).toBeNull();
  });

  it('the way to the current one leaves the focus on the page', async () => {
    signIn();
    setup({ view });
    const { user, router } = open(OLD);
    await user.click(await screen.findByRole('link', { name: 'To the current one' }));
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    expect(router.state.location.search).toBe('');
    expect(document.activeElement).not.toBe(document.body);
  });

  it('the question goes with the version when the person goes back', async () => {
    signIn();
    setup({ view });
    const { user, router } = open();
    await screen.findByRole('link', { name: 'History' });
    await act(() => router.navigate(OLD));
    await user.click(await screen.findByRole('button', { name: 'Restore it' }));
    expect(await screen.findByRole('alertdialog')).toBeTruthy();
    await act(() => router.navigate(-1));
    // Not by its role: under an open question the page is hidden from it.
    await waitFor(() => expect(screen.queryByText('This is version 1')).toBeNull());
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
    expect(document.activeElement?.contains(screen.getByRole('link', { name: 'History' }))).toBe(
      true,
    );
    // Nor does it wait there for the next visit.
    await act(() => router.navigate(1));
    await screen.findByRole('button', { name: 'Restore it' });
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  /** Version 1, asked for and confirmed; the answer comes with `answer`. */
  async function sent(result: () => Response) {
    signIn();
    setup({ view });
    let answer = noop;
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.post(`${API}/restore`, async () => {
        await held;
        return result();
      }),
    );
    const page = open();
    await screen.findByRole('link', { name: 'History' });
    await act(() => page.router.navigate(OLD));
    await page.user.click((await ask(page.user)).getByRole('button', { name: 'Restore' }));
    return { ...page, answer: () => answer() };
  }

  describe('a question that was left with Back', () => {
    it('fails, Back, Forward, asked again: the failure is not there', async () => {
      const { user, router, answer } = await sent(() => errorResponse(500, 'internal'));
      answer();
      expect(
        await within(screen.getByRole('alertdialog')).findByText('Server error (500). Try again.'),
      ).toBeTruthy();
      await act(() => router.navigate(-1));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      await act(() => router.navigate(1));
      const again = await ask(user);
      expect(again.queryByText(/Server error/)).toBeNull();
      expect(again.getByRole('button', { name: 'Restore' }).hasAttribute('disabled')).toBe(false);
    });

    it.each([
      ['a success', third, 'Version 3 created from version 1'],
      [
        'a failure',
        () => errorResponse(500, 'internal'),
        'Version 1 of deploy-docker was not restored. Server error (500). Try again.',
      ],
    ])('while it was sent: %s is told, and the person stays', async (_, result, says) => {
      const { router, answer } = await sent(result);
      server.use(http.get(`${API}/history`, () => HttpResponse.json([versionView()])));
      await act(() => router.navigate(`${PAGE}/history`));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      answer();
      // An error is there twice: once only for screen readers.
      expect((await screen.findAllByText(says)).length).toBeGreaterThan(0);
      expect(router.state.location.pathname).toBe(`${PAGE}/history`);
    });

    it.each([
      ['a success', third, /created from version 1/],
      ['a failure', () => errorResponse(500, 'internal'), /was not restored/],
    ])('while it was sent: %s leaves the next question alone', async (_, result, says) => {
      const { user, router, answer } = await sent(result);
      await act(() => router.navigate(-1));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      await act(() => router.navigate(1));
      const next = await ask(user);
      expect(next.getByRole('button', { name: 'Restore' }).hasAttribute('disabled')).toBe(false);
      answer();
      // Under the question the rest of the page is hidden from its role, not from its text.
      // An error is there twice: once only for screen readers.
      expect((await screen.findAllByText(says)).length).toBeGreaterThan(0);
      expect(router.state.location.search).toBe('?version=1');
      expect(next.getByText(/^Its content becomes/)).toBeTruthy();
      expect(next.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('alertdialog')).toBeTruthy();
    });
  });

  it('"Restore it" leads to the current version', async () => {
    signIn();
    setup({ view });
    const bodies: unknown[] = [];
    server.use(
      http.post(`${API}/restore`, async ({ request }) => {
        bodies.push(await request.json());
        return HttpResponse.json({
          kind: 'skill',
          slug: SLUG,
          version: versionView({ number: 3 }),
        });
      }),
    );
    const { user, router } = open(OLD);
    await user.click(await screen.findByRole('button', { name: 'Restore it' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Restore' }),
    );
    expect(await screen.findByText('Version 3 created from version 1')).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(router.state.location.pathname).toBe(PAGE);
    expect(bodies).toEqual([{ version: 1, baseVersion: 2 }]);
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
    // The whole page has it, for the button that asked is gone.
    expect(document.activeElement?.contains(screen.getByRole('link', { name: 'History' }))).toBe(
      true,
    );
  });
});
