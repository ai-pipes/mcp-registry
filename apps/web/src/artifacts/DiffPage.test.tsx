import type {
  ArtifactView,
  ContentChecks,
  FileDiff,
  FolderView,
  VersionView,
} from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const API = '/api/artifacts/:kind/deploy-docker';
const VIEW_KEY = artifactKeys.view('skill', 'deploy-docker');
const CLEAN: ContentChecks = { high: 0, warnings: 0, findings: [] };
const FOUND: ContentChecks = {
  high: 1,
  warnings: 0,
  findings: [
    {
      path: 'scripts/run me.sh',
      line: 4,
      rule: 'pipe-to-shell',
      severity: 'high',
      description: 'Runs what it downloads',
    },
  ],
};

const file = (line: string): FileDiff[] => [
  { path: 'SKILL.md', status: 'modified', patch: `@@ -1,1 +1,1 @@\n-old line\n+${line}\n` },
];

const published = (n: number, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-00000000010${n}`,
    number: n,
    message: `Change number ${n}`,
    publishedAt: `2026-12-0${n}T10:00:00Z`,
    ...over,
  });

/** A version that waits; its author, message and line in the changes have its letter. */
const waiting = (letter: string, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-0000000000a${letter.charCodeAt(0) - 65}`,
    number: null,
    state: 'pending',
    baseVersion: 3,
    authorId: `author-${letter}`,
    authorName: `Author ${letter}`,
    message: `Message ${letter}`,
    publishedAt: null,
    createdAt: '2026-12-24T10:00:00Z',
    ...over,
  });

interface World {
  /** The current version; null when nothing is published. */
  current?: number | null;
  pending?: VersionView | null;
  view?: Partial<ArtifactView>;
  folder?: Partial<FolderView>;
  checks?: ContentChecks;
}

/** The page's answers. As on the server, a comparison is of what waits when it is asked for. */
function setup({
  current = 3,
  pending = null,
  view = {},
  folder = {},
  checks = CLEAN,
}: World = {}) {
  const world = { current, pending, checks, diffs: [] as string[], versions: [] as string[] };
  server.use(
    ...artifactPageHandlers([folderView(folder)]),
    http.get(API, () =>
      HttpResponse.json(
        artifactView({
          version: world.current,
          current: world.current === null ? null : published(world.current),
          pending: world.pending,
          ...view,
        }),
      ),
    ),
    http.get(`${API}/versions/:n`, ({ params }) => {
      world.versions.push(String(params['n']));
      return HttpResponse.json(published(Number(params['n'])));
    }),
    http.get(`${API}/checks`, () => HttpResponse.json(world.checks)),
    http.get(`${API}/diff`, ({ request }) => {
      const { search, searchParams } = new URL(request.url);
      world.diffs.push(search);
      if (searchParams.get('to') !== 'pending') return HttpResponse.json(file('new line'));
      return world.pending
        ? HttpResponse.json(file(`line of ${world.pending.authorName}`))
        : errorResponse(404, 'not_found', 'skill "deploy-docker" has no pending version');
    }),
  );
  return world;
}

const open = (search: string, section = 'skills') =>
  renderWithApp(routes, { route: `/${section}/deploy-docker/diff${search}` });
const title = (name: string) => screen.findByRole('heading', { level: 1, name });
const href = (name: string) => screen.getByRole('link', { name }).getAttribute('href');
const expectBothWays = () => {
  expect(href('deploy-docker')).toBe('/skills/deploy-docker');
  expect(href('History of deploy-docker')).toBe('/skills/deploy-docker/history');
};
const rightsCame = (queryClient: ReturnType<typeof open>['queryClient']) =>
  waitFor(() =>
    expect(queryClient.getQueryData(artifactKeys.folderList('all'))).not.toBeUndefined(),
  );

const noop = () => {};

/** For an answer that waits for `held` until `release`. */
function hold() {
  const hand = { release: noop };
  const held = new Promise<void>((resolve) => {
    hand.release = resolve;
  });
  return { held, release: () => hand.release() };
}

