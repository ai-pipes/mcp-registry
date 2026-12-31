import type { FolderView } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import type { RouteObject } from 'react-router';
import { describe, expect, it } from 'vite-plus/test';
import { artifactView, folderView, reviewItem, versionView } from '../../test/fixtures.ts';
import {
  artifactPageHandlers,
  errorResponse,
  foldersHandler,
  server,
  signIn,
} from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { ToolsPage } from '@/tools/ToolsPage.tsx';
import { Layout } from './Layout.tsx';
import { routes } from './routes.tsx';

const shell = (page = <h1>Page</h1>): RouteObject[] => [
  {
    element: (
      <AuthProvider>
        <RequireAuth />
      </AuthProvider>
    ),
    children: [{ element: <Layout />, children: [{ path: '*', element: page }] }],
  },
];

const connection = (slug: string, status: 'missing' | 'expired' | 'ready') => ({
  server: slug,
  name: slug,
  authKind: 'oauth_user',
  status,
});

const waiting = (n: number) =>
  Array.from({ length: n }, (_, i) => {
    const item = reviewItem();
    const id = `00000000-0000-4000-8000-${String(i + 10).padStart(12, '0')}`;
    return { ...item, pending: { ...item.pending, id } };
  });

/** Answers the three requests of the menu and counts them. */
function serveMenu({
  connections = () => HttpResponse.json([]),
  reviews = () => HttpResponse.json([]),
  folders = () => HttpResponse.json([] as FolderView[]),
}: {
  connections?: () => Response | Promise<Response>;
  reviews?: () => Response | Promise<Response>;
  folders?: () => Response | Promise<Response>;
} = {}) {
  const seen = { connections: 0, reviews: 0, folders: 0 };
  server.use(
    http.get('/api/connections', () => {
      seen.connections += 1;
      return connections();
    }),
    http.get('/api/reviews', () => {
      seen.reviews += 1;
      return reviews();
    }),
    http.get('/api/folders', () => {
      seen.folders += 1;
      return folders();
    }),
  );
  return seen;
}

const sections = async () =>
  within(within(await screen.findByRole('banner')).getByRole('navigation', { name: 'Navigation' }));
const link = async (name: string) => (await sections()).findByRole('link', { name });
const noLink = async (name: RegExp) =>
  expect((await sections()).queryByRole('link', { name })).toBeNull();

const reviewer = () =>
  HttpResponse.json([folderView(), folderView({ slug: 'ops', canReview: true })]);

const twoWaiting = (): Response => HttpResponse.json(waiting(2));

const broken = () => errorResponse(500, 'internal');
const expired = () => errorResponse(401, 'unauthenticated');

