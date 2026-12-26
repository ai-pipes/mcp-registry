import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { folderView } from '../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { routes } from '@/app/routes.tsx';

const counts = (skills: number, subagents: number) => ({
  skill: { active: skills, archived: 0 },
  subagent: { active: subagents, archived: 0 },
});

const ops = folderView({
  slug: 'ops',
  name: 'Ops',
  description: 'Operations skills',
  review: 'required',
  canPublish: false,
  counts: counts(2, 1),
});

/** Answers `GET /api/folders` and records every request's URL. */
function listFolders(folders = [folderView(), ops], subscribed: string[] = []) {
  const seen: string[] = [];
  server.use(
    http.get('/api/skill-set/choices', () =>
      HttpResponse.json({ skills: [], folders: subscribed, hidden: [] }),
    ),
    http.get('/api/folders', ({ request }) => {
      seen.push(new URL(request.url).search);
      return HttpResponse.json(folders);
    }),
  );
  return seen;
}

describe('FoldersPage', () => {
  it('a refusal of the list shows the server text', async () => {
    signIn();
    server.use(
      http.get('/api/skill-set/choices', () =>
        HttpResponse.json({ skills: [], folders: [], hidden: [] }),
      ),
      http.get('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'status: must be active, archived or all'),
      ),
    );
    renderWithApp(routes, { route: '/folders' });
    expect(await screen.findByText('status: must be active, archived or all')).toBeTruthy();
  });

  it('a member sees folders with review badge and counts, and no admin actions', async () => {
    signIn('member');
    const seen = listFolders();
    renderWithApp(routes, { route: '/folders' });
    const row = (await screen.findByText('Ops')).closest('tr')!;
    expect(within(row).getByText('Operations skills')).toBeTruthy();
    expect(within(row).getByText('Review required')).toBeTruthy();
    expect(within(row).getByText('2 skills')).toBeTruthy();
    expect(within(row).getByText('1 subagent')).toBeTruthy();
    expect(within(row).queryByText('You can publish')).toBeNull();
    const general = screen.getByText('Shared skills').closest('tr')!;
    expect(within(general).getByText('You can publish')).toBeTruthy();
    expect(within(general).queryByText('Review required')).toBeNull();
    expect(within(row).getByRole('link', { name: 'Ops' }).getAttribute('href')).toBe(
      '/skills?folder=ops',
    );
    expect(screen.queryByRole('link', { name: 'New folder' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Archive' })).toBeNull();
    // `?status=all` is the menu's: it looks for a folder the person reviews.
    expect(new Set(seen)).toEqual(new Set(['?status=active', '?status=all']));
  });

  it('the status filter asks for archived folders', async () => {
    signIn('member');
    const seen = listFolders([folderView({ slug: 'old', name: 'Old', status: 'archived' })]);
    renderWithApp(routes, { route: '/folders?status=archived' });
    expect(await screen.findByText('Old')).toBeTruthy();
    expect(seen).toContain('?status=archived');
  });

  it('an empty list says so', async () => {
    signIn('member');
    listFolders([]);
    renderWithApp(routes, { route: '/folders' });
    expect(await screen.findByText('No folders')).toBeTruthy();
  });

  it('archive warns with both counts and posts', async () => {
    signIn('admin');
    listFolders();
    let posted = 0;
    server.use(
      http.post('/api/folders/ops/archive', () => {
        posted += 1;
        return HttpResponse.json({ ...ops, status: 'archived' });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    const row = (await screen.findByText('Ops')).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Archive' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog.textContent).toContain('2 active skills and 1 active subagent will be archived');
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }));
    expect(await screen.findByText('Folder archived')).toBeTruthy();
    expect(posted).toBe(1);
  });

  it('shows a refused archive inside the dialog', async () => {
    signIn('admin');
    listFolders();
    server.use(
      http.post('/api/folders/ops/archive', () =>
        errorResponse(409, 'archived', 'already archived'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    const row = (await screen.findByText('Ops')).closest('tr')!;
    await user.click(within(row).getByRole('button', { name: 'Archive' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }));
    expect(await within(dialog).findByText('already archived')).toBeTruthy();
  });

  it('the general folder has no Archive button, the others do', async () => {
    signIn('admin');
    listFolders();
    renderWithApp(routes, { route: '/folders' });
    const general = (await screen.findByText('Shared skills')).closest('tr')!;
    expect(within(general).getByRole('link', { name: 'Edit' }).getAttribute('href')).toBe(
      '/admin/folders/general',
    );
    expect(within(general).queryByRole('button', { name: 'Archive' })).toBeNull();
    const row = screen.getByText('Ops').closest('tr')!;
    expect(within(row).getByRole('button', { name: 'Archive' })).toBeTruthy();
    expect(within(row).getByRole('link', { name: 'Edit' }).getAttribute('href')).toBe(
      '/admin/folders/ops',
    );
  });

  it('an admin unarchives an archived folder', async () => {
    signIn('admin');
    listFolders([folderView({ slug: 'old', name: 'Old', status: 'archived' })]);
    let posted = 0;
    server.use(
      http.post('/api/folders/old/unarchive', () => {
        posted += 1;
        return HttpResponse.json(folderView({ slug: 'old', name: 'Old' }));
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders?status=archived' });
    await user.click(await screen.findByRole('button', { name: 'Unarchive' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Unarchive' }));
    expect(await screen.findByText('Folder unarchived')).toBeTruthy();
    expect(posted).toBe(1);
  });

  it('an admin sees "New folder" leading to the form', async () => {
    signIn('admin');
    listFolders();
    const { user, router } = renderWithApp(routes, { route: '/folders' });
    await user.click(await screen.findByRole('link', { name: 'New folder' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/folders/new'));
  });

  it('Library lists Folders after Subagents', async () => {
    signIn('member');
    listFolders();
    renderWithApp(routes, { route: '/folders' });
    const nav = await screen.findByRole('navigation', { name: 'Library' });
    const names = within(nav)
      .getAllByRole('link')
      .map((l) => l.textContent);
    expect(names.slice(0, 3)).toEqual(['Skills', 'Subagents', 'Folders']);
  });

  it('the folders page subscribes a folder', async () => {
    signIn('member');
    listFolders();
    const posts: unknown[] = [];
    server.use(
      http.post('/api/skill-set/subscribe', async ({ request }) => {
        posts.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    const general = (await screen.findByText('Shared skills')).closest('tr')!;
    await user.click(await within(general).findByRole('button', { name: 'Subscribe' }));
    expect(await screen.findByText('Subscribed to the folder')).toBeTruthy();
    expect(posts).toEqual([{ folder: 'general' }]);
  });

  it('a subscribed folder offers Unsubscribe, an archived one nothing', async () => {
    signIn('member');
    const posts: unknown[] = [];
    listFolders([folderView(), ops], ['ops']);
    server.use(
      http.post('/api/skill-set/unsubscribe', async ({ request }) => {
        posts.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    const row = (await screen.findByText('Ops')).closest('tr')!;
    await user.click(await within(row).findByRole('button', { name: 'Unsubscribe' }));
    expect(await screen.findByText('Unsubscribed from the folder')).toBeTruthy();
    expect(posts).toEqual([{ folder: 'ops' }]);
  });

  it('an archived folder has no subscribe button', async () => {
    signIn('member');
    listFolders([folderView({ slug: 'old', name: 'Old', status: 'archived' })]);
    renderWithApp(routes, { route: '/folders?status=archived' });
    await screen.findByText('Old');
    expect(screen.queryByRole('button', { name: /subscribe/i })).toBeNull();
  });
});
