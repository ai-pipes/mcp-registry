import type { ArtifactAccess, ArtifactView, FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, onTestFinished } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactAccess, artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const docs = { slug: 'docs', name: 'Docs' };

/** The artifact, the folders, and a recorder for every POST under it. */
function setup(view: ArtifactView, folders: FolderView[] = [folderView()]) {
  const posts: { path: string; body: unknown }[] = [];
  server.use(
    ...artifactPageHandlers(folders),
    http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(view)),
    http.post('/api/artifacts/skill/deploy-docker/:action', async ({ request, params }) => {
      const text = await request.text();
      posts.push({ path: String(params.action), body: text ? JSON.parse(text) : null });
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return posts;
}

const open = () => renderWithApp(routes, { route: '/skills/deploy-docker' });

describe('ArtifactActions', () => {
  it('a member without canPublish has no actions and no folder mutation is requested', async () => {
    signIn();
    const posts = setup(artifactView(), [folderView({ canPublish: false })]);
    open();
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'History' }).getAttribute('href')).toBe(
      '/skills/deploy-docker/history',
    );
    // The rights have come.
    await screen.findByText('Go live at once');
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(posts).toEqual([]);
  });

  it('nothing published has no History link', async () => {
    signIn();
    setup(artifactView({ version: null, current: null, entry: null, hasPending: true }));
    open();
    expect(await screen.findAllByRole('link', { name: 'Edit' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'History' })).toBeNull();
  });

  it('a publisher sees Edit, Archive and Move', async () => {
    signIn();
    setup(artifactView(), [folderView(), folderView(docs)]);
    open();
    expect((await screen.findByRole('link', { name: 'Edit' })).getAttribute('href')).toBe(
      '/skills/deploy-docker/edit',
    );
    expect(screen.getByRole('button', { name: 'Archive' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Move' })).toBeTruthy();
  });

  it('archive asks, posts and toasts', async () => {
    signIn();
    const posts = setup(artifactView());
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Archive' }));
    const dialog = within(
      await screen.findByRole('alertdialog', { name: 'Archive deploy-docker?' }),
    );
    expect(dialog.getByText(/^Agents stop getting it, and it leaves the list/)).toBeTruthy();
    await user.click(dialog.getByRole('button', { name: 'Archive' }));
    expect(await screen.findByText('deploy-docker archived')).toBeTruthy();
    expect(posts).toEqual([{ path: 'archive', body: null }]);
  });

  it.each([
    ['skill', 'active', 'Archive', 'It leaves the list. You can restore it later.'],
    ['skill', 'archived', 'Restore', 'It is back in the list.'],
    ['subagent', 'active', 'Archive', 'It leaves the list. You can restore it later.'],
    ['subagent', 'archived', 'Restore', 'It is back in the list.'],
  ] as const)('an unpublished %s that is %s: %s promises nothing else', async (...row) => {
    const [kind, status, action, says] = row;
    signIn();
    const view = artifactView({ kind, status, version: null, current: null, entry: null });
    setup(view);
    server.use(http.get(`/api/artifacts/${kind}/deploy-docker`, () => HttpResponse.json(view)));
    const { user } = renderWithApp(routes, { route: `/${kind}s/deploy-docker` });
    await user.click(await screen.findByRole('button', { name: action }));
    const dialog = await screen.findByRole('alertdialog', { name: `${action} deploy-docker?` });
    expect(within(dialog).getByText(says)).toBeTruthy();
  });

  it('an archived skill offers Restore and no Edit or Move', async () => {
    signIn();
    const posts = setup(artifactView({ status: 'archived' }), [folderView(), folderView(docs)]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Restore' }));
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Restore' }),
    );
    expect(await screen.findByText('deploy-docker restored')).toBeTruthy();
    expect(posts).toEqual([{ path: 'unarchive', body: null }]);
  });

  it('an archived artifact in an archived folder offers no Restore and says the folder is archived', async () => {
    signIn();
    const posts = setup(artifactView({ status: 'archived' }), [folderView({ status: 'archived' })]);
    open();
    expect(await screen.findByText(/^The folder General is archived/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
    expect(screen.getByRole('link', { name: 'History' })).toBeTruthy();
    expect(posts).toEqual([]);
  });

  it('an active artifact in an archived folder has no Edit, Archive or Move', async () => {
    signIn();
    setup(artifactView(), [folderView({ status: 'archived' })]);
    open();
    // The hint is rendered once the folder rights have loaded.
    expect(await screen.findByText(/^The folder General is archived/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
  });

  it('an active folder shows no archived-folder hint', async () => {
    signIn();
    setup(artifactView());
    open();
    expect(await screen.findByRole('link', { name: 'Edit' })).toBeTruthy();
    expect(screen.queryByText(/^The folder General is archived/)).toBeNull();
  });
});

/** Off for the person; one that is off for a moment keeps the focus. */
const isOff = (button: HTMLButtonElement) =>
  button.disabled || button.getAttribute('aria-disabled') === 'true';

async function openMove() {
  const { user, router } = open();
  await user.click(await screen.findByRole('button', { name: 'Move' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Move deploy-docker' }));
  const picker = () => dialog.getByRole('combobox', { name: 'From General to' });
  const move = () => dialog.getByRole<HTMLButtonElement>('button', { name: 'Move' });
  return {
    user,
    router,
    dialog,
    picker,
    choose: async (option: string | RegExp) => {
      await user.click(await dialog.findByRole('combobox', { name: 'From General to' }));
      await user.click(await screen.findByRole('option', { name: option }));
    },
    move,
    off: () => isOff(move()),
    /** Nothing is being asked, and nothing else keeps it from being moved. */
    ready: () => waitFor(() => expect(isOff(move())).toBe(false)),
    /** The cells of a row, "Now" and "After the move". */
    row: async (name: string) =>
      within(await dialog.findByRole('row', { name: new RegExp(`^${name}`) }))
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    says: () => dialog.getAllByRole('listitem').map((item) => item.textContent),
  };
}

const ANNA = '00000000-0000-4000-8000-00000000000a';
const BORIS = '00000000-0000-4000-8000-00000000000b';

type Policy = ArtifactAccess['folder']['policy'];
const some = (groups: string[], users: string[] = []) => ({
  kind: 'groups' as const,
  groups,
  users,
});

/** Who sees the artifact in a folder with this name. */
const access = (name: string, policy: Partial<Policy> = {}, rest: Partial<ArtifactAccess> = {}) =>
  artifactAccess({
    folder: {
      slug: name.toLowerCase(),
      name,
      status: 'active',
      ownPolicy: true,
      policy: {
        visibility: { kind: 'all' },
        publishers: { kind: 'all' },
        review: 'none',
        ...policy,
      },
    },
    people: [
      { id: ANNA, name: 'Anna' },
      { id: BORIS, name: 'Boris' },
    ],
    ...rest,
  });

/** Both answers of an administrator's preview; `fail` makes the one about the target fail. */
function preview(now: ArtifactAccess, after: ArtifactAccess) {
  const state = { fail: false };
  server.use(
    http.get('/api/artifacts/skill/deploy-docker/access', ({ request }) => {
      const to = new URL(request.url).searchParams.get('folder');
      if (to !== null && state.fail) return errorResponse(500, 'internal');
      return HttpResponse.json(to === null ? now : after);
    }),
  );
  return state;
}

it('the question keeps its words when the answer comes before it has closed', async () => {
  signIn();
  let status: ArtifactView['status'] = 'active';
  setup(artifactView());
  server.use(
    http.get('/api/artifacts/skill/deploy-docker', () =>
      HttpResponse.json(artifactView({ status })),
    ),
    http.post('/api/artifacts/skill/deploy-docker/archive', () => {
      status = 'archived';
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const { user } = open();
  await user.click(await screen.findByRole('button', { name: 'Archive' }));
  const dialog = await screen.findByRole('alertdialog');
  const titles = new Set<string>();
  const watch = new MutationObserver(() =>
    titles.add(dialog.querySelector('h2')?.textContent ?? ''),
  );
  watch.observe(dialog, { subtree: true, childList: true, characterData: true });
  await user.click(within(dialog).getByRole('button', { name: 'Archive' }));
  // One button for both: it has the focus back.
  const restore = await screen.findByRole('button', { name: 'Restore' });
  await waitFor(() => expect(document.activeElement).toBe(restore));
  watch.disconnect();
  expect([...titles].filter((title) => title.startsWith('Restore'))).toEqual([]);
});

/** Answers of these addresses fail while `state.fail`, and wait while `state.wait` is there. */
function refresh(folders: () => FolderView[], view: () => ArtifactView = () => artifactView()) {
  const state: { fail: 'folders' | 'artifact' | null; wait: Promise<void> | null } = {
    fail: null,
    wait: null,
  };
  server.use(
    http.get('/api/folders', async () => {
      await state.wait;
      return state.fail === 'folders'
        ? errorResponse(500, 'internal')
        : HttpResponse.json(folders());
    }),
    http.get('/api/artifacts/skill/deploy-docker', () =>
      state.fail === 'artifact' ? errorResponse(500, 'internal') : HttpResponse.json(view()),
    ),
  );
  return state;
}

/** Holds answers back until `go`. */
function hold() {
  let go!: () => void;
  const wait = new Promise<void>((resolve) => {
    go = resolve;
  });
  return { wait, go };
}

/** The person comes back to the tab: everything is asked again. */
const back = () => document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));

describe('MoveDialog', () => {
  const restricted = folderView({ audience: 'restricted' });
  const everyone = folderView({ ...docs, audience: 'everyone' });
  const closed = folderView({ ...docs, audience: 'restricted' });
  const reviewed = folderView({ ...docs, review: 'required', canReview: true });
  /** The artifact at 7, General at 3, Docs at 5. */
  const at = (more: Partial<FolderView> = {}) => {
    const folders = [
      { ...restricted, revision: 3 },
      { ...closed, revision: 5, ...more },
    ];
    return { view: artifactView({ revision: 7 }), folders };
  };

  const legal = folderView({ slug: 'legal', name: 'Legal', review: 'required' });
  const waiting = {
    hasPending: true,
    pending: versionView({ id: 'p', number: null, state: 'pending', authorId: 'u9' }),
  };
  const draft = { version: null, current: null, entry: null };
  const CONFIRM = 'I understand that everyone will see this skill';
  const FOLLOWERS =
    'Agents of people who follow General stop getting it from there, agents of those who follow Docs start.';
  const COPIES = 'Copies that people installed stay.';

  it('opens without a folder, and does not move before one is chosen', async () => {
    signIn();
    const posts = setup(artifactView(), [folderView(), folderView(docs)]);
    const { user, dialog, move, choose, off, ready } = await openMove();
    expect((await dialog.findByRole('combobox')).textContent).toContain('Choose a folder…');
    expect(off()).toBe(true);
    expect(dialog.queryByRole('table')).toBeNull();
    await choose('Docs');
    await ready();
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('Cancel closes it, and the next opening begins anew', async () => {
    signIn();
    const posts = setup(artifactView(), [folderView(), folderView(docs)]);
    const { user, dialog, choose } = await openMove();
    await choose('Docs');
    await user.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Move' }));
    expect(
      (await screen.findByRole('combobox', { name: 'From General to' })).textContent,
    ).toContain('Choose a folder…');
    expect(posts).toEqual([]);
  });

  it('keeps its words when the answer comes before it has closed', async () => {
    signIn();
    setup(artifactView(), [folderView(), folderView(docs)]);
    let moved = false;
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () =>
        HttpResponse.json(artifactView(moved ? { folder: docs } : {})),
      ),
      http.post('/api/artifacts/skill/deploy-docker/move', () => {
        moved = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user, choose, move, ready } = await openMove();
    await choose('Docs');
    const dialog = screen.getByRole('dialog');
    const seen = new Set<string>();
    const watch = new MutationObserver(() => seen.add(dialog.textContent ?? ''));
    watch.observe(dialog, { subtree: true, childList: true, characterData: true });
    await ready();
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    watch.disconnect();
    expect([...seen].filter((text) => !text.includes('From General to'))).toEqual([]);
  });

  it('a move from a restricted folder to an open one waits for its own confirmation', async () => {
    signIn();
    const posts = setup(artifactView(), [restricted, everyone]);
    const { user, dialog, choose, move, row, off, ready } = await openMove();
    await choose(/^Docs/);
    expect(dialog.getByText('Everyone will see it')).toBeTruthy();
    expect(
      dialog.getByText(
        'Now only some groups and people see this skill. Docs is open to everyone who can sign in.',
      ),
    ).toBeTruthy();
    expect(await row('Seen by')).toEqual(['Some groups and people', 'Everyone who can sign in']);
    expect(off()).toBe(true);
    await user.click(move());
    expect(posts).toEqual([]);
    await user.click(dialog.getByRole('checkbox', { name: CONFIRM }));
    await ready();
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('the confirmation is asked again for another folder, also on the way back', async () => {
    signIn();
    setup(artifactView(), [
      restricted,
      everyone,
      folderView({ slug: 'public', name: 'Public', audience: 'everyone' }),
    ]);
    const { user, dialog, choose, off, ready } = await openMove();
    const confirmFor = async (name: RegExp) => {
      await choose(name);
      expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
      expect(off()).toBe(true);
      await user.click(dialog.getByRole('checkbox'));
      await ready();
    };
    await confirmFor(/^Docs/);
    await confirmFor(/^Public/);
    await confirmFor(/^Docs/);
  });

  it('a source the server says nothing about counts as restricted, and nothing is said of it', async () => {
    signIn();
    setup(artifactView(), [folderView(), everyone]);
    const { dialog, choose, off } = await openMove();
    await choose(/^Docs/);
    expect(dialog.getByRole('checkbox')).toBeTruthy();
    expect(off()).toBe(true);
    expect(dialog.getByText('Docs is open to everyone who can sign in.')).toBeTruthy();
    expect(dialog.queryByRole('row', { name: /^Seen by/ })).toBeNull();
    expect(dialog.queryByText(/only some groups/)).toBeNull();
  });

  it('a publisher moving between restricted folders is told the audience may differ, without names', async () => {
    signIn();
    let asked = false;
    setup(artifactView(), [restricted, closed]);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', () => {
        asked = true;
        return errorResponse(403, 'forbidden', 'admin only');
      }),
    );
    const { dialog, choose, row, says, ready } = await openMove();
    await choose(/^Docs/);
    expect(says()).toEqual([
      'Both folders are open only to some, not necessarily the same ones. An administrator can tell who sees them.',
      FOLLOWERS,
      'If a version waits for review, it moves too.',
      COPIES,
    ]);
    // The same words of two folders do not mean the same people.
    expect(await row('Seen by')).toEqual(['Some groups and people', 'Some groups and people']);
    // Nor is the second one told apart: that would say that it changes.
    const after = within(dialog.getByRole('row', { name: /^Seen by/ })).getAllByRole('cell')[1]!;
    expect(after.querySelector('.font-medium')).toBeNull();
    expect(await row('Changes approved by')).toEqual(['Nobody, they go live at once', 'The same']);
    expect(dialog.queryByRole('row', { name: /^Published by/ })).toBeNull();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    await ready();
    expect(asked).toBe(false);
  });

  it('a subagent has no followers', async () => {
    signIn();
    const view = artifactView({ kind: 'subagent' });
    setup(view, [folderView(), folderView(docs)]);
    server.use(http.get('/api/artifacts/subagent/deploy-docker', () => HttpResponse.json(view)));
    const { user } = renderWithApp(routes, { route: '/subagents/deploy-docker' });
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    await user.click(await screen.findByRole('combobox', { name: 'From General to' }));
    await user.click(await screen.findByRole('option', { name: 'Docs' }));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'If a version waits for review, it moves too.',
      'Copies already on computers stay.',
    ]);
  });

  it('an administrator sees who loses it, who gets it, and whom the gift does not reach', async () => {
    signIn('admin');
    const posts = setup(artifactView(), [restricted, closed]);
    preview(
      access('General', { visibility: some(['dev', 'ops'], [ANNA]), publishers: some(['dev']) }),
      access(
        'Docs',
        {
          visibility: some(['qa', 'dev'], [BORIS]),
          publishers: some(['dev']),
          review: 'required',
          reviewers: some([], [BORIS]),
        },
        {
          baseline: {
            mode: 'required',
            access: some(['ops']),
            unreached: { everyone: false, groups: ['ops'], people: [] },
          },
        },
      ),
    );
    const { user, dialog, choose, move, row, says, ready } = await openMove();
    await choose(/^Docs/);
    expect(await row('Seen by')).toEqual(['Groups dev, opsAnna', 'Groups qa, devBoris']);
    expect(await row('Published by')).toEqual(['Group dev', 'The same']);
    expect(await row('Changes approved by')).toEqual(['Nobody, they go live at once', 'Boris']);
    expect(says()).toEqual([
      'Members of the group ops stop seeing it, unless they see Docs for another reason.',
      'Anna stops seeing it, unless they see Docs for another reason.',
      'Members of the group qa start seeing it, if they did not before.',
      'Boris starts seeing it, if they did not before.',
      FOLLOWERS,
      COPIES,
    ]);
    expect(dialog.getByText(/^The folder Docs is not visible to the group ops/)).toBeTruthy();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    await ready();
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('an administrator reads that everyone outside stops seeing it', async () => {
    signIn('admin');
    setup(artifactView(), [folderView({ audience: 'everyone' }), closed]);
    preview(access('General'), access('Docs', { visibility: some(['dev']) }));
    const { choose, row, says } = await openMove();
    await choose(/^Docs/);
    expect(await row('Seen by')).toEqual(['Everyone who can sign in', 'Group dev']);
    // Not the same people: they are those who see each folder.
    expect(await row('Published by')).toEqual([
      'Everyone who sees General',
      'Everyone who sees Docs',
    ]);
    expect(says()[0]).toBe(
      'Everyone outside these groups and people stops seeing it, except administrators.',
    );
  });

  it('what opens to everyone is told an administrator by the answers about access', async () => {
    signIn('admin');
    // The list of folders is older.
    setup(artifactView(), [restricted, closed]);
    preview(access('General', { visibility: some(['dev']) }), access('Docs'));
    const { user, dialog, choose, ready } = await openMove();
    await choose(/^Docs/);
    await user.click(await dialog.findByRole('checkbox', { name: CONFIRM }));
    await ready();
  });

  it('of what is not published nobody is said to see it', async () => {
    signIn('admin');
    setup(artifactView({ ...draft, ...waiting }), [restricted, everyone]);
    preview(
      access('General', { visibility: some(['dev']) }, { published: false }),
      access('Docs', {}, { published: false }),
    );
    const { user, dialog, choose, row, says, ready } = await openMove();
    await choose(/^Docs/);
    expect(await row('Seen by, once published')).toEqual(['Group dev', 'Everyone who can sign in']);
    expect(says()).toEqual([
      'Nothing is published yet: only its authors, the reviewers and administrators know about it.',
      'The version that waits for review goes with it, and only an administrator can approve it there.',
    ]);
    expect(dialog.getByText('Everyone will see it once it is published')).toBeTruthy();
    expect(dialog.queryByText(/Now only some groups/)).toBeNull();
    await user.click(dialog.getByRole('checkbox', { name: `${CONFIRM} once it is published` }));
    await ready();
  });

  describe('a version that waits for review', () => {
    const DECIDED =
      'The version that waits for review goes with it, and the reviewers of Docs decide on it.';
    const ADMIN_ONLY =
      'The version that waits for review goes with it, and only an administrator can approve it there.';
    const MAYBE = 'If a version waits for review, it moves too.';
    it.each([
      ['is decided by the reviewers there', waiting, folderView(), reviewed, DECIDED],
      [
        'is for an administrator where nothing is reviewed',
        waiting,
        folderView(),
        folderView(docs),
        ADMIN_ONLY,
      ],
      ['may be there when one would not be told', {}, folderView(), reviewed, MAYBE],
      ['is not there for who would be told', {}, folderView({ canReview: true }), reviewed, null],
    ])('%s', async (_, view, from, to, expected) => {
      signIn('member', 'u2');
      setup(artifactView(view), [from, to]);
      const { choose, says } = await openMove();
      await choose('Docs');
      expect(says().filter((text) => text?.includes('waits for review'))).toEqual(
        expected === null ? [] : [expected],
      );
    });
  });

  it('without what the move changes it cannot be moved, until that has come', async () => {
    signIn('admin');
    setup(artifactView(), [restricted, everyone]);
    const state = preview(access('General', { visibility: some(['dev']) }), access('Docs'));
    state.fail = true;
    const { user, dialog, picker, choose, off, ready } = await openMove();
    await choose(/^Docs/);
    expect(
      await dialog.findByText(
        'What the move changes could not be loaded, so it cannot be moved now',
      ),
    ).toBeTruthy();
    expect(off()).toBe(true);
    expect(dialog.queryByRole('table')).toBeNull();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    state.fail = false;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    await user.click(await dialog.findByRole('checkbox'));
    expect(dialog.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);
    expect(picker().textContent).toContain('Docs');
    await ready();
  });

  it('an answer that can no longer be confirmed stays and does not let it be moved', async () => {
    signIn('admin');
    setup(artifactView(), [folderView(), folderView(docs)]);
    const state = preview(access('General', { review: 'required' }), access('Docs'));
    const { user, dialog, choose, row, off, ready } = await openMove();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Administrators only',
      'Nobody, they go live at once',
    ]);
    await ready();
    state.fail = true;
    back();
    expect(
      await dialog.findByText(
        'What the move changes may be out of date, so it cannot be moved now',
      ),
    ).toBeTruthy();
    expect(await row('Changes approved by')).toEqual([
      'Administrators only',
      'At the last check: nobody',
    ]);
    expect(off()).toBe(true);
    state.fail = false;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    await ready();
    expect(dialog.queryByText(/out of date/)).toBeNull();
  });

  it('a refusal to say what the move changes is shown as the server sent it', async () => {
    signIn('admin');
    setup(artifactView(), [restricted, everyone]);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', () =>
        errorResponse(404, 'not_found', 'folder "docs" not found'),
      ),
    );
    const { dialog, choose, off } = await openMove();
    await choose(/^Docs/);
    expect(await dialog.findByText('folder "docs" not found')).toBeTruthy();
    expect(off()).toBe(true);
  });

  it('an answer from before the window was opened does not do', async () => {
    signIn('admin');
    setup(artifactView(), [folderView(), folderView(docs)]);
    const state = preview(access('General'), access('Docs'));
    const { user, dialog, choose, ready } = await openMove();
    await choose('Docs');
    await ready();
    await user.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    state.fail = true;
    await user.click(screen.getByRole('button', { name: 'Move' }));
    await user.click(await screen.findByRole('combobox', { name: 'From General to' }));
    await user.click(await screen.findByRole('option', { name: 'Docs' }));
    const again = within(screen.getByRole('dialog'));
    expect(again.queryByRole('table')).toBeNull();
    expect(await again.findByText(/^What the move changes could not be loaded/)).toBeTruthy();
    expect(again.queryByRole('table')).toBeNull();
    expect(isOff(again.getByRole('button', { name: 'Move' }))).toBe(true);
  });

  it.each([
    ['folders', 'The folders could not be loaded, so it cannot be moved now'],
    ['artifact', 'This skill could not be loaded again, so it cannot be moved now'],
  ] as const)('without the latest %s nothing is offered or denied', async (what, title) => {
    signIn();
    setup(artifactView());
    const state = refresh(() => [folderView(), folderView(docs), legal]);
    open();
    const button = await screen.findByRole('button', { name: 'Move' });
    state.fail = what;
    const user = userEvent.setup();
    await user.click(button);
    const dialog = within(await screen.findByRole('dialog'));
    expect(await dialog.findByText(title)).toBeTruthy();
    expect(dialog.queryByRole('combobox')).toBeNull();
    expect(dialog.queryByText(/no other folder|Not offered/)).toBeNull();
    expect(isOff(dialog.getByRole('button', { name: 'Move' }))).toBe(true);
    state.fail = null;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    expect(await dialog.findByText(/^Not offered: Legal/)).toBeTruthy();
    expect(dialog.getByRole('combobox')).toBeTruthy();
    expect(dialog.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it.each(['folders', 'artifact'] as const)(
    'a refresh of the %s that fails keeps the choice and denies nothing',
    async (what) => {
      signIn();
      setup(artifactView());
      const state = refresh(() => [folderView(), folderView(docs), legal]);
      const { user, dialog, picker, choose, off, ready } = await openMove();
      await choose('Docs');
      await ready();
      expect(dialog.getByText(/^Not offered/)).toBeTruthy();
      state.fail = what;
      back();
      expect(await dialog.findByText(/so it cannot be moved now$/)).toBeTruthy();
      expect(dialog.getByText('At the last check: nobody')).toBeTruthy();
      expect(dialog.queryByText(/^Not offered/)).toBeNull();
      expect(picker().textContent).toContain('Docs');
      expect(off()).toBe(true);
      state.fail = null;
      await user.click(dialog.getByRole('button', { name: 'Try again' }));
      await ready();
      expect(dialog.getByText(/^Not offered/)).toBeTruthy();
    },
  );

  it('a list from before the window was opened offers nothing', async () => {
    signIn();
    const posts = setup(artifactView());
    let source = folderView({ audience: 'everyone' });
    const state = refresh(() => [source, everyone]);
    open();
    const button = await screen.findByRole('button', { name: 'Move' });
    // Somebody restricts the folder meanwhile, and the answer that says so is slow.
    source = restricted;
    const { wait, go } = hold();
    state.wait = wait;
    const user = userEvent.setup();
    await user.click(button);
    const dialog = within(await screen.findByRole('dialog'));
    expect(await dialog.findByText('Loading…')).toBeTruthy();
    expect(dialog.queryByRole('combobox')).toBeNull();
    expect(isOff(dialog.getByRole('button', { name: 'Move' }))).toBe(true);
    go();
    await user.click(await dialog.findByRole('combobox'));
    await user.click(await screen.findByRole('option', { name: /^Docs/ }));
    expect(dialog.getByRole('checkbox', { name: CONFIRM })).toBeTruthy();
    expect(isOff(dialog.getByRole('button', { name: 'Move' }))).toBe(true);
    expect(posts).toEqual([]);
  });

  it('an artifact that was moved meanwhile is moved from where it is', async () => {
    signIn();
    const ops = { slug: 'ops', name: 'Ops' };
    let view = artifactView();
    setup(view);
    refresh(
      () => [
        folderView({ audience: 'everyone' }),
        everyone,
        folderView({ ...ops, audience: 'restricted' }),
      ],
      () => view,
    );
    open();
    const button = await screen.findByRole('button', { name: 'Move' });
    view = artifactView({ folder: ops });
    const user = userEvent.setup();
    await user.click(button);
    await user.click(await screen.findByRole('combobox', { name: 'From Ops to' }));
    await user.click(await screen.findByRole('option', { name: /^Docs/ }));
    expect(screen.getByRole('checkbox', { name: CONFIRM })).toBeTruthy();
  });

  it('while it is asked again it cannot be moved, and the focus and the tick stay', async () => {
    signIn();
    setup(artifactView());
    let source = restricted;
    const state = refresh(() => [source, everyone]);
    const { user, dialog, choose, move, off, ready } = await openMove();
    await choose(/^Docs/);
    await user.click(dialog.getByRole('checkbox'));
    await ready();
    const ticked = () => dialog.getByRole('checkbox').getAttribute('aria-checked');
    const again = async () => {
      const { wait, go } = hold();
      state.wait = wait;
      back();
      await waitFor(() => expect(off()).toBe(true));
      return go;
    };
    move().focus();
    let go = await again();
    expect(document.activeElement).toBe(move());
    expect(ticked()).toBe('true');
    go();
    await ready();
    expect(document.activeElement).toBe(move());
    expect(ticked()).toBe('true');

    // Opened to everyone and closed again: that is another question.
    dialog.getByRole('checkbox').focus();
    source = folderView({ audience: 'everyone' });
    go = await again();
    go();
    await waitFor(() => expect(dialog.queryByRole('checkbox')).toBeNull());
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);
    await ready();
    source = restricted;
    go = await again();
    go();
    await waitFor(() => expect(ticked()).toBe('false'));
    expect(off()).toBe(true);
  });

  it('what was agreed to of a draft is asked again when it has been published meanwhile', async () => {
    signIn();
    let view = artifactView(draft);
    setup(view);
    refresh(
      () => [restricted, everyone],
      () => view,
    );
    const { user, dialog, choose, off, ready } = await openMove();
    await choose(/^Docs/);
    await user.click(dialog.getByRole('checkbox', { name: `${CONFIRM} once it is published` }));
    await ready();
    view = artifactView();
    back();
    const tick = await dialog.findByRole('checkbox', { name: CONFIRM });
    expect(tick.getAttribute('aria-checked')).toBe('false');
    expect(off()).toBe(true);
  });

  it.each<[string, ArtifactView, string]>([
    ['archived', artifactView({ status: 'archived' }), 'Restore'],
    ['moved out of reach', artifactView({ folder: { slug: 'legal', name: 'Legal' } }), ''],
  ])('the window goes with what was %s meanwhile, and the page has the focus', async (...row) => {
    const [, changed, button] = row;
    signIn();
    let view = artifactView();
    setup(view);
    refresh(
      () => [folderView(), folderView({ slug: 'legal', name: 'Legal', canPublish: false })],
      () => view,
    );
    const { user } = open();
    const trigger = await screen.findByRole('button', { name: 'Move' });
    view = changed;
    await user.click(trigger);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Move' })).toBeNull());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    if (button) expect(screen.getByRole('button', { name: button })).toBeTruthy();
    const heading = screen.getByRole('heading', { level: 1, name: /^deploy-docker/ });
    await waitFor(() => expect(document.activeElement?.contains(heading)).toBe(true));
    expect(document.activeElement).not.toBe(document.body);
  });

  it('an administrator back at an earlier folder waits for its new answer', async () => {
    signIn('admin');
    const posts = setup(artifactView(), [
      restricted,
      closed,
      folderView({ slug: 'public', name: 'Public', audience: 'restricted' }),
    ]);
    let target = access('Docs', { visibility: some(['dev']) });
    let wait: Promise<void> | null = null;
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', async ({ request }) => {
        const to = new URL(request.url).searchParams.get('folder');
        if (to === 'docs') await wait;
        return HttpResponse.json(
          to === 'docs' ? target : access('General', { visibility: some(['dev']) }),
        );
      }),
    );
    const { user, dialog, choose, move, off, ready } = await openMove();
    await choose(/^Docs/);
    await ready();
    await choose(/^Public/);
    await ready();
    target = access('Docs');
    const held = hold();
    wait = held.wait;
    await choose(/^Docs/);
    expect(off()).toBe(true);
    await user.click(move());
    expect(posts).toEqual([]);
    held.go();
    expect(await dialog.findByRole('checkbox', { name: CONFIRM })).toBeTruthy();
    expect(off()).toBe(true);
  });

  describe('what the move changes is asked again before it is made', () => {
    const CHANGED = 'What the move changes is not the same any more. Look at it before you go on.';
    const inGroups = access('General', { visibility: some(['dev']) });

    const SEEN = { artifact: 7, from: 3, to: 5 };

    it.each(['member', 'admin'] as const)(
      'the revisions of what a %s read go with the move',
      async (role) => {
        signIn(role);
        const { view, folders } = at();
        const posts = setup(view, folders);
        preview(inGroups, access('Docs', { visibility: some(['qa']) }));
        const { user, choose, move, ready } = await openMove();
        await choose(/^Docs/);
        await ready();
        await user.click(move());
        expect(await screen.findByText('Moved to Docs')).toBeTruthy();
        expect(posts).toEqual([{ path: 'move', body: { folder: 'docs', seen: SEEN } }]);
      },
    );

    it('unless one of them is not known: then none does', async () => {
      signIn();
      const { view, folders } = at({ revision: undefined });
      const posts = setup(view, folders);
      const { user, choose, move, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      await user.click(move());
      expect(await screen.findByText('Moved to Docs')).toBeTruthy();
      expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
    });

    it('who sees it is asked after the revisions: a folder opened in between has an older one', async () => {
      signIn('admin');
      const { view, folders } = at();
      const posts = setup(view, folders);
      preview(inGroups, access('Docs', { visibility: some(['qa']) }));
      const asked: string[] = [];
      const { user, choose, move, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      const note = ({ request }: { request: Request }) => {
        asked.push(new URL(request.url).pathname);
      };
      server.events.on('request:start', note);
      onTestFinished(() => {
        server.events.removeListener('request:start', note);
      });
      server.use(
        http.get('/api/folders', () => {
          asked.push('the folders are answered');
          return HttpResponse.json(folders);
        }),
      );
      await user.click(move());
      expect(await screen.findByText('Moved to Docs')).toBeTruthy();
      const first = asked.findIndex((path) => path.endsWith('/access'));
      expect(first).toBeGreaterThan(asked.indexOf('the folders are answered'));
      expect(asked.indexOf('the folders are answered')).toBeGreaterThan(-1);
      expect(posts).toHaveLength(1);
    });

    it.each<[string, Partial<FolderView>, Partial<FolderView>, string]>([
      ['opened to everyone', { audience: 'restricted' }, { audience: 'everyone' }, CHANGED],
      [
        'given another description',
        { audience: 'everyone' },
        { audience: 'everyone', description: 'Other' },
        'It or one of the two folders has just changed. Look at this before you go on.',
      ],
    ])(
      'a folder that is %s at that very moment does not get it, and the tick goes',
      async (_, was, is, says) => {
        signIn();
        const before = at(was);
        const after = at({ ...is, revision: 6 });
        setup(before.view);
        const bodies: unknown[] = [];
        refresh(
          () => (bodies.length > 0 ? after : before).folders,
          () => before.view,
        );
        server.use(
          http.post('/api/artifacts/skill/deploy-docker/move', async ({ request }) => {
            bodies.push(await request.json());
            return bodies.length > 1
              ? new HttpResponse(null, { status: 204 })
              : errorResponse(409, 'version_conflict', 'folder "docs" was changed meanwhile');
          }),
        );
        const { user, dialog, picker, choose, move, off, ready } = await openMove();
        await choose(/^Docs/);
        if (was.audience === 'everyone') {
          await user.click(await dialog.findByRole('checkbox', { name: CONFIRM }));
        }
        await ready();
        await user.click(move());
        expect(await dialog.findByText(says)).toBeTruthy();
        expect(dialog.getByText('Not moved')).toBeTruthy();
        expect(dialog.queryByText('Error')).toBeNull();
        expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
        expect(off()).toBe(true);
        expect(picker().textContent).toContain('Docs');
        await user.click(dialog.getByRole('checkbox', { name: CONFIRM }));
        await ready();
        await user.click(move());
        expect(await screen.findByText('Moved to Docs')).toBeTruthy();
        expect(bodies).toEqual([
          { folder: 'docs', seen: SEEN },
          { folder: 'docs', seen: { ...SEEN, to: 6 } },
        ]);
      },
    );

    const OUTDATED =
      'It or one of the two folders has just changed. Look at this before you go on.';

    it.each<[string, ArtifactView, FolderView[]]>([
      ['the skill', artifactView({ revision: 8, name: 'Other' }), at().folders],
      [
        'the folder it is in',
        at().view,
        [{ ...restricted, name: 'Other', revision: 4 }, at().folders[1]!],
      ],
      ['the folder it goes to', at().view, at({ name: 'Other', revision: 6 }).folders],
    ])('what was not on the screen is not vouched for: another name of %s', async (...row) => {
      const [, laterView, laterFolders] = row;
      signIn();
      let now: { view: ArtifactView; folders: FolderView[] } = at();
      const posts = setup(now.view);
      refresh(
        () => now.folders,
        () => now.view,
      );
      const { user, dialog, choose, move, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      now = { view: laterView, folders: laterFolders };
      await user.click(move());
      expect(await dialog.findByText(OUTDATED)).toBeTruthy();
      expect(posts).toEqual([]);
      await ready();
      await user.click(move());
      expect(await screen.findByText(/^Moved to/)).toBeTruthy();
      expect(posts).toHaveLength(1);
    });

    describe('a folder archived between the check and the move', () => {
      const text = 'folder "docs" is archived';
      /** The server has `after` from the refused move on. */
      async function refused(after: { view: ArtifactView; folders: FolderView[] }) {
        signIn();
        const before = at({ audience: 'everyone' });
        setup(before.view);
        let sent = false;
        refresh(
          () => (sent ? after : before).folders,
          () => (sent ? after : before).view,
        );
        server.use(
          http.post('/api/artifacts/skill/deploy-docker/move', () => {
            sent = true;
            return errorResponse(409, 'archived', text);
          }),
        );
        const window = await openMove();
        await window.choose(/^Docs/);
        await window.user.click(await window.dialog.findByRole('checkbox', { name: CONFIRM }));
        await window.ready();
        await window.user.click(window.move());
        return window;
      }

      it('the one it goes to is not offered any more', async () => {
        const { dialog } = await refused(at({ status: 'archived', revision: 6 }));
        expect(await dialog.findByText(/^Docs is not offered any more/)).toBeTruthy();
        expect(dialog.getByText('Not moved')).toBeTruthy();
        expect(dialog.queryByText('Error')).toBeNull();
        expect(dialog.queryByRole('checkbox')).toBeNull();
      });

      it('the one it is in: the window goes, and the page says it', async () => {
        await refused({
          view: artifactView({ status: 'archived', revision: 8 }),
          folders: [{ ...restricted, status: 'archived', revision: 4 }, at().folders[1]!],
        });
        expect(await screen.findByText(/^The folder General is archived/)).toBeTruthy();
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      });

      it('what the server says is shown when nothing else has changed, and the tick goes', async () => {
        const { dialog, off } = await refused(at({ audience: 'everyone' }));
        expect(await dialog.findByText(text)).toBeTruthy();
        expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
        expect(off()).toBe(true);
      });
    });

    it('a folder that was opened to everyone meanwhile asks for the tick', async () => {
      signIn();
      const posts = setup(artifactView());
      let target = closed;
      refresh(() => [restricted, target]);
      const { user, dialog, choose, move, off, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      expect(dialog.queryByRole('checkbox')).toBeNull();
      target = everyone;
      await user.click(move());
      expect(await dialog.findByText(CHANGED)).toBeTruthy();
      expect(dialog.getByText('Not moved')).toBeTruthy();
      expect(dialog.queryByText('Error')).toBeNull();
      expect(posts).toEqual([]);
      expect(off()).toBe(true);
      await user.click(dialog.getByRole('checkbox', { name: CONFIRM }));
      expect(dialog.queryByText(CHANGED)).toBeNull();
      await ready();
      await user.click(move());
      expect(await screen.findByText('Moved to Docs')).toBeTruthy();
      expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
    });

    it.each<[string, () => ArtifactAccess, () => ArtifactAccess]>([
      ['who sees the new folder', () => inGroups, () => access('Docs')],
      [
        'who sees the folder it is in',
        () => access('General', { visibility: some(['dev', 'ops']) }),
        () => access('Docs', { visibility: some(['qa']) }),
      ],
      [
        'the review',
        () => inGroups,
        () => access('Docs', { visibility: some(['qa']), review: 'required' }),
      ],
      [
        'whether it is published',
        () => ({ ...inGroups, published: false }),
        () => access('Docs', { visibility: some(['qa']) }, { published: false }),
      ],
    ])('an administrator is told when it is %s', async (_, now, after) => {
      signIn('admin');
      const posts = setup(artifactView(), [restricted, closed]);
      preview(inGroups, access('Docs', { visibility: some(['qa']) }));
      const { user, dialog, choose, move, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      preview(now(), after());
      await user.click(move());
      expect(await dialog.findByText(CHANGED)).toBeTruthy();
      expect(posts).toEqual([]);
    });

    it('a tick for what has changed is taken away', async () => {
      signIn('admin');
      const posts = setup(artifactView(), [restricted, everyone]);
      preview(inGroups, access('Docs'));
      const { user, dialog, choose, move, off, ready } = await openMove();
      await choose(/^Docs/);
      await user.click(await dialog.findByRole('checkbox', { name: CONFIRM }));
      await ready();
      preview(inGroups, access('Docs', { review: 'required' }));
      await user.click(move());
      expect(await dialog.findByText(CHANGED)).toBeTruthy();
      expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
      expect(off()).toBe(true);
      expect(posts).toEqual([]);
    });

    it('it is not moved when that does not load', async () => {
      signIn('admin');
      const posts = setup(artifactView(), [restricted, closed]);
      const state = preview(inGroups, access('Docs', { visibility: some(['qa']) }));
      const { user, dialog, choose, move, off, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      state.fail = true;
      await user.click(move());
      expect(
        await dialog.findByText('What the move changes could not be loaded again.'),
      ).toBeTruthy();
      expect(dialog.getByText('Not moved')).toBeTruthy();
      expect(off()).toBe(true);
      expect(posts).toEqual([]);
    });

    /** Both answers with several names in every list, each list through `turn`. */
    const answers = (turn: <T>(of: T[]) => T[]) => {
      const all = (names: string[], users: string[]) => some(turn(names), turn(users));
      const policy = {
        visibility: all(['qa', 'ops'], [ANNA, BORIS]),
        publishers: all(['qa', 'ops'], []),
        review: 'required' as const,
        reviewers: all(['leads', 'qa'], []),
      };
      const unreached = {
        everyone: false,
        groups: turn(['dev', 'web']),
        people: turn([
          { id: ANNA, name: 'Anna' },
          { id: BORIS, name: 'Boris' },
        ]),
      };
      const baseline = { mode: 'default' as const, access: some(['dev', 'web']), unreached };
      preview(access('General', policy), access('Docs', policy, { baseline }));
    };

    it('the same groups and people in another order are no change', async () => {
      signIn('admin');
      const posts = setup(artifactView(), [restricted, closed]);
      answers((of) => of);
      const { user, choose, move, ready } = await openMove();
      await choose(/^Docs/);
      await ready();
      answers((of) => of.toReversed());
      await user.click(move());
      expect(await screen.findByText('Moved to Docs')).toBeTruthy();
      expect(posts).toHaveLength(1);
    });

    it.each([
      [
        [folderView({ slug: 'apps', name: 'Apps' })],
        'Docs is not offered any more. Choose another.',
      ],
      [[], 'Docs is not offered any more.'],
    ])('a folder that has gone meanwhile is not to be looked at', async (others, says) => {
      signIn();
      const posts = setup(artifactView());
      let offered = [folderView(docs)];
      refresh(() => [folderView(), ...offered, ...others]);
      const { user, dialog, choose, move, ready } = await openMove();
      await choose('Docs');
      await ready();
      offered = [];
      await user.click(move());
      expect(await dialog.findByText(says)).toBeTruthy();
      expect(dialog.getByText('Not moved')).toBeTruthy();
      expect(dialog.queryByText(CHANGED)).toBeNull();
      expect(posts).toEqual([]);
    });

    it('somebody else has moved it to the chosen folder: there is nothing left to confirm', async () => {
      signIn();
      const hidden = { slug: 'docs', name: 'Do\u202Ecs' };
      let view = artifactView();
      const posts = setup(view);
      refresh(
        () => [folderView({ audience: 'restricted' }), folderView({ ...everyone, ...hidden })],
        () => view,
      );
      const { user, dialog, choose, move, ready, off } = await openMove();
      await choose(/^Do/);
      await user.click(await dialog.findByRole('checkbox', { name: CONFIRM }));
      await ready();
      view = artifactView({ folder: hidden });
      await user.click(move());
      await waitFor(() =>
        expect(dialog.getByRole('alert').textContent).toBe('Not movedIt is in DoU+202Ecs already.'),
      );
      expect(dialog.queryByRole('checkbox')).toBeNull();
      expect(off()).toBe(true);
      expect(posts).toEqual([]);
    });

    it('it is not moved when the page was left meanwhile', async () => {
      signIn();
      const posts = setup(artifactView());
      const state = refresh(() => [folderView(), folderView(docs)]);
      const { user, router, choose, move, ready } = await openMove();
      await choose('Docs');
      await ready();
      const { wait, go } = hold();
      state.wait = wait;
      await user.click(move());
      await act(() => router.navigate('/folders'));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      go();
      expect(await screen.findByRole('link', { name: 'Docs' })).toBeTruthy();
      await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
      expect(posts).toEqual([]);
    });

    it('while it is asked the window stays, and what was chosen with it', async () => {
      signIn();
      const posts = setup(artifactView());
      const state = refresh(() => [
        folderView(),
        folderView(docs),
        folderView({ slug: 'apps', name: 'Apps' }),
      ]);
      const { user, dialog, picker, choose, move, ready } = await openMove();
      await choose('Docs');
      await ready();
      const { wait, go } = hold();
      state.wait = wait;
      await user.click(move());
      expect(isOff(dialog.getByRole('button', { name: 'Cancel' }))).toBe(true);
      const moving = dialog.getByRole<HTMLButtonElement>('button', { name: 'Moving…' });
      expect(isOff(moving)).toBe(true);
      expect(document.activeElement).toBe(moving);
      await user.keyboard('{Escape}');
      await choose('Apps');
      expect(picker().textContent).toContain('Docs');
      expect(posts).toEqual([]);
      go();
      expect(await screen.findByText('Moved to Docs')).toBeTruthy();
      expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
    });
  });

  it('lists only other active folders the user can publish into', async () => {
    signIn();
    setup(artifactView(), [
      folderView(),
      folderView(docs),
      folderView({ slug: 'old', name: 'Old', status: 'archived' }),
      folderView({ slug: 'ro', name: 'Read only', canPublish: false }),
    ]);
    const { user, dialog } = await openMove();
    await user.click(await dialog.findByRole('combobox'));
    const options = (await screen.findAllByRole('option')).map((o) => o.textContent);
    expect(options).toEqual(['Docs']);
    expect(dialog.queryByText(/Not offered/)).toBeNull();
  });

  it('with no other folder says so and offers no confirm', async () => {
    signIn();
    setup(artifactView(), [folderView(), legal]);
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(
      await dialog.findByText('There is no other folder you can move this into.'),
    ).toBeTruthy();
    expect(
      dialog.getByText(
        'Not offered: Legal, because its changes are reviewed and you do not review there. An administrator can move it there.',
      ),
    ).toBeTruthy();
    expect(dialog.queryByRole('combobox')).toBeNull();
    expect(dialog.queryByRole('button', { name: 'Move' })).toBeNull();
    await user.click(dialog.getAllByRole('button', { name: 'Close' })[0]!);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('offers a folder with a review to its reviewer', async () => {
    signIn('member', 'u2');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      reviewed,
      legal,
    ]);
    const { dialog, choose, row, ready } = await openMove();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Nobody, they go live at once',
      'A reviewer',
    ]);
    await ready();
    expect(dialog.getByText(/^Not offered: Legal,/)).toBeTruthy();
  });

  it('of two folders that are not offered says either', async () => {
    signIn('member', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      reviewed,
      legal,
    ]);
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(
      await dialog.findByText(/An administrator can move it to either of them\.$/),
    ).toBeTruthy();
  });

  it('says of each folder that is not offered why', async () => {
    signIn('member', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      reviewed,
      legal,
      folderView({ slug: 'hr', name: 'HR', review: 'required' }),
      folderView({ slug: 'apps', name: 'Apps' }),
    ]);
    const { dialog } = await openMove();
    expect(
      await dialog.findByText(
        'Not offered: Docs, because its changes are reviewed and you wrote the current version; HR, because its changes are reviewed and you do not review there; Legal, because its changes are reviewed and you do not review there. An administrator can move it to any of them.',
      ),
    ).toBeTruthy();
  });

  it('an admin may move their own version into a review folder', async () => {
    signIn('admin', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [folderView(), reviewed]);
    preview(access('General'), access('Docs', { review: 'required', reviewers: some(['leads']) }));
    const { dialog, choose, row, ready } = await openMove();
    expect(dialog.queryByText(/Not offered/)).toBeNull();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Nobody, they go live at once',
      'Group leads',
    ]);
    await ready();
  });

  it('a refused move shows the server message, and the choice stays', async () => {
    signIn();
    setup(artifactView(), [folderView(), folderView(docs)]);
    const refusal = 'you may not move artifacts without a review in folder "docs"';
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/move', () =>
        errorResponse(403, 'forbidden', refusal),
      ),
    );
    const { user, dialog, picker, choose, move, ready } = await openMove();
    await choose('Docs');
    await ready();
    await user.click(move());
    expect(await dialog.findByText(refusal)).toBeTruthy();
    expect(picker().textContent).toContain('Docs');
    await ready();
  });

  it('hidden characters of a name are shown', async () => {
    signIn();
    setup(artifactView({ folder: { slug: 'general', name: 'Gen\u200Beral' } }), [
      folderView(),
      folderView({ slug: 'docs', name: 'Do\u202Ecs' }),
    ]);
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const picker = await screen.findByRole('combobox', { name: /^From GenU\+200Beral to$/ });
    await user.click(picker);
    await user.click(await screen.findByRole('option', { name: 'DoU+202Ecs' }));
    expect(picker.textContent).toContain('DoU+202Ecs');
    expect(screen.getByRole('dialog').textContent).not.toMatch(/[\u200B\u202E]/);
  });
});
