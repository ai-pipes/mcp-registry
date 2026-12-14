import type { ArtifactView, FolderView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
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
  it('a member without canPublish sees History only and no folder mutation is requested', async () => {
    signIn();
    const posts = setup(artifactView(), [folderView({ canPublish: false })]);
    open();
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'History' }).getAttribute('href')).toBe(
      '/skills/deploy-docker/history',
    );
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull());
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    expect(posts).toEqual([]);
  });

  it('nothing published has no History link', async () => {
    signIn();
    setup(artifactView({ version: null, current: null, entry: null, hasPending: true }));
    open();
    expect(await screen.findByRole('link', { name: 'Edit' })).toBeTruthy();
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
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Archive' }),
    );
    expect(await screen.findByText('Skill archived')).toBeTruthy();
    expect(posts).toEqual([{ path: 'archive', body: null }]);
  });

  it('an archived skill offers Unarchive and no Edit or Move', async () => {
    signIn();
    const posts = setup(artifactView({ status: 'archived' }), [folderView(), folderView(docs)]);
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Unarchive' }));
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Unarchive' }),
    );
    expect(await screen.findByText('Skill unarchived')).toBeTruthy();
    expect(posts).toEqual([{ path: 'unarchive', body: null }]);
  });

  it('unarchive in an archived folder shows the server message in the dialog', async () => {
    signIn();
    setup(artifactView({ status: 'archived' }), [folderView({ status: 'archived' })]);
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/unarchive', () =>
        errorResponse(409, 'archived', 'folder "General" is archived'),
      ),
    );
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Unarchive' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Unarchive' }));
    expect(await within(dialog).findByText('folder "General" is archived')).toBeTruthy();
  });

  it('an active artifact in an archived folder has no Edit, Archive or Move', async () => {
    signIn();
    setup(artifactView(), [folderView({ status: 'archived' })]);
    const folderRequested = new Promise<void>((resolve) => {
      server.events.on('response:mocked', ({ request }) => {
        if (new URL(request.url).pathname === '/api/folders') resolve();
      });
    });
    open();
    await screen.findByRole('link', { name: 'History' });
    // Rights load after the page: wait until the folders were answered and rendered.
    await folderRequested;
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move' })).toBeNull();
  });
});

describe('MoveDialog', () => {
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
