import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { http, HttpResponse, type JsonBodyType } from 'msw';
import { createElement, type ReactNode } from 'react';
import { describe, expect, it, vi } from 'vite-plus/test';
import {
  artifactSummary,
  artifactView,
  baseline,
  folderView,
  reviewItem,
  skillSetEntry,
  versionView,
} from '../../test/fixtures.ts';
import { errorResponse, foldersHandler, server } from '../../test/msw/handlers.ts';
import {
  invalidateArtifacts,
  useClearFolderPolicy,
  useCreateArtifact,
  useCreateFolder,
  useMoveArtifact,
  usePublishVersion,
  useRemoveBaseline,
  useRestoreVersion,
  useReview,
  useSetArtifactArchived,
  useSetBaseline,
  useSetFolderArchived,
  useSetFolderPolicy,
  useSetHidden,
  useSubscription,
  useUpdateFolder,
} from './artifactMutations.ts';
import {
  artifactKeys,
  artifactPath,
  diffPath,
  fileUrl,
  listPath,
  useArtifact,
  useAllActiveArtifacts,
  useArtifactPages,
  useArtifactText,
  useBaselines,
  useChoices,
  useDiff,
  useFolders,
  useHistory,
  useReviews,
  useSkillSet,
  useVersion,
  versionPath,
} from './artifacts.ts';

describe('paths', () => {
  it.each([
    ['a b#1.md', '/api/artifacts/skill/x/file?path=a%20b%231.md'],
    ['dir/%&+?.txt', '/api/artifacts/skill/x/file?path=dir%2F%25%26%2B%3F.txt'],
    ['ü/ñ.md', '/api/artifacts/skill/x/file?path=%C3%BC%2F%C3%B1.md'],
  ])('fileUrl encodes %s', (path, url) => expect(fileUrl('skill', 'x', path)).toBe(url));

  it('fileUrl adds the version', () =>
    expect(fileUrl('skill', 'x', 'SKILL.md', 3)).toBe(
      '/api/artifacts/skill/x/file?path=SKILL.md&version=3',
    ));

  it('artifactPath, versionPath and diffPath', () => {
    expect(artifactPath('skill')).toBe('/api/artifacts/skill');
    expect(artifactPath('subagent', 'a b')).toBe('/api/artifacts/subagent/a%20b');
    expect(artifactPath('skill', 'x', 'history')).toBe('/api/artifacts/skill/x/history');
    expect(versionPath('skill', 'x', 2)).toBe('/api/artifacts/skill/x/versions/2');
    expect(diffPath('skill', 'x', 1, 'pending')).toBe(
      '/api/artifacts/skill/x/diff?from=1&to=pending',
    );
    expect(diffPath('skill', 'x', 0, 3)).toBe('/api/artifacts/skill/x/diff?from=0&to=3');
  });

  it('listPath drops empty params and trims q', () => {
    expect(listPath('subagent', { q: '  ', status: 'all' })).toBe(
      '/api/artifacts/subagent?status=all',
    );
    expect(listPath('skill', { q: ' dock er ', folder: 'general' })).toBe(
      '/api/artifacts/skill?folder=general&q=dock+er',
    );
    expect(listPath('skill', {})).toBe('/api/artifacts/skill');
    expect(listPath('skill', { folder: 'general' }, { cursor: 'a+b', limit: 500 })).toBe(
      '/api/artifacts/skill?folder=general&limit=500&cursor=a%2Bb',
    );
  });

  it('keys nest under artifacts', () => {
    expect(artifactKeys.file('skill', 'x', 'a', undefined)).toEqual([
      'artifacts',
      'skill',
      'x',
      'file',
      'a',
      null,
    ]);
  });
});

function setup() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client }, children);
  return { client, wrapper };
}

