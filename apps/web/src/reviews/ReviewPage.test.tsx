import type { ArtifactView, FileDiff, FolderView } from '@mcp/contracts';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, reviewItem, versionView } from '../../test/fixtures.ts';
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
  message: 'Add the rollback step',
  createdAt: '2026-12-05T09:30:00Z',
});
const patch = [
  'Index: SKILL.md',
  '===================================================================',
  '--- SKILL.md',
  '+++ SKILL.md',
  '@@ -1,1 +1,2 @@',
  ' # Deploy',
  '+Rollback',
  '',
].join('\n');
const diffs: FileDiff[] = [
  { path: 'SKILL.md', status: 'modified', patch },
  { path: 'logo.png', status: 'modified', patch: null },
];

interface Calls {
  diffs: string[];
  posts: { action: string; body: unknown }[];
  views: number;
  queues: number;
}

function setup(
  view: ArtifactView = artifactView({ hasPending: true, pending }),
  folders: FolderView[] = [folderView({ canReview: true })],
  post: () => Response = () =>
    HttpResponse.json({
      kind: 'skill',
      slug: 'deploy-docker',
      version: { ...pending, number: 2, state: 'published' },
    }),
): Calls {
  const calls: Calls = { diffs: [], posts: [], views: 0, queues: 0 };
  server.use(
    ...artifactPageHandlers(folders),
    http.get('/api/artifacts/skill/deploy-docker', () => {
      calls.views += 1;
      return HttpResponse.json(view);
    }),
    http.get('/api/artifacts/skill/deploy-docker/diff', ({ request }) => {
      calls.diffs.push(new URL(request.url).search);
      return HttpResponse.json(diffs);
    }),
    http.get('/api/reviews', () => {
      calls.queues += 1;
      return HttpResponse.json([reviewItem()]);
    }),
    http.post('/api/artifacts/skill/deploy-docker/:action', async ({ request, params }) => {
      calls.posts.push({ action: String(params.action), body: await request.json() });
      return post();
    }),
  );
  return calls;
}

const open = (path = '/reviews/skill/deploy-docker') => renderWithApp(routes, { route: path });

/** Resolvers of the gates a test holds a response behind. */
const gateOpen: (() => void)[] = [];

/** As the server: from the answer to the decision on, there is no version that waits. */
function decided(answer: () => Response) {
  const calls = setup(undefined, undefined, answer);
  const late: string[] = [];
  const gone = () => calls.posts.length > 0;
  const about = (what: string, there: object) =>
    http.get(`/api/artifacts/skill/deploy-docker/${what}`, () => {
      if (!gone()) return HttpResponse.json(there);
      late.push(what);
      return errorResponse(404, 'not_found', 'no version waits for review');
    });
  server.use(
    about('diff', diffs),
    about('checks', { high: 0, warnings: 0, findings: [] }),
    http.get('/api/artifacts/skill/deploy-docker', () =>
      HttpResponse.json(
        gone() ? artifactView({ version: 2 }) : artifactView({ hasPending: true, pending }),
      ),
    ),
  );
  return late;
}

