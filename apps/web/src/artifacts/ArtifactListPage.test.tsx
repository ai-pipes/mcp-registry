import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactKeys } from '@/api/artifacts.ts';
import { artifactSummary, folderView, skillSetEntry } from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

/** Answers the kind's list and records the request URLs. */
function listHandler(kind: string, body: unknown[], seen: URL[] = []) {
  return http.get(`/api/artifacts/${kind}`, ({ request }) => {
    seen.push(new URL(request.url));
    return HttpResponse.json({ artifacts: body });
  });
}

/** Answers the kind's list two artifacts a page (the cursor is an offset); records the URLs. */
function pagedHandler(slugs: string[], seen: URL[] = []) {
  return http.get('/api/artifacts/skill', ({ request }) => {
    const url = new URL(request.url);
    seen.push(url);
    const from = Number(url.searchParams.get('cursor') ?? 0);
    return HttpResponse.json({
      artifacts: slugs.slice(from, from + 2).map((slug) => artifactSummary({ slug, name: slug })),
      ...(from + 2 < slugs.length && { nextCursor: String(from + 2) }),
    });
  });
}

/** What the person's agents get, and what of it is the person's own choice. */
function mineHandlers(set: SkillSetEntry[] = [], choices: Partial<SkillSetChoices> = {}) {
  return [
    http.get('/api/skill-set', () => HttpResponse.json(set)),
    http.get('/api/skill-set/choices', () =>
      HttpResponse.json({ skills: [], folders: [], hidden: [], ...choices }),
    ),
  ];
}
beforeEach(() => server.use(...mineHandlers()));

const row = (name: string) => screen.getByRole('link', { name }).closest('li')!;
const rowButtons = (name: string) =>
  within(row(name))
    .queryAllByRole('button')
    .map((b) => b.textContent);
const says = (name: string, text: string) => within(row(name)).queryByText(text) !== null;
const search = () => screen.getByRole<HTMLInputElement>('searchbox', { name: SEARCH });
const SEARCH = 'Describe what you need';
const LOOKS = 'Search looks only at what is published and active.';

const shownSkills = () =>
  screen
    .getAllByRole('link')
    .map((a) => a.getAttribute('href') ?? '')
    .filter((href) => /^\/skills\/s\d$/.test(href));