describe('read hooks', () => {
  it('useArtifactPages, useArtifact and useArtifactText fetch and validate', async () => {
    server.use(
      http.get('/api/artifacts/skill', () => HttpResponse.json({ artifacts: [artifactSummary()] })),
      http.get('/api/artifacts/skill/deploy-docker', () => HttpResponse.json(artifactView())),
      http.get('/api/artifacts/skill/deploy-docker/file', ({ request }) => {
        expect(new URL(request.url).searchParams.get('path')).toBe('scripts/run.sh');
        return new HttpResponse('echo hi');
      }),
    );
    const { wrapper } = setup();
    const list = renderHook(() => useArtifactPages('skill', { status: 'active' }), { wrapper });
    const one = renderHook(() => useArtifact('skill', 'deploy-docker'), { wrapper });
    const text = renderHook(
      () =>
        useArtifactText('skill', 'deploy-docker', 'scripts/run.sh', undefined, { enabled: true }),
      { wrapper },
    );
    await waitFor(() => expect(list.result.current.data?.pages[0]?.artifacts).toHaveLength(1));
    await waitFor(() => expect(one.result.current.data?.slug).toBe('deploy-docker'));
    await waitFor(() => expect(text.result.current.data).toBe('echo hi'));
  });

  it('useArtifactPages asks for 20 a page, and leaves the number of a search to the server', async () => {
    const seen: string[] = [];
    server.use(
      http.get('/api/artifacts/skill', ({ request }) => {
        const { search } = new URL(request.url);
        seen.push(search);
        return HttpResponse.json({
          artifacts: [artifactSummary()],
          ...(search === '?folder=ops&limit=20' && { nextCursor: 'n' }),
        });
      }),
    );
    const { wrapper } = setup();
    const { result } = renderHook(() => useArtifactPages('skill', { folder: 'ops' }), { wrapper });
    await waitFor(() => expect(result.current.hasNextPage).toBe(true));
    await act(() => result.current.fetchNextPage());
    renderHook(() => useArtifactPages('skill', { q: 'x' }), { wrapper });
    await waitFor(() => expect(seen).toHaveLength(3));
    expect(seen).toEqual(['?folder=ops&limit=20', '?folder=ops&limit=20&cursor=n', '?q=x']);
  });

  it('useAllActiveArtifacts reads every page, and fails whole when one fails', async () => {
    const total = 1100;
    let broken = false;
    const seen: string[] = [];
    server.use(
      http.get('/api/artifacts/skill', ({ request }) => {
        const params = new URL(request.url).searchParams;
        seen.push(params.toString());
        const from = Number(params.get('cursor') ?? 0);
        if (broken && from > 0) return errorResponse(500, 'internal', 'Internal error');
        const to = Math.min(from + Number(params.get('limit')), total);
        return HttpResponse.json({
          artifacts: Array.from({ length: to - from }, (_, i) =>
            artifactSummary({ slug: `s-${from + i}` }),
          ),
          ...(to < total && { nextCursor: String(to) }),
        });
      }),
    );
    const { client, wrapper } = setup();
    const all = renderHook(() => useAllActiveArtifacts('skill'), { wrapper });
    await waitFor(() => expect(all.result.current.data).toHaveLength(total));
    expect(new Set(all.result.current.data?.map((a) => a.slug)).size).toBe(total);
    expect(seen).toEqual([
      'status=active&limit=500',
      'status=active&limit=500&cursor=500',
      'status=active&limit=500&cursor=1000',
    ]);
    broken = true;
    client.clear();
    const failed = renderHook(() => useAllActiveArtifacts('skill'), { wrapper });
    await waitFor(() => expect(failed.result.current.isError).toBe(true));
    expect(failed.result.current.data).toBeUndefined();
  });

  it('the other reads hit their endpoints and parse', async () => {
    const seen: string[] = [];
    const answer =
      (body: JsonBodyType) =>
      ({ request }: { request: Request }) => {
        const u = new URL(request.url);
        seen.push(u.pathname + u.search);
        return HttpResponse.json(body);
      };
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/versions/1', answer(versionView())),
      http.get('/api/artifacts/skill/deploy-docker/history', answer([versionView()])),
      http.get(
        '/api/artifacts/skill/deploy-docker/diff',
        answer([{ path: 'SKILL.md', status: 'unchanged', patch: null }]),
      ),
      foldersHandler(),
      http.get('/api/reviews', answer([reviewItem()])),
      http.get('/api/skill-set', answer([skillSetEntry()])),
      http.get('/api/skill-set/choices', answer({ skills: [], folders: [], hidden: [] })),
      http.get('/api/baselines', answer([baseline()])),
    );
    const { wrapper } = setup();
    const hooks = [
      renderHook(() => useVersion('skill', 'deploy-docker', 1), { wrapper }),
      renderHook(() => useHistory('skill', 'deploy-docker'), { wrapper }),
      renderHook(() => useDiff('skill', 'deploy-docker', 0, 'pending'), { wrapper }),
      renderHook(() => useFolders('all'), { wrapper }),
      renderHook(() => useReviews(), { wrapper }),
      renderHook(() => useSkillSet(), { wrapper }),
      renderHook(() => useChoices(), { wrapper }),
      renderHook(() => useBaselines(), { wrapper }),
    ];
    await waitFor(() => expect(hooks.map((h) => h.result.current.isSuccess)).not.toContain(false));
    expect(seen).toContain('/api/artifacts/skill/deploy-docker/diff?from=0&to=pending');
  });

  it('a disabled query requests nothing', () => {
    const { wrapper } = setup();
    const h = renderHook(() => useHistory('skill', 'nope', { enabled: false }), { wrapper });
    expect(h.result.current.fetchStatus).toBe('idle');
  });
});

