import type { ArtifactView, FolderView, VersionView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const v = (n: number, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-00000000010${n}`,
    number: n,
    publishedAt: `2026-12-0${n}T10:00:00Z`,
    ...over,
  });

const HISTORY = [
  v(1, { message: 'first cut' }),
  v(2, { authorName: null, message: 'tweak' }),
  v(3, { restoredFrom: 1, sourceCommit: 'abcdef0123456789' }),
];

/** Artifact at version 3, its history, the folders; a recorder for every restore POST. */
function setup(
  view: ArtifactView = artifactView({ version: 3, current: v(3) }),
  folders: FolderView[] = [folderView()],
) {
  const state = { history: 0, restores: [] as unknown[] };
  server.use(
    ...artifactPageHandlers(folders),
    http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(view)),
    http.get('/api/artifacts/skill/deploy-docker/history', () => {
      state.history++;
      return HttpResponse.json(HISTORY);
    }),
    http.post('/api/artifacts/skill/deploy-docker/restore', async ({ request }) => {
      state.restores.push(await request.json());
      return HttpResponse.json({ kind: 'skill', slug: 'deploy-docker', version: v(4) });
    }),
  );
  return state;
}

const open = () => renderWithApp(routes, { route: '/skills/deploy-docker/history' });

describe('HistoryPage', () => {
  it('lists versions newest first with author, message, restoredFrom, source and the current badge', async () => {
    signIn();
    setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    expect(rows.map((r) => within(r).getByText(/^v\d$/).textContent)).toEqual(['v3', 'v2', 'v1']);
    expect(within(rows[0]!).getByText('current')).toBeTruthy();
    expect(within(rows[0]!).getByText('Restored from version 1')).toBeTruthy();
    expect(within(rows[0]!).getByText('From source commit abcdef0')).toBeTruthy();
    expect(within(rows[2]!).getByText('Anna')).toBeTruthy();
    expect(within(rows[2]!).getByText('first cut')).toBeTruthy();
    expect(within(rows[1]!).queryByText('current')).toBeNull();
  });

  it('is titled with the artifact name', async () => {
    signIn();
    setup();
    open();
    expect(
      await screen.findByRole('heading', { level: 1, name: 'History: deploy-docker' }),
    ).toBeTruthy();
  });

  it('an unknown author reads "unknown user"', async () => {
    signIn();
    setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    expect(within(rows[1]!).getByText('unknown user')).toBeTruthy();
  });

  it('Open links to the version', async () => {
    signIn();
    setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    expect(within(rows[1]!).getByRole('link', { name: 'Open' }).getAttribute('href')).toBe(
      '/skills/deploy-docker?version=2',
    );
  });

  it('compare opens the diff of the two picked versions, smaller first', async () => {
    signIn();
    setup();
    const user = userEvent.setup();
    const { router } = open();
    await screen.findAllByRole('listitem');
    expect(screen.getByRole('button', { name: 'Compare' }).hasAttribute('disabled')).toBe(true);
    await user.click(screen.getByRole('checkbox', { name: 'Select version 3 to compare' }));
    await user.click(screen.getByRole('checkbox', { name: 'Select version 1 to compare' }));
    await user.click(screen.getByRole('link', { name: 'Compare' }));
    await waitFor(() => expect(router.state.location.search).toBe('?from=1&to=3'));
    expect(router.state.location.pathname).toBe('/skills/deploy-docker/diff');
  });

  it('a third pick is refused while two are selected', async () => {
    signIn();
    setup();
    const user = userEvent.setup();
    open();
    await screen.findAllByRole('listitem');
    await user.click(screen.getByRole('checkbox', { name: 'Select version 3 to compare' }));
    await user.click(screen.getByRole('checkbox', { name: 'Select version 2 to compare' }));
    expect(
      screen
        .getByRole('checkbox', { name: 'Select version 1 to compare' })
        .getAttribute('aria-disabled'),
    ).toBe('true');
  });

  it('restore posts version and baseVersion and toasts the new number', async () => {
    signIn();
    const state = setup();
    const user = userEvent.setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    expect(within(rows[0]!).queryByRole('button', { name: 'Restore this version' })).toBeNull();
    await user.click(within(rows[2]!).getByRole('button', { name: 'Restore this version' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Restore this version',
      }),
    );
    expect(await screen.findByText('Version 4 created from version 1')).toBeTruthy();
    expect(state.restores).toEqual([{ version: 1, baseVersion: 3 }]);
  });

  it('a restore into a review folder says "Submitted for review"', async () => {
    signIn();
    const state = setup(undefined, [folderView({ review: 'required' })]);
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/restore', async ({ request }) => {
        state.restores.push(await request.json());
        return HttpResponse.json({
          kind: 'skill',
          slug: 'deploy-docker',
          version: v(4, { number: null, state: 'pending', publishedAt: null }),
        });
      }),
    );
    const user = userEvent.setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    await user.click(within(rows[2]!).getByRole('button', { name: 'Restore this version' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Restore this version',
      }),
    );
    expect(await screen.findByText('Submitted for review')).toBeTruthy();
    expect(screen.queryByText(/Version null|^v0$/)).toBeNull();
  });

  it('a restore conflict shows the message and refetches the history', async () => {
    signIn();
    const state = setup();
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/restore', () =>
        errorResponse(409, 'version_conflict', 'stale base'),
      ),
    );
    const user = userEvent.setup();
    open();
    const rows = await screen.findAllByRole('listitem');
    const before = state.history;
    await user.click(within(rows[2]!).getByRole('button', { name: 'Restore this version' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Restore this version' }));
    expect(
      await within(dialog).findByText(/Someone published a newer version meanwhile/),
    ).toBeTruthy();
    await waitFor(() => expect(state.history).toBeGreaterThan(before));
  });

  it('a member without canPublish has no restore button', async () => {
    signIn();
    setup(undefined, [folderView({ canPublish: false })]);
    open();
    await screen.findAllByRole('listitem');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: 'Restore this version' })).toBeNull();
  });

  it('an archived folder or artifact has no restore button', async () => {
    signIn();
    setup(artifactView({ version: 3, current: v(3), status: 'archived' }));
    open();
    await screen.findAllByRole('listitem');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: 'Restore this version' })).toBeNull();
  });

  it('nothing published says so and requests no history', async () => {
    signIn();
    const state = setup(artifactView({ version: null, current: null, entry: null }));
    open();
    expect(await screen.findByText('Nothing has been published yet.')).toBeTruthy();
    expect(state.history).toBe(0);
  });

  it('a missing artifact shows not found', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.get('/api/artifacts/skill/deploy-docker', () =>
        errorResponse(404, 'not_found', 'not found'),
      ),
    );
    open();
    expect(await screen.findByText('Skill not found')).toBeTruthy();
  });
});
