import type { ArtifactView, FolderView } from '@mcp/contracts';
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
  return { user, dialog: within(await screen.findByRole('dialog')) };
}

/** Who sees the artifact in a restricted folder with this name. */
const access = (name: string, groups: string[]) =>
  artifactAccess({
    folder: {
      slug: name.toLowerCase(),
      name,
      status: 'active',
      ownPolicy: true,
      policy: {
        visibility: { kind: 'groups', groups },
        publishers: { kind: 'groups', groups: ['leads'] },
        review: 'none',
      },
    },
  });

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

  it('a move from a restricted folder to an open one waits for its own confirmation', async () => {
    signIn();
    const posts = setup(artifactView(), [restricted, everyone]);
    const { user, dialog } = await openMove();
    expect(dialog.getByText('Everyone will see it')).toBeTruthy();
    expect(
      dialog.getByText(
        'Now only some groups and people see this skill, in the folder “General”. The folder “Docs” is open to everyone who can sign in.',
      ),
    ).toBeTruthy();
    const row = dialog.getByRole('row', { name: /Visible to/ });
    expect(within(row).getByText('Only some groups and people')).toBeTruthy();
    expect(within(row).getByText('Everyone')).toBeTruthy();
    const move = dialog.getByRole<HTMLButtonElement>('button', { name: 'Move' });
    expect(move.disabled).toBe(true);
    await user.click(move);
    expect(posts).toEqual([]);
    await user.click(
      dialog.getByRole('checkbox', { name: 'I understand that everyone will see this skill' }),
    );
    expect(move.disabled).toBe(false);
    await user.click(move);
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('the confirmation is asked again for another folder', async () => {
    signIn();
    setup(artifactView(), [
      restricted,
      everyone,
      folderView({ slug: 'public', name: 'Public', audience: 'everyone' }),
    ]);
    const { user, dialog } = await openMove();
    await user.click(dialog.getByRole('checkbox'));
    await user.click(dialog.getByRole('combobox', { name: 'Folder' }));
    await user.click(await screen.findByRole('option', { name: 'Public — Visible to everyone' }));
    expect(dialog.getByRole('checkbox').getAttribute('aria-checked')).toBe('false');
    expect(dialog.getByRole<HTMLButtonElement>('button', { name: 'Move' }).disabled).toBe(true);
  });

  it('a source the server says nothing about counts as restricted', async () => {
    signIn();
    setup(artifactView(), [folderView(), everyone]);
    const { dialog } = await openMove();
    expect(dialog.getByRole('checkbox')).toBeTruthy();
  });

  it('a publisher moving between restricted folders is told the audience may differ, without names', async () => {
    signIn();
    let asked = false;
    setup(artifactView(), [restricted, folderView({ ...docs, audience: 'restricted' })]);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', () => {
        asked = true;
        return errorResponse(403, 'forbidden', 'admin only');
      }),
    );
    const { dialog } = await openMove();
    expect(dialog.getByText(/not necessarily the same ones/)).toBeTruthy();
    expect(dialog.queryByRole('checkbox')).toBeNull();
    expect(dialog.getByRole<HTMLButtonElement>('button', { name: 'Move' }).disabled).toBe(false);
    expect(
      dialog.getByText(/People subscribed to the folder “General” will no longer/),
    ).toBeTruthy();
    expect(asked).toBe(false);
  });

  it('an administrator sees who saw it, who will, and whom the baseline loses', async () => {
    signIn('admin');
    setup(artifactView(), [restricted, folderView({ ...docs, audience: 'restricted' })]);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', ({ request }) =>
        HttpResponse.json(
          new URL(request.url).searchParams.get('folder') === 'docs'
            ? {
                ...access('Docs', ['qa', 'dev']),
                baseline: {
                  mode: 'required',
                  access: { kind: 'groups', groups: ['ops'] },
                  unreached: { everyone: false, groups: ['ops'], people: [] },
                },
              }
            : access('General', ['dev', 'ops']),
        ),
      ),
    );
    const { dialog } = await openMove();
    const row = await dialog.findByRole('row', { name: /Visible to/ });
    expect(within(row).getByText('Groups: dev, ops')).toBeTruthy();
    expect(within(row).getByText('Groups: qa, dev')).toBeTruthy();
    expect(
      dialog.getByText('The move also makes it visible to new groups or people. Groups: qa'),
    ).toBeTruthy();
    expect(dialog.getByText(/“Docs” is not visible to the group ops/)).toBeTruthy();
  });

  it('a failed preview shows its error and keeps the confirmation', async () => {
    signIn('admin');
    setup(artifactView(), [restricted, everyone]);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/access', () =>
        errorResponse(404, 'not_found', 'folder "docs" not found'),
      ),
    );
    const { dialog } = await openMove();
    expect(await dialog.findByText('folder "docs" not found')).toBeTruthy();
    expect(dialog.getByRole('checkbox')).toBeTruthy();
  });

  it('lists only other active folders the user can publish into and posts {folder}', async () => {
    signIn();
    const posts = setup(artifactView(), [
      folderView(),
      folderView(docs),
      folderView({ slug: 'old', name: 'Old', status: 'archived' }),
      folderView({ slug: 'ro', name: 'Read only', canPublish: false }),
    ]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('combobox', { name: 'Folder' }));
    const options = (await screen.findAllByRole('option')).map((o) => o.textContent);
    expect(options).toEqual(['Docs']);
    await user.click(screen.getByRole('option', { name: 'Docs' }));
    await user.click(within(dialog).getByRole('button', { name: 'Move' }));
    expect(await screen.findByText('Moved to Docs')).toBeTruthy();
    expect(posts).toEqual([{ path: 'move', body: { folder: 'docs' } }]);
  });

  it('with no other folder says so and offers no confirm', async () => {
    signIn();
    setup(artifactView());
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/no other folder/)).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Move' })).toBeNull();
  });

  it('offers a review-required folder only to its reviewer, not for their own version', async () => {
    signIn('member', 'u2');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      folderView({ ...docs, review: 'required', canReview: true }),
      folderView({ slug: 'legal', name: 'Legal', review: 'required', canReview: false }),
    ]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('combobox', { name: 'Folder' }));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual(['Docs']);
    expect(within(dialog).getByText(/requires review/)).toBeTruthy();
  });

  it('does not offer a review-required folder for a version the non-admin wrote', async () => {
    signIn('member', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      folderView({ ...docs, review: 'required', canReview: true }),
    ]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    expect(within(await screen.findByRole('dialog')).getByText(/no other folder/)).toBeTruthy();
  });

  it('an admin may move their own version into a review folder', async () => {
    signIn('admin', 'u1');
    setup(artifactView({ current: versionView({ authorId: 'u1' }) }), [
      folderView(),
      folderView({ ...docs, review: 'required', canReview: true }),
    ]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('combobox', { name: 'Folder' })).toBeTruthy();
  });

  it('a move refused with 403 shows the server message in the dialog', async () => {
    signIn();
    setup(artifactView(), [folderView(), folderView(docs)]);
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/move', () =>
        errorResponse(
          403,
          'forbidden',
          'you may not move artifacts without a review in folder "docs"',
        ),
      ),
    );
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Move' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Move' }));
    expect(
      await within(dialog).findByText(
        'you may not move artifacts without a review in folder "docs"',
      ),
    ).toBeTruthy();
  });
});