describe('ArtifactListPage', () => {
  it('lists skills with folder, version, day and a link', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary()]), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const link = await screen.findByRole('link', { name: 'deploy-docker' });
    expect(link.getAttribute('href')).toBe('/skills/deploy-docker');
    const shown = within(row('deploy-docker'));
    expect(shown.getByText('Version 1')).toBeTruthy();
    expect(shown.getByText('General')).toBeTruthy();
    expect(shown.getByText('Deploy with Docker')).toBeTruthy();
    expect(shown.getByText(/^Updated/).textContent).toMatch(/^Updated Dec 1/);
    expect(screen.getByText('1 skill')).toBeTruthy();
  });

  it('shows the hidden characters of a name, a description and a folder', async () => {
    signIn();
    const item = artifactSummary({
      name: 'na\u200bme',
      description: 'te\u200bxt',
      folder: { slug: 'ops', name: 'O\u200bps' },
    });
    server.use(listHandler('skill', [item]));
    renderWithApp(routes, { route: '/skills' });
    const link = await screen.findByRole('link', { name: 'naU+200Bme' });
    expect(link.closest('li')!.querySelectorAll('mark')).toHaveLength(3);
  });

  it('"Show more" adds the next page until the last, with the filters', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(pagedHandler(['s1', 's2', 's3', 's4', 's5'], seen), foldersHandler());
    const { user } = renderWithApp(routes, { route: '/skills?folder=general&status=all' });
    await screen.findByRole('link', { name: 's2' });
    expect(shownSkills()).toEqual(['/skills/s1', '/skills/s2']);
    // The server does not say how many there are.
    expect(screen.getByText('2 skills shown')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's4' });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Show more' }));
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's5' });
    expect(shownSkills()).toEqual([1, 2, 3, 4, 5].map((n) => `/skills/s${n}`));
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
    expect(screen.getByText('5 skills')).toBeTruthy();
    expect(seen.map((u) => u.search)).toEqual([
      '?status=all&folder=general&limit=20',
      '?status=all&folder=general&limit=20&cursor=2',
      '?status=all&folder=general&limit=20&cursor=4',
    ]);
  });

  it('a page that fails leaves the shown ones and can be asked for again', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/skill', ({ request }) =>
        new URL(request.url).searchParams.has('cursor')
          ? errorResponse(422, 'invalid_request', 'cursor: is not a cursor of this listing')
          : HttpResponse.json({
              artifacts: [artifactSummary({ slug: 's1', name: 's1' })],
              nextCursor: '2',
            }),
      ),
      foldersHandler(),
    );
    const { user } = renderWithApp(routes, { route: '/skills' });
    await user.click(await screen.findByRole('button', { name: 'Show more' }));
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('More skills could not be loaded')).toBeTruthy();
    // By the button that asked for it.
    const last = screen.getByRole('link', { name: 's1' });
    expect(last.compareDocumentPosition(alert)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(shownSkills()).toEqual(['/skills/s1']);
    server.use(pagedHandler(['s1', 's2', 's3']));
    await user.click(screen.getByRole('button', { name: 'Show more' }));
    await screen.findByRole('link', { name: 's3' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('tells a first version that waits from one that was rejected', async () => {
    signIn();
    server.use(
      listHandler('skill', [
        artifactSummary({ slug: 'waits', name: 'waits', version: null, hasPending: true }),
        // Without a version to read, the server has no name either.
        artifactSummary({ slug: 'rejected', name: '', description: '', version: null }),
      ]),
    );
    renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('link', { name: 'waits' });
    expect(within(row('waits')).getByText('Waits for the first review')).toBeTruthy();
    expect(within(row('rejected')).getByText('Not published')).toBeTruthy();
    expect(screen.queryByText(/^Version/)).toBeNull();
  });

  it('marks archived artifacts', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary({ status: 'archived' })]), foldersHandler());
    renderWithApp(routes, { route: '/skills?status=archived' });
    expect(await screen.findByText('Archived', { selector: '[data-slot=badge]' })).toBeTruthy();
  });

  it('a search asks by meaning at once and says what it covers', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(
      listHandler('skill', [artifactSummary(), artifactSummary({ slug: 'b', name: 'b' })], seen),
    );
    const { user, router } = renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('link', { name: 'deploy-docker' });
    await user.type(search(), ' docker ');
    expect(seen).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Search' }));
    expect(await screen.findByText(`2 skills found, the best match first. ${LOOKS}`)).toBeTruthy();
    // The number of answers is the server's: it has its own limit for a search.
    expect(seen.at(-1)?.search).toBe('?q=docker');
    expect(router.state.location.search).toBe('?q=docker');
    expect(screen.queryByText('2 skills')).toBeNull();
  });

  it('a search has no state, and the state is back after it', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(listHandler('skill', [artifactSummary()], seen));
    const { user, router } = renderWithApp(routes, { route: '/skills?status=archived&q=x' });
    await screen.findByText(/^1 skill found/);
    expect(seen.map((u) => u.search)).toEqual(['?q=x']);
    expect(screen.queryByRole('combobox', { name: 'State' })).toBeNull();

    await user.clear(search());
    await user.keyboard('{Enter}');
    const state = await screen.findByRole('combobox', { name: 'State' });
    expect(within(state).getByText('Archived')).toBeTruthy();
    expect(router.state.location.search).toBe('?status=archived');
    await waitFor(() => expect(seen.at(-1)?.search).toBe('?status=archived&limit=20'));
  });

  it('Clear takes away the search and the folder, not the state it does not show', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary()]), foldersHandler());
    const { user, router } = renderWithApp(routes, {
      route: '/skills?status=archived&q=x&folder=general',
    });
    await screen.findByText(/^1 skill found/);
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(router.state.location.search).toBe('?status=archived');
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(router.state.location.search).toBe('');
  });

  it('the state goes into the request and the address', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(listHandler('skill', [artifactSummary()], seen));
    const { user, router } = renderWithApp(routes, { route: '/skills' });
    const choose = async (name: string) => {
      await user.click(await screen.findByRole('combobox', { name: 'State' }));
      await user.click(await screen.findByRole('option', { name }));
    };
    await choose('Archived');
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('status')).toBe('archived'));
    await choose('Active and archived');
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('status')).toBe('all'));
    await choose('Active');
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(seen[0]?.searchParams.get('status')).toBe('active');
  });

  it('the folder filter sends folder and marks archived folders', async () => {
    signIn();
    const seen: URL[] = [];
    server.use(
      listHandler('skill', [], seen),
      foldersHandler([
        folderView(),
        folderView({ slug: 'old', name: 'Old', status: 'archived', canPublish: false }),
      ]),
    );
    const { user } = renderWithApp(routes, { route: '/skills' });
    // The way to a new skill comes with the folders.
    await screen.findByRole('link', { name: 'New skill' });
    await user.click(screen.getByRole('combobox', { name: 'Folder' }));
    await user.click(await screen.findByRole('option', { name: 'Old (archived)' }));
    await waitFor(() => expect(seen.at(-1)?.searchParams.get('folder')).toBe('old'));
  });

  it.each([
    ['do not answer', () => new Promise<never>(() => {})],
    ['fail', () => errorResponse(403, 'forbidden')],
    ['do not have it', () => HttpResponse.json([folderView()])],
  ])('the folder of the address is asked for when the folders %s', async (_name, answer) => {
    signIn();
    const seen: URL[] = [];
    server.use(listHandler('skill', [artifactSummary()], seen), http.get('/api/folders', answer));
    renderWithApp(routes, { route: '/skills?folder=ops' });
    await screen.findByRole('link', { name: 'deploy-docker' });
    expect(seen.map((u) => u.search)).toEqual(['?status=active&folder=ops&limit=20']);
    const filter = screen.getByRole('combobox', { name: 'Folder' });
    expect(within(filter).getByText('ops')).toBeTruthy();
  });

  it('nothing found is said with a way to clear the filters', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    const { user, router } = renderWithApp(routes, { route: '/skills?folder=old&q=x' });
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByText(`0 skills found. ${LOOKS}`)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(router.state.location.search).toBe('');
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Results' }));
    expect(await screen.findByText('No skills yet')).toBeTruthy();
  });

  it.each(['Clear filters', 'Clear'])('"%s" takes what is typed and not searched', async (name) => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    const { user } = renderWithApp(routes, { route: '/skills?folder=general' });
    const button = await screen.findByRole('button', { name });
    await user.type(search(), 'typed');
    await user.click(button);
    expect(search().value).toBe('');
  });

  it('a list that is gone leaves no hidden "Show more" behind', async () => {
    signIn();
    server.use(pagedHandler(['s1', 's2', 's3']));
    const { queryClient } = renderWithApp(routes, { route: '/skills?folder=general' });
    await screen.findByRole('button', { name: 'Show more' });
    server.use(http.get('/api/artifacts/skill', () => errorResponse(404, 'not_found', 'gone')));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.all }));
    expect(await screen.findByText('gone')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  });

  it('a failure shows what the server says and can be tried again', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/skill', () =>
        errorResponse(404, 'not_found', 'folder "x" not found'),
      ),
      foldersHandler(),
    );
    const { user } = renderWithApp(routes, { route: '/skills?folder=x&q=y' });
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('The skills could not be loaded')).toBeTruthy();
    expect(within(alert).getByText('folder "x" not found')).toBeTruthy();
    expect(screen.queryByText('Nothing found')).toBeNull();
    server.use(listHandler('skill', [artifactSummary()]));
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('link', { name: 'deploy-docker' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a refresh that fails keeps the list, and an empty one is not repeated', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary()]));
    const { queryClient } = renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('link', { name: 'deploy-docker' });
    const refresh = () => act(() => queryClient.refetchQueries({ queryKey: artifactKeys.all }));
    server.use(http.get('/api/artifacts/skill', () => errorResponse(500, 'internal')));
    await refresh();
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'deploy-docker' })).toBeTruthy();

    server.use(listHandler('skill', []));
    await refresh();
    expect(await screen.findByText('No skills yet')).toBeTruthy();
    server.use(http.get('/api/artifacts/skill', () => errorResponse(500, 'internal')));
    await refresh();
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(screen.queryByText('No skills yet')).toBeNull();
  });

  it('says that the list loads', async () => {
    signIn();
    server.use(http.get('/api/artifacts/skill', () => new Promise<never>(() => {})));
    renderWithApp(routes, { route: '/skills' });
    const results = await screen.findByRole('region', { name: 'Results' });
    expect(within(results).getByText('Loading…')).toBeTruthy();
    expect(screen.getByRole('searchbox', { name: SEARCH })).toBeTruthy();
  });

  it('"New skill" appears only when some active folder can be published into', async () => {
    signIn();
    server.use(
      listHandler('skill', []),
      foldersHandler([
        folderView({ canPublish: false }),
        folderView({ slug: 'old', name: 'Old', status: 'archived' }),
      ]),
    );
    const { user } = renderWithApp(routes, { route: '/skills' });
    await screen.findByText('No skills yet');
    await user.click(screen.getByRole('combobox', { name: 'Folder' }));
    // The folders are there.
    await screen.findByRole('option', { name: 'General' });
    expect(screen.queryByRole('link', { name: 'New skill', hidden: true })).toBeNull();
  });

  it('"New skill" links to the new page when a folder can be published into', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const link = await screen.findByRole('link', { name: 'New skill' });
    expect(link.getAttribute('href')).toBe('/skills/new');
  });

  it('Library offers Skills and Subagents first', async () => {
    signIn();
    server.use(listHandler('skill', []), foldersHandler());
    renderWithApp(routes, { route: '/skills' });
    const nav = await screen.findByRole('navigation', { name: 'Library' });
    const names = within(nav)
      .getAllByRole('link')
      .map((a) => a.textContent);
    expect(names.slice(0, 2)).toEqual(['Skills', 'Subagents']);
  });
});

