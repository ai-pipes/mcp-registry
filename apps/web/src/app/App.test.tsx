import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { setThemeChoice, THEME_KEY } from '@/lib/theme.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { App } from './App.tsx';
import { routes } from './routes.tsx';

describe('App', () => {
  it('runs the routes on the browser router: signed in, / opens the catalog in the shell', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({ userId: 'u1', name: 'Anna', role: 'member', groups: [] }),
      ),
      http.get('/api/catalog', () => HttpResponse.json([])),
    );
    render(
      <QueryClientProvider client={new QueryClient()}>
        <App />
      </QueryClientProvider>,
    );
    expect(await screen.findByRole('navigation', { name: 'Navigation' })).toBeTruthy();
    expect(await screen.findByRole('heading', { name: 'Catalog', level: 1 })).toBeTruthy();
  });
});

const signedOut = () =>
  server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));

describe('theme', () => {
  afterEach(() => {
    localStorage.clear();
    setThemeChoice('system');
  });

  // These pages stand outside the shell with its theme switch.
  it.each([
    ['the consent page', '/consent', 'main', () => signIn()],
    ['the consent error', '/consent/error?code=invalid_request', 'main', signedOut],
    ['the sign-in page', '/catalog', 'main', signedOut],
    [
      'a sign-in link that is loading',
      '/login#link=ll_x',
      '[aria-busy="true"]',
      () => {
        signedOut();
        server.use(http.get('/api/auth/methods', () => delay('infinite')));
      },
    ],
  ])('%s follows a choice made in another tab', async (_, route, shown, prepare) => {
    prepare();
    const { container } = renderWithApp(routes, { route });
    await expect.poll(() => container.querySelector(shown)).toBeTruthy();
    localStorage.setItem(THEME_KEY, 'dark');
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', { key: THEME_KEY }));
    });
    expect(document.documentElement.classList.contains('dark')).toBe(true);
  });
});
