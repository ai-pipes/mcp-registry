import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

// The real followClientRedirect runs; only the browser's navigation is replaced.
const followed = vi.fn();
vi.stubGlobal('location', {
  href: 'http://localhost:3000/',
  origin: 'http://localhost:3000',
  assign: followed,
});

const me = { userId: 'u1', name: 'Anna', role: 'member', groups: [] };
const view = {
  clientName: 'Claude',
  clientUri: 'https://claude.ai',
  redirectHost: 'claude.ai',
  scope: 'mcp',
};
const signedIn = http.get('/api/auth/me', () => HttpResponse.json(me));
const signedOut = http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated'));

let releaseGate: () => void;

describe('consent page', () => {
  const bodies: unknown[] = [];
  beforeEach(() => {
    followed.mockClear();
    bodies.length = 0;
    sessionStorage.clear();
  });
  function serve(readResponse: () => Response = () => HttpResponse.json(view)) {
    server.use(
      signedIn,
      http.post('/api/oauth/authorization', async ({ request }) => {
        bodies.push(await request.json());
        return readResponse();
      }),
      http.post('/api/oauth/authorization/decision', async ({ request }) => {
        bodies.push(await request.json());
        return HttpResponse.json({ redirectTo: 'https://claude.ai/cb?code=c' });
      }),
    );
  }

  it('shows the client, its site, the redirect host and the account', async () => {
    serve();
    renderWithApp(routes, { route: '/consent?request=r1' });
    expect(await screen.findByRole('heading', { name: 'Claude wants to connect' })).toBeTruthy();
    const link = screen.getByRole('link', { name: 'https://claude.ai' });
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(screen.getByText(strings.oauth.redirectsTo('claude.ai'))).toBeTruthy();
    expect(screen.getByText('Signed in as Anna')).toBeTruthy();
    expect(screen.getByText(strings.oauth.scope)).toBeTruthy();
    expect(screen.getByText(strings.oauth.unverified)).toBeTruthy();
    expect(screen.getByText(strings.oauth.duration)).toBeTruthy();
    expect(bodies).toEqual([{ request: 'r1' }]);
  });

  it('names the host of a client known by its metadata document', async () => {
    serve(() =>
      HttpResponse.json({
        ...view,
        clientUri: null,
        redirectHost: 'app.example.com',
        clientHost: 'app.example.com',
        loopbackRedirect: false,
      }),
    );
    renderWithApp(routes, { route: '/consent?request=r1' });
    expect(await screen.findByText(strings.oauth.clientHost('app.example.com'))).toBeTruthy();
    expect(screen.queryByText(strings.oauth.loopbackWarning('app.example.com'))).toBeNull();
    expect(screen.queryByText(strings.oauth.unverified)).toBeNull();
  });

  it('warns when such a client returns to an app on this computer', async () => {
    serve(() =>
      HttpResponse.json({
        ...view,
        redirectHost: 'localhost:7000',
        clientHost: 'app.example.com',
        loopbackRedirect: true,
      }),
    );
    renderWithApp(routes, { route: '/consent?request=r1' });
    const warning = await screen.findByText(strings.oauth.loopbackWarning('app.example.com'));
    expect(warning.closest('[role="note"]')).toBeTruthy();
  });

  it('says nothing of a host for a registered client (null or, from 2.4.0, absent)', async () => {
    serve(() => HttpResponse.json({ ...view, clientHost: null, loopbackRedirect: false }));
    renderWithApp(routes, { route: '/consent?request=r1' });
    await screen.findByRole('heading', { name: 'Claude wants to connect' });
    expect(screen.queryByText(/identifies itself as/)).toBeNull();
  });

  it('says nothing of a host when the view has no such keys, as 2.4.0 sends it', async () => {
    serve();
    renderWithApp(routes, { route: '/consent?request=r1' });
    await screen.findByRole('heading', { name: 'Claude wants to connect' });
    expect(screen.queryByText(/identifies itself as/)).toBeNull();
    expect(screen.queryByRole('note')).toBeNull();
  });

  it('does not make a link of a site that is not https', async () => {
    serve(() => HttpResponse.json({ ...view, clientUri: 'http://evil.example' }));
    renderWithApp(routes, { route: '/consent?request=r1' });
    await screen.findByText('http://evil.example');
    expect(screen.queryByRole('link', { name: 'http://evil.example' })).toBeNull();
  });

  it('Allow sends the decision and follows redirectTo', async () => {
    serve();
    const { user, queryClient } = renderWithApp(routes, { route: '/consent?request=r1' });
    await user.click(await screen.findByRole('button', { name: 'Allow' }));
    await waitFor(() => expect(followed).toHaveBeenCalledWith('https://claude.ai/cb?code=c'));
    expect(bodies).toEqual([{ request: 'r1' }, { request: 'r1', allow: true }]);
    // the request id is in no query key
    const keys = JSON.stringify(
      queryClient
        .getQueryCache()
        .getAll()
        .map((q) => q.queryKey),
    );
    expect(keys).not.toContain('r1');
  });

  it.each(['javascript:alert(1)', 'myapp://cb'])(
    'does not navigate to %s and shows a generic text',
    async (target) => {
      serve();
      server.use(
        http.post('/api/oauth/authorization/decision', () =>
          HttpResponse.json({ redirectTo: target }),
        ),
      );
      const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
      await user.click(await screen.findByRole('button', { name: 'Allow' }));
      expect(
        await screen.findByText(
          'The connection could not be completed. Reconnect it from your MCP client.',
        ),
      ).toBeTruthy();
      expect(followed).not.toHaveBeenCalled();
    },
  );

  it('Deny sends allow=false and follows redirectTo too', async () => {
    serve();
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    await user.click(await screen.findByRole('button', { name: 'Deny' }));
    await waitFor(() => expect(followed).toHaveBeenCalled());
    expect(bodies[1]).toEqual({ request: 'r1', allow: false });
  });

  it('disables both buttons while the decision is pending', async () => {
    serve();
    const gate = new Promise<void>((resolve) => {
      releaseGate = resolve;
    });
    server.use(
      http.post('/api/oauth/authorization/decision', async () => {
        await gate;
        return HttpResponse.json({ redirectTo: 'https://claude.ai/cb?code=c' });
      }),
    );
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    await user.click(await screen.findByRole('button', { name: 'Allow' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Allow' }).hasAttribute('disabled')).toBe(true);
      expect(screen.getByRole('button', { name: 'Deny' }).hasAttribute('disabled')).toBe(true);
    });
    releaseGate();
    await waitFor(() => expect(followed).toHaveBeenCalledTimes(1));
  });

  it('says so when the request expired', async () => {
    serve(() => errorResponse(404, 'not_found'));
    renderWithApp(routes, { route: '/consent?request=r1' });
    expect(await screen.findByText(strings.oauth.expired)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  });

  it('shows a text and does not redirect when the decision is forbidden', async () => {
    serve();
    server.use(
      http.post('/api/oauth/authorization/decision', () => errorResponse(403, 'forbidden')),
    );
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    await user.click(await screen.findByRole('button', { name: 'Allow' }));
    expect(await screen.findByText(strings.oauth.forbidden)).toBeTruthy();
    expect(followed).not.toHaveBeenCalled();
  });

  it('a signed-out visitor sees sign-in, with the request kept for OIDC and for a link', async () => {
    server.use(signedOut);
    renderWithApp(routes, { route: '/consent?request=r1' });
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe(
      `/api/auth/login?returnTo=${encodeURIComponent('/consent?request=r1')}`,
    );
    await waitFor(() =>
      expect(JSON.parse(sessionStorage.getItem('mcp.oauthRequest') ?? '{}').id).toBe('r1'),
    );
  });

  it('the SSO link carries the request in returnTo', async () => {
    server.use(signedOut);
    renderWithApp(routes, { route: '/consent?request=abc' });
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2Fconsent%3Frequest%3Dabc');
  });

  it('an old remembered request is dropped and the person lands on the catalog', async () => {
    sessionStorage.setItem(
      'mcp.oauthRequest',
      JSON.stringify({ id: 'old', at: Date.now() - 11 * 60 * 1000 }),
    );
    let session = false;
    server.use(
      http.get('/api/auth/me', () =>
        session ? HttpResponse.json(me) : errorResponse(401, 'unauthenticated'),
      ),
      http.post('/api/auth/link', () => {
        session = true;
        return new HttpResponse(null, { status: 204 });
      }),
      http.get('/api/catalog', () => HttpResponse.json([])),
    );
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    await screen.findByRole('heading', { name: 'Catalog', level: 1 });
    expect(router.state.location.pathname).toBe('/catalog');
    expect(sessionStorage.getItem('mcp.oauthRequest')).toBeNull();
  });

  it('a session found after a rejected link clears the remembered request', async () => {
    sessionStorage.setItem('mcp.oauthRequest', JSON.stringify({ id: 'r1', at: Date.now() }));
    let session = false;
    server.use(
      http.get('/api/auth/me', () =>
        session ? HttpResponse.json(me) : errorResponse(401, 'unauthenticated'),
      ),
      http.post('/api/auth/link', () => errorResponse(401, 'invalid_link')),
      http.get('/api/catalog', () => HttpResponse.json([])),
    );
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
    session = true; // another tab signed in
    await user.click(confirm);
    await screen.findByRole('heading', { name: 'Catalog', level: 1 });
    expect(router.state.location.pathname).toBe('/catalog');
    expect(sessionStorage.getItem('mcp.oauthRequest')).toBeNull();
  });

  it('after a link sign-in the person lands on the consent page and the key is cleared', async () => {
    sessionStorage.setItem('mcp.oauthRequest', JSON.stringify({ id: 'r1', at: Date.now() }));
    let session = false;
    serve();
    server.use(
      http.get('/api/auth/me', () =>
        session ? HttpResponse.json(me) : errorResponse(401, 'unauthenticated'),
      ),
      http.post('/api/auth/link', () => {
        session = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    expect(await screen.findByRole('button', { name: 'Allow' })).toBeTruthy();
    expect(router.state.location.pathname).toBe('/consent');
    expect(sessionStorage.getItem('mcp.oauthRequest')).toBeNull();
    expect(bodies[0]).toEqual({ request: 'r1' });
  });
});

describe('consent error page', () => {
  it.each([
    [
      'invalid_client',
      'This client is not registered here, or its metadata document could not be used. Reconnect it from your MCP client.',
    ],
    ['nonsense', 'The connection could not be completed. Reconnect it from your MCP client.'],
  ])('shows the text of %s', async (code, text) => {
    server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
    renderWithApp(routes, { route: `/consent/error?code=${code}` });
    expect(await screen.findByText(text)).toBeTruthy();
  });
});