/** Every state of the page in which the changes of one stand under the name of another. */
function watchMismatch() {
  const seen: string[] = [];
  const look = () => {
    const text = document.body.textContent;
    const author = /Author (\w), Dec/.exec(text)?.[1];
    const line = /line of Author (\w)/.exec(text)?.[1];
    if (line !== undefined && author !== line) seen.push(`${line} under ${author}`);
  };
  const observer = new MutationObserver(look);
  observer.observe(document.body, { childList: true, subtree: true, characterData: true });
  return { seen, stop: () => observer.disconnect() };
}

describe('the title of a comparison', () => {
  const A = waiting('A');
  it.each<[string, string, World]>([
    ['?from=1&to=3', 'From version 1 to version 3', {}],
    ['?from=0&to=1', 'What version 1 brought', {}],
    ['?from=0&to=3', 'From nothing to version 3', {}],
    ['?from=3&to=pending', 'What the waiting version changes', { pending: A }],
    ['?from=0&to=pending', 'The first version, waiting for review', { pending: A, current: null }],
    ['?from=2&to=pending', 'From version 2 to the waiting version', { pending: A }],
    ['?from=0&to=pending', 'From nothing to the waiting version', { pending: A }],
  ])('%s: %s', async (search, name, state) => {
    signIn();
    const world = setup(state);
    open(search);
    expect(await title(name)).toBeTruthy();
    expect(await screen.findByRole('heading', { level: 2, name: 'SKILL.md' })).toBeTruthy();
    expect(world.diffs).toEqual([search]);
  });
});

