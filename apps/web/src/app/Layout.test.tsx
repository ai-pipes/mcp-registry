import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import type { RouteObject } from 'react-router';
import { describe, expect, it, vi } from 'vite-plus/test';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { useUnsavedChanges } from '@/lib/unsavedChanges.ts';
import { Layout } from './Layout.tsx';
import { routes } from './routes.tsx';

const signedIn = () =>
  server.use(
    http.get('/api/auth/me', () =>
      HttpResponse.json({ userId: 'u1', name: 'Anna', role: 'member', groups: [] }),
    ),
  );

describe('sidebar version', () => {
  it('shows the gateway version in the sidebar', async () => {
    signedIn();
    server.use(http.get('/api/version', () => HttpResponse.json({ version: '1.2.3' })));
    renderWithApp(routes, { route: '/catalog' });
    expect(await screen.findByText('v1.2.3')).toBeTruthy();
  });

  it('shows nothing when the version request fails', async () => {
    signedIn();
    server.use(http.get('/api/version', () => errorResponse(500, 'internal')));
    renderWithApp(routes, { route: '/catalog' });
    expect(await screen.findByText('Anna')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeTruthy();
    expect(screen.queryByText(/^v\d/)).toBeNull();
  });

  it('a long version does not add inline styles', async () => {
    signedIn();
    server.use(http.get('/api/version', () => HttpResponse.json({ version: '1.10.12-rc.1' })));
    renderWithApp(routes, { route: '/catalog' });
    const line = await screen.findByText('v1.10.12-rc.1');
    expect(line.hasAttribute('style')).toBe(false);
    expect(document.querySelectorAll('style').length).toBe(0);
  });
});

/** A page holding unsaved changes, inside the real shell. */
function DirtyPage() {
  useUnsavedChanges(true);
  return <h1>Editing</h1>;
}

const shellWithDirtyPage: RouteObject[] = [
  {
    element: (
      <AuthProvider>
        <RequireAuth />
      </AuthProvider>
    ),
    children: [{ element: <Layout />, children: [{ path: 'edit', element: <DirtyPage /> }] }],
  },
];

describe('sign out', () => {
  it('signs out at once when nothing is unsaved', async () => {
    signedIn();
    let calls = 0;
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([])),
      http.post('/api/auth/logout', () => {
        calls += 1;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/tokens' });
    await user.click(await screen.findByRole('button', { name: 'Sign out' }));
    await waitFor(() => expect(calls).toBe(1));
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('with unsaved changes asks first; Cancel keeps the session', async () => {
    signedIn();
    let calls = 0;
    server.use(
      http.post('/api/auth/logout', () => {
        calls += 1;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(shellWithDirtyPage, { route: '/edit' });
    await user.click(await screen.findByRole('button', { name: 'Sign out' }));
    let dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Leave without saving?')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(calls).toBe(0);

    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(calls).toBe(1);
  });
});

describe('theme switch', () => {
  it('is in the side bar and in the menu of a phone', async () => {
    signedIn();
    const { user } = renderWithApp(shellWithDirtyPage, { route: '/edit' });
    const sideBar = await screen.findByRole('complementary');
    expect(within(sideBar).getByRole('combobox', { name: 'Theme' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Open menu' }));
    const menu = await screen.findByRole('dialog', { name: 'Navigation' });
    expect(within(menu).getByRole('combobox', { name: 'Theme' })).toBeTruthy();
  });
});

describe('scroll position', () => {
  it('a navigation to a new route starts at the top of the window', async () => {
    signedIn();
    const scrollTo = vi.fn();
    window.scrollTo = scrollTo as typeof window.scrollTo;
    const { user, router } = renderWithApp(routes, { route: '/catalog' });
    await user.click(await screen.findByRole('link', { name: 'Folders' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/folders'));
    await waitFor(() => expect(scrollTo).toHaveBeenCalledWith(0, 0));
  });
});
