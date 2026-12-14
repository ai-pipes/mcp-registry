import type { ArtifactView, FolderView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const PENDING_ID = '00000000-0000-4000-8000-000000000002';
const pending = versionView({
  id: PENDING_ID,
  number: null,
  state: 'pending',
  baseVersion: 1,
  publishedAt: null,
  authorId: 'u1',
  authorName: 'Anna',
});

function setup(view: ArtifactView, folders: FolderView[] = [folderView()]) {
  const bodies: { path: string; body: unknown }[] = [];
  server.use(
    ...artifactPageHandlers(folders),
    http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(view)),
    http.post('/api/artifacts/skill/deploy-docker/:action', async ({ request, params }) => {
      bodies.push({ path: String(params.action), body: await request.json() });
      return HttpResponse.json({
        kind: 'skill',
        slug: 'deploy-docker',
        version: { ...pending, state: 'rejected' },
      });
    }),
  );
  return bodies;
}

const open = () => renderWithApp(routes, { route: '/skills/deploy-docker' });

describe('PendingBanner', () => {
  it('is absent without a pending version', async () => {
    signIn();
    setup(artifactView());
    open();
    await screen.findByRole('heading', { level: 1, name: 'deploy-docker' });
    expect(screen.queryByText(/waiting for review/)).toBeNull();
  });

  it('names the author and links to the diff from the current version', async () => {
    signIn('member', 'u2');
    setup(artifactView({ hasPending: true, pending }));
    open();
    expect(await screen.findByText(/Anna submitted a version/)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'View changes' }).getAttribute('href')).toBe(
      '/skills/deploy-docker/diff?from=1&to=pending',
    );
  });

  it('links to the diff from version 0 when nothing is published', async () => {
    signIn('member', 'u2');
    setup(artifactView({ version: null, current: null, entry: null, hasPending: true, pending }));
    open();
    expect((await screen.findByRole('link', { name: 'View changes' })).getAttribute('href')).toBe(
      '/skills/deploy-docker/diff?from=0&to=pending',
    );
  });

  it('a reviewer who is not the author gets a Review link and no Withdraw', async () => {
    signIn('member', 'u2');
    setup(artifactView({ hasPending: true, pending }), [folderView({ canReview: true })]);
    open();
    expect((await screen.findByRole('link', { name: 'Review' })).getAttribute('href')).toBe(
      '/reviews/skill/deploy-docker',
    );
    expect(screen.queryByRole('button', { name: 'Withdraw' })).toBeNull();
  });

  it('a non-admin reviewer does not get Review on their own version', async () => {
    signIn('member', 'u1');
    setup(artifactView({ hasPending: true, pending }), [folderView({ canReview: true })]);
    open();
    expect(await screen.findByRole('button', { name: 'Withdraw' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Review' })).toBeNull();
  });

  it('an admin reviewer gets Review on their own version', async () => {
    signIn('admin', 'u1');
    setup(artifactView({ hasPending: true, pending }), [folderView({ canReview: true })]);
    open();
    expect(await screen.findByRole('link', { name: 'Review' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Withdraw' })).toBeTruthy();
  });

  it('someone without review rights who is not the author sees neither', async () => {
    signIn('member', 'u2');
    setup(artifactView({ hasPending: true, pending }));
    open();
    await screen.findByText(/Anna submitted a version/);
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Review' })).toBeNull());
    expect(screen.queryByRole('button', { name: 'Withdraw' })).toBeNull();
  });

  it.each([
    ['an archived artifact', { status: 'archived' as const }, folderView({ canReview: true })],
    ['an archived folder', {}, folderView({ canReview: true, status: 'archived' })],
  ])('in %s neither Withdraw nor Review is offered', async (_, extra, folder) => {
    signIn('admin', 'u1');
    setup(artifactView({ hasPending: true, pending, ...extra }), [folder]);
    open();
    await screen.findByText(/Anna submitted a version/);
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Review' })).toBeNull());
    expect(screen.queryByRole('button', { name: 'Withdraw' })).toBeNull();
    expect(screen.getByRole('link', { name: 'View changes' })).toBeTruthy();
  });

  it('the author withdraws the pending version with its versionId', async () => {
    signIn('member', 'u1');
    const bodies = setup(artifactView({ hasPending: true, pending }));
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Withdraw' }),
    );
    expect(await screen.findByText('Version withdrawn')).toBeTruthy();
    expect(bodies).toEqual([{ path: 'reject', body: { versionId: PENDING_ID } }]);
  });

  it.each([
    [409, 'no_pending', 'there is no pending version'],
    [403, 'forbidden', 'you may not withdraw this version'],
  ])('a %i refusal shows the message in the dialog and no toast', async (status, code, message) => {
    signIn('member', 'u1');
    setup(artifactView({ hasPending: true, pending }));
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/reject', () =>
        errorResponse(status, code, message),
      ),
    );
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Withdraw' }));
    expect(await within(dialog).findByText(message)).toBeTruthy();
    expect(screen.queryByText('Version withdrawn')).toBeNull();
  });
});