describe('two published versions', () => {
  it('says who wrote the newer one, when and why, over the changes', async () => {
    signIn();
    const world = setup();
    open('?from=1&to=2');
    await title('From version 1 to version 2');
    expect(await screen.findByText(/Change number 2/)).toBeTruthy();
    expect(screen.getByText(/Change number 2/).textContent).toBe('Anna, Dec 2: “Change number 2”');
    expect(await screen.findByText('new line')).toBeTruthy();
    expect(screen.getByText('1 file changed')).toBeTruthy();
    expect(world.versions).toEqual(['2']);
    expect(href('History of deploy-docker')).toBe('/skills/deploy-docker/history');
    expect(screen.queryByRole('link', { name: 'Review' })).toBeNull();
  });

  it('names the version a restored one came from, not the message of the server', async () => {
    signIn();
    setup();
    server.use(
      http.get(`${API}/versions/2`, () =>
        HttpResponse.json(
          published(2, { message: 'Rollback to version 1', restoredFrom: 1, authorName: null }),
        ),
      ),
    );
    open('?from=1&to=2');
    expect((await screen.findByText(/Restored from version 1/)).textContent).toBe(
      'Unknown user, Dec 2. Restored from version 1.',
    );
    expect(screen.queryByText(/Rollback/)).toBeNull();
  });

  it('shows hidden characters of the name, the author and the message', async () => {
    signIn();
    setup({ view: { name: 'dep\u202Eloy' } });
    server.use(
      http.get(`${API}/versions/2`, () =>
        HttpResponse.json(published(2, { message: 'a\u202Eb', authorName: 'An\u200Bna' })),
      ),
    );
    open('?from=1&to=2');
    await screen.findByText(/Dec 2/);
    const text = screen.getByRole('main').textContent;
    expect(text).not.toMatch(/[\u202E\u200B]/);
    expect(text.match(/202E/g)).toHaveLength(3);
    expect(text).toContain('200B');
  });

  it('shows the changes also when it is not known who wrote them', async () => {
    signIn();
    setup();
    server.use(http.get(`${API}/versions/2`, () => errorResponse(400, 'internal'), { once: true }));
    const { user } = open('?from=1&to=2');
    expect(await screen.findByText('Who wrote this version could not be loaded')).toBeTruthy();
    expect(await screen.findByText('new line')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText(/Change number 2/)).toBeTruthy();
    expect(screen.queryByText('Who wrote this version could not be loaded')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('says that they are the same', async () => {
    signIn();
    setup();
    server.use(
      http.get(`${API}/diff`, () =>
        HttpResponse.json([{ path: 'SKILL.md', status: 'unchanged', patch: null }]),
      ),
    );
    open('?from=1&to=2');
    expect(await screen.findByText('These versions have the same content.')).toBeTruthy();
  });

  it('says that the changes could not be loaded, and tries again', async () => {
    signIn();
    setup();
    server.use(http.get(`${API}/diff`, () => errorResponse(400, 'internal'), { once: true }));
    const { user } = open('?from=1&to=2');
    expect(await screen.findByText('The changes could not be loaded')).toBeTruthy();
    expect(await screen.findByText(/Change number 2/)).toBeTruthy();
    expect(screen.queryByText('These versions have the same content.')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('new line')).toBeTruthy();
    expect(screen.queryByText('The changes could not be loaded')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('keeps the changes when a refresh fails', async () => {
    signIn();
    setup();
    const { queryClient } = open('?from=1&to=2');
    await screen.findByText('new line');
    server.use(http.get(`${API}/diff`, () => errorResponse(400, 'internal')));
    await queryClient.invalidateQueries({ queryKey: VIEW_KEY });
    expect(await screen.findByText('The changes may be out of date')).toBeTruthy();
    expect(screen.getByText('new line')).toBeTruthy();
  });

  it('a version that is not there leads to the history', async () => {
    signIn();
    setup();
    server.use(
      http.get(`${API}/versions/9`, () => errorResponse(404, 'not_found', 'no version 9')),
      http.get(`${API}/diff`, () => errorResponse(404, 'not_found', 'no version 9')),
    );
    open('?from=1&to=9');
    expect(await screen.findByText('No such version')).toBeTruthy();
    expect(screen.getByText('deploy-docker has versions 1 to 3.')).toBeTruthy();
    expect(href('Open the history')).toBe('/skills/deploy-docker/history');
    expectBothWays();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('of what was never published lead to its page, not to a history', async () => {
    signIn();
    setup({ current: null });
    server.use(http.get(`${API}/diff`, () => errorResponse(404, 'not_found', 'no version 1')));
    open('?from=0&to=1');
    expect(await screen.findByText('No such version')).toBeTruthy();
    expect(href('Open the skill')).toBe('/skills/deploy-docker');
    expect(screen.queryByRole('link', { name: /history/i })).toBeNull();
  });

  it('keeps the focus when trying again finds no such version', async () => {
    signIn();
    setup();
    server.use(
      http.get(`${API}/diff`, () => errorResponse(400, 'internal'), { once: true }),
      http.get(`${API}/diff`, () => errorResponse(404, 'not_found', 'no version 1')),
    );
    const { user } = open('?from=1&to=2');
    await user.click(await screen.findByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No such version')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('does not miss the author of a version that is not there', async () => {
    signIn();
    setup();
    const answer = hold();
    server.use(
      http.get(`${API}/versions/9`, () => errorResponse(404, 'not_found', 'no version 9')),
      http.get(`${API}/diff`, async () => {
        await answer.held;
        return errorResponse(400, 'internal');
      }),
    );
    const { queryClient } = open('?from=1&to=9');
    const key = artifactKeys.version('skill', 'deploy-docker', 9);
    await waitFor(() => expect(queryClient.getQueryState(key)?.status).toBe('error'));
    await title('From version 1 to version 9');
    expect(screen.queryByRole('alert')).toBeNull();
    answer.release();
    expect(await screen.findByText('The changes could not be loaded')).toBeTruthy();
    expect(screen.queryByText('Who wrote this version could not be loaded')).toBeNull();
  });

  it('does not miss the author while the changes are loading', async () => {
    signIn();
    setup();
    const answer = hold();
    server.use(
      http.get(`${API}/versions/2`, () => errorResponse(400, 'internal')),
      http.get(`${API}/diff`, async () => {
        await answer.held;
        return HttpResponse.json(file('new line'));
      }),
    );
    const { queryClient } = open('?from=1&to=2');
    const key = artifactKeys.version('skill', 'deploy-docker', 2);
    await waitFor(() => expect(queryClient.getQueryState(key)?.status).toBe('error'));
    expect(screen.queryByRole('alert')).toBeNull();
    answer.release();
    expect(await screen.findByText('Who wrote this version could not be loaded')).toBeTruthy();
  });

  it('a skill that is missing is not found', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.get(API, () => errorResponse(404, 'not_found', 'gone')),
    );
    open('?from=1&to=2');
    expect(await screen.findByText('Skill not found')).toBeTruthy();
  });
});

describe('a finding of the checks', () => {
  it.each([
    ['an earlier version', 2, '?file=scripts%2Frun%20me.sh&version=2'],
    ['the current version', 3, '?file=scripts%2Frun%20me.sh'],
  ])('leads to the file of %s', async (_, to, search) => {
    signIn();
    setup({ checks: FOUND });
    open(`?from=1&to=${to}`);
    const link = await screen.findByRole('link', { name: /scripts\/run me\.sh/ });
    expect(link.getAttribute('href')).toBe(`/skills/deploy-docker${search}`);
  });

  it('only names the file of the waiting version, which cannot be opened', async () => {
    signIn();
    setup({ checks: FOUND, pending: waiting('A') });
    open('?from=3&to=pending');
    expect(await screen.findByText(/scripts\/run me\.sh/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: /scripts/ })).toBeNull();
  });
});

describe('the waiting version', () => {
  it('says whose it is, and leads back to the skill', async () => {
    signIn();
    setup({ pending: waiting('A') });
    open('?from=3&to=pending');
    expect((await screen.findByText(/Message A/)).textContent).toBe(
      'Author A, Dec 24: “Message A”',
    );
    expect(await screen.findByText('line of Author A')).toBeTruthy();
    expectBothWays();
  });

  it('that is the first one has no history to lead to', async () => {
    signIn();
    setup({ current: null, pending: waiting('A') });
    open('?from=0&to=pending');
    expect(await screen.findByText('line of Author A')).toBeTruthy();
    expect(href('deploy-docker')).toBe('/skills/deploy-docker');
    expect(screen.queryByRole('link', { name: /history/i })).toBeNull();
  });

  it('offers Review to a reviewer', async () => {
    signIn();
    setup({ pending: waiting('A'), folder: { canReview: true } });
    open('?from=3&to=pending');
    expect((await screen.findByRole('link', { name: 'Review' })).getAttribute('href')).toBe(
      '/reviews/skill/deploy-docker',
    );
  });

  it.each<[string, World]>([
    ['who may not review', { pending: waiting('A') }],
    ['who wrote it', { pending: waiting('A', { authorId: 'u1' }), folder: { canReview: true } }],
    [
      'when the folder is archived',
      { pending: waiting('A'), folder: { canReview: true, status: 'archived' } },
    ],
    [
      'when the skill is archived',
      { pending: waiting('A'), folder: { canReview: true }, view: { status: 'archived' } },
    ],
  ])('does not offer Review to somebody %s', async (_, state) => {
    signIn();
    setup(state);
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('line of Author A');
    await rightsCame(queryClient);
    expect(screen.queryByRole('link', { name: 'Review' })).toBeNull();
  });

  it('says when it is not known who may review', async () => {
    signIn();
    setup({ pending: waiting('A') });
    server.use(http.get('/api/folders', () => errorResponse(400, 'internal')));
    open('?from=3&to=pending');
    expect(await screen.findByText('What you may do here could not be loaded')).toBeTruthy();
    expect(await screen.findByText('line of Author A')).toBeTruthy();
  });

  it('is not there: nothing is compared', async () => {
    signIn();
    const world = setup();
    open('?from=3&to=pending');
    expect(await screen.findByText('Nothing waits for review now')).toBeTruthy();
    expect(href('Open the skill')).toBe('/skills/deploy-docker');
    expect(world.diffs).toEqual([]);
  });

  it('is not denied when a refresh has failed', async () => {
    signIn();
    setup();
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('Nothing waits for review now');
    server.use(http.get(API, () => errorResponse(400, 'internal')));
    await queryClient.invalidateQueries({ queryKey: VIEW_KEY });
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText('Nothing waits for review now')).toBeNull();
    expect(screen.queryByText(/No version that you can see/)).toBeNull();
    expect(href('deploy-docker')).toBe('/skills/deploy-docker');
  });

  it.each([
    ['approved', 4],
    ['withdrawn', 3],
  ])('is %s while its changes are on the screen', async (_, version) => {
    signIn();
    const world = setup({ pending: waiting('A') });
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('line of Author A');
    world.pending = null;
    world.current = version;
    await queryClient.refetchQueries({ queryKey: [...VIEW_KEY, 'diff'], type: 'active' });
    expect(await screen.findByText('Nothing waits for review now')).toBeTruthy();
    expect(screen.queryByText(/Author A/)).toBeNull();
  });

  it('has gone when the changes are tried again: the focus stays on the page', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    server.use(http.get(`${API}/diff`, () => errorResponse(400, 'internal'), { once: true }));
    const { user } = open('?from=3&to=pending');
    const again = await screen.findByRole('button', { name: 'Try again' });
    world.pending = null;
    await user.click(again);
    expect(await screen.findByText('Nothing waits for review now')).toBeTruthy();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('waits on while another version is published: the title follows', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('line of Author A');
    await title('What the waiting version changes');
    world.current = 4;
    await queryClient.refetchQueries({ queryKey: [...VIEW_KEY, 'diff'], type: 'active' });
    expect(await title('From version 3 to the waiting version')).toBeTruthy();
    expect(screen.getByText('line of Author A')).toBeTruthy();
  });

  it('a late answer about it does not bring the earlier current version back', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('line of Author A');
    // The checks read the artifact again too, and would put this right.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    const earlier = queryClient.getQueryData<ArtifactView>(VIEW_KEY)!;
    server.use(
      http.get(
        API,
        () => {
          // Read before version 4 was published, and answered after another read has told of it.
          world.current = 4;
          queryClient.setQueryData(VIEW_KEY, { ...earlier, version: 4, current: published(4) });
          return HttpResponse.json(earlier);
        },
        { once: true },
      ),
    );
    await queryClient.refetchQueries({ queryKey: [...VIEW_KEY, 'diff'], type: 'active' });
    expect(await title('From version 3 to the waiting version')).toBeTruthy();
    expect(queryClient.getQueryData<ArtifactView>(VIEW_KEY)?.version).toBe(4);
    expect(screen.getByText('line of Author A')).toBeTruthy();
  });

  it('is of a skill that has gone meanwhile: the skill is not found', async () => {
    signIn();
    setup({ pending: waiting('A') });
    const { queryClient } = open('?from=3&to=pending');
    await screen.findByText('line of Author A');
    server.use(http.get(API, () => errorResponse(404, 'not_found', 'gone')));
    await queryClient.refetchQueries({ queryKey: [...VIEW_KEY, 'diff'], type: 'active' });
    expect(await screen.findByText('Skill not found')).toBeTruthy();
    expect(screen.queryByText('No such version')).toBeNull();
  });

  it('has gone while the changes were read', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    server.use(
      http.get(
        `${API}/diff`,
        () => {
          world.pending = null;
          return errorResponse(404, 'not_found', 'no pending version');
        },
        { once: true },
      ),
    );
    open('?from=3&to=pending');
    expect(await screen.findByText('Nothing waits for review now')).toBeTruthy();
    expect(screen.queryByText('No such version')).toBeNull();
  });

  it('compared with a version that is not there', async () => {
    signIn();
    setup({ pending: waiting('A') });
    server.use(http.get(`${API}/diff`, () => errorResponse(404, 'not_found', 'no version 9')));
    open('?from=9&to=pending');
    expect(await screen.findByText('No such version')).toBeTruthy();
  });

  it('is replaced before its changes are read: the page shows the new one whole', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    server.use(
      http.get(
        `${API}/diff`,
        () => {
          world.pending = waiting('B');
          world.checks = FOUND;
          return HttpResponse.json(file('line of Author B'));
        },
        { once: true },
      ),
      // It answers for the new one, and later than the changes.
      http.get(
        `${API}/checks`,
        async () => {
          await delay(50);
          return HttpResponse.json(FOUND);
        },
        { once: true },
      ),
    );
    const { seen, stop } = watchMismatch();
    open('?from=3&to=pending');
    expect(await screen.findByText('line of Author B')).toBeTruthy();
    expect(screen.getByText(/Message B/)).toBeTruthy();
    expect(await screen.findByText('Runs what it downloads')).toBeTruthy();
    expect(screen.queryByText(/Message A/)).toBeNull();
    stop();
    expect(seen).toEqual([]);
  });

  it.each([['diff'], ['checks']] as const)(
    'is replaced while the page is open, and only the %s are read again',
    async (what) => {
      signIn();
      const world = setup({ pending: waiting('A') });
      const { queryClient } = open('?from=3&to=pending');
      await screen.findByText('line of Author A');
      const { seen, stop } = watchMismatch();
      world.pending = waiting('B');
      world.checks = FOUND;
      await queryClient.refetchQueries({ queryKey: [...VIEW_KEY, what], type: 'active' });
      expect(await screen.findByText('line of Author B')).toBeTruthy();
      expect(screen.getByText(/Message B/)).toBeTruthy();
      expect(await screen.findByText('Runs what it downloads')).toBeTruthy();
      stop();
      expect(seen).toEqual([]);
    },
  );

  it('takes nothing from what another page has read for it', async () => {
    signIn();
    const world = setup({ pending: waiting('A') });
    const { queryClient } = renderWithApp(routes, { route: '/skills/deploy-docker' });
    await screen.findByRole('link', { name: 'What changes' });
    // Another page reads the changes without asking whose they are.
    queryClient.setQueryData(
      artifactKeys.diff('skill', 'deploy-docker', 3, 'pending', waiting('A').id),
      file('line of Author B'),
    );
    const { seen, stop } = watchMismatch();
    screen.getByRole('link', { name: 'What changes' }).click();
    expect(await screen.findByText('line of Author A')).toBeTruthy();
    stop();
    expect(seen).toEqual([]);
    expect(world.diffs).toHaveLength(1);
  });

  it('shows its changes also when the checks fail', async () => {
    signIn();
    setup({ pending: waiting('A') });
    server.use(http.get(`${API}/checks`, () => errorResponse(400, 'internal')));
    open('?from=3&to=pending');
    expect(await screen.findByText('line of Author A')).toBeTruthy();
    expect(await screen.findByText(/The content checks did not run/)).toBeTruthy();
  });
});

it('compares versions of a subagent', async () => {
  signIn();
  setup({ checks: FOUND, view: { kind: 'subagent' } });
  open('?from=1&to=2', 'subagents');
  expect(await screen.findByText('new line')).toBeTruthy();
  expect(href('History of deploy-docker')).toBe('/subagents/deploy-docker/history');
  const link = await screen.findByRole('link', { name: /scripts\/run me\.sh/ });
  // Its page has the one file it consists of.
  expect(link.getAttribute('href')).toBe('/subagents/deploy-docker?version=2');
});

describe('a bad range', () => {
  it.each([
    [''],
    ['?from=1'],
    ['?to=3'],
    ['?from=-1&to=3'],
    ['?from=a&to=3'],
    ['?from=1.5&to=3'],
    ['?from=01&to=3'],
    ['?from=3&to=3'],
    ['?from=3&to=2'],
    ['?from=1&to=pending2'],
    ['?from=1&to=99999999999'],
  ])('%s leads to the history, and nothing is compared', async (search) => {
    signIn();
    const world = setup();
    open(search);
    const main = within(await screen.findByRole('main'));
    expect(await main.findByText('Choose two versions to compare')).toBeTruthy();
    expect(href('Open the history')).toBe('/skills/deploy-docker/history');
    expectBothWays();
    expect(world.diffs).toEqual([]);
  });

  it('of what was never published leads to its page', async () => {
    signIn();
    setup({ current: null });
    open('');
    expect(await screen.findByText('Choose two versions to compare')).toBeTruthy();
    expect(href('Open the skill')).toBe('/skills/deploy-docker');
    expect(screen.queryByRole('link', { name: /history/i })).toBeNull();
  });
});
