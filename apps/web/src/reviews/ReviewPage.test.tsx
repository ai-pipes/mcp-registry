import type { ArtifactView, FileDiff, FolderView } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { z } from 'zod';
import { routes } from '@/app/routes.tsx';
import { formatShortDate } from '@/lib/format.ts';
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

const reviewed = folderView({ review: 'required', canReview: true });
const NOTHING = 'Nothing here waits for your review';

interface Calls {
  diffs: string[];
  posts: { action: string; body: unknown }[];
  views: number;
  queues: number;
}

function setup(
  view: ArtifactView = artifactView({ hasPending: true, pending }),
  folders: FolderView[] = [reviewed],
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

let app: ReturnType<typeof renderWithApp> | undefined;
const open = (path = '/reviews/skill/deploy-docker') =>
  (app = renderWithApp(routes, { route: path }));
// A request that is still under way would be answered, and counted, by the handlers of the next test.
afterEach(async () => {
  await waitFor(() => expect(app?.queryClient.isFetching() ?? 0).toBe(0));
  app = undefined;
});

const APPROVE = { name: 'Approve' };
const REJECT = { name: 'Reject' };
/** Off, and still in the order of the Tab key. */
const isOff = (button: HTMLElement) => button.getAttribute('aria-disabled') === 'true';
const approveWhenRead = async (user: ReturnType<typeof open>['user']) => {
  await screen.findByText('Rollback');
  await user.click(screen.getByRole('button', APPROVE));
};
const noteField = () => screen.findByLabelText<HTMLTextAreaElement>('Note for Anna');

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

const asSubagent = (view: ArtifactView) => {
  const at = '/api/artifacts/subagent/deploy-docker';
  server.use(
    http.get(at, () => HttpResponse.json({ ...view, kind: 'subagent' })),
    http.get(`${at}/diff`, () => HttpResponse.json(diffs)),
  );
};

describe('ReviewPage', () => {
  it('shows the diff from the current version to the pending one', async () => {
    signIn('member', 'u2');
    const calls = setup();
    open();
    expect(await screen.findByRole('heading', { level: 1, name: 'deploy-docker' })).toBeTruthy();
    const says = `An update of version 1 for General, sent by Anna on ${formatShortDate(pending.createdAt)}`;
    expect(
      screen.getByText((_, el) => el?.tagName === 'P' && el.textContent === says),
    ).toBeTruthy();
    expect(screen.getByText('Add the rollback step')).toBeTruthy();
    expect(
      screen.getByRole('link', { name: 'Open the current version' }).getAttribute('href'),
    ).toBe('/skills/deploy-docker');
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
    await user.type(await noteField(), 'Looks good');
    expect(
      screen.getByText('Optional. Anna reads it if you reject the version. 1990 characters left.'),
    ).toBeTruthy();
    await approveWhenRead(user);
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
      expect(await screen.findByText('Nothing here waits for your review')).toBeTruthy();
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
    await approveWhenRead(user);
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
    await approveWhenRead(user);
    expect(await screen.findByText('You cannot approve your own version')).toBeTruthy();
  });

  it('the author (non-admin) sees the diff but no Approve or Reject', async () => {
    signIn('member', 'u1');
    setup();
    open();
    await screen.findByText('Rollback');
    expect(await screen.findByRole('heading', { name: 'You wrote this version' })).toBeTruthy();
    expect(screen.getByText('Someone else who reviews General decides on it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull();
  });

  it('the author withdraws it after a question and goes to the page of the skill', async () => {
    signIn('member', 'u1');
    const calls = setup();
    const { user, router } = open();
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }));
    const question = await screen.findByRole('alertdialog', { name: 'Withdraw this version?' });
    expect(calls.posts).toEqual([]);
    await user.click(within(question).getByRole('button', { name: 'Withdraw' }));
    expect(await screen.findByText('Version withdrawn')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe('/skills/deploy-docker'));
    expect(calls.posts).toEqual([{ action: 'reject', body: { versionId: PENDING_ID } }]);
  });

  it('an admin who is the author may review, and is told so', async () => {
    signIn('admin', 'u1');
    setup();
    open();
    expect(await screen.findByRole('button', { name: 'Approve' })).toBeTruthy();
    expect(
      screen.getByText('You wrote it. As an administrator you may approve it yourself.'),
    ).toBeTruthy();
    expect(screen.getByText('Rejected, it is lost: you cannot open its text again.')).toBeTruthy();
    expect(screen.getByLabelText('Note')).toBeTruthy();
    expect(screen.getByText('Optional. 2000 characters left.')).toBeTruthy();
  });

  it('a member without the review right sees no buttons', async () => {
    signIn('member', 'u2');
    setup(undefined, [folderView({ review: 'required', canReview: false })]);
    open();
    await screen.findByText('Rollback');
    expect(await screen.findByRole('heading', { name: 'You do not review here' })).toBeTruthy();
    for (const name of ['Approve', 'Reject', 'Withdraw']) {
      expect(screen.queryByRole('button', { name })).toBeNull();
    }
  });

  it.each([
    [
      'artifact',
      { status: 'archived' as const },
      reviewed,
      'This skill is archived. It has to be restored before anyone can decide.',
    ],
    [
      'folder',
      {},
      folderView({ canReview: true, status: 'archived' }),
      'This folder is archived. An administrator has to restore it before anyone can decide.',
    ],
  ])(
    'in an archived %s the changes are shown, and what is to be done instead of a decision',
    async (_, extra, folder, says) => {
      signIn('admin', 'u2');
      setup(artifactView({ hasPending: true, pending, ...extra }), [folder]);
      open();
      await screen.findByText('Rollback');
      expect(await screen.findByText(says)).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'No decision now' })).toBeTruthy();
      for (const name of ['Approve', 'Reject', 'Withdraw']) {
        expect(screen.queryByRole('button', { name })).toBeNull();
      }
    },
  );

  it('nothing pending says so and requests no diff', async () => {
    signIn('member', 'u2');
    const calls = setup(artifactView());
    open();
    expect(await screen.findByText('Nothing here waits for your review')).toBeTruthy();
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
    const note = await noteField();
    expect(note.maxLength).toBe(-1);
    fireEvent.change(note, { target: { value: '😀'.repeat(2000) } });
    expect(screen.getByText(/ 0 characters left\.$/)).toBeTruthy();
    await approveWhenRead(user);
    await waitFor(() => expect(calls.posts).toHaveLength(1));
  });

  it('a note over 2000 code points is refused in the form before any request', async () => {
    signIn('member', 'u2');
    const calls = setup();
    const { user } = open();
    const note = await noteField();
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
    const approve = await screen.findByRole('button', { name: 'Approve' });
    const reject = screen.getByRole('button', { name: 'Reject' });
    expect(isOff(approve)).toBe(true);
    // Rejecting needs no diff on screen: only approving does.
    expect(isOff(reject)).toBe(false);
    gateOpen[0]?.();
    await screen.findByText('Rollback');
    await waitFor(() => expect(isOff(approve)).toBe(false));
    expect(isOff(reject)).toBe(false);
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
    const approve = await screen.findByRole('button', { name: 'Approve' });
    expect(await screen.findByText('The changes could not be loaded')).toBeTruthy();
    expect(isOff(approve)).toBe(true);
    // The button says why to a screen reader too.
    const why = screen.getByText(
      'You cannot approve what you have not seen. You can still reject it.',
    );
    expect(approve.getAttribute('aria-describedby')).toBe(why.id);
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
    const retry = await screen.findByRole('button', { name: 'Try again' });
    const approve = screen.getByRole('button', { name: 'Approve' });
    const reject = screen.getByRole('button', { name: 'Reject' });
    expect(isOff(approve)).toBe(true);
    expect(isOff(reject)).toBe(false);
    await user.click(retry);
    await screen.findByText('Rollback');
    await waitFor(() => expect(isOff(approve)).toBe(false));
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    await user.click(reject);
    await screen.findByText('Version rejected');
    expect(calls.posts).toEqual([{ action: 'reject', body: { versionId: PENDING_ID } }]);
  });

  describe('what approving does', () => {
    const first = {
      version: null,
      current: null,
      entry: null,
      hasPending: true,
      pending: { ...pending, baseVersion: 0 },
    };
    it('agents get an update of a skill at once', async () => {
      signIn('member', 'u2');
      setup();
      open();
      expect(
        await screen.findByText('Approved, it becomes version 2, and agents get it at once.'),
      ).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'What changes' })).toBeTruthy();
      expect(screen.queryByText(/will see it/)).toBeNull();
    });

    it('nothing of the kind is said of a subagent', async () => {
      signIn('member', 'u2');
      setup();
      asSubagent(artifactView({ hasPending: true, pending }));
      open('/reviews/subagent/deploy-docker');
      expect(await screen.findByText('Approved, it becomes version 2.')).toBeTruthy();
      await screen.findByText('Rollback');
      expect(document.body.textContent).not.toMatch(/agents get it/);
    });

    it.each([
      ['everyone', 'Everyone who can sign in will see it.'],
      ['restricted', 'Only some groups and people will see it.'],
      [undefined, null],
    ] as const)('who sees a first version: %s', async (audience, says) => {
      signIn('member', 'u2');
      setup(artifactView(first), [{ ...reviewed, ...(audience && { audience }) }]);
      open();
      expect(
        await screen.findByText('Approved, it becomes version 1, and agents get it at once.'),
      ).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'What is in it' })).toBeTruthy();
      expect(screen.getByText(/^A new skill for/)).toBeTruthy();
      expect(screen.queryByText(/will see it/)?.textContent ?? null).toBe(says);
    });
  });

  it.each([
    [1, 'It was made from version 1, and version 2 is published now.'],
    [0, 'It was made before anything was published, and version 2 is published now.'],
  ])(
    'one made from version %i, with version 2 published, can only be rejected',
    async (baseVersion, why) => {
      signIn('admin', 'u2');
      const calls = setup(
        artifactView({ version: 2, hasPending: true, pending: { ...pending, baseVersion } }),
      );
      const { user } = open();
      expect(await screen.findByText('This version can no longer be approved')).toBeTruthy();
      expect(
        screen.getByText(`${why} Reject it and ask Anna to send it again: their text is kept.`),
      ).toBeTruthy();
      await screen.findByText('Rollback');
      expect(calls.diffs).toEqual(['?from=2&to=pending']);
      expect(isOff(await screen.findByRole('button', APPROVE))).toBe(true);
      expect(screen.queryByText(/^Approved, it becomes/)).toBeNull();
      await user.click(screen.getByRole('button', APPROVE));
      await user.click(screen.getByRole('button', REJECT));
      await screen.findByText('Version rejected');
      expect(calls.posts).toEqual([{ action: 'reject', body: { versionId: PENDING_ID } }]);
    },
  );

  it('its author is told that a version made from an older one cannot be approved', async () => {
    signIn('member', 'u1');
    setup(artifactView({ version: 2, hasPending: true, pending }));
    open();
    expect(await screen.findByText('This version can no longer be approved')).toBeTruthy();
    expect(
      screen.getByText(/Send your text again first: once you withdraw it, you cannot open it\.$/),
    ).toBeTruthy();
    expect(await screen.findByRole('button', { name: 'Withdraw' })).toBeTruthy();
    expect(screen.queryByText(/decides on it/)).toBeNull();
  });

  it('says who can approve in a folder without the review', async () => {
    signIn('admin', 'u2');
    setup(undefined, [folderView({ canReview: true })]);
    const { user } = open();
    expect(await screen.findByText('General does not ask for reviews now')).toBeTruthy();
    expect(
      screen.getByText(
        'Only an administrator can approve this version. If anything newer is published first, nobody can.',
      ),
    ).toBeTruthy();
    await approveWhenRead(user);
    expect(await screen.findByText('Version 2 published')).toBeTruthy();
  });

  it('claims nothing of a folder that did not load, and a decision is still possible', async () => {
    signIn('member', 'u2');
    const calls = setup();
    server.use(http.get('/api/folders', () => errorResponse(500, 'internal')));
    const { user } = open();
    expect(await screen.findByText('What you may do here could not be loaded')).toBeTruthy();
    expect(screen.queryByText(/ask for reviews|will see it|archived/)).toBeNull();
    await approveWhenRead(user);
    await waitFor(() => expect(calls.posts).toHaveLength(1));
  });

  it.each([
    ['You do not review here', { canReview: false }],
    [
      'This folder is archived. An administrator has to restore it before anyone can decide.',
      { status: 'archived' as const },
    ],
  ])('rules that are out of date take no decision away: %s', async (says, rules) => {
    signIn('member', 'u2');
    setup(undefined, [{ ...reviewed, ...rules }]);
    const { queryClient } = open();
    expect(await screen.findByText(says)).toBeTruthy();
    expect(screen.queryByRole('button', APPROVE)).toBeNull();
    server.use(http.get('/api/folders', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: ['folders'] }));
    expect(await screen.findByText('What you may do here may be out of date')).toBeTruthy();
    expect(screen.getByRole('button', APPROVE)).toBeTruthy();
    expect(screen.getByRole('button', REJECT)).toBeTruthy();
    expect(screen.queryByText(says)).toBeNull();
    expect(screen.queryByText(/archived|decides on it/)).toBeNull();
  });

  it('a restored version is told in the words of the page', async () => {
    signIn('member', 'u2');
    setup(
      artifactView({
        hasPending: true,
        pending: { ...pending, restoredFrom: 1, message: 'Rollback to version 1' },
      }),
    );
    open();
    expect(await screen.findByText('Restored from version 1.')).toBeTruthy();
    expect(screen.queryByText(/Rollback to/)).toBeNull();
  });

  it('shows hidden characters of what the author wrote, and that there is no message', async () => {
    signIn('member', 'u2');
    const calls = setup(
      artifactView({ hasPending: true, pending: { ...pending, message: 'safe\u202Etext' } }),
    );
    const { unmount } = open();
    expect((await screen.findByText('U+202E')).tagName).toBe('MARK');
    expect(calls.posts).toEqual([]);
    unmount();
    setup(artifactView({ hasPending: true, pending: { ...pending, message: null } }));
    open();
    expect(await screen.findByText('No message.')).toBeTruthy();
  });

  it('says that the content checks found nothing', async () => {
    signIn('member', 'u2');
    setup();
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/checks', () =>
        HttpResponse.json({ high: 0, warnings: 0, findings: [] }),
      ),
    );
    open();
    expect(await screen.findByText('Content checks found nothing')).toBeTruthy();
  });

  describe('a version that is replaced while it is read', () => {
    const NEXT_ID = '00000000-0000-4000-8000-000000000003';
    const next = { ...pending, id: NEXT_ID, message: 'With a check' };
    const SWAPPED = 'Anna sent a newer version while you were reading';

    /** Anna sends `next` when the test calls `replace`; its changes come with `load`. */
    function replaceable() {
      const calls = setup();
      let now = pending;
      let load!: () => void;
      const loaded = new Promise<void>((resolve) => {
        load = resolve;
      });
      server.use(
        http.get('/api/artifacts/skill/deploy-docker', () =>
          HttpResponse.json(artifactView({ hasPending: true, pending: now })),
        ),
        http.get('/api/artifacts/skill/deploy-docker/diff', async () => {
          if (now.id === NEXT_ID) await loaded;
          return HttpResponse.json([
            {
              path: 'SKILL.md',
              status: 'modified',
              patch: patch.replace('+Rollback', `+${now.id}`),
            },
          ]);
        }),
        http.post('/api/artifacts/skill/deploy-docker/:action', async ({ request, params }) => {
          const body = z
            .object({ versionId: z.string() })
            .loose()
            .parse(await request.json());
          calls.posts.push({ action: String(params.action), body });
          return body.versionId === now.id
            ? HttpResponse.json({
                kind: 'skill',
                slug: 'deploy-docker',
                version: { ...now, number: 2, state: 'published' },
              })
            : errorResponse(409, 'no_pending', `no pending version "${body.versionId}"`);
        }),
      );
      return { calls, load, replace: () => (now = next) };
    }

    it('the new one is shown and said, the note stays, and Approve waits for its changes', async () => {
      signIn('member', 'u2');
      const { calls, load, replace } = replaceable();
      const { user, queryClient } = open();
      await screen.findByText(PENDING_ID);
      await user.type(await noteField(), 'Keep the example');
      expect(screen.queryByText(SWAPPED)).toBeNull();
      replace();
      await act(() =>
        queryClient.invalidateQueries({
          queryKey: ['artifacts', 'skill', 'deploy-docker'],
          exact: true,
        }),
      );
      expect(await screen.findByText(SWAPPED)).toBeTruthy();
      expect(
        screen.getByText('This is the newer one, with its own changes. Your note is still here.'),
      ).toBeTruthy();
      expect(screen.getByText('With a check')).toBeTruthy();
      expect(screen.queryByText(PENDING_ID)).toBeNull();
      const approve = screen.getByRole('button', APPROVE);
      expect(isOff(approve)).toBe(true);
      await user.click(approve);
      expect(calls.posts).toEqual([]);
      load();
      await screen.findByText(NEXT_ID);
      expect(screen.getByText(SWAPPED)).toBeTruthy();
      await waitFor(() => expect(isOff(approve)).toBe(false));
      await user.click(approve);
      expect(await screen.findByText('Version 2 published')).toBeTruthy();
      expect(calls.posts).toEqual([
        { action: 'approve', body: { versionId: NEXT_ID, note: 'Keep the example' } },
      ]);
    });

    it('is not said on arrival of one that is only remembered from a visit before', async () => {
      signIn('member', 'u2');
      const { load, replace } = replaceable();
      load();
      const { router } = open();
      await screen.findByText(PENDING_ID);
      await act(() => router.navigate('/reviews'));
      await screen.findByRole('heading', { level: 1, name: 'Reviews' });
      replace();
      await act(() => router.navigate('/reviews/skill/deploy-docker'));
      expect(await screen.findByText(NEXT_ID)).toBeTruthy();
      expect(screen.queryByText(SWAPPED)).toBeNull();
    });

    it('a note begun for one that is only remembered counts as reading it', async () => {
      signIn('member', 'u2');
      const { load, replace } = replaceable();
      load();
      const { router, user } = open();
      await screen.findByText(PENDING_ID);
      await act(() => router.navigate('/reviews'));
      await screen.findByRole('heading', { level: 1, name: 'Reviews' });
      let answer!: () => void;
      const slow = new Promise<void>((resolve) => {
        answer = resolve;
      });
      server.use(
        http.get('/api/artifacts/skill/deploy-docker', async () => {
          await slow;
          return HttpResponse.json(artifactView({ hasPending: true, pending: next }));
        }),
      );
      replace();
      await act(() => router.navigate('/reviews/skill/deploy-docker'));
      await user.type(await noteField(), 'Keep the example');
      expect(screen.queryByText(SWAPPED)).toBeNull();
      answer();
      expect(await screen.findByText(SWAPPED)).toBeTruthy();
      expect(
        screen.getByText('This is the newer one, with its own changes. Your note is still here.'),
      ).toBeTruthy();
      expect((await noteField()).value).toBe('Keep the example');
    });

    it('has a place that a screen reader knows before anything is said in it', async () => {
      signIn('member', 'u2');
      replaceable();
      open();
      await screen.findByText(PENDING_ID);
      const empty = screen.getAllByRole('status').filter((el) => el.textContent === '');
      expect(empty.map((el) => el.className)).toContain('empty:absolute');
    });

    it('Approve names the version that was shown, and its refusal and the note stay', async () => {
      signIn('member', 'u2');
      const { calls, load, replace } = replaceable();
      load();
      const { user } = open();
      await screen.findByText(PENDING_ID);
      await user.type(await noteField(), 'Fine');
      replace();
      await user.click(screen.getByRole('button', APPROVE));
      expect(await screen.findByText(`no pending version "${PENDING_ID}"`)).toBeTruthy();
      expect(calls.posts).toEqual([
        { action: 'approve', body: { versionId: PENDING_ID, note: 'Fine' } },
      ]);
      const about = 'About the earlier version';
      expect(await screen.findByText(SWAPPED)).toBeTruthy();
      expect(await screen.findByText(NEXT_ID)).toBeTruthy();
      const alert = screen.getByText(about).closest<HTMLElement>('[role="alert"]')!;
      expect(within(alert).getByText(`no pending version "${PENDING_ID}"`)).toBeTruthy();
      expect((await noteField()).value).toBe('Fine');
    });
  });

  it('a refresh that fails keeps the changes and the note, and does not say that nothing waits', async () => {
    signIn('member', 'u2');
    setup();
    const { user, queryClient } = open();
    await screen.findByText('Rollback');
    await user.type(await noteField(), 'Fine');
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(500, 'internal')),
      http.get('/api/artifacts/skill/deploy-docker/diff', () => errorResponse(500, 'internal')),
    );
    await act(() => queryClient.refetchQueries({ queryKey: ['artifacts'] }));
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.getByText('The changes may be out of date')).toBeTruthy();
    expect(screen.getByText('Rollback')).toBeTruthy();
    expect((await noteField()).value).toBe('Fine');
    expect(screen.queryByText(NOTHING)).toBeNull();
  });

  it('nothing waits is not said on an answer that is out of date', async () => {
    signIn('member', 'u2');
    setup(artifactView());
    const { queryClient } = open();
    await screen.findByText(NOTHING);
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(500, 'internal')),
    );
    await act(() => queryClient.refetchQueries({ queryKey: ['artifacts'] }));
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText(NOTHING)).toBeNull();
  });

  it('a version that did not load says so and leads back to the queue', async () => {
    signIn('member', 'u2');
    setup();
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(500, 'internal')),
    );
    open();
    expect(await screen.findByText('This version could not be loaded')).toBeTruthy();
    expect(within(screen.getByRole('main')).getByRole('link', { name: 'Reviews' })).toBeTruthy();
  });

  it('the focus stays on the page when the decision goes from it', async () => {
    signIn('member', 'u2');
    decided(() => errorResponse(409, 'no_pending', 'no pending version'));
    const { user } = open();
    await approveWhenRead(user);
    await screen.findByText(NOTHING);
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement?.contains(screen.getByText(NOTHING))).toBe(true);
  });

  it('a decision that is answered after the page was left does not take the person away', async () => {
    signIn('member', 'u2');
    setup();
    let answer!: () => void;
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.post('/api/artifacts/skill/deploy-docker/reject', async () => {
        await held;
        return HttpResponse.json({
          kind: 'skill',
          slug: 'deploy-docker',
          version: { ...pending, state: 'rejected' },
        });
      }),
    );
    const { user, router } = open();
    await user.click(await screen.findByRole('button', REJECT));
    await act(() => router.navigate('/skills/deploy-docker'));
    answer();
    expect(await screen.findByText('Version rejected')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/skills/deploy-docker');
  });
});