interface Call {
  method: string;
  path: string;
  body: string;
}

describe('mutations', () => {
  it('a publish invalidates artifacts, folders, reviews and the skill set', async () => {
    server.use(
      http.put('/api/artifacts/skill/deploy-docker', () =>
        HttpResponse.json({ kind: 'skill', slug: 'deploy-docker', version: versionView() }),
      ),
    );
    const { client, wrapper } = setup();
    const spy = vi.spyOn(client, 'invalidateQueries');
    const { result } = renderHook(() => usePublishVersion('skill', 'deploy-docker'), { wrapper });
    await result.current.mutateAsync(new FormData());
    const keys = spy.mock.calls.map((c) => c[0]?.queryKey);
    expect(keys).toEqual(
      expect.arrayContaining([['artifacts'], ['folders'], ['reviews'], ['skill-set']]),
    );
  });

  it('invalidateArtifacts resolves once the five keys are invalidated', async () => {
    const { client } = setup();
    const spy = vi.spyOn(client, 'invalidateQueries');
    await invalidateArtifacts(client);
    expect(spy).toHaveBeenCalledTimes(5);
  });

  it('every mutation sends the documented request and invalidates', async () => {
    const calls: Call[] = [];
    const version = { kind: 'skill', slug: 'deploy-docker', version: versionView() };
    server.use(
      http.all('/api/*', async ({ request }) => {
        const u = new URL(request.url);
        calls.push({ method: request.method, path: u.pathname, body: await request.text() });
        if (u.pathname.startsWith('/api/folders')) return HttpResponse.json(folderView());
        if (
          /\/(approve|reject|restore)$/.test(u.pathname) ||
          (request.method === 'POST' && u.pathname === '/api/artifacts/skill')
        )
          return HttpResponse.json(version);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { client, wrapper } = setup();
    const spy = vi.spyOn(client, 'invalidateQueries');
    const slug = 'deploy-docker';
    const hooks = renderHook(
      () => ({
        create: useCreateArtifact('skill'),
        restore: useRestoreVersion('skill', slug),
        archive: useSetArtifactArchived('skill', slug),
        move: useMoveArtifact('skill', slug),
        review: useReview('skill', slug),
        createFolder: useCreateFolder(),
        updateFolder: useUpdateFolder('general'),
        policy: useSetFolderPolicy('general'),
        clearPolicy: useClearFolderPolicy('general'),
        archiveFolder: useSetFolderArchived('general'),
        subscription: useSubscription(),
        hidden: useSetHidden(),
        setBaseline: useSetBaseline(),
        removeBaseline: useRemoveBaseline(),
      }),
      { wrapper },
    );
    const h = hooks.result.current;
    const id = '00000000-0000-4000-8000-000000000002';
    // The query keys each mutation invalidated, by hook name; a hook run twice must agree.
    const invalidated = new Map<string, unknown[]>();
    async function step(name: string, run: () => Promise<unknown>) {
      spy.mockClear();
      await run();
      const keys = spy.mock.calls
        .map((c) => c[0]?.queryKey)
        .toSorted((a, b) => JSON.stringify(a).localeCompare(JSON.stringify(b)));
      const before = invalidated.get(name);
      if (before !== undefined) expect(keys, name).toEqual(before);
      invalidated.set(name, keys);
    }
    await step('create', () => h.create.mutateAsync(new FormData()));
    await step('restore', () => h.restore.mutateAsync({ version: 1, baseVersion: 2 }));
    await step('archive', () => h.archive.mutateAsync(true));
    await step('archive', () => h.archive.mutateAsync(false));
    await step('move', () => h.move.mutateAsync('docs'));
    await step('review', () =>
      h.review.mutateAsync({ action: 'approve', versionId: id, note: '  ' }),
    );
    await step('review', () =>
      h.review.mutateAsync({ action: 'reject', versionId: id, note: 'no' }),
    );
    await step('createFolder', () =>
      h.createFolder.mutateAsync({ slug: 'docs', name: 'Docs', description: 'd' }),
    );
    await step('updateFolder', () => h.updateFolder.mutateAsync({ name: 'G', description: 'd' }));
    await step('policy', () =>
      h.policy.mutateAsync({
        visibility: { kind: 'all' },
        publishers: { kind: 'all' },
        review: 'none',
      }),
    );
    await step('clearPolicy', () => h.clearPolicy.mutateAsync());
    await step('archiveFolder', () => h.archiveFolder.mutateAsync(true));
    await step('archiveFolder', () => h.archiveFolder.mutateAsync(false));
    await step('subscription', () =>
      h.subscription.mutateAsync({ action: 'subscribe', skill: slug }),
    );
    await step('subscription', () =>
      h.subscription.mutateAsync({ action: 'unsubscribe', folder: 'general' }),
    );
    await step('hidden', () => h.hidden.mutateAsync({ slug, hidden: true }));
    await step('setBaseline', () =>
      h.setBaseline.mutateAsync({ slug, body: { access: { kind: 'all' }, mode: 'default' } }),
    );
    await step('removeBaseline', () => h.removeBaseline.mutateAsync(slug));

    const line = (c: Call) => `${c.method} ${c.path}${c.body ? ` ${c.body}` : ''}`;
    expect(calls.map((c) => (c.body.startsWith('{') ? line(c) : `${c.method} ${c.path}`))).toEqual([
      'POST /api/artifacts/skill',
      `POST /api/artifacts/skill/${slug}/restore {"version":1,"baseVersion":2}`,
      `POST /api/artifacts/skill/${slug}/archive`,
      `POST /api/artifacts/skill/${slug}/unarchive`,
      `POST /api/artifacts/skill/${slug}/move {"folder":"docs"}`,
      `POST /api/artifacts/skill/${slug}/approve {"versionId":"${id}"}`,
      `POST /api/artifacts/skill/${slug}/reject {"versionId":"${id}","note":"no"}`,
      'POST /api/folders {"slug":"docs","name":"Docs","description":"d"}',
      'PUT /api/folders/general {"name":"G","description":"d"}',
      'PUT /api/folders/general/policy {"visibility":{"kind":"all"},"publishers":{"kind":"all"},"review":"none"}',
      'DELETE /api/folders/general/policy',
      'POST /api/folders/general/archive',
      'POST /api/folders/general/unarchive',
      `POST /api/skill-set/subscribe {"skill":"${slug}"}`,
      'POST /api/skill-set/unsubscribe {"folder":"general"}',
      `PUT /api/skill-set/hidden/${slug} {"hidden":true}`,
      `PUT /api/baselines/${slug} {"access":{"kind":"all"},"mode":"default"}`,
      `DELETE /api/baselines/${slug}`,
    ]);
    const artifactChange = [['artifacts'], ['baselines'], ['folders'], ['reviews'], ['skill-set']];
    const skillSetChange = [['skill-set']];
    const baselineChange = [['baselines'], ['skill-set']];
    expect(Object.fromEntries(invalidated)).toEqual({
      create: artifactChange,
      restore: artifactChange,
      archive: artifactChange,
      move: artifactChange,
      review: artifactChange,
      createFolder: artifactChange,
      updateFolder: artifactChange,
      policy: artifactChange,
      clearPolicy: artifactChange,
      archiveFolder: artifactChange,
      subscription: skillSetChange,
      hidden: skillSetChange,
      setBaseline: baselineChange,
      removeBaseline: baselineChange,
    });
  });
});
