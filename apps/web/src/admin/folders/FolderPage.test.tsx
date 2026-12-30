import type { FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { folderView } from '../../../test/fixtures.ts';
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
  ops as folderOps,
  region,
  skillIn,
  some,
  stale,
  waitingIn,
} from '../../../test/folderWorld.ts';
import { errorResponse, foldersHandler, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { routes } from '@/app/routes.tsx';

const ops = folderView({ slug: 'ops', name: 'Ops', description: 'Operations skills' });

/** What the page of a folder asks for besides the folders. */
const quiet = () => [
  http.get('/api/users', () => HttpResponse.json([])),
  http.get('/api/baselines', () => HttpResponse.json([])),
  http.get('/api/reviews', () => HttpResponse.json([])),
];

async function fillCreate(
  user: ReturnType<typeof renderWithApp>['user'],
  values: { slug?: string; name?: string; description?: string },
) {
  if (values.slug !== undefined) await user.type(await screen.findByLabelText('Slug'), values.slug);
  if (values.name !== undefined) await user.type(screen.getByLabelText('Name'), values.name);
  if (values.description !== undefined) {
    await user.type(screen.getByLabelText('Description'), values.description);
  }
}

describe('FolderPage', () => {
  it('a refusal of the folders shows the server text', async () => {
    signIn('admin');
    server.use(
      http.get('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'status: must be active, archived or all'),
      ),
    );
    renderWithApp(routes, { route: '/admin/folders/ops' });
    expect(await screen.findByText('status: must be active, archived or all')).toBeTruthy();
  });

  it('an admin creates a folder and lands on its page', async () => {
    signIn('admin');
    let body: unknown;
    server.use(
      ...quiet(),
      foldersHandler([folderView()]),
      http.post('/api/folders', async ({ request }) => {
        body = await request.json();
        server.use(foldersHandler([folderView(), ops]));
        return HttpResponse.json(ops, { status: 201 });
      }),
    );
    const { user, router } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: ' Ops ', description: 'Operations skills' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/folders/ops'));
    expect(body).toEqual({ slug: 'ops', name: 'Ops', description: 'Operations skills' });
    expect(await screen.findByRole('heading', { name: 'Ops' })).toBeTruthy();
    expect(await screen.findByText('Folder created')).toBeTruthy();
  });

  it('links back to the folder list', async () => {
    signIn('admin');
    server.use(foldersHandler());
    renderWithApp(routes, { route: '/admin/folders/new' });
    expect((await screen.findByRole('link', { name: 'Cancel' })).getAttribute('href')).toBe(
      '/folders',
    );
    const main = within(screen.getByRole('main'));
    expect(main.getByRole('link', { name: 'Folders' }).getAttribute('href')).toBe('/folders');
    expect(main.getByText(/^A new folder is open to everyone\./)).toBeTruthy();
  });

  it('"exists" shows under the slug field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () => errorResponse(409, 'exists', 'folder exists')),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    const slug = await screen.findByLabelText('Slug');
    await waitFor(() => expect(slug.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('A folder with this slug already exists')).toBeTruthy();
  });

  it('an invalid_request "name: …" shows under the name field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'name: must not be empty'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    const name = await screen.findByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('name: must not be empty')).toBeTruthy();
    expect(screen.getByLabelText('Slug').getAttribute('aria-invalid')).toBeNull();
  });

  it('an invalid_folder about the description shows under the description field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_folder', 'folder description must be 1-1000 characters'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    const description = await screen.findByLabelText('Description');
    await waitFor(() => expect(description.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('folder description must be 1-1000 characters')).toBeTruthy();
    expect(screen.getByLabelText('Name').getAttribute('aria-invalid')).toBeNull();
  });

  it('an invalid_folder about the name shows under the name field', async () => {
    signIn('admin');
    server.use(
      foldersHandler(),
      http.post('/api/folders', () =>
        errorResponse(422, 'invalid_folder', 'folder name must be 1-100 characters'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'Ops', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    const name = await screen.findByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('folder name must be 1-100 characters')).toBeTruthy();
  });

  it('refuses a NUL character in the name or description before any request', async () => {
    signIn('admin');
    server.use(foldersHandler()); // no POST handler: a request would fail the test
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: 'O\u0000ps', description: 'd\u0000' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    expect(await screen.findAllByText('Must not contain a NUL character')).toHaveLength(2);
  });

  it('checks the bounds before any request', async () => {
    signIn('admin');
    server.use(foldersHandler()); // no POST handler: a request would fail the test
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'Bad Slug', name: '   ', description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    expect(
      await screen.findByText('Use lower-case letters, digits and single hyphens, up to 64'),
    ).toBeTruthy();
    expect(screen.getByText('Enter a name')).toBeTruthy();
  });

  it('counts the name in code points, after trimming', async () => {
    signIn('admin');
    server.use(foldersHandler());
    const { user } = renderWithApp(routes, { route: '/admin/folders/new' });
    await fillCreate(user, { slug: 'ops', name: '😀'.repeat(101), description: 'd' });
    await user.click(screen.getByRole('button', { name: 'Create the folder' }));
    expect(await screen.findByText('At most 100 characters')).toBeTruthy();
  });

  it('a folder that is not there is "Folder not found"', async () => {
    signIn('admin');
    server.use(foldersHandler());
    renderWithApp(routes, { route: '/admin/folders/nope' });
    expect(await screen.findByText('Folder not found')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All folders' }).getAttribute('href')).toBe('/folders');
  });

  it('a member opening /admin/folders/new sees Access denied', async () => {
    signIn('member');
    const asked: string[] = [];
    server.events.on('request:start', ({ request }) => asked.push(new URL(request.url).pathname));
    onTestFinished(() => server.events.removeAllListeners());
    const { queryClient } = renderWithApp(routes, { route: '/admin/folders/new' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(screen.queryByLabelText('Slug')).toBeNull();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    // Only what the shell asks for any member: nothing of the admin page.
    expect(asked.toSorted()).toEqual(['/api/auth/me', '/api/connections', '/api/folders']);
  });
});

const rule = (label: string) => {
  const row = region('Rules')
    .getAllByRole('listitem')
    .find((li) => within(li).queryByText(label));
  return row?.textContent;
};
/** Nobody in the list of people. */
const GONE = '22222222-2222-4222-8222-222222222222';
const NONE = { active: 0, archived: 0 };
const EMPTY = { skill: NONE, subagent: NONE };
const ACTIVE = { skill: { active: 3, archived: 0 }, subagent: NONE };
const SEES = 'Who sees it';
const NONE_NOW = 'None that can be reviewed now';
const PUBLISHES = 'Who publishes into it';
const APPROVES = 'Who approves changes';

async function edit() {
  const app = await openFolder();
  await app.user.click(screen.getByRole('button', { name: 'Edit' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Edit Ops' }));
  return { ...app, dialog };
}

const CONFIRM = 'I understand that everyone will see what is in it';
const CONFIRM_EMPTY = 'I understand that everyone will see this folder';

async function ask() {
  const app = await openFolder();
  await app.user.click(screen.getByRole('button', { name: 'Remove the rules' }));
  const question = within(
    await screen.findByRole('alertdialog', { name: 'Remove the rules of Ops?' }),
  );
  const remove = () => question.getByRole('button', { name: 'Remove the rules' });
  const tick = (name = CONFIRM) => app.user.click(question.getByRole('checkbox', { name }));
  return { ...app, question, remove, tick };
}

describe('the page of a folder', () => {
  it('says its rules in words', async () => {
    folderWorld(
      folderOps({ ...closedRules, publishers: { ...some('eng', 'qa'), users: [ANNA, GONE] } }),
    );
    await openFolder();
    const main = within(screen.getByRole('main'));
    expect(main.getByText('Operations skills')).toBeTruthy();
    expect(main.getByText('ops')).toBeTruthy();
    expect(rule(SEES)).toContain('Group eng');
    expect(rule(SEES)).toContain('Nobody else sees the folder');
    await waitFor(() => expect(rule(PUBLISHES)).toContain(`Anna Ivanova, ${GONE}`));
    expect(rule(PUBLISHES)).toContain('Groups eng, qa');
    expect(rule(APPROVES)).toContain('Group qa');
    expect(rule(APPROVES)).toContain('A new version waits until one of them approves it.');
    expect(screen.queryByText('This folder has no rules yet')).toBeNull();
    expect(screen.queryByText(/^Everyone who sees this folder can publish/)).toBeNull();
    expect(
      region('Rules').getByText('Administrators see and may do everything in every folder.'),
    ).toBeTruthy();
  });

  it('without the names of the people it says how many', async () => {
    folderWorld(folderOps({ ...closedRules, publishers: { ...some(), users: [ANNA, GONE] } }), {
      users: null,
    });
    await openFolder();
    expect(rule(PUBLISHES)).toContain('2 people');
  });

  it('a folder without rules says what that means', async () => {
    folderWorld(folderOps());
    await openFolder();
    expect(screen.getByText('This folder has no rules yet')).toBeTruthy();
    expect(
      screen.getByText(
        'Everyone who can sign in sees it and can publish into it, without a review.',
      ),
    ).toBeTruthy();
    expect(rule(SEES)).toContain('Everyone who can sign in');
    expect(rule(PUBLISHES)).toContain('Everyone who sees it');
    expect(rule(APPROVES)).toContain('Nobody, they go live at once');
    expect(screen.getByRole('button', { name: 'Set the rules' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Remove the rules' })).toBeNull();
  });

  it('warns when only some see it and all of them publish', async () => {
    folderWorld(folderOps({ ...closedRules, publishers: everyone }));
    await openFolder();
    expect(region('Rules').getByText(/^Everyone who sees this folder can publish/)).toBeTruthy();
    expect(rule(PUBLISHES)).toContain('They also move and archive what is in it.');
  });

  it('of an archived folder that is once more said in one place', async () => {
    folderWorld(folderOps({ ...closedRules, publishers: everyone }, { status: 'archived' }));
    await openFolder();
    expect(region('Rules').getByText(/^Once this folder is restored, everyone who/)).toBeTruthy();
    expect(rule(PUBLISHES)).toContain(
      'Nothing can be published there until the folder is restored.',
    );
    expect(rule(PUBLISHES)).not.toContain('Then they also');
  });

  it('an archived folder says of a kind it has none of just that', async () => {
    const counts = { skill: { active: 0, archived: 2 }, subagent: { active: 0, archived: 0 } };
    folderWorld(folderOps(undefined, { status: 'archived', counts }));
    await openFolder();
    const content = region('What is in it');
    expect(content.getAllByRole('link').map((link) => link.textContent)).toEqual(['2 archived']);
    expect(content.getByText('None')).toBeTruthy();
  });

  it('an archived folder can be restored, and says that nobody publishes into it now', async () => {
    const none = { active: 0, archived: 2 };
    const world = folderWorld(
      folderOps(undefined, { status: 'archived', counts: { skill: none, subagent: none } }),
    );
    server.use(
      http.post('/api/folders/ops/unarchive', () => {
        world.folder = folderOps();
        return HttpResponse.json(world.folder);
      }),
    );
    const { user } = await openFolder();
    expect(screen.getByText(/^This folder is archived: agents do not get/)).toBeTruthy();
    expect(screen.getByText(/once it is restored, can publish into it/)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Ops Archived' })).toBeTruthy();
    expect(rule(PUBLISHES)).toContain('Nothing can be published there until the folder is rest');
    expect(rule(APPROVES)).toContain('Nothing goes live there until the folder is restored.');
    const links = region('What is in it').getAllByRole('link');
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['2 archived', '/skills?folder=ops&status=archived'],
      ['2 archived', '/subagents?folder=ops&status=archived'],
    ]);
    await user.click(screen.getByRole('button', { name: 'Restore' }));
    const question = within(await screen.findByRole('alertdialog', { name: 'Restore Ops?' }));
    await user.click(question.getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Folder restored')).toBeTruthy();
    expect(screen.queryByText(/^This folder is archived/)).toBeNull();
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Archive' })),
    );
  });

  it('General has no Archive', async () => {
    folderWorld(folderOps());
    server.use(foldersHandler([folderView({ policy: openRules, ownPolicy: false })]));
    renderWithApp(routes, { route: '/admin/folders/general' });
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
  });

  it('counts what is in it and leads there', async () => {
    folderWorld(folderOps(closedRules));
    await openFolder();
    const links = region('What is in it').getAllByRole('link');
    expect(links.map((a) => [a.getAttribute('aria-label'), a.getAttribute('href')])).toEqual([
      ['3 skills', '/skills?folder=ops'],
      [null, '/skills?folder=ops&status=archived'],
      ['1 subagent', '/subagents?folder=ops'],
    ]);
  });

  it('with nothing in it says so', async () => {
    const none = { active: 0, archived: 0 };
    folderWorld(folderOps(undefined, { counts: { skill: none, subagent: none } }));
    await openFolder();
    expect(region('What is in it').getByText('Nothing published.')).toBeTruthy();
  });

  it('counts what is given out and what waits', async () => {
    folderWorld(folderOps(closedRules), {
      baselines: [givenIn('a'), givenIn('gone'), givenIn('c', 'general')],
      skills: [skillIn('a')],
      reviews: [waitingIn('a'), waitingIn('c', { slug: 'general', name: 'General' })],
    });
    await openFolder();
    const use = region('In use');
    expect((await use.findByRole('link', { name: '2 skills' })).getAttribute('href')).toBe(
      '/admin/baselines?folder=ops',
    );
    expect((await use.findByRole('link', { name: '1 version' })).getAttribute('href')).toBe(
      '/reviews',
    );
    expect(
      await use.findByText('1 of them reaches nobody: archived, or nothing is published.'),
    ).toBeTruthy();
  });

  it.each<[string, Partial<FolderView>, boolean, string]>([
    ['none, nothing archived', { counts: ACTIVE }, true, NONE_NOW],
    ['none, something archived', {}, true, NONE_NOW],
    ['none, all archived', { status: 'archived', counts: EMPTY }, true, NONE_NOW],
    ['some', {}, false, '1 versionNot counting what is archived here.'],
    // One that was archived before it was published is in no number.
    [
      'some, nothing archived',
      { counts: ACTIVE },
      false,
      '1 versionNot counting what is archived here.',
    ],
  ])('what waits is counted without what is archived: %s', async (_, rest, none, says) => {
    folderWorld(folderOps(closedRules, rest), { reviews: none ? [] : [waitingIn('a')] });
    await openFolder();
    const label = await region('In use').findByText('Waiting for review');
    expect(label.nextElementSibling?.textContent).toBe(says);
  });

  it('says "None" only when that is known', async () => {
    const world = folderWorld(folderOps(closedRules), { baselines: null });
    const { user } = await openFolder();
    const use = region('In use');
    expect(await use.findByText('This could not be loaded')).toBeTruthy();
    expect(use.getByText('Not known')).toBeTruthy();
    expect(use.queryByText('None')).toBeNull();
    expect(use.getByText(NONE_NOW)).toBeTruthy();
    world.baselines = [];
    await user.click(use.getByRole('button', { name: 'Try again' }));
    expect(await use.findByText('None')).toBeTruthy();
    expect(use.queryByText('This could not be loaded')).toBeNull();
  });

  it('says that nothing waits of an earlier answer as of then', async () => {
    const world = folderWorld(folderOps(closedRules));
    const { queryClient } = await openFolder();
    const use = region('In use');
    expect(await use.findByText(NONE_NOW)).toBeTruthy();
    world.reviews = null;
    await act(() => queryClient.invalidateQueries());
    expect(await use.findByText('None that could be reviewed at the last check')).toBeTruthy();
    expect(use.queryByText(NONE_NOW)).toBeNull();
  });

  it('after a failed refresh it stays, and denies nothing', async () => {
    const world = folderWorld(folderOps());
    const { queryClient } = await openFolder();
    world.foldersFail = true;
    await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText('This folder has no rules yet')).toBeNull();
    expect(rule(APPROVES)).toContain('At the last check: nobody');
  });

  it('a refresh that refuses the folders closes it', async () => {
    folderWorld(folderOps(closedRules));
    const { queryClient } = await openFolder();
    server.use(http.get('/api/folders', () => errorResponse(403, 'forbidden')));
    await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    expect(await screen.findByText('The folder could not be loaded')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Rules' })).toBeNull();
  });

  describe('Edit', () => {
    it('saves the name and the description, and closes', async () => {
      const world = folderWorld(folderOps(closedRules));
      let body: unknown;
      server.use(
        http.put('/api/folders/ops', async ({ request }) => {
          body = await request.json();
          world.folder = { ...world.folder, name: 'Operations', description: 'Run books' };
          return HttpResponse.json(world.folder);
        }),
      );
      const { user, dialog } = await edit();
      expect(dialog.queryByLabelText('Slug')).toBeNull();
      expect(dialog.getByText('The slug ops cannot be changed.')).toBeTruthy();
      const name = dialog.getByLabelText('Name');
      expect(name).toHaveProperty('value', 'Ops');
      await user.clear(name);
      await user.type(name, 'Operations');
      const description = dialog.getByLabelText('Description');
      await user.clear(description);
      await user.type(description, 'Run books');
      await user.click(dialog.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('Folder saved')).toBeTruthy();
      await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Edit/ })).toBeNull());
      expect(body).toEqual({ name: 'Operations', description: 'Run books' });
      expect(screen.getByRole('heading', { name: 'Operations' })).toBeTruthy();
      await waitFor(() =>
        expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit' })),
      );
    });

    it('a refusal stays under its field, with what was typed', async () => {
      folderWorld(folderOps(closedRules));
      server.use(
        http.put('/api/folders/ops', () =>
          errorResponse(422, 'invalid_folder', 'folder name must be 1-100 characters'),
        ),
      );
      const { user, dialog } = await edit();
      await user.type(dialog.getByLabelText('Name'), ' two');
      await user.click(dialog.getByRole('button', { name: 'Save' }));
      expect(await dialog.findByText('folder name must be 1-100 characters')).toBeTruthy();
      expect(dialog.getByLabelText('Name')).toHaveProperty('value', 'Ops two');
    });

    it('a failed refresh keeps what was typed', async () => {
      const world = folderWorld(folderOps(closedRules));
      const { user, dialog, queryClient } = await edit();
      const name = dialog.getByLabelText('Name');
      await user.type(name, ' and more');
      world.foldersFail = true;
      await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
      world.foldersFail = false;
      await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
      expect(name.isConnected).toBe(true);
      expect(name).toHaveProperty('value', 'Ops and more');
    });
  });

  describe('Remove the rules', () => {
    it('says what follows, asks, and removes them', async () => {
      const world = folderWorld(folderOps(closedRules), { reviews: [waitingIn('a')] });
      const { user, question, remove, tick } = await ask();
      expect(
        question.getByText(
          /^Everyone who can sign in then sees the folder and can publish into it, without a review\./,
        ),
      ).toBeTruthy();
      expect(question.getByText('Everyone will see what is in it')).toBeTruthy();
      expect(
        question.getByText(
          'Now only some groups and people see its 3 skills, 1 subagent and 2 archived items.',
        ),
      ).toBeTruthy();
      expect(await question.findByText(/1 version waits for review here\./)).toBeTruthy();
      // Not without the tick.
      expect(isOff(remove())).toBe(true);
      await user.click(remove());
      expect(world.sent).toEqual([]);
      await tick();
      await user.click(remove());
      expect(await screen.findByText('Rules removed')).toBeTruthy();
      expect(world.sent).toEqual([null]);
      expect(await screen.findByText('This folder has no rules yet')).toBeTruthy();
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      // The button went with the rules.
      await waitFor(() =>
        expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Rules' })),
      );
    });

    it('of a folder that is open and not reviewed speaks of neither', async () => {
      folderWorld(folderOps({ ...openRules, publishers: some('eng') }), {
        reviews: [waitingIn('a')],
      });
      const { question, remove } = await ask();
      expect(
        question.getByText(
          'Everyone who can sign in then sees the folder and can publish into it, without a review.',
        ),
      ).toBeTruthy();
      expect(question.queryByRole('checkbox')).toBeNull();
      expect(isOff(remove())).toBe(false);
    });

    it.each<[string, Partial<FolderView>, boolean, RegExp]>([
      ['nothing archived', { counts: ACTIVE }, true, /If a version waits for review here, only/],
      ['something archived', {}, true, /If a version waits for review here, only an admin/],
      ['the folder archived', { status: 'archived' }, true, /If a version waits for review here/],
      [
        'one that waits',
        {},
        false,
        /^.*1 version waits .* Archived items may have waiting versions too\.$/,
      ],
    ])('what waits is never denied: %s', async (_, rest, none, says) => {
      const rules = { ...closedRules, visibility: everyone };
      folderWorld(folderOps(rules, rest), { reviews: none ? [] : [waitingIn('a')] });
      const { question } = await ask();
      expect(await question.findByText(says)).toBeTruthy();
    });

    it('a tick is given for one opening of the question', async () => {
      folderWorld(folderOps(closedRules));
      const { user, question, remove, tick } = await ask();
      await tick();
      expect(isOff(remove())).toBe(false);
      await user.click(question.getByRole('button', { name: 'Cancel' }));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
      await user.click(screen.getByRole('button', { name: 'Remove the rules' }));
      const again = within(await screen.findByRole('alertdialog'));
      expect(again.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
    });

    it('does not remove rules that somebody has just changed', async () => {
      const world = folderWorld(folderOps({ ...openRules, publishers: some('eng') }));
      const { user, question, remove, tick } = await ask();
      await waitFor(() => expect(remove()).toBeTruthy());
      world.folder = folderOps(closedRules);
      await user.click(remove());
      expect(await question.findByText(/^The rules have just changed\./)).toBeTruthy();
      expect(question.getByText('Not removed')).toBeTruthy();
      expect(question.queryByText('Error')).toBeNull();
      expect(question.getByText(/^Now only some groups and people see its/)).toBeTruthy();
      expect(world.sent).toEqual([]);
      expect(isOff(remove())).toBe(true);
      await tick();
      await user.click(remove());
      expect(await screen.findByText('Rules removed')).toBeTruthy();
    });

    it('does not open what was published after the question', async () => {
      const none = { active: 0, archived: 0 };
      const world = folderWorld(
        folderOps(closedRules, { counts: { skill: none, subagent: none } }),
      );
      const { user, question, remove, tick } = await ask();
      await tick(CONFIRM_EMPTY);
      const counts = { skill: { active: 5, archived: 0 }, subagent: none };
      world.folder = folderOps(closedRules, { counts });
      await user.click(remove());
      expect(await question.findByText(/^What is in this folder has just changed\./)).toBeTruthy();
      expect(world.sent).toEqual([]);
      expect(
        question.getByText('What is in this folder has changed meanwhile, so the tick is gone.'),
      ).toBeTruthy();
      expect(question.getByText(/only some groups and people see its 5 skills\./)).toBeTruthy();
      expect(isOff(remove())).toBe(true);
      // Off, it keeps the focus.
      expect(remove().hasAttribute('disabled')).toBe(false);
      expect(document.activeElement).toBe(remove());
      await tick();
      await user.click(remove());
      await waitFor(() => expect(world.sent).toEqual([null]));
    });

    it('other contents do not stop it where everyone sees them already', async () => {
      const rules = { ...closedRules, visibility: everyone };
      const world = folderWorld(folderOps(rules));
      const { user, remove } = await ask();
      const none = { active: 0, archived: 0 };
      world.folder = folderOps(rules, { counts: { skill: none, subagent: none } });
      await user.click(remove());
      await waitFor(() => expect(world.sent).toEqual([null]));
    });

    it('removes nothing when the rules there are now do not load', async () => {
      const world = folderWorld(folderOps(closedRules));
      const { user, question, remove, tick } = await ask();
      await tick();
      world.foldersFail = true;
      await user.click(remove());
      expect(
        await question.findByText(/^The rules there are now could not be loaded/),
      ).toBeTruthy();
      expect(world.sent).toEqual([]);
      // What it says of now is no longer known.
      expect(
        question.getByText(/^At the last check only some groups and people saw its 3 skills/),
      ).toBeTruthy();
      expect(question.queryByText(/Now only some/)).toBeNull();
    });

    it('removes nothing when the page was left meanwhile', async () => {
      const world = folderWorld(folderOps(closedRules));
      const { user, router, remove, tick } = await ask();
      await tick();
      const go = holdFolders(world);
      await user.click(remove());
      await act(() => router.navigate('/folders'));
      go();
      expect(await screen.findByRole('link', { name: 'Ops' })).toBeTruthy();
      await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
      expect(world.sent).toEqual([]);
    });

    it('a refusal leaves the question open, with the text of the server', async () => {
      const text = 'only administrators can change folder policies';
      const world = folderWorld(folderOps(closedRules), {
        refuse: errorResponse(403, 'forbidden', text),
      });
      const { user, question, remove, tick } = await ask();
      await tick();
      await user.click(remove());
      expect(await question.findByText(text)).toBeTruthy();
      expect(question.getByText('Error')).toBeTruthy();
      expect(world.sent).toEqual([null]);
      expect(question.getByText(/^Everyone who can sign in then sees the folder/)).toBeTruthy();
      expect(screen.queryByText('Rules removed')).toBeNull();
    });

    it('the revision of the folder goes with it', async () => {
      const world = folderWorld(folderOps(closedRules, { revision: 4 }));
      const { user, remove, tick } = await ask();
      await tick();
      await user.click(remove());
      await waitFor(() => expect(world.asked).toEqual(['?revision=4']));
    });

    it.each([4, undefined])(
      'a folder that was restored meanwhile is read again first (revision %s)',
      async (revision) => {
        const world = folderWorld(folderOps(closedRules, { status: 'archived', revision }));
        const { user, question, remove, tick } = await ask();
        expect(question.getByText(/once it is restored, can publish into it/)).toBeTruthy();
        await tick();
        world.folder = folderOps(closedRules, { revision: revision && revision + 1 });
        await user.click(remove());
        expect(
          await question.findByText(
            'This folder has just changed. Read this again before you go on.',
          ),
        ).toBeTruthy();
        expect(world.sent).toEqual([]);
        expect(question.queryByText(/once it is restored/)).toBeNull();
        expect(question.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
        await tick();
        await user.click(remove());
        await waitFor(() => expect(world.asked).toEqual([revision ? '?revision=5' : '']));
      },
    );

    it('when the folder changes at that very moment nothing is removed, and the tick goes', async () => {
      folderWorld(folderOps(closedRules, { revision: 4 }), { refuse: stale() });
      const { user, question, remove, tick } = await ask();
      await tick();
      await user.click(remove());
      expect(
        await question.findByText(
          'This folder has just changed. Read this again before you go on.',
        ),
      ).toBeTruthy();
      expect(question.getByText('Not removed')).toBeTruthy();
      expect(question.queryByText('Error')).toBeNull();
      expect(question.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
      expect(isOff(remove())).toBe(true);
      expect(screen.queryByText('Rules removed')).toBeNull();
    });

    it('says that somebody else changed the rules while it was open', async () => {
      const world = folderWorld(folderOps(closedRules));
      const { question, queryClient } = await ask();
      const told = 'Somebody else changed these rules meanwhile.';
      expect(question.queryByText(told)).toBeNull();
      world.folder = folderOps({ ...closedRules, visibility: everyone });
      await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
      expect(await question.findByText(told)).toBeTruthy();
      expect(question.queryByText(/only some groups and people see/)).toBeNull();
      expect(question.queryByRole('checkbox')).toBeNull();
    });
  });
});
