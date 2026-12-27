import type { CatalogServer, ConnectionSummary, UsageResponse } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { routes } from '@/app/routes.tsx';
import { redirectTo } from '@/lib/navigate.ts';
import { homeHandlers, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

// A sign-in at the service's own page leaves the app; the server brings the browser to
// /connections. Each `open` is a page loaded anew.
vi.mock('@/lib/navigate.ts', () => ({ redirectTo: vi.fn() }));

const NAMES = ['Docs', 'Gitea', 'Jira'];
const catalog: CatalogServer[] = NAMES.map((name) => ({
  slug: name.toLowerCase(),
  name,
  description: '',
  tools: [{ ref: `${name.toLowerCase()}.get`, title: null, description: '', annotations: {} }],
}));
const connections = (states: Partial<Record<string, ConnectionSummary['status']>>) =>
  NAMES.map((name) => ({
    server: name.toLowerCase(),
    name,
    authKind: 'oauth_user' as const,
    status: states[name] ?? 'missing',
  }));
const usage = (hasCalls: boolean): UsageResponse => ({
  hasCalls,
  days: Array.from({ length: 7 }, (_, i) => ({ day: `2026-12-0${i + 1}`, calls: 0, failed: 0 })),
  servers: [],
});

let signIns: ConnectionSummary[];
let hasCalls: boolean;

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  vi.mocked(redirectTo).mockClear();
  signIns = connections({});
  hasCalls = false;
  server.use(
    http.get('/api/catalog', () => HttpResponse.json(catalog)),
    http.get('/api/connections', () => HttpResponse.json(signIns)),
    http.get('/api/usage', () => HttpResponse.json(usage(hasCalls))),
    http.post('/api/connections/:slug/start', () =>
      HttpResponse.json({ url: 'https://id.example.com/authorize' }),
    ),
    ...homeHandlers(),
  );
});

const open = (route: string) => {
  signIn();
  return renderWithApp(routes, { route });
};
/** Presses the button of a service and leaves for its page. */
async function leave(app: ReturnType<typeof open>, name: string) {
  await app.user.click(await screen.findByRole('button', { name }));
  await app.user.click(await screen.findByRole('button', { name: /^Continue to / }));
  await waitFor(() => expect(redirectTo).toHaveBeenCalledTimes(1));
  app.unmount();
}
const step = (name: RegExp) => screen.findByRole('button', { name });
const cleaned = ({ router }: ReturnType<typeof open>) =>
  waitFor(() => {
    expect(router.state.location.pathname).toBe('/');
    expect(router.state.location.search).toBe('');
  });

async function begin() {
  const app = open('/');
  await app.user.click(await step(/^2?Sign in to your services/));
  await leave(app, 'Connect Gitea');
}

describe('begun in the guide', () => {
  it('comes back to step 2, where the service is connected', async () => {
    await begin();
    signIns = connections({ Gitea: 'ready' });
    const app = open('/connections?connected=gitea');
    expect(await screen.findByText('Gitea connected')).toBeTruthy();
    await cleaned(app);
    const services = await step(/^2?Sign in to your services/);
    expect(services.getAttribute('aria-expanded')).toBe('true');
    const list = within(screen.getByRole('list', { name: 'Sign in to your services' }));
    const row = list.getByText('Gitea').closest('li')!;
    expect(within(row).getByText('Connected')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('comes back there after a refusal, with the reason', async () => {
    await begin();
    const app = open('/connections?error=denied');
    expect((await screen.findByRole('alert')).textContent).toContain('You declined');
    await cleaned(app);
    const services = await step(/^2?Sign in to your services/);
    expect(services.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByRole('button', { name: 'Connect Gitea' })).toBeTruthy();
    // It belongs to the guide.
    await app.user.click(screen.getByRole('button', { name: 'Skip the guide' }));
    await screen.findByRole('heading', { level: 1, name: 'No agent connected yet' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a refusal is no news on Home after the first call', async () => {
    await begin();
    const app = open('/connections?error=denied');
    await screen.findByRole('alert');
    await cleaned(app);
    hasCalls = true;
    await act(() => app.queryClient.refetchQueries({ queryKey: queryKeys.anyUsage }));
    await app.user.click(await screen.findByRole('button', { name: 'Go to Home' }));
    await screen.findByRole('region', { name: 'Your agents' });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('is told once: the next visit starts where the guide would', async () => {
    await begin();
    signIns = connections({ Gitea: 'ready' });
    const app = open('/connections?connected=gitea');
    await cleaned(app);
    app.unmount();
    open('/');
    expect((await step(/^1?Connect your agent/)).getAttribute('aria-expanded')).toBe('true');
  });
});

describe('begun on Home', () => {
  beforeEach(() => {
    hasCalls = true;
    signIns = connections({ Jira: 'expired' });
  });

  it('comes back to Home, which says that it worked', async () => {
    await leave(open('/'), 'Sign in again to Jira');
    signIns = connections({ Jira: 'ready' });
    const app = open('/connections?connected=jira');
    expect(await screen.findByText('Jira connected')).toBeTruthy();
    await cleaned(app);
    expect(screen.queryByText('Sign in to Jira again')).toBeNull();
  });

  it('comes back to Home after a refusal, with the reason', async () => {
    await leave(open('/'), 'Sign in again to Jira');
    const app = open('/connections?error=exchange_failed');
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Connection failed');
    await cleaned(app);
    expect(await screen.findByRole('button', { name: 'Sign in again to Jira' })).toBeTruthy();
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('a later one from Tools comes back to Tools', async () => {
    await leave(open('/'), 'Sign in again to Jira');
    vi.mocked(redirectTo).mockClear();
    // Back from the service without an answer, straight to Tools.
    await leave(open('/catalog'), 'Connect Gitea');
    const app = open('/connections?connected=gitea');
    await screen.findByRole('heading', { level: 1, name: 'Tools' });
    await waitFor(() => expect(app.router.state.location.pathname).toBe('/catalog'));
  });

  it('a visit of Home without an answer ends the wait for one', async () => {
    await leave(open('/'), 'Sign in again to Jira');
    const back = open('/');
    await screen.findByRole('button', { name: 'Sign in again to Jira' });
    back.unmount();
    const app = open('/connections?error=denied');
    await screen.findByRole('heading', { level: 1, name: 'Tools' });
    expect(app.router.state.location.pathname).toBe('/catalog');
  });

  it('a link of an agent leads to Tools all the same', async () => {
    await leave(open('/'), 'Sign in again to Jira');
    const app = open('/connections');
    await screen.findByRole('heading', { level: 1, name: 'Tools' });
    await waitFor(() => expect(app.router.state.location.search).toBe('?show=need'));
  });
});
