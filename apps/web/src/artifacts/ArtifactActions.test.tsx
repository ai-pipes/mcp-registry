import type { ArtifactAccess, ArtifactView, FolderView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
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

async function openMove() {
  const { user } = open();
  await user.click(await screen.findByRole('button', { name: 'Move' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Move deploy-docker' }));
  const picker = () => dialog.getByRole('combobox', { name: 'From General to' });
  return {
    user,
    dialog,
    picker,
    choose: async (option: string | RegExp) => {
      await user.click(picker());
      await user.click(await screen.findByRole('option', { name: option }));
    },
    move: () => dialog.getByRole<HTMLButtonElement>('button', { name: 'Move' }),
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

describe('MoveDialog', () => {
  const restricted = folderView({ audience: 'restricted' });
  const everyone = folderView({ ...docs, audience: 'everyone' });
  const closed = folderView({ ...docs, audience: 'restricted' });
  const reviewed = folderView({ ...docs, review: 'required', canReview: true });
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
    const { user, dialog, picker, move, choose } = await openMove();
    expect(picker().textContent).toContain('Choose a folder…');
    expect(move().disabled).toBe(true);
    expect(dialog.queryByRole('table')).toBeNull();
    await choose('Docs');
    expect(move().disabled).toBe(false);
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
    const { user, choose, move } = await openMove();
    await choose('Docs');
    const dialog = screen.getByRole('dialog');
    const seen = new Set<string>();
    const watch = new MutationObserver(() => seen.add(dialog.textContent ?? ''));
    watch.observe(dialog, { subtree: true, childList: true, characterData: true });
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    watch.disconnect();
    expect([...seen].filter((text) => !text.includes('From General to'))).toEqual([]);
  });

  it('a move from a restricted folder to an open one waits for its own confirmation', async () => {
    signIn();
    const posts = setup(artifactView(), [restricted, everyone]);
    const { user, dialog, choose, move, row } = await openMove();
    await choose(/^Docs/);
    expect(dialog.getByText('Everyone will see it')).toBeTruthy();
    expect(
      dialog.getByText(
        'Now only some groups and people see this skill. Docs is open to everyone who can sign in.',
      ),
    ).toBeTruthy();
    expect(await row('Seen by')).toEqual(['Some groups and people', 'Everyone who can sign in']);
    expect(move().disabled).toBe(true);
    await user.click(move());
    expect(posts).toEqual([]);
    await user.click(dialog.getByRole('checkbox', { name: CONFIRM }));
    expect(move().disabled).toBe(false);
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
    const { user, dialog, choose, move } = await openMove();
    const confirmFor = async (name: RegExp) => {
      await choose(name);
      expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
      expect(move().disabled).toBe(true);
      await user.click(dialog.getByRole('checkbox'));
      expect(move().disabled).toBe(false);
    };
    await confirmFor(/^Docs/);
    await confirmFor(/^Public/);
    await confirmFor(/^Docs/);
  });

  it('a source the server says nothing about counts as restricted, and nothing is said of it', async () => {
    signIn();
    setup(artifactView(), [folderView(), everyone]);
    const { dialog, choose, move } = await openMove();
    await choose(/^Docs/);
    expect(dialog.getByRole('checkbox')).toBeTruthy();
    expect(move().disabled).toBe(true);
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
    const { dialog, choose, move, row, says } = await openMove();
    await choose(/^Docs/);
    expect(says()).toEqual([
      'Both folders are open only to some, not necessarily the same ones. An administrator can tell who sees them.',
      FOLLOWERS,
      'If a version waits for review, it goes with it.',
      COPIES,
    ]);
    // The same words of two folders do not mean the same people.
    expect(await row('Seen by')).toEqual(['Some groups and people', 'Some groups and people']);
    expect(await row('Changes approved by')).toEqual(['Nobody, they go live at once', 'The same']);
    expect(dialog.queryByRole('row', { name: /^Published by/ })).toBeNull();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    expect(move().disabled).toBe(false);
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
      'If a version waits for review, it goes with it.',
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
    const { user, dialog, choose, move, row, says } = await openMove();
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
    expect(dialog.getByText(/“Docs” is not visible to the group ops/)).toBeTruthy();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    await user.click(move());
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('an administrator reads that everyone else stops seeing it', async () => {
    signIn('admin');
    setup(artifactView(), [folderView({ audience: 'everyone' }), closed]);
    preview(access('General'), access('Docs', { visibility: some(['dev']) }));
    const { choose, row, says } = await openMove();
    await choose(/^Docs/);
    expect(await row('Seen by')).toEqual(['Everyone who can sign in', 'Group dev']);
    // Not the same people: they are those who see each folder.
    expect(await row('Published by')).toEqual(['Everyone who sees it', 'Everyone who sees it']);
    expect(says()[0]).toBe('Everyone else but administrators stops seeing it.');
  });

  it('what opens to everyone is told an administrator by the answers about access', async () => {
    signIn('admin');
    // The list of folders is older.
    setup(artifactView(), [restricted, closed]);
    preview(access('General', { visibility: some(['dev']) }), access('Docs'));
    const { user, dialog, choose, move } = await openMove();
    await choose(/^Docs/);
    await user.click(await dialog.findByRole('checkbox', { name: CONFIRM }));
    expect(move().disabled).toBe(false);
  });

  it('of what is not published nobody is said to see it', async () => {
    signIn('admin');
    setup(artifactView({ ...draft, ...waiting }), [restricted, everyone]);
    preview(
      access('General', { visibility: some(['dev']) }, { published: false }),
      access('Docs', {}, { published: false }),
    );
    const { user, dialog, choose, move, row, says } = await openMove();
    await choose(/^Docs/);
    expect(await row('Seen by, once published')).toEqual(['Group dev', 'Everyone who can sign in']);
    expect(says()).toEqual([
      'Nothing is published yet: only its authors, the reviewers and administrators know about it.',
      'The version that waits for review goes with it, and only an administrator can approve it there.',
    ]);
    expect(dialog.getByText('Everyone will see it once it is published')).toBeTruthy();
    expect(dialog.queryByText(/Now only some groups/)).toBeNull();
    await user.click(dialog.getByRole('checkbox', { name: `${CONFIRM} once it is published` }));
    expect(move().disabled).toBe(false);
  });

  describe('a version that waits for review', () => {
    const DECIDED =
      'The version that waits for review goes with it, and the reviewers of Docs decide on it.';
    const ADMIN_ONLY =
      'The version that waits for review goes with it, and only an administrator can approve it there.';
    const MAYBE = 'If a version waits for review, it goes with it.';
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
    const { user, dialog, picker, choose, move } = await openMove();
    await choose(/^Docs/);
    expect(
      await dialog.findByText(
        'What the move changes could not be loaded, so it cannot be moved now',
      ),
    ).toBeTruthy();
    expect(move().disabled).toBe(true);
    expect(dialog.queryByRole('table')).toBeNull();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    state.fail = false;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    await user.click(await dialog.findByRole('checkbox'));
    expect(dialog.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);
    expect(picker().textContent).toContain('Docs');
    expect(move().disabled).toBe(false);
  });

  it('an answer that can no longer be confirmed stays and does not let it be moved', async () => {
    signIn('admin');
    setup(artifactView(), [folderView(), folderView(docs)]);
    const state = preview(access('General', { review: 'required' }), access('Docs'));
    const { user, dialog, choose, move, row } = await openMove();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Administrators only',
      'Nobody, they go live at once',
    ]);
    expect(move().disabled).toBe(false);
    state.fail = true;
    // The person comes back to the tab: everything is asked again.
    document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));
    expect(
      await dialog.findByText(
        'What the move changes may be out of date, so it cannot be moved now',
      ),
    ).toBeTruthy();
    expect(await row('Changes approved by')).toEqual([
      'Administrators only',
      'At the last check: nobody',
    ]);
    expect(move().disabled).toBe(true);
    state.fail = false;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(move().disabled).toBe(false));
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
    const { dialog, choose, move } = await openMove();
    await choose(/^Docs/);
    expect(await dialog.findByText('folder "docs" not found')).toBeTruthy();
    expect(move().disabled).toBe(true);
  });

  it('an answer from before the window was opened does not do', async () => {
    signIn('admin');
    setup(artifactView(), [folderView(), folderView(docs)]);
    const state = preview(access('General'), access('Docs'));
    const { user, dialog, choose, move } = await openMove();
    await choose('Docs');
    await waitFor(() => expect(move().disabled).toBe(false));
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
    expect(again.getByRole<HTMLButtonElement>('button', { name: 'Move' }).disabled).toBe(true);
  });

  it.each([
    ['with a folder to offer', [folderView(docs), legal], true],
    ['with none to offer', [legal], false],
  ])('folders that fail to load, %s, are not said to be none', async (_, others, offers) => {
    signIn();
    setup(artifactView(), [folderView(), ...others]);
    open();
    const button = await screen.findByRole('button', { name: 'Move' });
    let fail = true;
    server.use(
      http.get('/api/folders', () =>
        fail ? errorResponse(500, 'internal') : HttpResponse.json([folderView(), ...others]),
      ),
    );
    const user = userEvent.setup();
    await user.click(button);
    const dialog = within(await screen.findByRole('dialog'));
    expect(await dialog.findByText(/so it cannot be moved now$/)).toBeTruthy();
    expect(dialog.queryByText(/no other folder/)).toBeNull();
    expect(dialog.queryByText(/Not offered/)).toBeNull();
    const move = () => dialog.queryByRole<HTMLButtonElement>('button', { name: 'Move' });
    if (offers) {
      // What is chosen meanwhile stays.
      await user.click(dialog.getByRole('combobox'));
      await user.click(await screen.findByRole('option', { name: 'Docs' }));
      expect(await dialog.findByText('At the last check: nobody')).toBeTruthy();
    }
    expect(move()?.disabled ?? true).toBe(true);
    fail = false;
    await user.click(dialog.getByRole('button', { name: 'Try again' }));
    expect(await dialog.findByText(/^Not offered: Legal/)).toBeTruthy();
    expect(dialog.queryByRole('button', { name: 'Try again' })).toBeNull();
    if (offers) expect(move()?.disabled).toBe(false);
    else expect(dialog.getByText(/no other folder/)).toBeTruthy();
  });

  it('lists only other active folders the user can publish into', async () => {
    signIn();
    setup(artifactView(), [
      folderView(),
      folderView(docs),
      folderView({ slug: 'old', name: 'Old', status: 'archived' }),
      folderView({ slug: 'ro', name: 'Read only', canPublish: false }),
    ]);
    const { user, dialog, picker } = await openMove();
    await user.click(picker());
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
    expect(dialog.getByText('There is no other folder you can move this into.')).toBeTruthy();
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
    const { dialog, choose, move, row } = await openMove();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Nobody, they go live at once',
      'A reviewer',
    ]);
    expect(move().disabled).toBe(false);
    expect(dialog.getByText(/^Not offered: Legal,/)).toBeTruthy();
  });

  it('says of each folder that is not offered why', async () => {
    signIn('member', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      reviewed,
      legal,
      folderView({ slug: 'apps', name: 'Apps' }),
    ]);
    const { dialog } = await openMove();
    expect(
      dialog.getByText(
        'Not offered: Docs, because its changes are reviewed and you wrote the current version; Legal, because its changes are reviewed and you do not review there. An administrator can move it there.',
      ),
    ).toBeTruthy();
  });

  it('an admin may move their own version into a review folder', async () => {
    signIn('admin', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [folderView(), reviewed]);
    preview(access('General'), access('Docs', { review: 'required', reviewers: some(['leads']) }));
    const { dialog, choose, move, row } = await openMove();
    expect(dialog.queryByText(/Not offered/)).toBeNull();
    await choose('Docs');
    expect(await row('Changes approved by')).toEqual([
      'Nobody, they go live at once',
      'Group leads',
    ]);
    expect(move().disabled).toBe(false);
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
    const { user, dialog, picker, choose, move } = await openMove();
    await choose('Docs');
    await user.click(move());
    expect(await dialog.findByText(refusal)).toBeTruthy();
    expect(picker().textContent).toContain('Docs');
    expect(move().disabled).toBe(false);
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
