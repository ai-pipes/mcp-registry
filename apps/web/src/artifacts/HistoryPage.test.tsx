import type { ArtifactView, FolderView, VersionView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const PAGE = '/skills/deploy-docker/history';
const API = '/api/artifacts/skill/deploy-docker';

const v = (n: number, over: Partial<VersionView> = {}) =>
  versionView({
    id: `00000000-0000-4000-8000-0000000${String(10_000 + n)}`,
    number: n,
    message: `Change number ${n}`,
    publishedAt: `2026-12-${String(n).padStart(2, '0')}T10:00:00Z`,
    ...over,
  });
const upTo = (n: number) => Array.from({ length: n }, (_, i) => v(i + 1));

const THREE = [
  v(1, { message: 'first cut' }),
  v(2, { authorName: null, message: 'tweak' }),
  v(3, {
    message: 'Rollback to version 1',
    restoredFrom: 1,
    sourceCommit: 'abcdef0123456789',
  }),
];

interface World {
  versions?: VersionView[];
  view?: Partial<ArtifactView>;
  folder?: Partial<FolderView>;
}

/** The page's answers. A restore publishes the next version, or sends it for review. */
function setup({ versions = THREE, view = {}, folder = {} }: World = {}) {
  const world = { versions, asked: 0, restores: [] as unknown[] };
  const reviewed = folder.review === 'required';
  server.use(
    ...artifactPageHandlers([folderView(folder)]),
    http.get(API, () => {
      const current = world.versions.at(-1)!;
      return HttpResponse.json(artifactView({ version: current.number, current, ...view }));
    }),
    http.get(`${API}/checks`, () => HttpResponse.json({ high: 0, warnings: 0, findings: [] })),
    http.get(`${API}/history`, () => {
      world.asked++;
      return HttpResponse.json(world.versions);
    }),
    http.post(`${API}/restore`, async ({ request }) => {
      world.restores.push(await request.json());
      const next = v(world.versions.length + 1);
      if (!reviewed) world.versions = [...world.versions, next];
      const version = reviewed
        ? { ...next, number: null, state: 'pending', publishedAt: null }
        : next;
      return HttpResponse.json({ kind: 'skill', slug: 'deploy-docker', version });
    }),
  );
  return world;
}

const open = (search = '') => renderWithApp(routes, { route: `${PAGE}${search}` });
/** The row of a version. */
const row = async (n: number) =>
  (await screen.findByRole('checkbox', { name: `Compare version ${n}` })).closest('li')!;
const tick = (n: number) => screen.findByRole('checkbox', { name: `Compare version ${n}` });
const shown = () =>
  screen
    .getAllByRole('checkbox')
    .map((box) => Number(/\d+$/.exec(box.getAttribute('aria-label') ?? '')?.[0]));
const range = (from: number, to: number) =>
  Array.from({ length: from - to + 1 }, (_, i) => from - i);
const results = () => screen.getByRole('region', { name: 'Results' });
const search = () =>
  screen.findByRole('searchbox', { name: 'Find a version, an author or a message' });
/** The rights in the folder have come: "About" tells its rules. */
const rightsCame = () => screen.findByText(/^(Go live at once|Are reviewed first)$/);
const restoreButton = (n: number) => screen.findByRole('button', { name: `Restore version ${n}` });
const href = (name: string) => screen.getByRole('link', { name }).getAttribute('href');
const compare = () => screen.queryByRole('link', { name: 'Compare' });
const confirm = async () =>
  within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Restore' });

describe('HistoryPage', () => {
  it('is a tab of the page of the skill, under its name', async () => {
    signIn();
    setup();
    open();
    expect(await screen.findByRole('heading', { level: 1, name: 'deploy-docker' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'History' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('link', { name: 'Contents' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
  });

  it('lists the versions, the newest first, with what is known of each', async () => {
    signIn();
    setup();
    open();
    const [third, second, first] = [await row(3), await row(2), await row(1)];
    expect(shown()).toEqual([3, 2, 1]);
    expect(within(third).getByText('Version 3')).toBeTruthy();
    expect(within(third).getByText('Current')).toBeTruthy();
    expect(within(second).queryByText('Current')).toBeNull();
    expect(within(third).getByText('Restored from version 1')).toBeTruthy();
    expect(within(third).queryByText(/Rollback/)).toBeNull();
    expect(within(third).getByText(/From commit/).textContent).toBe('From commit abcdef0');
    expect(within(second).getByText('unknown user')).toBeTruthy();
    expect(within(second).getByText('tweak')).toBeTruthy();
    expect(within(first).getByText('Anna')).toBeTruthy();
    expect(within(first).getByText('first cut')).toBeTruthy();
    expect(within(first).getByText('Dec 1', { exact: false })).toBeTruthy();
    expect(screen.getByText('3 versions')).toBeTruthy();
  });

  it('shows hidden characters of a message and an author', async () => {
    signIn();
    setup({ versions: [v(1, { message: 'a\u202Eb', authorName: 'An\u200Bna' })] });
    open();
    const text = (await row(1)).textContent;
    expect(text).not.toContain('\u202E');
    expect(text).not.toContain('\u200B');
    expect(text).toContain('202E');
    expect(text).toContain('200B');
  });

  it('leads to what each version changed, and to the version', async () => {
    signIn();
    setup({ versions: upTo(5) });
    open();
    await row(5);
    expect(href('What changed in version 5')).toBe('/skills/deploy-docker/diff?from=4&to=5');
    expect(href('What changed in version 1')).toBe('/skills/deploy-docker/diff?from=0&to=1');
    expect(href('Open version 2')).toBe('/skills/deploy-docker?version=2');
  });

  it('has the same for a subagent', async () => {
    signIn();
    const view = artifactView({ kind: 'subagent', version: 2, current: v(2) });
    server.use(
      ...artifactPageHandlers(),
      http.get('/api/artifacts/subagent/deploy-docker', () => HttpResponse.json(view)),
      http.get('/api/artifacts/subagent/deploy-docker/history', () => HttpResponse.json(upTo(2))),
      http.get('/api/artifacts/subagent/deploy-docker/checks', () =>
        HttpResponse.json({ high: 0, warnings: 0, findings: [] }),
      ),
    );
    renderWithApp(routes, { route: '/subagents/deploy-docker/history' });
    const link = await screen.findByRole('link', { name: 'What changed in version 2' });
    expect(link.getAttribute('href')).toBe('/subagents/deploy-docker/diff?from=1&to=2');
  });
});

describe('the search and the pages of the history', () => {
  it('shows 20 versions a page', async () => {
    signIn();
    setup({ versions: upTo(24) });
    const { user, router } = open();
    await row(24);
    expect(shown()).toEqual(range(24, 5));
    expect(screen.getByText('1–20 of 24')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await row(4);
    expect(shown()).toEqual(range(4, 1));
    expect(router.state.location.search).toBe('?page=2');
  });

  it('takes the page and the search from the address', async () => {
    signIn();
    setup({ versions: upTo(24) });
    open('?page=2');
    await row(4);
    expect(shown()).toEqual(range(4, 1));
  });

  it('takes the search from the address, and keeps what is typed in it', async () => {
    signIn();
    setup({ versions: THREE });
    const { user, router } = open('?q=TWEAK');
    await row(2);
    expect(shown()).toEqual([2]);
    await user.clear(await search());
    await user.type(await search(), 'version 1');
    await row(1);
    expect(shown()).toEqual([1]);
    expect(router.state.location.search).toBe('?q=version+1');
  });

  it('says that nothing is found, and clears the search', async () => {
    signIn();
    setup();
    const { user } = open('?q=nowhere');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(screen.getByText('0 versions')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear the search' }));
    await row(3);
    expect(shown()).toEqual([3, 2, 1]);
    expect(document.activeElement).toBe(results());
  });
});

describe('two versions to compare', () => {
  it('takes them from different pages, the older first', async () => {
    signIn();
    setup({ versions: upTo(24) });
    const { user, router } = open();
    await user.click(await tick(24));
    expect(screen.getByText('Version 24 and one more')).toBeTruthy();
    expect(compare()).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await user.click(await tick(2));
    expect(screen.getByText('Versions 2 and 24')).toBeTruthy();
    await user.click(compare()!);
    await waitFor(() => expect(router.state.location.search).toBe('?from=2&to=24'));
    expect(router.state.location.pathname).toBe('/skills/deploy-docker/diff');
  });

  it('refuses a third one until one of the two is taken back', async () => {
    signIn();
    setup();
    const { user } = open();
    expect(await screen.findByText('Tick two versions to compare them')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Compare' }).hasAttribute('disabled')).toBe(true);
    await user.click(await tick(3));
    await user.click(await tick(2));
    expect((await tick(1)).getAttribute('aria-disabled')).toBe('true');
    await user.click(await tick(3));
    expect((await tick(1)).getAttribute('aria-disabled')).not.toBe('true');
    expect(screen.getByText('Version 2 and one more')).toBeTruthy();
  });

  it('keeps them through a search, also when no row is left, until they are cleared', async () => {
    signIn();
    setup();
    const { user } = open();
    await user.click(await tick(3));
    await user.click(await tick(1));
    await user.type(await search(), 'nowhere');
    expect(await screen.findByText('Nothing found')).toBeTruthy();
    expect(screen.getByText('Versions 1 and 3')).toBeTruthy();
    expect(compare()?.getAttribute('href')).toBe('/skills/deploy-docker/diff?from=1&to=3');
    await user.click(screen.getByRole('button', { name: 'Clear the search' }));
    expect((await tick(3)).getAttribute('aria-checked')).toBe('true');

    await user.click(screen.getByRole('button', { name: 'Clear the ticks' }));
    expect((await tick(3)).getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText('Tick two versions to compare them')).toBeTruthy();
    // The button has gone: its place keeps the focus.
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Compare versions' }));
  });
});

describe('restoring a version from the history', () => {
  it('publishes it at once, and the list shows the new version', async () => {
    signIn();
    const world = setup();
    const { user } = open();
    const button = await restoreButton(1);
    expect(screen.queryByRole('button', { name: 'Restore version 3' })).toBeNull();
    await user.click(button);
    expect(await screen.findByText(/Agents get it at once\./)).toBeTruthy();
    await user.click(await confirm());
    expect(await screen.findByText('Version 4 created from version 1')).toBeTruthy();
    expect(world.restores).toEqual([{ version: 1, baseVersion: 3 }]);
    expect(within(await row(4)).getByText('Current')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button));
  });

  it('leaves the focus in the list when the row has gone to the next page', async () => {
    signIn();
    setup({ versions: upTo(24) });
    const { user } = open();
    await user.click(await restoreButton(5));
    await user.click(await confirm());
    await row(25);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(screen.queryByRole('button', { name: 'Restore version 5' })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(results()));
  });

  it('sends it for review where changes are reviewed', async () => {
    signIn();
    setup({ folder: { review: 'required' } });
    const { user } = open();
    await user.click(await restoreButton(1));
    expect(await screen.findByText(/it waits for a reviewer first\./)).toBeTruthy();
    await user.click(await confirm());
    expect(await screen.findByText('Submitted for review')).toBeTruthy();
    expect(shown()).toEqual([3, 2, 1]);
  });

  it('says that a newer version is out, with the list up to date, and can be tried again', async () => {
    signIn();
    const world = setup({ versions: upTo(24) });
    server.use(
      http.post(
        `${API}/restore`,
        () => {
          world.versions = upTo(25);
          return errorResponse(409, 'version_conflict', 'stale base');
        },
        { once: true },
      ),
    );
    const { user } = open();
    // Its row goes to the next page with the refresh; the question stays.
    await user.click(await restoreButton(5));
    await user.click(await confirm());
    const dialog = await screen.findByRole('alertdialog', { name: 'Restore version 5?' });
    expect(
      await within(dialog).findByText(/Someone published a newer version meanwhile/),
    ).toBeTruthy();
    await waitFor(() => expect(screen.getByText('Version 25')).toBeTruthy());
    await user.click(await confirm());
    expect(await screen.findByText('Version 26 created from version 5')).toBeTruthy();
    expect(world.restores).toEqual([{ version: 5, baseVersion: 25 }]);
  });

  it.each<[string, World]>([
    ['without the right to publish', { folder: { canPublish: false } }],
    ['in an archived folder', { folder: { status: 'archived' } }],
    ['when it is archived itself', { view: { status: 'archived' } }],
  ])('is not offered %s', async (_, world) => {
    signIn();
    setup(world);
    open();
    await row(1);
    await rightsCame();
    expect(screen.queryByRole('button', { name: /^Restore version/ })).toBeNull();
  });
});

describe('a history that is not there', () => {
  it('asks for none when nothing is published', async () => {
    signIn();
    const world = setup({ view: { version: null, current: null, entry: null } });
    open();
    expect(await screen.findByText('Nothing has been published yet.')).toBeTruthy();
    await rightsCame();
    expect(world.asked).toBe(0);
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(href('Open the skill')).toBe('/skills/deploy-docker');
  });

  it('does not say that nothing is published when a refresh has failed', async () => {
    signIn();
    setup({ view: { version: null, current: null, entry: null } });
    const { queryClient } = open();
    expect(await screen.findByText('Nothing has been published yet.')).toBeTruthy();
    server.use(http.get(API, () => errorResponse(400, 'internal')));
    await queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', 'deploy-docker') });
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText('Nothing has been published yet.')).toBeNull();
    expect(href('Open the skill')).toBe('/skills/deploy-docker');
  });

  it('blames the search only when something is searched', async () => {
    signIn();
    setup();
    server.use(http.get(`${API}/history`, () => HttpResponse.json([])));
    const { user } = open();
    expect(await screen.findByText('No versions to show')).toBeTruthy();
    expect(screen.queryByText('No version matches the search.')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear the search' })).toBeNull();
    await user.type(await search(), 'tweak');
    expect(await screen.findByText('No version matches the search.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Clear the search' })).toBeTruthy();
  });

  it('shows not found for a skill that is missing', async () => {
    signIn();
    server.use(
      ...artifactPageHandlers(),
      http.get(API, () => errorResponse(404, 'not_found', 'not found')),
    );
    open();
    expect(await screen.findByText('Skill not found')).toBeTruthy();
  });

  it('says that it could not be loaded, and tries again', async () => {
    signIn();
    setup();
    server.use(http.get(`${API}/history`, () => errorResponse(500, 'internal'), { once: true }));
    const { user } = open();
    expect(await screen.findByText('The history could not be loaded')).toBeTruthy();
    // The rest of the page is there.
    expect(screen.getByRole('heading', { level: 1, name: 'deploy-docker' })).toBeTruthy();
    expect(screen.queryByText('Nothing found')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await row(3);
    expect(screen.queryByText('The history could not be loaded')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('keeps the list when a refresh fails, and denies nothing by it', async () => {
    signIn();
    setup();
    const { user, queryClient } = open();
    await row(3);
    server.use(http.get(`${API}/history`, () => errorResponse(500, 'internal')));
    await queryClient.invalidateQueries({
      queryKey: artifactKeys.history('skill', 'deploy-docker'),
    });
    expect(await screen.findByText('The history may be out of date')).toBeTruthy();
    expect(shown()).toEqual([3, 2, 1]);
    await user.type(await search(), 'nowhere');
    expect(await screen.findAllByText('Nothing found in the earlier list')).toHaveLength(2);
    expect(screen.queryByText('Nothing found')).toBeNull();
    expect(screen.queryByText('0 versions')).toBeNull();
  });
});
