import type { FolderView } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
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
import { ConnectionsPage } from '@/connections/ConnectionsPage.tsx';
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

const broken = () => errorResponse(500, 'internal');
const expired = () => errorResponse(401, 'unauthenticated');

describe('numbers in the menu', () => {
  it('counts the services that are not ready and the changes that wait', async () => {
    signIn('admin');
    serveMenu({
      connections: () =>
        HttpResponse.json([
          connection('a', 'missing'),
          connection('b', 'expired'),
          connection('c', 'ready'),
        ]),
      reviews: () => HttpResponse.json(waiting(2)),
    });
    renderWithApp(shell(), { route: '/catalog' });
    expect((await link('Tools, 2 to connect')).textContent).toBe('Tools2');
    expect((await link('Reviews, 2 waiting')).textContent).toBe('Reviews2');
  });

  it('shows them in the phone menu too', async () => {
    signIn('admin');
    serveMenu({
      connections: () => HttpResponse.json([connection('a', 'missing')]),
      reviews: () => HttpResponse.json(waiting(3)),
    });
    const { user } = renderWithApp(shell(), { route: '/catalog' });
    await link('Reviews, 3 waiting');
    await user.click(screen.getByRole('button', { name: 'Open menu' }));
    const menu = await screen.findByRole('dialog', { name: 'Menu' });
    expect(within(menu).getByRole('link', { name: 'Tools, 1 to connect' })).toBeTruthy();
    expect(within(menu).getByRole('link', { name: 'Reviews, 3 waiting' })).toBeTruthy();
  });

  it('shows no number for nothing', async () => {
    signIn('admin');
    const seen = serveMenu({
      connections: () => HttpResponse.json([connection('a', 'ready')]),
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
        HttpResponse.json(Array.from({ length: 120 }, (_, i) => connection(`s${i}`, 'missing'))),
      reviews: () => HttpResponse.json(waiting(100)),
    });
    renderWithApp(shell(), { route: '/catalog' });
    expect((await link('Tools, 99+ to connect')).textContent).toBe('Tools99+');
    expect((await link('Reviews, 99+ waiting')).textContent).toBe('Reviews99+');
  });

  it('failed requests leave the menu without numbers, say nothing and are not repeated', async () => {
    signIn('admin');
    const seen = serveMenu({ connections: broken, reviews: broken });
    const { queryClient } = renderWithApp(shell(), { route: '/catalog' });
    // The app repeats a request that failed; the menu does not.
    queryClient.setDefaultOptions({ queries: { retry: 2, retryDelay: 1 } });
    await waitFor(() => expect(queryClient.getQueryState(['reviews'])?.status).toBe('error'));
    await waitFor(() => expect(queryClient.getQueryState(['connections'])?.status).toBe('error'));
    expect((await link('Tools')).textContent).toBe('Tools');
    expect((await link('Reviews')).textContent).toBe('Reviews');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(seen).toMatchObject({ connections: 1, reviews: 1 });
  });

  it('a page that shares a request keeps its own retries', async () => {
    signIn();
    let calls = 0;
    serveMenu({
      connections: () => {
        calls += 1;
        return calls === 1
          ? errorResponse(500, 'internal')
          : HttpResponse.json([connection('gitea', 'missing')]);
      },
    });
    const { queryClient } = renderWithApp(shell(<ConnectionsPage />), { route: '/connections' });
    queryClient.setDefaultOptions({ queries: { retry: 2, retryDelay: 1 } });
    expect(await screen.findByRole('button', { name: 'Connect gitea' })).toBeTruthy();
    expect(await link('Tools, 1 to connect')).toBeTruthy();
    expect(calls).toBe(2);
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
    let status: 'ready' | 'missing' = 'ready';
    serveMenu({ connections: () => HttpResponse.json([connection('gitea', status)]) });
    server.use(
      http.delete('/api/connections/gitea', () => {
        status = 'missing';
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(shell(<ConnectionsPage />), { route: '/connections' });
    await user.click(await screen.findByRole('button', { name: 'Disconnect gitea' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    expect(await link('Tools, 1 to connect')).toBeTruthy();
  });

  it('follows a saved token without a reload', async () => {
    signIn();
    let status: 'ready' | 'missing' = 'missing';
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
    const { user } = renderWithApp(shell(<ConnectionsPage />), { route: '/connections' });
    await link('Tools, 1 to connect');
    await user.type(screen.getByLabelText('Token for grafana'), 't');
    await user.click(screen.getByRole('button', { name: 'Save token for grafana' }));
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
    const { user } = renderWithApp(routes, { route: '/reviews/skill/deploy-docker' });
    await link('Reviews, 1 waiting');
    await user.click(await screen.findByRole('button', { name: 'Reject' }));
    expect(await link('Reviews')).toBeTruthy();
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
    expect(await screen.findByText('Nothing is waiting for your review')).toBeTruthy();
    await noLink(/^Reviews/);
  });
});
