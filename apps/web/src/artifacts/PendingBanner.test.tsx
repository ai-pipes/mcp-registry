import type { ArtifactView, FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { formatShortDate } from '@/lib/format.ts';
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
    expect(screen.queryByText(/waits for review/)).toBeNull();
  });

  const day = formatShortDate(pending.createdAt);
  const reviewed = folderView({ review: 'required' });
  const UNTIL = 'Agents keep the current one until a reviewer approves this.';
  it.each([
    [
      'a message',
      { message: 'Safer rules' },
      {},
      `Anna sent it on ${day}: “Safer rules”. ${UNTIL}`,
    ],
    ['no message', {}, {}, `Anna sent it on ${day}. ${UNTIL}`],
    [
      'the words of the server about a restored one',
      { message: 'Rollback to version 1', restoredFrom: 1 },
      {},
      `Anna sent it on ${day}. Restored from version 1. ${UNTIL}`,
    ],
    ['no name', { authorName: null }, {}, `Unknown user sent it on ${day}. ${UNTIL}`],
    ['an archived skill', {}, { status: 'archived' as const }, `Anna sent it on ${day}.`],
  ])('tells of the version with %s', async (_, version, view, says) => {
    signIn('member', 'u2');
    setup(artifactView({ hasPending: true, pending: { ...pending, ...version }, ...view }), [
      reviewed,
    ]);
    open();
    const title = await screen.findByText('A new version waits for review');
    await waitFor(() => expect(title.nextSibling?.textContent).toBe(says));
  });

  it('names the author and links to the diff from the current version', async () => {
    signIn('member', 'u2');
    setup(artifactView({ hasPending: true, pending }));
    open();
    expect(await screen.findByText(/^Anna sent it on/)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'What changes' }).getAttribute('href')).toBe(
      '/skills/deploy-docker/diff?from=1&to=pending',
    );
  });

  it('links to the diff from version 0 when nothing is published', async () => {
    signIn('member', 'u2');
    setup(
      artifactView({
        version: null,
        current: null,
        entry: null,
        hasPending: true,
        pending: { ...pending, baseVersion: 0 },
      }),
      [reviewed],
    );
    open();
    expect((await screen.findByRole('link', { name: 'Read it' })).getAttribute('href')).toBe(
      '/skills/deploy-docker/diff?from=0&to=pending',
    );
    expect(screen.getByText('The first version waits for review')).toBeTruthy();
    expect(screen.getByText(/Nobody gets it before a reviewer approves it\.$/)).toBeTruthy();
  });

  const unpublished = { version: null, current: null, entry: null };
  it.each([
    ['a new version', {}, 1],
    ['the first version', unpublished, 0],
  ])(
    'without a review, only an administrator can approve %s, and not once a newer one is there',
    async (_, over, baseVersion) => {
      signIn('member', 'u2');
      setup(artifactView({ hasPending: true, pending: { ...pending, baseVersion }, ...over }), [
        folderView({ review: 'none' }),
      ]);
      open();
      expect(
        await screen.findByText(
          /Only an administrator can approve this version\. If anything newer is published first, nobody can\.$/,
        ),
      ).toBeTruthy();
      expect(screen.queryByText(/a reviewer/)).toBeNull();
    },
  );

  it.each([
    ['a new version', {}, 1, /Agents keep the current one until this is approved\.$/],
    ['the first version', unpublished, 0, /Nobody gets it before it is approved\.$/],
  ])(
    'with rules that may be out of date it is not said who approves %s',
    async (_, over, baseVersion, says) => {
      signIn('member', 'u2');
      setup(artifactView({ hasPending: true, pending: { ...pending, baseVersion }, ...over }), [
        reviewed,
      ]);
      const { queryClient } = open();
      await screen.findByText(/^Anna sent it on .* a reviewer approves/);
      server.use(http.get('/api/folders', () => errorResponse(500, 'internal')));
      await act(() => queryClient.refetchQueries({ queryKey: artifactKeys.folders }));
      expect(await screen.findByText(says)).toBeTruthy();
      expect(screen.queryByText(/a reviewer|administrator can/)).toBeNull();
    },
  );

  it.each([
    [1, 'it was made from version 1, and version 2 is published now.'],
    [0, 'it was made before anything was published, and version 2 is published now.'],
  ])('says that one made from version %i can no longer be approved', async (baseVersion, why) => {
    signIn('admin', 'u2');
    setup(artifactView({ version: 2, hasPending: true, pending: { ...pending, baseVersion } }), [
      folderView({ canReview: true }),
    ]);
    open();
    const title = await screen.findByText('A new version waits for review');
    await waitFor(() =>
      expect(title.nextSibling?.textContent).toBe(
        `Anna sent it on ${day}. It can no longer be approved: ${why}`,
      ),
    );
    // It can still be rejected.
    expect(await screen.findByRole('link', { name: 'Review' })).toBeTruthy();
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
    await screen.findByText(/^Anna sent it on/);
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
    await screen.findByText(/^Anna sent it on/);
    expect(await screen.findByRole('link', { name: 'History' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Review' })).toBeNull());
    expect(screen.queryByRole('button', { name: 'Withdraw' })).toBeNull();
    expect(screen.getByRole('link', { name: 'What changes' })).toBeTruthy();
  });

  it('the author withdraws the pending version with its versionId', async () => {
    signIn('member', 'u1');
    const bodies = setup(artifactView({ hasPending: true, pending }));
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    const question = await screen.findByRole('alertdialog');
    expect(
      within(question).getByText(
        'It no longer waits for review, and you cannot open its text again. What is published now stays.',
      ),
    ).toBeTruthy();
    await user.click(within(question).getByRole('button', { name: 'Withdraw' }));
    expect(await screen.findByText('Version withdrawn')).toBeTruthy();
    expect(bodies).toEqual([{ path: 'reject', body: { versionId: PENDING_ID } }]);
  });

  it('before a first version is withdrawn it is said that nothing is published', async () => {
    signIn('member', 'u1');
    setup(
      artifactView({
        ...unpublished,
        hasPending: true,
        pending: { ...pending, baseVersion: 0 },
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    expect(
      within(await screen.findByRole('alertdialog')).getByText(
        'It no longer waits for review, and you cannot open its text again. Nothing is published.',
      ),
    ).toBeTruthy();
  });

  it('the withdrawn version leaves the page, and the focus stays on it', async () => {
    signIn('member', 'u1');
    let view = artifactView({ hasPending: true, pending });
    setup(view);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(view)),
      http.post('/api/artifacts/skill/deploy-docker/reject', () => {
        view = artifactView();
        return HttpResponse.json({ kind: 'skill', slug: 'deploy-docker', version: pending });
      }),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Withdraw' }),
    );
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(screen.queryByText(/waits for review/)).toBeNull();
    await waitFor(() =>
      expect(
        document.activeElement?.contains(
          screen.getByRole('heading', { level: 1, name: 'deploy-docker' }),
        ),
      ).toBe(true),
    );
    expect(document.activeElement).not.toBe(document.body);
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
