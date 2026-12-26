import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { errorResponse, homeHandlers, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { routes } from './routes.tsx';

const me = (role: 'admin' | 'member') =>
  http.get('/api/auth/me', () =>
    HttpResponse.json({ userId: 'u1', name: 'Anna', role, groups: [] }),
  );

describe('routes and access', () => {
  it('a signed-out visitor sees the SSO login with a returnTo link', async () => {
    server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
    renderWithApp(routes, { route: '/tokens' });
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2Ftokens');
  });

  it.each([
    ['invalid_state', 'The sign-in attempt expired'],
    ['not_allowed', 'not in a group'],
    ['disabled', 'disabled by an administrator'],
    ['forbidden', 'suspended by your identity provider'],
    ['idp_unavailable', 'The sign-in provider is unavailable'],
    ['internal', 'Internal gateway error'],
    ['something_new', 'Sign-in failed'],
    ['__proto__', 'Sign-in failed'],
    ['constructor', 'Sign-in failed'],
    ['toString', 'Sign-in failed'],
  ])('/?loginError=%s shows a Russian message', async (code, text) => {
    server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
    renderWithApp(routes, { route: `/?loginError=${code}` });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain(text);
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2F');
  });

  it('the login page follows the system dark theme', async () => {
    const original = window.matchMedia;
    window.matchMedia = (q: string) => {
      // jsdom 31 defines `matches` as a getter on the prototype that cannot be shadowed by a derived
      // object, so a plain MediaQueryList stand-in is returned.
      return {
        matches: true,
        media: q,
        onchange: null,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
        dispatchEvent: () => false,
      };
    };
    try {
      server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
      renderWithApp(routes, { route: '/' });
      await screen.findByRole('link', { name: 'Sign in with SSO' });
      expect(document.documentElement.classList.contains('dark')).toBe(true);
    } finally {
      window.matchMedia = original;
      document.documentElement.classList.remove('dark');
    }
  });

  it('a member sees no admin menu and "Access denied" on admin routes', async () => {
    server.use(me('member'));
    renderWithApp(routes, { route: '/admin/users' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'People' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Users' })).toBeNull();
    expect(screen.queryByText('Manage')).toBeNull();
    expect(screen.getByRole('link', { name: 'My agents' })).toBeTruthy();
  });

  it('an admin sees the admin menu', async () => {
    server.use(
      me('admin'),
      http.get('/api/servers', () => HttpResponse.json([])),
    );
    renderWithApp(routes, { route: '/admin/servers' });
    expect(await screen.findByRole('link', { name: 'People' })).toBeTruthy();
    expect(await screen.findByText('No servers yet')).toBeTruthy();
  });

  it('/ is Home', async () => {
    server.use(me('member'), ...homeHandlers());
    const { router } = renderWithApp(routes, { route: '/' });
    expect(await screen.findByRole('group', { name: 'Home' })).toBeTruthy();
    expect(router.state.location.pathname).toBe('/');
  });

  it('the error of a sign-in leaves the address of a signed-in person, and nothing else does', async () => {
    server.use(me('member'), ...homeHandlers());
    const { router } = renderWithApp(routes, { route: '/tokens' });
    await screen.findByRole('heading', { name: 'Tokens', level: 1 });
    const seen: string[] = [];
    router.subscribe(({ location }) => {
      const address = location.pathname + location.search;
      if (seen.at(-1) !== address) seen.push(address);
    });
    await act(() => router.navigate('/?a=1&loginError=invalid_state&b=2'));
    expect(await screen.findByRole('group', { name: 'Home' })).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe('?a=1&b=2'));
    expect(screen.queryByRole('alert')).toBeNull();
    // The address was replaced: "back" does not lead to the error.
    await act(() => router.navigate(-1));
    await screen.findByRole('heading', { name: 'Tokens', level: 1 });
    expect(seen).toEqual(['/?a=1&loginError=invalid_state&b=2', '/?a=1&b=2', '/tokens']);
  });

  it('a page opened with the error of a sign-in is Home for a person with a session', async () => {
    server.use(me('member'), ...homeHandlers());
    const { router } = renderWithApp(routes, { route: '/?loginError=invalid_state' });
    expect(await screen.findByRole('group', { name: 'Home' })).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(router.state.location.pathname).toBe('/');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    ['/connections', '/catalog'],
    ['/admin', '/admin/servers'],
  ])('%s still leads to %s', async (route, page) => {
    server.use(
      me('admin'),
      http.get('/api/catalog', () => HttpResponse.json([])),
      http.get('/api/servers', () => HttpResponse.json([])),
    );
    const { router } = renderWithApp(routes, { route });
    await waitFor(() => expect(router.state.location.pathname).toBe(page));
  });
});