describe('ReviewPage', () => {
  it('shows the diff from the current version to the pending one', async () => {
    signIn('member', 'u2');
    const calls = setup();
    open();
    expect(await screen.findByText(/Submitted by Anna on/)).toBeTruthy();
    expect(screen.getByText('Add the rollback step')).toBeTruthy();
    expect(await screen.findByText('Rollback')).toBeTruthy();
    expect(screen.getByText('logo.png')).toBeTruthy();
    expect(calls.diffs).toEqual(['?from=1&to=pending']);
  });

  it('shows what the content checks found in the pending version, and a refused approval', async () => {
    signIn('member', 'u2');
    const refusal = 'refused by the content checks: SKILL.md:2: hidden text (tag-characters)';
    setup(undefined, undefined, () => errorResponse(422, 'content_refused', refusal));
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/checks', ({ request }) => {
        expect(new URL(request.url).search).toBe('?version=pending');
        return HttpResponse.json({
          high: 1,
          warnings: 0,
          findings: [
            {
              rule: 'tag-characters',
              severity: 'high',
              path: 'SKILL.md',
              line: 2,
              description: 'hidden text',
            },
          ],
        });
      }),
    );
    open();
    expect(await screen.findByText('SKILL.md:2')).toBeTruthy();
    await screen.findByText('Rollback');
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }));
    expect(await screen.findByText(refusal)).toBeTruthy();
  });

  it('diffs from version 0 when nothing is published', async () => {
    signIn('member', 'u2');
    const calls = setup(
      artifactView({
        version: null,
        current: null,
        entry: null,
        hasPending: true,
        pending: { ...pending, baseVersion: 0 },
      }),
    );
    open();
    await screen.findByText('Rollback');
    expect(calls.diffs).toEqual(['?from=0&to=pending']);
  });

  it('approve sends the shown versionId and the note, toasts the number and returns to the queue', async () => {
    signIn('member', 'u2');
    const calls = setup();
    const { user, router } = open();
    await user.type(await screen.findByLabelText('Note (optional)'), 'Looks good');
    expect(screen.getByText('1990 characters left')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Approve' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/reviews'));
    expect(calls.posts).toEqual([
      { action: 'approve', body: { versionId: PENDING_ID, note: 'Looks good' } },
    ]);
    expect(await screen.findByText('Version 2 published')).toBeTruthy();
  });

  it('reject without a note sends only the versionId', async () => {
    signIn('member', 'u2');
    const calls = setup(undefined, undefined, () =>
      HttpResponse.json({
        kind: 'skill',
        slug: 'deploy-docker',
        version: { ...pending, state: 'rejected' },
      }),
    );
    const { user, router } = open();
    await user.click(await screen.findByRole('button', { name: 'Reject' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/reviews'));
    expect(calls.posts).toEqual([{ action: 'reject', body: { versionId: PENDING_ID } }]);
    expect(await screen.findByText('Version rejected')).toBeTruthy();
  });

  describe('a version that no longer waits is not asked about again', () => {
    it.each([
      ['Approve', 'published', 'Version 2 published'],
      ['Reject', 'rejected', 'Version rejected'],
    ])('after %s, and no failure shows', async (button, state, says) => {
      signIn('member', 'u2');
      const late = decided(() =>
        HttpResponse.json({
          kind: 'skill',
          slug: 'deploy-docker',
          version: { ...pending, number: state === 'published' ? 2 : null, state },
        }),
      );
      const { user, router } = open();
      await screen.findByText('Rollback');
      const alerts: string[] = [];
      const watch = new MutationObserver(() => {
        for (const alert of screen.queryAllByRole('alert')) alerts.push(alert.textContent ?? '');
        if (screen.queryByText(/no version waits/)) alerts.push('no version waits');
      });
      watch.observe(document.body, { subtree: true, childList: true, characterData: true });
      await user.click(screen.getByRole('button', { name: button }));
      expect(await screen.findByText(says)).toBeTruthy();
      await waitFor(() => expect(router.state.location.pathname).toBe('/reviews'));
      watch.disconnect();
      expect(late).toEqual([]);
      expect(alerts).toEqual([]);
    });

    it('when somebody else has decided on it', async () => {
      signIn('member', 'u2');
      const text = 'skill "deploy-docker" has no pending version';
      const late = decided(() => errorResponse(409, 'no_pending', text));
      const { user } = open();
      await screen.findByText('Rollback');
      await user.click(screen.getByRole('button', { name: 'Approve' }));
      expect(await screen.findByText('Nothing is waiting for review')).toBeTruthy();
      expect(screen.getByText(text)).toBeTruthy();
      expect(late).toEqual([]);
    });
  });

  it('an approval refused as stale shows the server message and refetches', async () => {
    signIn('member', 'u2');
    const calls = setup(undefined, undefined, () =>
      errorResponse(409, 'version_conflict', 'Version 2 was published meanwhile'),
    );
    const { user, router } = open();
    await user.click(await screen.findByRole('button', { name: 'Approve' }));
    expect(await screen.findByText('Version 2 was published meanwhile')).toBeTruthy();
    expect(screen.getAllByRole('alert').length).toBeGreaterThan(0);
    expect(router.state.location.pathname).toBe('/reviews/skill/deploy-docker');
    await waitFor(() => expect(calls.views).toBeGreaterThan(1));
  });

  it('a version replaced meanwhile (no_pending) says so', async () => {
    signIn('member', 'u2');
    setup(undefined, undefined, () =>
      errorResponse(409, 'no_pending', 'This version is no longer waiting for review'),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Reject' }));
    expect(await screen.findByText('This version is no longer waiting for review')).toBeTruthy();
  });

  it('a 403 shows the server text', async () => {
    signIn('member', 'u2');
    setup(undefined, undefined, () =>
      errorResponse(403, 'forbidden', 'You cannot approve your own version'),
    );
    const { user } = open();
    await user.click(await screen.findByRole('button', { name: 'Approve' }));
    expect(await screen.findByText('You cannot approve your own version')).toBeTruthy();
  });

  it('the author (non-admin) sees the diff but no Approve or Reject', async () => {
    signIn('member', 'u1');
    setup();
    open();
    await screen.findByText('Rollback');
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull();
  });

  it('an admin who is the author may review', async () => {
    signIn('admin', 'u1');
    setup();
    open();
    expect(await screen.findByRole('button', { name: 'Approve' })).toBeTruthy();
  });

  it('a member without the review right sees no buttons', async () => {
    signIn('member', 'u2');
    setup(undefined, [folderView({ canReview: false })]);
    open();
    await screen.findByText('Rollback');
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
  });

  it.each([
    ['an archived artifact', { status: 'archived' as const }, folderView({ canReview: true })],
    ['an archived folder', {}, folderView({ canReview: true, status: 'archived' })],
  ])(
    'in %s shows the diff and an archived notice instead of Approve and Reject',
    async (_, extra, folder) => {
      signIn('admin', 'u2');
      setup(artifactView({ hasPending: true, pending, ...extra }), [folder]);
      open();
      await screen.findByText('Rollback');
      expect(
        await screen.findByText('This artifact or its folder is archived: restore it to review'),
      ).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull();
    },
  );

  it('nothing pending says so and requests no diff', async () => {
    signIn('member', 'u2');
    const calls = setup(artifactView());
    open();
    expect(await screen.findByText('Nothing is waiting for review')).toBeTruthy();
    expect(calls.diffs).toEqual([]);
  });

  it('an unknown kind in the URL shows the not-found page without a request', async () => {
    signIn('member', 'u2');
    const calls = setup();
    open('/reviews/widget/deploy-docker');
    expect(await screen.findByText('Page not found')).toBeTruthy();
    expect(calls.views).toBe(0);
    expect(calls.diffs).toEqual([]);
  });

  it('a hidden artifact is not found', async () => {
    signIn('member', 'u2');
    setup();
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(404, 'not_found')),
    );
    open();
    expect(await screen.findByText('Skill not found')).toBeTruthy();
  });

  it('counts the note in code points, not UTF-16 units, and has no maxLength', async () => {
    signIn('member', 'u2');
    const calls = setup();
    const { user } = open();
    const note = await screen.findByLabelText<HTMLTextAreaElement>('Note (optional)');
    expect(note.maxLength).toBe(-1);
    fireEvent.change(note, { target: { value: '😀'.repeat(2000) } });
    expect(screen.getByText('0 characters left')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Approve' }));
    await waitFor(() => expect(calls.posts).toHaveLength(1));
  });

  it('a note over 2000 code points is refused in the form before any request', async () => {
    signIn('member', 'u2');
    const calls = setup();
    const { user } = open();
    const note = await screen.findByLabelText('Note (optional)');
    fireEvent.change(note, { target: { value: '😀'.repeat(2001) } });
    await user.click(screen.getByRole('button', { name: 'Reject' }));
    expect(await screen.findByText('The note is at most 2000 characters')).toBeTruthy();
    expect(calls.posts).toEqual([]);
  });

  it('approve waits for the diff it decides on, reject does not', async () => {
    signIn('member', 'u2');
    setup();
    gateOpen.length = 0;
    const gate = new Promise<void>((resolve) => {
      gateOpen.push(resolve);
    });
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/diff', async () => {
        await gate;
        return HttpResponse.json(diffs);
      }),
    );
    open();
    const approve = await screen.findByRole<HTMLButtonElement>('button', { name: 'Approve' });
    const reject = screen.getByRole<HTMLButtonElement>('button', { name: 'Reject' });
    expect(approve.disabled).toBe(true);
    // Rejecting needs no diff on screen: only approving does.
    expect(reject.disabled).toBe(false);
    gateOpen[0]?.();
    await screen.findByText('Rollback');
    await waitFor(() => expect(approve.disabled).toBe(false));
    expect(reject.disabled).toBe(false);
  });

  it('a diff that failed to load leaves nothing to approve', async () => {
    signIn('member', 'u2');
    setup();
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/diff', () =>
        errorResponse(500, 'internal', 'boom'),
      ),
    );
    open();
    const approve = await screen.findByRole<HTMLButtonElement>('button', { name: 'Approve' });
    await screen.findAllByRole('alert');
    expect(approve.disabled).toBe(true);
  });

  it('a diff that failed to load still lets the reviewer reject, and can be retried', async () => {
    signIn('member', 'u2');
    const calls = setup();
    let failures = 1;
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/diff', () => {
        if (failures > 0) {
          failures -= 1;
          return errorResponse(500, 'internal', 'boom');
        }
        return HttpResponse.json(diffs);
      }),
    );
    const { user } = open();
    const retry = await screen.findByRole('button', { name: 'Load the changes again' });
    const approve = screen.getByRole<HTMLButtonElement>('button', { name: 'Approve' });
    const reject = screen.getByRole<HTMLButtonElement>('button', { name: 'Reject' });
    expect(approve.disabled).toBe(true);
    expect(reject.disabled).toBe(false);
    await user.click(retry);
    await screen.findByText('Rollback');
    await waitFor(() => expect(approve.disabled).toBe(false));
    expect(screen.queryByRole('button', { name: 'Load the changes again' })).toBeNull();
    await user.click(reject);
    await screen.findByText('Version rejected');
    expect(calls.posts).toEqual([{ action: 'reject', body: { versionId: PENDING_ID } }]);
  });
});