describe('numbers in the menu', () => {
  it('counts the services whose sign-in has expired and the changes that wait', async () => {
    signIn('admin');
    serveMenu({
      connections: () =>
        HttpResponse.json([
          connection('a', 'missing'),
          connection('b', 'expired'),
          connection('c', 'ready'),
          connection('d', 'expired'),
        ]),
      reviews: () => HttpResponse.json(waiting(2)),
    });
    renderWithApp(shell(), { route: '/catalog' });
    expect((await link('Tools, 2 to sign in again')).textContent).toBe('Tools2');
    expect((await link('Reviews, 2 waiting')).textContent).toBe('Reviews2');
  });

  it('shows them in the phone menu too', async () => {
    signIn('admin');
    serveMenu({
      connections: () => HttpResponse.json([connection('a', 'expired')]),
      reviews: () => HttpResponse.json(waiting(3)),
    });
    const { user } = renderWithApp(shell(), { route: '/catalog' });
    await link('Reviews, 3 waiting');
    await user.click(screen.getByRole('button', { name: 'Open menu' }));
    const menu = await screen.findByRole('dialog', { name: 'Menu' });
    expect(within(menu).getByRole('link', { name: 'Tools, 1 to sign in again' })).toBeTruthy();
    expect(within(menu).getByRole('link', { name: 'Reviews, 3 waiting' })).toBeTruthy();
  });

  it('shows no number for nothing', async () => {
    signIn('admin');
    const seen = serveMenu({
      connections: () => HttpResponse.json([connection('a', 'ready'), connection('b', 'missing')]),
    });
    const { queryClient } = renderWithApp(shell(), { route: '/catalog' });
    await waitFor(() => expect(seen.reviews).toBe(1));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect((await link('Tools')).textContent).toBe('Tools');
    expect((await link('Reviews')).textContent).toBe('Reviews');
  });

  it('stops at 99+', async () => {
    signIn('admin');
    serveMenu({
      connections: () =>
        HttpResponse.json(Array.from({ length: 120 }, (_, i) => connection(`s${i}`, 'expired'))),
      reviews: () => HttpResponse.json(waiting(100)),
    });
    renderWithApp(shell(), { route: '/catalog' });
    expect((await link('Tools, 99+ to sign in again')).textContent).toBe('Tools99+');
    expect((await link('Reviews, 99+ waiting')).textContent).toBe('Reviews99+');
  });

  it('failed requests leave the menu without numbers and say nothing', async () => {
    signIn('admin');
    serveMenu({ connections: broken, reviews: broken });
    const { queryClient } = renderWithApp(shell(), { route: '/catalog' });
    await waitFor(() => expect(queryClient.getQueryState(['reviews'])?.status).toBe('error'));
    await waitFor(() => expect(queryClient.getQueryState(['connections'])?.status).toBe('error'));
    expect((await link('Tools')).textContent).toBe('Tools');
    expect((await link('Reviews')).textContent).toBe('Reviews');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('an expired session found by the menu leads to the sign-in page, asking once', async () => {
    signIn('admin');
    const seen = serveMenu({ connections: expired, reviews: expired });
    renderWithApp(shell(), { route: '/catalog' });
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(seen).toEqual({ connections: 1, reviews: 1, folders: 0 });
  });

  it('follows a disconnected service without a reload', async () => {
    signIn();
    server.use(http.get('/api/catalog', () => HttpResponse.json([])));
    let status: 'expired' | 'missing' = 'expired';
    serveMenu({ connections: () => HttpResponse.json([connection('gitea', status)]) });
    server.use(
      http.delete('/api/connections/gitea', () => {
        status = 'missing';
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(shell(<ToolsPage />), { route: '/catalog' });
    await link('Tools, 1 to sign in again');
    await user.click(await screen.findByRole('button', { name: 'Disconnect gitea' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    expect(await link('Tools')).toBeTruthy();
  });

  it('follows a saved token without a reload', async () => {
    signIn();
    server.use(http.get('/api/catalog', () => HttpResponse.json([])));
    let status: 'ready' | 'expired' = 'expired';
    serveMenu({
      connections: () =>
        HttpResponse.json([{ ...connection('grafana', status), authKind: 'pat_user' }]),
    });
    server.use(
      http.put('/api/connections/grafana/pat', () => {
        status = 'ready';
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(shell(<ToolsPage />), { route: '/catalog' });
    await link('Tools, 1 to sign in again');
    await user.click(await screen.findByRole('button', { name: 'Sign in again to grafana' }));
    await user.type(await screen.findByLabelText('Your grafana token'), 't{Enter}');
    expect(await link('Tools')).toBeTruthy();
  });

  it('follows a decision on a review without a reload', async () => {
    signIn('member', 'u2');
    let queue = waiting(1);
    serveMenu({ reviews: () => HttpResponse.json(queue) });
    const pending = versionView({
      id: '00000000-0000-4000-8000-000000000002',
      number: null,
      state: 'pending',
      baseVersion: 1,
      publishedAt: null,
    });
    server.use(
      ...artifactPageHandlers([folderView({ canReview: true })]),
      http.get('/api/artifacts/skill/deploy-docker', () =>
        HttpResponse.json(artifactView({ hasPending: true, pending })),
      ),
      http.get('/api/artifacts/skill/deploy-docker/diff', () => HttpResponse.json([])),
      http.post('/api/artifacts/skill/deploy-docker/reject', () => {
        queue = [];
        return HttpResponse.json({
          kind: 'skill',
          slug: 'deploy-docker',
          version: { ...pending, state: 'rejected' },
        });
      }),
    );
    const { user, queryClient } = renderWithApp(routes, {
      route: '/reviews/skill/deploy-docker',
    });
    await link('Reviews, 1 waiting');
    await user.click(await screen.findByRole('button', { name: 'Reject' }));
    expect(await link('Reviews')).toBeTruthy();
    // The queue opens and asks once more: not in the middle of the next test.
    expect(await screen.findByText('Nothing waits for your review')).toBeTruthy();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  });
});

describe('who sees Reviews', () => {
  it('a member who reviews no folder neither sees it nor asks for the queue', async () => {
    signIn();
    const seen = serveMenu({ folders: () => HttpResponse.json([folderView()]) });
    const { queryClient } = renderWithApp(shell(), { route: '/catalog' });
    await waitFor(() => expect(seen.folders).toBe(1));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    await noLink(/^Reviews/);
    expect(seen.reviews).toBe(0);
  });

  it('a member who reviews one folder sees it with its number', async () => {
    signIn();
    serveMenu({ folders: reviewer, reviews: () => HttpResponse.json(waiting(2)) });
    renderWithApp(shell(), { route: '/catalog' });
    expect(await link('Reviews, 2 waiting')).toBeTruthy();
  });

  it.each([
    ['load', () => new Promise<Response>(() => {})],
    ['fail', () => errorResponse(500, 'internal')],
  ])('it is hidden while the folders %s', async (_, folders) => {
    signIn();
    const seen = serveMenu({ folders });
    renderWithApp(shell(), { route: '/catalog' });
    await waitFor(() => expect(seen.folders).toBe(1));
    expect(await link('Tools')).toBeTruthy();
    await noLink(/^Reviews/);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(seen.reviews).toBe(0);
  });

  it('a refetch of the folders that fails leaves it, and the focus on it', async () => {
    signIn();
    let folders: () => Response = reviewer;
    let reviews = twoWaiting;
    serveMenu({ folders: () => folders(), reviews: () => reviews() });
    const { queryClient } = renderWithApp(shell(), { route: '/catalog' });
    const item = await link('Reviews, 2 waiting');
    item.focus();
    folders = broken;
    await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    expect(queryClient.getQueryState(['folders', 'all'])?.status).toBe('error');
    expect(await link('Reviews, 2 waiting')).toBe(item);
    expect(document.activeElement).toBe(item);
    // Its number goes only with a failure of the queue itself.
    reviews = broken;
    await act(() => queryClient.invalidateQueries({ queryKey: ['reviews'] }));
    expect((await link('Reviews')).textContent).toBe('Reviews');
    expect(document.activeElement).toBe(item);
  });

  it('an administrator sees it without any folder', async () => {
    signIn('admin');
    const seen = serveMenu({ folders: () => errorResponse(500, 'internal') });
    renderWithApp(shell(), { route: '/catalog' });
    expect(await link('Reviews')).toBeTruthy();
    expect(seen.folders).toBe(0);
  });

  it('the page stays open to a member by its address', async () => {
    signIn();
    server.use(foldersHandler([folderView()]));
    renderWithApp(routes, { route: '/reviews' });
    expect(await screen.findByText('Nothing waits for your review')).toBeTruthy();
    await noLink(/^Reviews/);
  });
});

/** An answer that waits until the test sends one. */
function held() {
  let send!: (res: Response) => void;
  const response = new Promise<Response>((resolve) => {
    send = resolve;
  });
  return { response, send };
}

const SKILL = '/api/artifacts/skill/deploy-docker';
const list = () => [connection('gitea', 'missing')];

const folderHeading = () => screen.findByRole('heading', { name: 'General' });
const oneFolder = () => HttpResponse.json([folderView()]);

describe('an old failure of a shared query', () => {
  const pages = [
    {
      page: 'Tools',
      route: '/catalog',
      url: '/api/connections',
      key: ['connections'],
      data: list,
      shown: () => screen.findByRole('button', { name: 'Connect gitea' }),
    },
    {
      page: 'Reviews',
      route: '/reviews',
      url: '/api/reviews',
      key: ['reviews'],
      data: () => waiting(1),
      shown: () => screen.findByRole('link', { name: 'deploy-docker' }),
    },
    {
      page: 'the editor of a new skill',
      route: '/skills/new',
      url: '/api/folders',
      key: ['folders', 'all'],
      data: () => [folderView()],
      shown: () => screen.findByLabelText('Slug'),
    },
    {
      page: 'the editor of a skill',
      route: '/skills/deploy-docker/edit',
      url: '/api/folders',
      key: ['folders', 'all'],
      data: () => [folderView()],
      shown: () => screen.findByRole('button', { name: 'Save' }),
    },
  ];

  /** Loads the menu away from the page, fails its refetch, then opens the page. */
  async function openAfterFailure({ route, url, key, data }: (typeof pages)[number]) {
    signIn();
    sessionStorage.clear();
    let answer: () => Response | Promise<Response> = () => HttpResponse.json(data());
    // The first handler that matches answers: the one under test goes first.
    server.use(
      http.get(url, () => answer()),
      // The menu of a member asks for the queue only as a reviewer.
      foldersHandler([folderView({ canReview: url === '/api/reviews' })]),
      http.get('/api/skill-set/choices', () =>
        HttpResponse.json({ skills: [], folders: [], hidden: [] }),
      ),
      http.get('/api/catalog', () => HttpResponse.json([])),
      http.get(SKILL, () => HttpResponse.json(artifactView())),
    );
    const app = renderWithApp(routes, { route: '/nowhere' });
    const status = () => app.queryClient.getQueryState(key)?.status;
    await waitFor(() => expect(status()).toBe('success'));
    answer = broken;
    await act(() => app.queryClient.invalidateQueries({ queryKey: key }));
    expect(status()).toBe('error');
    const next = held();
    answer = () => next.response;
    await act(() => app.router.navigate(route));
    return { ...next, settled: () => app.queryClient.isFetching({ queryKey: key }) === 0 };
  }

  it.each(pages)('is not shown on $page while it asks again', async (page) => {
    const next = await openAfterFailure(page);
    expect(await page.shown()).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    next.send(HttpResponse.json(page.data()));
  });

  const isList = ({ url }: (typeof pages)[number]) => url !== '/api/folders';

  it.each(pages.filter(isList))(
    'gives way to the failure of the request of $page itself',
    async (page) => {
      const next = await openAfterFailure(page);
      await page.shown();
      next.send(errorResponse(500, 'internal'));
      expect(await screen.findByRole('alert')).toBeTruthy();
    },
  );

  it.each(pages.filter((page) => !isList(page)))(
    'nor does the failure of the request of $page itself close it',
    async (page) => {
      const next = await openAfterFailure(page);
      const shown = await page.shown();
      next.send(errorResponse(500, 'internal'));
      await waitFor(() => expect(next.settled()).toBe(true));
      expect(shown.isConnected).toBe(true);
      expect(screen.queryByRole('alert')).toBeNull();
    },
  );

  it('is not shown on the page of a folder while it asks again, and does not close it', async () => {
    signIn('admin');
    let answer: () => Response | Promise<Response> = oneFolder;
    server.use(
      http.get('/api/folders', () => answer()),
      ...['/api/users', '/api/baselines', '/api/reviews'].map((path) =>
        http.get(path, () => HttpResponse.json([])),
      ),
    );
    const { router, queryClient } = renderWithApp(routes, { route: '/admin/folders/general' });
    const heading = await folderHeading();
    answer = broken;
    await act(() => queryClient.invalidateQueries({ queryKey: ['folders'] }));
    expect(queryClient.getQueryState(['folders', 'all'])?.status).toBe('error');
    expect(heading.isConnected).toBe(true);
    await act(() => router.navigate('/nowhere'));

    const next = held();
    answer = () => next.response;
    await act(() => router.navigate('/admin/folders/general'));
    const again = await folderHeading();
    expect(screen.queryByRole('alert')).toBeNull();
    next.send(errorResponse(500, 'internal'));
    await waitFor(() => expect(queryClient.isFetching({ queryKey: ['folders'] })).toBe(0));
    expect(again.isConnected).toBe(true);
    // The failure of the request of the page itself.
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
  });
});
