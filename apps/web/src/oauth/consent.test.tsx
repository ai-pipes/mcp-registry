import { onlineManager } from '@tanstack/react-query';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { strings } from '@/strings.ts';
import { errorResponse, homeHandlers, server } from '../../test/msw/handlers.ts';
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

const DECISION = '/api/oauth/authorization/decision';
const t = strings.oauth;

/** What the card says beside the name of a fact. */
const fact = (name: string) => screen.getByText(name, { selector: 'dt' }).nextElementSibling;
const button = (name: string) => screen.getByRole('button', { name });
const isOff = (name: string) =>
  button(name).hasAttribute('disabled') || button(name).getAttribute('aria-disabled') === 'true';
const noDecision = () => {
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull();
};

/** Answers the decision with each of these in turn, the last one again and again. */
function decideWith(...answers: (() => Response)[]) {
  const sent: unknown[] = [];
  server.use(
    http.post(DECISION, async ({ request }) => {
      sent.push(await request.json());
      return answers[Math.min(sent.length, answers.length) - 1]!();
    }),
  );
  return sent;
}

function gateOf() {
  let open!: () => void;
  const passed = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { passed, open };
}

describe('consent page', () => {
  const bodies: unknown[] = [];
  beforeEach(() => {
    followed.mockClear();
    bodies.length = 0;
    sessionStorage.clear();
  });
  afterEach(() => onlineManager.setOnline(true));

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
    expect(fact(t.site)?.contains(link)).toBe(true);
    expect(fact(t.returnsTo)?.textContent).toBe('claude.ai');
    expect(fact(t.you)?.textContent).toBe('Anna');
    expect(screen.getByText(t.gets)).toBeTruthy();
    const note = screen.getByRole('note');
    expect(within(note).getByText('Nobody checked this name')).toBeTruthy();
    expect(within(note).getByText(t.unverified)).toBeTruthy();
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
    const calm = await screen.findByText(/^The name comes from a page on/);
    expect(calm.textContent).toBe('The name comes from a page on app.example.com.');
    expect(fact(t.describedAt)?.textContent).toBe('app.example.com');
    expect(screen.queryByText(t.site, { selector: 'dt' })).toBeNull();
    expect(screen.queryByRole('note')).toBeNull();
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
    const note = await screen.findByRole('note');
    expect(note.textContent).toContain('Did you start this yourself?');
    expect(note.textContent).toContain(
      'The sign-in returns to an app on your computer, not to app.example.com. Allow it only if',
    );
    expect(fact(t.returnsTo)?.textContent).toBe('localhost:7000');
    expect(screen.queryByText('Nobody checked this name')).toBeNull();
    // The site is the document's word too; only the host that holds the document is known.
    expect(screen.queryByText('https://claude.ai')).toBeNull();
  });

  it.each([
    ['null', { clientHost: null, loopbackRedirect: false }],
    ['null, with a return to this computer', { clientHost: null, loopbackRedirect: true }],
    ['absent, as 2.4.0 sends it', {}],
  ])('nobody vouches for a client whose host is %s', async (_, more) => {
    serve(() => HttpResponse.json({ ...view, ...more }));
    renderWithApp(routes, { route: '/consent?request=r1' });
    const note = await screen.findByRole('note');
    expect(note.textContent).toContain('Nobody checked this name');
    expect(screen.queryByText(t.describedAt)).toBeNull();
    expect(screen.queryByText(/comes from a page/)).toBeNull();
  });

  it('a client without a site is not said to have given one', async () => {
    serve(() => HttpResponse.json({ ...view, clientUri: null }));
    renderWithApp(routes, { route: '/consent?request=r1' });
    const note = await screen.findByRole('note');
    expect(fact(t.site)?.textContent).toBe('None given');
    expect(note.textContent).toContain(t.unverifiedNoSite);
  });

  it('shows the hidden characters of the name, the site and the hosts', async () => {
    serve(() =>
      HttpResponse.json({
        ...view,
        clientName: 'Cla\u202Eude',
        clientUri: 'https://claude.ai/\u200Bx',
        redirectHost: 'a\u200Bb',
      }),
    );
    renderWithApp(routes, { route: '/consent?request=r1' });
    expect((await screen.findByRole('heading')).textContent).toBe('ClaU+202Eude wants to connect');
    expect(fact(t.site)?.textContent).toBe('https://claude.ai/U+200Bx');
    expect(fact(t.returnsTo)?.textContent).toBe('aU+200Bb');
  });

  it('does not name a person it could not check', async () => {
    serve();
    const { queryClient } = renderWithApp(routes, { route: '/consent?request=r1' });
    await screen.findByText('Anna');
    server.use(http.get('/api/auth/me', () => errorResponse(500, 'internal')));
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });
    await waitFor(() => expect(fact(t.you)?.textContent).toBe(t.youUnknown));
  });

  it('opens with the focus on its title, which is read with what the agent gets', async () => {
    serve();
    renderWithApp(routes, { route: '/consent?request=r1' });
    const title = await screen.findByRole('heading');
    expect(document.activeElement).toBe(title);
    const about = document.getElementById(title.getAttribute('aria-describedby') ?? '');
    expect(about?.textContent).toBe(t.gets);
    // Who goes straight to the button hears the warning too.
    const warning = document.getElementById(button('Allow').getAttribute('aria-describedby') ?? '');
    expect(warning?.textContent).toContain('Nobody checked this name');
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
    const mutations = queryClient.getMutationCache().getAll();
    expect(JSON.stringify(mutations.map((m) => m.state)).includes('r1')).toBe(false);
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
      expect(await screen.findByText(t.errors.unknown)).toBeTruthy();
      expect(screen.getByRole('heading').textContent).toBe('The agent could not connect');
      noDecision(); // it was taken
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

  it.each([
    ['Allow', 'Allowing…', 'Deny', true],
    ['Deny', 'Denying…', 'Allow', false],
  ])(
    '%s is sent once, both buttons are off then and after it',
    async (name, busy, other, allow) => {
      serve();
      const gate = gateOf();
      const sent: unknown[] = [];
      server.use(
        http.post(DECISION, async ({ request }) => {
          sent.push(await request.json());
          await gate.passed;
          return HttpResponse.json({ redirectTo: 'https://claude.ai/cb?code=c' });
        }),
      );
      const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
      await screen.findByRole('button', { name });
      const status = screen.getByRole('status');
      expect(status.textContent).toBe('');
      const pressed = button(name);
      pressed.focus();
      fireEvent.click(pressed);
      fireEvent.click(button(other)); // before the page could show that it is busy
      await screen.findByRole('button', { name: busy });
      expect(status.textContent).toBe(busy);
      expect([isOff(busy), isOff(other)]).toEqual([true, true]);
      expect(document.activeElement).toBe(pressed);
      await user.keyboard('{Enter}');
      gate.open();
      await waitFor(() => expect(followed).toHaveBeenCalledTimes(1));
      expect([isOff(busy), isOff(other)]).toEqual([true, true]);
      expect(sent).toEqual([{ request: 'r1', allow }]);
    },
  );

  it('says so when the request expired', async () => {
    serve(() => errorResponse(404, 'not_found'));
    renderWithApp(routes, { route: '/consent?request=r1' });
    expect(await screen.findByRole('heading', { name: 'This request expired' })).toBeTruthy();
    expect(screen.getByText(t.expired)).toBeTruthy();
    expect(screen.getByRole('link', { name: t.openGateway }).getAttribute('href')).toBe('/');
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    noDecision();
  });

  it('asks nothing without a request', async () => {
    serve();
    renderWithApp(routes, { route: '/consent' });
    expect(await screen.findByRole('heading', { name: 'This request expired' })).toBeTruthy();
    expect(bodies).toEqual([]);
  });

  it.each([
    [404, 'not_found', 'This request expired', t.expired],
    [403, 'forbidden', 'You cannot connect agents', t.forbidden],
  ])(
    'a decision answered %i makes the whole card about it, without a redirect',
    async (status, code, title, text) => {
      serve();
      decideWith(() => errorResponse(status, code));
      const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
      await user.click(await screen.findByRole('button', { name: 'Allow' }));
      const heading = await screen.findByRole('heading', { name: title });
      expect(screen.getByText(text)).toBeTruthy();
      expect(document.activeElement).toBe(heading); // the pressed button is gone
      noDecision();
      expect(followed).not.toHaveBeenCalled();
    },
  );

  it.each([
    ['a failure of the gateway', () => errorResponse(500, 'internal')],
    ['a 404 of a proxy', () => new HttpResponse('no such page', { status: 404 })],
    ['a 403 that is not about the account', () => errorResponse(403, 'csrf')],
  ])('%s leaves the decision to be sent again', async (_, failure) => {
    serve();
    const sent = decideWith(failure, () =>
      HttpResponse.json({ redirectTo: 'https://claude.ai/cb?code=c' }),
    );
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    await user.click(await screen.findByRole('button', { name: 'Allow' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Your answer did not go through');
    expect(document.activeElement).toBe(button('Allow'));
    await user.click(button('Allow'));
    await waitFor(() => expect(followed).toHaveBeenCalledTimes(1));
    expect(sent).toHaveLength(2);
  });

  describe('a decision whose answer was lost', () => {
    const lost = [
      ['the connection broke', () => HttpResponse.error()],
      ['a proxy answered', () => new HttpResponse('bad gateway', { status: 502 })],
      ['the answer could not be read', () => HttpResponse.json({})],
    ] as const;

    it.each(lost)('may have gone through: %s', async (_, failure) => {
      serve();
      // The gateway took the first one, so the request is gone.
      decideWith(failure, () => errorResponse(404, 'not_found'));
      const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
      await user.click(await screen.findByRole('button', { name: 'Allow' }));
      expect((await screen.findByRole('alert')).textContent).toContain(t.unsureTitle);
      await user.click(button('Allow'));
      expect(await screen.findByRole('heading', { name: t.closedTitle })).toBeTruthy();
      expect(screen.getByText(t.closed)).toBeTruthy();
      noDecision();
    });

    it('is not forgotten after another failure, and nobody says that nothing was connected', async () => {
      serve();
      decideWith(
        () => HttpResponse.error(),
        () => errorResponse(500, 'internal'),
        () => errorResponse(403, 'forbidden'),
      );
      const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
      await user.click(await screen.findByRole('button', { name: 'Allow' }));
      await screen.findByText(t.unsureTitle);
      await user.click(button('Allow'));
      await waitFor(() => expect(isOff('Allow')).toBe(false));
      expect(await screen.findByText(t.unsureTitle)).toBeTruthy();
      await user.click(button('Allow'));
      expect(await screen.findByText(t.forbiddenUnsure)).toBeTruthy();
      expect(screen.queryByText(/Nothing was connected/)).toBeNull();
    });
  });

  it('a decision made offline fails at once and is not sent later', async () => {
    serve();
    const sent = decideWith(() => HttpResponse.error());
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    await screen.findByRole('button', { name: 'Allow' });
    onlineManager.setOnline(false);
    await user.click(button('Allow'));
    expect(await screen.findByText(t.unsureTitle)).toBeTruthy();
    onlineManager.setOnline(true);
    expect(sent).toHaveLength(1);
  });

  it('a request that could not be loaded is asked for again, once per press', async () => {
    const gate = gateOf();
    let asked = 0;
    serve();
    server.use(
      http.post('/api/oauth/authorization', async () => {
        asked += 1;
        if (asked === 3) await gate.passed;
        return asked < 3 ? errorResponse(500, 'internal') : HttpResponse.json(view);
      }),
    );
    const { user } = renderWithApp(routes, { route: '/consent?request=r1' });
    const again = await screen.findByRole('button', { name: 'Try again' });
    expect(screen.getByText(t.notLoaded)).toBeTruthy();
    expect(screen.getByRole('link', { name: t.openGateway })).toBeTruthy();
    noDecision();

    again.focus();
    fireEvent.click(again);
    fireEvent.click(again);
    // Another failure is read out, and the button keeps the focus.
    await waitFor(() => expect(screen.getByRole('status').textContent).toBe(t.notLoaded));
    expect(asked).toBe(2);
    expect(document.activeElement).toBe(again);

    await user.click(again);
    await waitFor(() => expect(isOff('Try again')).toBe(true));
    expect(screen.getByRole('status').textContent).toBe(strings.common.loading);
    gate.open();
    const title = await screen.findByRole('heading', { name: 'Claude wants to connect' });
    expect(document.activeElement).toBe(title);
    expect(asked).toBe(3);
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

  it('an old remembered request is dropped and the person lands on Home', async () => {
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
      ...homeHandlers(),
    );
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    await screen.findByRole('group', { name: 'Home' });
    expect(router.state.location.pathname).toBe('/');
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
      ...homeHandlers(),
    );
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
    session = true; // another tab signed in
    await user.click(confirm);
    await screen.findByRole('group', { name: 'Home' });
    expect(router.state.location.pathname).toBe('/');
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
    ['invalid_request', t.errors.invalid_request],
    ['invalid_client', t.errors.invalid_client],
    ['invalid_redirect_uri', t.errors.invalid_redirect_uri],
    ['server_error', t.errors.server_error],
    ['unknown', t.errors.unknown],
    ['nonsense', t.errors.unknown],
    ['toString', t.errors.unknown],
  ])('shows the text of %s', async (code, text) => {
    server.use(signedOut);
    renderWithApp(routes, { route: `/consent/error?code=${code}` });
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'The agent could not connect' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open the gateway' }).getAttribute('href')).toBe('/');
  });
});
