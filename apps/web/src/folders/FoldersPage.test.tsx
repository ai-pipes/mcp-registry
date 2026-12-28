import type { FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { z } from 'zod';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { folderView } from '../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const ops = folderView({
  slug: 'ops',
  name: 'Ops',
  description: 'Operations skills',
  review: 'required',
  canPublish: false,
  counts: { skill: { active: 2, archived: 5 }, subagent: { active: 1, archived: 0 } },
});
const old = folderView({
  slug: 'old',
  name: 'Old',
  status: 'archived',
  counts: { skill: { active: 0, archived: 3 }, subagent: { active: 0, archived: 1 } },
});

/** Answers with the folders of the state asked for, and what of them is followed. */
function listFolders(folders: FolderView[] = [folderView(), ops], followed: string[] = []) {
  const world = { folders, followed };
  const seen: string[] = [];
  const sent: unknown[] = [];
  server.use(
    http.get('/api/skill-set', () => HttpResponse.json([])),
    http.get('/api/skill-set/choices', () =>
      HttpResponse.json({ skills: [], folders: world.followed, hidden: [] }),
    ),
    http.get('/api/folders', ({ request }) => {
      const url = new URL(request.url);
      seen.push(url.search);
      const status = url.searchParams.get('status');
      return HttpResponse.json(
        world.folders.filter((f) => status === 'all' || f.status === status),
      );
    }),
    http.post('/api/skill-set/:action', async ({ request, params }) => {
      const body = z.object({ folder: z.string() }).parse(await request.json());
      sent.push({ [String(params['action'])]: body });
      world.followed =
        params['action'] === 'subscribe'
          ? [...world.followed, body.folder]
          : world.followed.filter((slug) => slug !== body.folder);
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { world, seen, sent };
}

const link = (name: string) => screen.findByRole('link', { name });
const row = async (name: string) => within((await link(name)).closest('li')!);
const shown = () =>
  within(screen.getByRole('region', { name: 'Results' }))
    .queryAllByRole('listitem')
    .map((li) => within(li).getAllByRole('link')[0]!.textContent);
const results = () => screen.getByRole('region', { name: 'Results' });

async function choose(
  user: ReturnType<typeof renderWithApp>['user'],
  filter: string,
  option: string,
) {
  await user.click(await screen.findByRole('combobox', { name: filter }));
  await user.click(await screen.findByRole('option', { name: option }));
}

describe('the list of folders', () => {
  it('says what is in a folder and what the person may do there', async () => {
    signIn('member');
    const { seen } = listFolders();
    renderWithApp(routes, { route: '/folders' });
    const its = await row('Ops');
    expect(its.getByText('ops')).toBeTruthy();
    expect(its.getByText('Operations skills')).toBeTruthy();
    expect(its.getByText('2 skills, 1 subagent')).toBeTruthy();
    expect(its.getByText('Changes are reviewed')).toBeTruthy();
    expect(its.queryByText('You can publish here')).toBeNull();
    const general = await row('General');
    expect(general.getByText('You can publish here')).toBeTruthy();
    expect(general.queryByText('Changes are reviewed')).toBeNull();
    expect((await link('Ops')).getAttribute('href')).toBe('/skills?folder=ops');
    expect(screen.getByText('2 folders')).toBeTruthy();
    // `?status=all` is the menu's: it looks for a folder the person reviews.
    expect(new Set(seen)).toEqual(new Set(['?status=active', '?status=all']));
  });

  it('says nothing about who sees a folder when the server does not', async () => {
    signIn('member');
    listFolders([
      folderView({ audience: 'everyone' }),
      folderView({ slug: 'some', name: 'Some', audience: 'restricted' }),
      folderView({ slug: 'silent', name: 'Silent', canPublish: false }),
    ]);
    renderWithApp(routes, { route: '/folders' });
    expect((await row('General')).getByText('Seen by everyone')).toBeTruthy();
    expect((await row('Some')).getByText('Seen by some groups and people')).toBeTruthy();
    expect((await row('Silent')).queryByText(/^Seen by/)).toBeNull();
  });

  it('tells an administrator the groups by name', async () => {
    signIn('admin');
    const visibility = { kind: 'groups' as const, groups: ['local:ops'] };
    listFolders([
      folderView({
        audience: 'restricted',
        policy: { visibility, publishers: { kind: 'all' }, review: 'none' },
      }),
    ]);
    renderWithApp(routes, { route: '/folders' });
    expect((await row('General')).getByText('Seen by local:ops')).toBeTruthy();
  });

  it('shows the hidden characters of a name, a description and a group', async () => {
    signIn('admin');
    const visibility = { kind: 'groups' as const, groups: ['g\u200bp'] };
    listFolders([
      folderView({
        name: 'na\u200bme',
        description: 'te\u200bxt',
        policy: { visibility, publishers: { kind: 'all' }, review: 'none' },
      }),
    ]);
    renderWithApp(routes, { route: '/folders' });
    expect((await link('naU+200Bme')).closest('li')!.querySelectorAll('mark')).toHaveLength(3);
  });

  it('an archived folder has the counts of the archived, leads to them and cannot be followed', async () => {
    signIn('member');
    const { seen } = listFolders([folderView(), old]);
    const { user, router } = renderWithApp(routes, { route: '/folders' });
    await screen.findByRole('button', { name: 'Follow General' });
    await choose(user, 'State', 'Archived');
    const its = await row('Old');
    expect(router.state.location.search).toBe('?status=archived');
    expect(seen).toContain('?status=archived');
    expect(its.getByText('3 skills, 1 subagent')).toBeTruthy();
    expect((await link('Old')).getAttribute('href')).toBe('/skills?folder=old&status=archived');
    expect(its.queryByRole('button')).toBeNull();
    // Nobody can publish into it before it is restored.
    expect(its.queryByText('You can publish here')).toBeNull();
    expect(shown()).toEqual(['Old']);
  });

  it('finds a folder by its slug, and Clear filters brings the others back', async () => {
    signIn('member');
    listFolders([folderView(), folderView({ slug: 'xyz', name: 'Other' })]);
    const { user } = renderWithApp(routes, { route: '/folders' });
    await link('Other');
    const search = screen.getByRole('searchbox', { name: 'Find a folder' });
    await user.type(search, 'XYZ');
    expect(shown()).toEqual(['Other']);
    await user.type(search, 'nothing');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(shown()).toEqual(['General', 'Other']);
    expect(document.activeElement).toBe(results());
  });

  it('separates the thousands of the counts', async () => {
    signIn('member');
    const counts = {
      skill: { active: 1234, archived: 0 },
      subagent: { active: 1, archived: 0 },
    };
    listFolders([folderView({ counts })]);
    renderWithApp(routes, { route: '/folders' });
    expect(await screen.findByText('1,234 skills, 1 subagent')).toBeTruthy();
  });

  it('shows twenty at a time', async () => {
    signIn('member');
    listFolders(
      Array.from({ length: 21 }, (_, i) => folderView({ slug: `f${i}`, name: `Folder ${i}` })),
    );
    const { user, router } = renderWithApp(routes, { route: '/folders' });
    expect(await screen.findByText('1–20 of 21')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(shown()).toEqual(['Folder 20']);
    expect(router.state.location.search).toBe('?page=2');
  });

  it.each([
    ['/folders', 'No folders'],
    ['/folders?status=archived', 'No archived folders'],
  ])('%s without any says so, with a way to the others', async (route, text) => {
    signIn('member');
    listFolders([]);
    renderWithApp(routes, { route });
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.getByRole('combobox', { name: 'State' })).toBeTruthy();
    expect(screen.queryByText('Nothing found')).toBeNull();
  });

  it('a failure shows what the server says and can be tried again', async () => {
    signIn('member');
    listFolders();
    server.use(
      http.get('/api/folders', () =>
        errorResponse(422, 'invalid_request', 'status: must be active, archived or all'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('The folders could not be loaded')).toBeTruthy();
    expect(within(alert).getByText('status: must be active, archived or all')).toBeTruthy();
    expect(screen.queryByText('No folders')).toBeNull();
    listFolders();
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await link('Ops');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a refresh that fails keeps the list and denies nothing', async () => {
    signIn('member');
    listFolders();
    const { user, queryClient } = renderWithApp(routes, { route: '/folders' });
    await link('Ops');
    server.use(http.get('/api/folders', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.folders }));
    expect(await screen.findByText('This list may be out of date')).toBeTruthy();
    expect(shown()).toEqual(['General', 'Ops']);
    await user.type(screen.getByRole('searchbox'), 'nothing');
    // On the page and in the status under the list.
    expect(await screen.findAllByText('Nothing found in the earlier list')).toHaveLength(2);
    expect(screen.queryByText('Nothing found')).toBeNull();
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
});

describe('following a folder', () => {
  it('Follow and Unfollow change the row and keep the focus on its button', async () => {
    signIn('member');
    const { sent } = listFolders();
    const { user } = renderWithApp(routes, { route: '/folders' });
    await user.click(await screen.findByRole('button', { name: 'Follow Ops' }));
    expect(await screen.findByText('You follow Ops: your agents get its skills')).toBeTruthy();
    const unfollow = screen.getByRole('button', { name: 'Unfollow Ops' });
    expect((await row('Ops')).getByText('Following')).toBeTruthy();
    expect((await row('General')).queryByText('Following')).toBeNull();
    expect(document.activeElement).toBe(unfollow);
    await user.click(unfollow);
    expect(await screen.findByText('You no longer follow Ops')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Follow Ops' })).toBeTruthy();
    expect(sent).toEqual([{ subscribe: { folder: 'ops' } }, { unsubscribe: { folder: 'ops' } }]);
  });

  it('what is done is told at once when the refresh fails', async () => {
    signIn('member');
    listFolders();
    const { user, queryClient } = renderWithApp(routes, { route: '/folders' });
    // As in the app: a 5xx is asked for again, and that takes seconds.
    queryClient.setDefaultOptions({ queries: { retry: 3 } });
    const button = await screen.findByRole('button', { name: 'Follow Ops' });
    server.use(http.get('/api/skill-set/choices', () => errorResponse(500, 'internal')));
    await user.click(button);
    await screen.findByText(/^You follow Ops/, {}, { timeout: 900 });
    expect(
      await screen.findByText(
        'What you follow may be out of date, so nothing can be followed here now',
      ),
    ).toBeTruthy();
  });

  it('a refusal is told, and the folder is not followed', async () => {
    signIn('member');
    listFolders();
    server.use(
      http.post('/api/skill-set/subscribe', () =>
        errorResponse(409, 'archived', 'folder "ops" is archived'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    await user.click(await screen.findByRole('button', { name: 'Follow Ops' }));
    expect((await screen.findAllByText('folder "ops" is archived')).length).toBeGreaterThan(0);
    expect(screen.queryByText(/^You follow Ops/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Follow Ops' })).toBeTruthy();
  });

  it('the filter shows what is followed, and a row that leaves it hands the focus over', async () => {
    signIn('member');
    listFolders([folderView(), ops], ['ops']);
    const { user, router } = renderWithApp(routes, { route: '/folders' });
    await choose(user, 'Following', 'You do not follow');
    expect(shown()).toEqual(['General']);
    await choose(user, 'Following', 'You follow');
    expect(shown()).toEqual(['Ops']);
    expect(router.state.location.search).toBe('?follow=yes');
    await user.click(screen.getByRole('button', { name: 'Unfollow Ops' }));
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(document.activeElement).toBe(results());
  });

  it('the list stands without what is followed, and it can be tried again', async () => {
    signIn('member');
    listFolders([folderView(), ops], ['ops']);
    server.use(http.get('/api/skill-set/choices', () => errorResponse(403, 'forbidden')));
    const { user } = renderWithApp(routes, { route: '/folders?follow=yes' });
    const alert = await screen.findByRole('alert');
    expect(
      within(alert).getByText(
        'What you follow could not be loaded, so nothing can be followed here now',
      ),
    ).toBeTruthy();
    await link('Ops');
    expect(shown()).toEqual(['General', 'Ops']);
    expect(screen.queryByRole('button', { name: /follow/i })).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Following' })).toBeNull();
    listFolders([folderView(), ops], ['ops']);
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('button', { name: 'Unfollow Ops' });
    expect(shown()).toEqual(['Ops']);
  });

  it('does not offer Follow by an answer that is out of date', async () => {
    signIn('member');
    listFolders([folderView(), ops], ['ops']);
    const { queryClient } = renderWithApp(routes, { route: '/folders' });
    await screen.findByRole('button', { name: 'Follow General' });
    server.use(http.get('/api/skill-set/choices', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.choices }));
    await screen.findByText(
      'What you follow may be out of date, so nothing can be followed here now',
    );
    expect(screen.queryByRole('button', { name: 'Follow General' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Unfollow Ops' })).toBeTruthy();
  });
});

describe('what an administrator does with folders', () => {
  it('a member sees none of it', async () => {
    signIn('member');
    listFolders();
    renderWithApp(routes, { route: '/folders' });
    await screen.findByRole('button', { name: 'Follow Ops' });
    expect(screen.queryByRole('link', { name: 'New folder' })).toBeNull();
    expect(screen.queryByRole('link', { name: /^Edit/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Archive/ })).toBeNull();
  });

  it('"New folder" leads to the form', async () => {
    signIn('admin');
    listFolders();
    const { user, router } = renderWithApp(routes, { route: '/folders' });
    await user.click(await link('New folder'));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/folders/new'));
  });

  it('every folder can be edited, every one but general archived', async () => {
    signIn('admin');
    listFolders();
    renderWithApp(routes, { route: '/folders' });
    expect((await link('Edit General')).getAttribute('href')).toBe('/admin/folders/general');
    expect((await link('Edit Ops')).getAttribute('href')).toBe('/admin/folders/ops');
    expect(screen.getByRole('button', { name: 'Archive Ops' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Archive General' })).toBeNull();
  });

  it('Archive says how much goes with the folder', async () => {
    signIn('admin');
    const { world } = listFolders();
    server.use(
      http.post('/api/folders/ops/archive', () => {
        const archived = { ...ops, status: 'archived' as const };
        world.folders = [folderView(), archived];
        return HttpResponse.json(archived);
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    await user.click(await screen.findByRole('button', { name: 'Archive Ops' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Archive Ops?' });
    expect(
      within(dialog).getByText(
        '2 skills and 1 subagent are archived with it, and agents stop getting them.',
      ),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }));
    expect(await screen.findByText('Folder archived')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(shown()).toEqual(['General']);
    // Its button is gone with the row.
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });

  it('a refused Archive is shown inside the dialog', async () => {
    signIn('admin');
    listFolders();
    server.use(
      http.post('/api/folders/ops/archive', () =>
        errorResponse(409, 'archived', 'already archived'),
      ),
    );
    const { user } = renderWithApp(routes, { route: '/folders' });
    await user.click(await screen.findByRole('button', { name: 'Archive Ops' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }));
    expect(await within(dialog).findByText('already archived')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    const button = screen.getByRole('button', { name: 'Archive Ops' });
    await waitFor(() => expect(document.activeElement).toBe(button));
    await user.click(button);
    const again = await screen.findByRole('alertdialog');
    expect(within(again).queryByText('already archived')).toBeNull();
  });

  it('Restore says that what was in the folder stays archived', async () => {
    signIn('admin');
    const { world } = listFolders([folderView(), old]);
    server.use(
      http.post('/api/folders/old/unarchive', () => {
        world.folders = [folderView(), { ...old, status: 'active' }];
        return HttpResponse.json(world.folders[1]);
      }),
    );
    const { user } = renderWithApp(routes, { route: '/folders?status=archived' });
    await user.click(await screen.findByRole('button', { name: 'Restore Old' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Restore Old?' });
    expect(
      within(dialog).getByText(
        'What was in it stays archived: unarchive each skill and subagent on its own page.',
      ),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Folder restored')).toBeTruthy();
    expect(await screen.findByText('No archived folders')).toBeTruthy();
  });
});