describe('what the agents of the person get', () => {
  const GET_IT = 'Your agents get it';
  const ops = { slug: 'ops', name: 'Ops' };

  it('says for each skill whether they get it and why it stays', async () => {
    signIn();
    const names = ['other', 'own', 'given', 'must', 'followed', 'mustToo'];
    server.use(
      listHandler(
        'skill',
        names.map((slug) => artifactSummary({ slug, name: slug })),
      ),
      ...mineHandlers(
        [
          skillSetEntry({ slug: 'own' }),
          skillSetEntry({ slug: 'given' }),
          skillSetEntry({ slug: 'must', required: true }),
          skillSetEntry({ slug: 'followed', folder: ops }),
          skillSetEntry({ slug: 'mustToo', folder: ops, required: true }),
        ],
        { skills: ['own', 'followed'], folders: ['ops'] },
      ),
    );
    renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('button', { name: 'Add other' });
    expect(names.map(rowButtons)).toEqual([['Add'], ['Remove'], ['Remove'], [], [], []]);
    expect(screen.getByRole('button', { name: 'Remove own' })).toBeTruthy();
    expect(names.map((name) => says(name, GET_IT))).toEqual([
      false,
      true,
      true,
      false,
      false,
      false,
    ]);
    expect(names.map((name) => says(name, 'Required'))).toEqual([
      false,
      false,
      false,
      true,
      false,
      true,
    ]);
    expect(says('followed', 'From Ops')).toBe(true);
  });

  it('says nothing of a skill that is archived or not published', async () => {
    signIn();
    server.use(
      listHandler('skill', [
        artifactSummary({ slug: 'active', name: 'active' }),
        artifactSummary({ slug: 'archived', name: 'archived', status: 'archived' }),
        artifactSummary({ slug: 'waits', name: 'waits', version: null, hasPending: true }),
      ]),
    );
    renderWithApp(routes, { route: '/skills?status=all' });
    await screen.findByRole('button', { name: 'Add active' });
    expect(rowButtons('archived')).toEqual([]);
    expect(rowButtons('waits')).toEqual([]);
  });

  it('Add and Remove change the row and keep the focus on its button', async () => {
    signIn();
    server.use(listHandler('skill', [artifactSummary()]));
    const { user } = renderWithApp(routes, { route: '/skills' });
    const add = await screen.findByRole('button', { name: 'Add deploy-docker' });
    const sent: unknown[] = [];
    server.use(
      http.post('/api/skill-set/subscribe', async ({ request }) => {
        sent.push(await request.json());
        server.use(...mineHandlers([skillSetEntry()], { skills: ['deploy-docker'] }));
        return new HttpResponse(null, { status: 204 });
      }),
      http.post('/api/skill-set/unsubscribe', async ({ request }) => {
        sent.push(await request.json());
        server.use(...mineHandlers());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await user.click(add);
    const remove = await screen.findByRole('button', { name: 'Remove deploy-docker' });
    expect(screen.getByText(GET_IT)).toBeTruthy();
    expect(document.activeElement).toBe(remove);
    await user.click(remove);
    await screen.findByRole('button', { name: 'Add deploy-docker' });
    expect(sent).toEqual([{ skill: 'deploy-docker' }, { skill: 'deploy-docker' }]);
  });

  it.each(['/api/skill-set', '/api/skill-set/choices'])(
    'the list stands without %s, and it can be tried again',
    async (path) => {
      signIn();
      server.use(
        listHandler('skill', [artifactSummary()]),
        http.get(path, () => errorResponse(500, 'internal')),
      );
      const { user } = renderWithApp(routes, { route: '/skills' });
      const alert = await screen.findByRole('alert');
      expect(
        within(alert).getByText(
          'What your agents get could not be loaded, so nothing can be added here now',
        ),
      ).toBeTruthy();
      await screen.findByRole('link', { name: 'deploy-docker' });
      expect(rowButtons('deploy-docker')).toEqual([]);
      server.use(...mineHandlers());
      await user.click(within(alert).getByRole('button', { name: 'Try again' }));
      await screen.findByRole('button', { name: 'Add deploy-docker' });
      expect(screen.queryByRole('alert')).toBeNull();
    },
  );

  it('does not offer Add by an answer that is out of date', async () => {
    signIn();
    server.use(
      listHandler('skill', [
        artifactSummary({ slug: 'mine', name: 'mine' }),
        artifactSummary({ slug: 'other', name: 'other' }),
        artifactSummary({ slug: 'given', name: 'given' }),
      ]),
      ...mineHandlers([skillSetEntry({ slug: 'mine' }), skillSetEntry({ slug: 'given' })], {
        skills: ['mine'],
      }),
    );
    const { queryClient } = renderWithApp(routes, { route: '/skills' });
    await screen.findByRole('button', { name: 'Add other' });
    server.use(http.get('/api/skill-set', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.skillSet }));
    await screen.findByText(
      'What your agents get may be out of date, so nothing can be added here now',
    );
    expect(rowButtons('other')).toEqual([]);
    expect(rowButtons('mine')).toEqual(['Remove']);
    // Nothing explains it, so it may come with a folder and Remove would not take it out.
    expect(rowButtons('given')).toEqual([]);
    expect(says('given', GET_IT)).toBe(true);
    expect(within(row('given')).queryByText(/^From/)).toBeNull();
  });
});

const subagent = (slug: string, rest = {}) =>
  artifactSummary({ kind: 'subagent', slug, name: slug, ...rest });
/** The words of the command are elements of their own. */
const command = () => document.querySelector('code')?.textContent;
const into = (dir: string) =>
  `Goes into ${dir} of the project you are in; add -g for all your projects.`;

describe('the list of subagents', () => {
  // The clipboard outlives a test, and what is put in the place of its method with it.
  afterEach(() => vi.restoreAllMocks());

  const COMMAND = 'skills-registry subagent install code-reviewer';

  it('reads the subagents, not the skill set, and says how to install one', async () => {
    signIn();
    const asked = vi.fn<() => void>();
    server.use(
      listHandler('subagent', [
        subagent('archived', { status: 'archived' }),
        subagent('draft', { version: null }),
        subagent('code-reviewer'),
        subagent('later'),
      ]),
      foldersHandler(),
      http.get('/api/skill-set', () => {
        asked();
        return HttpResponse.json([]);
      }),
      http.get('/api/skill-set/choices', () => {
        asked();
        return HttpResponse.json({ skills: [], folders: [], hidden: [] });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/subagents?status=all' });
    const link = await screen.findByRole('link', { name: 'code-reviewer' });
    expect(link.getAttribute('href')).toBe('/subagents/code-reviewer');
    expect(await screen.findByRole('link', { name: 'New subagent' })).toBeTruthy();
    expect(command()).toBe(COMMAND);
    await user.click(screen.getByRole('button', { name: 'Copy the command' }));
    expect(await navigator.clipboard.readText()).toBe(COMMAND);
    expect(rowButtons('code-reviewer')).toEqual([]);
    expect(asked).not.toHaveBeenCalled();
  });

  it('without a clipboard the command is selected', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    const copy = await screen.findByRole('button', { name: 'Copy the command' });
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('no'));
    await user.click(copy);
    expect(await screen.findByText(/^Could not copy/)).toBeTruthy();
    expect(window.getSelection()?.toString()).toBe(COMMAND);
  });

  it('the note about a copy that failed goes with its command', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user, queryClient } = renderWithApp(routes, { route: '/subagents' });
    const copy = await screen.findByRole('button', { name: 'Copy the command' });
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('no'));
    await user.click(copy);
    await screen.findByText(/^Could not copy/);
    server.use(listHandler('subagent', [subagent('another')]));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.all }));
    await screen.findByRole('link', { name: 'another' });
    expect(screen.queryByText(/^Could not copy/)).toBeNull();
  });

  it('gives the command for the agent that is chosen', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    const agents = await screen.findByRole('radiogroup', { name: 'Agent' });
    const chosen = () => within(agents).getByRole('radio', { checked: true }).textContent;
    expect(chosen()).toBe('Claude Code');
    const codex =
      'Goes into .codex/agents of the project you are in, and Codex reads it there only if you trust the project; add -g for all your projects. Codex takes only subagents that may use every tool.';
    expect(document.body.textContent).toContain(into('.claude/agents'));
    expect(document.body.textContent).not.toContain('Codex reads');

    await user.click(within(agents).getByRole('radio', { name: 'Codex' }));
    expect(command()).toBe(`${COMMAND} -a codex`);
    expect(document.body.textContent).toContain(codex);
    await user.click(screen.getByRole('button', { name: 'Copy the command' }));
    expect(await navigator.clipboard.readText()).toBe(`${COMMAND} -a codex`);

    within(agents).getByRole('radio', { name: 'Codex' }).focus();
    await user.keyboard('{ArrowRight}');
    expect(chosen()).toBe('OpenCode');
    expect(command()).toBe(`${COMMAND} -a opencode`);
    expect(document.body.textContent).toContain(into('.opencode/agents'));
    expect(document.body.textContent).not.toContain('Codex reads');
  });

  it('gives Cursor the command of Claude Code, whose folder it reads', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('explorer')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Cursor' }));
    expect(command()).toBe('skills-registry subagent install explorer');
    expect(document.body.textContent).toContain(
      'Goes into .claude/agents of the project you are in, which Cursor reads too; add -g for all your projects. Cursor does not keep to the list of tools of a subagent.',
    );
  });

  it('tells how to do without a command for another agent', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Another agent' }));
    expect(command()).toBeUndefined();
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull();
    expect(document.body.textContent).toContain(
      'The installer does not know other agents. If yours keeps subagents in a folder, open one here and copy its description and prompt into a file there.',
    );
    expect(document.body.textContent).not.toContain('Install one from your terminal');
  });

  it('the note about a copy that failed goes when another agent is chosen', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Codex' }));
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('no'));
    await user.click(screen.getByRole('button', { name: 'Copy the command' }));
    await screen.findByText(/^Could not copy/);
    expect(window.getSelection()?.toString()).toBe(`${COMMAND} -a codex`);
    await user.click(screen.getByRole('radio', { name: 'OpenCode' }));
    expect(screen.queryByText(/^Could not copy/)).toBeNull();
    // Also between two agents with the same command.
    await user.click(screen.getByRole('radio', { name: 'Claude Code' }));
    await user.click(screen.getByRole('button', { name: 'Copy the command' }));
    await screen.findByText(/^Could not copy/);
    await user.click(screen.getByRole('radio', { name: 'Cursor' }));
    expect(screen.queryByText(/^Could not copy/)).toBeNull();
  });

  it('keeps the agent when the example becomes another subagent', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('code-reviewer')]));
    const { user, queryClient } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Codex' }));
    server.use(listHandler('subagent', [subagent('another')]));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.all }));
    await screen.findByRole('link', { name: 'another' });
    expect(command()).toBe('skills-registry subagent install another -a codex');
  });

  it('does not offer Codex a subagent with the name of its own agent', async () => {
    signIn();
    server.use(
      listHandler('subagent', [
        subagent('explorer'),
        subagent('worker'),
        subagent('draft', { version: null }),
        subagent('code-reviewer'),
      ]),
    );
    const { user } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Codex' }));
    expect(command()).toBe(`${COMMAND} -a codex`);
    await user.click(screen.getByRole('radio', { name: 'OpenCode' }));
    expect(command()).toBe('skills-registry subagent install explorer -a opencode');
  });

  it('has no command for Codex when it takes none, and the other agents stay to choose', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('default')]));
    const { user } = renderWithApp(routes, { route: '/subagents' });
    await user.click(await screen.findByRole('radio', { name: 'Codex' }));
    expect(command()).toBeUndefined();
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull();
    await user.click(screen.getByRole('radio', { name: 'Claude Code' }));
    expect(command()).toBe('skills-registry subagent install default');
  });

  it('has no command without a subagent to install', async () => {
    signIn();
    server.use(listHandler('subagent', [subagent('draft', { version: null, hasPending: true })]));
    renderWithApp(routes, { route: '/subagents' });
    await screen.findByRole('link', { name: 'draft' });
    expect(command()).toBeUndefined();
  });

  it('begins anew after the list of skills', async () => {
    signIn();
    server.use(
      listHandler('skill', [artifactSummary()]),
      listHandler('subagent', [subagent('code-reviewer')]),
    );
    const { user } = renderWithApp(routes, { route: '/skills' });
    await user.type(await screen.findByRole('searchbox', { name: SEARCH }), 'not searched');
    await user.click(screen.getByRole('link', { name: 'Subagents' }));
    await screen.findByRole('link', { name: 'code-reviewer' });
    expect(search().value).toBe('');
  });
});
