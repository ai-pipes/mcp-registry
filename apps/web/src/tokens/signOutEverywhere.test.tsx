import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { TokensPage } from './TokensPage.tsx';

function open() {
  signIn();
  return renderWithApp(
    <AuthProvider>
      <TokensPage />
    </AuthProvider>,
    { route: '/tokens' },
  );
}

describe('Sign out everywhere', () => {
  it('asks first, then ends every session and drops the cached person', async () => {
    let calls = 0;
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([])),
      http.get('/api/oauth/grants', () => HttpResponse.json([])),
      http.post('/api/auth/logout-all', () => {
        calls += 1;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user, queryClient } = open();
    await user.click(await screen.findByRole('button', { name: 'Sign out everywhere' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Sign out in every browser?' });
    expect(calls).toBe(0);
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }));
    await waitFor(() => expect(calls).toBe(1));
    await waitFor(() => expect(queryClient.getQueryData(['auth', 'me'])).toBeNull());
  });

  it.each([204, 401])(
    'answered %i, it shows the sign-in page with the focus on its title, and tells of no session that ended',
    async (status) => {
      signIn();
      server.use(
        http.get('/api/tokens', () => HttpResponse.json([])),
        http.get('/api/oauth/grants', () => HttpResponse.json([])),
        http.post('/api/auth/logout-all', () =>
          status === 204
            ? new HttpResponse(null, { status })
            : errorResponse(status, 'unauthenticated'),
        ),
      );
      const { user } = renderWithApp(routes, { route: '/tokens' });
      await user.click(await screen.findByRole('button', { name: 'Sign out everywhere' }));
      const dialog = await screen.findByRole('alertdialog');
      await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }));
      await screen.findByRole('link', { name: 'Sign in with SSO' });
      expect(screen.queryByText(/Your session ended/)).toBeNull();
      const title = screen.getByRole('heading', { level: 1, name: 'Sign in to MCP Registry' });
      await waitFor(() => expect(document.activeElement).toBe(title));
    },
  );

  it('keeps the session and shows the error when the request fails', async () => {
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([])),
      http.get('/api/oauth/grants', () => HttpResponse.json([])),
      http.post('/api/auth/logout-all', () => errorResponse(500, 'internal')),
    );
    const { user, queryClient } = open();
    await user.click(await screen.findByRole('button', { name: 'Sign out everywhere' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Sign out in every browser?' });
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }));
    await waitFor(() => expect(within(dialog).getByRole('alert')).toBeTruthy());
    expect(queryClient.getQueryData(['auth', 'me'])).not.toBeNull();
  });
});
