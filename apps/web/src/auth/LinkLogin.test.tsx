import { onlineManager } from '@tanstack/react-query';
import { screen, waitFor } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { StrictMode } from 'react';
import { Outlet } from 'react-router';
import { afterEach, beforeEach, describe, expect, it } from 'vite-plus/test';
import { AuthProvider, useAuth } from './AuthProvider.tsx';
import { LinkLogin } from './LinkLogin.tsx';
import { routes } from '@/app/routes.tsx';
import { errorResponse, homeHandlers, server } from '../../test/msw/handlers.ts';
import { strings } from '@/strings.ts';
import { renderWithApp } from '../../test/setup.ts';

function StrictModeShell() {
  return (
    <StrictMode>
      <Outlet />
    </StrictMode>
  );
}

function AfterSession() {
  const { status } = useAuth();
  return status === 'loading' ? null : <LinkLogin />;
}

const signedOut = http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated'));
/** What the one message says; an error is also put, in words alone, where it is announced. */
const toast = async () =>
  (
    await screen.findByText(/^The (link did not work|gateway did not answer about the link)\./, {
      selector: '[role="group"] *',
    })
  ).textContent;
const home = () => screen.findByRole('group', { name: 'Home' });

const card = () => screen.getByRole('main').textContent;
const off = (name: string) => {
  const button = screen.getByRole<HTMLButtonElement>('button', { name });
  return button.disabled || button.getAttribute('aria-disabled') === 'true';
};

describe('LinkLogin', () => {
  const bodies: unknown[] = [];
  function signedOutWithLink(
    linkResponse: () => Response = () => new HttpResponse(null, { status: 204 }),
  ) {
    bodies.length = 0;
    let session = false;
    server.use(
      http.get('/api/auth/me', () =>
        session
          ? HttpResponse.json({ userId: 'u1', name: 'Anna', role: 'member', groups: [] })
          : errorResponse(401, 'unauthenticated'),
      ),
      http.post('/api/auth/link', async ({ request }) => {
        bodies.push(await request.json());
        const res = linkResponse();
        if (res.status === 204) session = true;
        return res;
      }),
      ...homeHandlers(),
    );
    return {
      appear: () => {
        session = true;
      },
    };
  }

  it('asks before signing in when nobody is signed in', async () => {
    signedOutWithLink();
    const { router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    expect(await screen.findByText(strings.login.linkHint)).toBeTruthy();
    expect(screen.getByRole('heading', { name: strings.login.linkTitle })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 300)); // a late send would show up here
    expect(bodies).toEqual([]);
    expect(router.state.location.hash).toBe('');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
  });

  it('says links are disabled and sends nothing when the server has them off', async () => {
    signedOutWithLink();
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: true, links: false })),
    );
    const { router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    expect(await screen.findByText(strings.login.linksDisabled)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Sign in with the link' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Back to sign-in' })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 300));
    expect(bodies).toEqual([]);
    expect(router.state.location.hash).toBe('');
  });

  it('signs in after confirmation and lands on Home', async () => {
    signedOutWithLink();
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    expect(await home()).toBeTruthy();
    expect(bodies).toEqual([{ code: 'll_x' }]);
    expect(router.state.location.pathname).toBe('/');
  });

  it('sends exactly one POST after one confirmation under StrictMode', async () => {
    signedOutWithLink();
    const { user } = renderWithApp([{ element: <StrictModeShell />, children: routes }], {
      route: '/login#link=ll_x',
    });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    await home();
    await new Promise((r) => setTimeout(r, 200));
    expect(bodies).toEqual([{ code: 'll_x' }]);
  });

  it('cancel returns to the login page without sending', async () => {
    signedOutWithLink();
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Cancel' }));
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2F');
    // The question went with the focus in it.
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1 }));
    expect(router.state.location.pathname).toBe('/');
    expect(bodies).toEqual([]);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a rejected link shows invalid_link when nobody is signed in', async () => {
    signedOutWithLink(() => errorResponse(401, 'invalid_link'));
    const { user, router } = renderWithApp(routes, { route: '/login#link=bad' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('not valid, has expired or was already used');
    expect(router.state.location.hash).toBe('');
  });

  it('a rejected link lands in the app when a session appeared meanwhile', async () => {
    const ctl = signedOutWithLink(() => errorResponse(401, 'invalid_link'));
    const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
    const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
    ctl.appear(); // another tab signed in
    await user.click(confirm);
    await home();
    expect(await toast()).toBe('The link did not work. You are signed in as Anna.');
    expect(screen.queryByText(strings.login.errorTitle)).toBeNull();
  });

  it.each([
    ['the connection broke', () => HttpResponse.error()],
    ['a proxy gave up', () => new HttpResponse('busy', { status: 503 })],
  ])('says that the link may be spent when nobody is signed in and %s', async (_, lost) => {
    signedOutWithLink(lost);
    const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain(
      'The gateway did not answer. The link may have been used: open it again or ask for a new one.',
    );
    expect(router.state.location.search).toBe('?loginError=no_answer');
  });

  it('shows rate_limited text when the server answers 429', async () => {
    signedOutWithLink(() => errorResponse(429, 'rate_limited'));
    const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
    await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Too many failed attempts');
  });

  describe('with a session', () => {
    const sessionBodies: unknown[] = [];
    function signedIn(linkStatus: number) {
      sessionBodies.length = 0;
      server.use(
        http.get('/api/auth/me', () =>
          HttpResponse.json({ userId: 'u1', name: 'Anna', role: 'member', groups: [] }),
        ),
        http.post('/api/auth/link', async ({ request }) => {
          sessionBodies.push(await request.json());
          return linkStatus === 204
            ? new HttpResponse(null, { status: 204 })
            : errorResponse(linkStatus, 'invalid_link');
        }),
        ...homeHandlers(),
      );
    }
    it('ignores a link fragment outside /login', async () => {
      signedIn(204);
      renderWithApp(routes, { route: '/catalog#link=ll_x' });
      await screen.findByRole('heading', { name: 'Tools', level: 1 });
      expect(sessionBodies).toEqual([]);
    });

    it('asks before replacing an existing session', async () => {
      signedIn(204);
      const { router } = renderWithApp(routes, { route: '/login#link=ll_x' });
      expect(
        await screen.findByRole('heading', { name: 'Sign in with a one-time link?' }),
      ).toBeTruthy();
      expect(screen.getByRole('main').textContent).toContain(
        'You are signed in as Anna. The link may be for someone else.',
      );
      await new Promise((r) => setTimeout(r, 300)); // a late send would show up here
      expect(screen.getByRole('heading', { name: 'Sign in with a one-time link?' })).toBeTruthy();
      expect(sessionBodies).toEqual([]);
      expect(router.state.location.hash).toBe('');
    });

    it('goes back to Home when links are disabled', async () => {
      signedIn(204);
      server.use(
        http.get('/api/auth/methods', () => HttpResponse.json({ oidc: true, links: false })),
      );
      const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Go to Home' }));
      await home();
      expect(router.state.location.pathname).toBe('/');
      expect(sessionBodies).toEqual([]);
    });

    it('replaces the session only after confirmation', async () => {
      signedIn(204);
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
      await home();
      expect(sessionBodies).toEqual([{ code: 'll_x' }]);
    });

    it('stays signed in when the person declines', async () => {
      signedIn(204);
      const { user, router } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Stay signed in' }));
      await home();
      expect(router.state.location.pathname).toBe('/');
      expect(sessionBodies).toEqual([]);
    });

    it('stays signed in when a confirmed link is rejected', async () => {
      signedIn(401);
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
      await home();
      expect(sessionBodies).toEqual([{ code: 'll_x' }]);
      expect(await toast()).toBe('The link did not work. You are signed in as Anna.');
      expect(screen.queryByText(strings.login.errorTitle)).toBeNull();
      expect(document.body.textContent).not.toContain('ll_x');
    });

    it.each([
      ['the connection broke', () => HttpResponse.error()],
      ['a proxy answered', () => new HttpResponse('Bad gateway', { status: 502 })],
      ['a proxy gave up', () => new HttpResponse('busy', { status: 503 })],
    ])('says that the answer about the link was lost: %s', async (_, answer) => {
      signedIn(401);
      server.use(http.post('/api/auth/link', answer));
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
      await home();
      expect(await toast()).toBe(
        'The gateway did not answer about the link. You are signed in as Anna.',
      );
      expect(document.body.textContent).not.toContain('ll_x');
    });

    it('names the person who is signed in after the link, and shows nothing of the one before', async () => {
      signedIn(401);
      let name = 'Anna';
      server.use(
        http.get('/api/auth/me', () =>
          HttpResponse.json({ userId: name, name, role: 'member', groups: [] }),
        ),
        http.post('/api/auth/link', () => {
          name = 'Bo\u202eris';
          return HttpResponse.error();
        }),
      );
      const { user, queryClient } = renderWithApp(routes, { route: '/login#link=ll_x' });
      const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
      queryClient.setQueryData(['kept'], 'of Anna');
      await user.click(confirm);
      await home();
      expect(await toast()).toBe(
        'The gateway did not answer about the link. You are signed in as BoU+202Eris.',
      );
      expect(queryClient.getQueryData(['kept'])).toBeUndefined();
    });

    it.each([
      [
        'rejected',
        () => errorResponse(401, 'invalid_link'),
        'The link did not work. Could not check who is signed in now.',
      ],
      [
        'unanswered',
        () => HttpResponse.error(),
        'The gateway did not answer about the link. Could not check who is signed in now.',
      ],
    ])(
      'names nobody when the session cannot be checked after a link that was %s',
      async (_, answer, text) => {
        signedIn(401);
        const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
        const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
        server.use(
          http.get('/api/auth/me', () => errorResponse(500, 'internal')),
          http.post('/api/auth/link', answer),
        );
        await user.click(confirm);
        await home();
        expect(await toast()).toBe(text);
      },
    );

    describe('when the browser is offline', () => {
      afterEach(() => onlineManager.setOnline(true));

      it('names nobody after a link that was not answered', async () => {
        signedIn(401);
        const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
        const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
        server.use(
          http.get('/api/auth/me', () => HttpResponse.error()),
          http.post('/api/auth/link', () => HttpResponse.error()),
        );
        onlineManager.setOnline(false);
        await user.click(confirm);
        expect(await toast()).toBe(
          'The gateway did not answer about the link. Could not check who is signed in now.',
        );
      });
    });

    it('says that the link is being sent, keeps the focus and sends it once', async () => {
      signedIn(204);
      let sent = 0;
      server.use(
        http.post('/api/auth/link', async () => {
          sent += 1;
          await delay(200);
          return new HttpResponse(null, { status: 204 });
        }),
      );
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      const confirm = await screen.findByRole('button', { name: 'Sign in with the link' });
      const said = screen.getByRole('status');
      expect(said.textContent).toBe('');
      await user.click(confirm);
      expect(screen.getByRole('status')).toBe(said); // filled, not put in anew
      expect(said.textContent).toBe('Signing in…');
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Signing in…' }));
      await user.keyboard('{Enter}');
      await user.click(confirm);
      await home();
      expect(sent).toBe(1);
    });

    it('keeps the card as it was while the link is sent, with both buttons off', async () => {
      signedIn(204);
      let meAsked = 0;
      server.use(
        http.get('/api/auth/me', async () => {
          meAsked += 1;
          if (meAsked > 1) await delay(100);
          const name = meAsked > 1 ? 'Boris' : 'Anna';
          return HttpResponse.json({ userId: name, name, role: 'member', groups: [] });
        }),
        http.post('/api/auth/link', async () => {
          await delay(100);
          return new HttpResponse(null, { status: 204 });
        }),
      );
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
      expect(off('Signing in…')).toBe(true);
      expect(off('Stay signed in')).toBe(true);
      expect(card()).toContain('You are signed in as Anna.');
      await waitFor(() => expect(meAsked).toBe(2)); // the link was accepted
      expect(off('Signing in…')).toBe(true);
      expect(card()).toContain('You are signed in as Anna.');
      await home();
    });
  });

  describe('when the session check fails', () => {
    const sessionBodies: unknown[] = [];
    beforeEach(() => {
      sessionBodies.length = 0;
      server.use(
        http.get('/api/auth/me', () => errorResponse(500, 'internal')),
        http.post('/api/auth/link', async ({ request }) => {
          sessionBodies.push(await request.json());
          return new HttpResponse(null, { status: 204 });
        }),
        ...homeHandlers(),
      );
    });

    it('does not send the code when the session check fails', async () => {
      renderWithApp(routes, { route: '/login#link=ll_x' });
      expect(await screen.findByText(strings.login.linkSessionUnknown)).toBeTruthy();
      await new Promise((r) => setTimeout(r, 300));
      expect(sessionBodies).toEqual([]);
    });

    it('sends after confirmation when the session check failed', async () => {
      const { user } = renderWithApp(routes, { route: '/login#link=ll_x' });
      await user.click(await screen.findByRole('button', { name: 'Sign in with the link' }));
      await waitFor(() => expect(sessionBodies).toEqual([{ code: 'll_x' }]));
    });
  });

  it('renders the card once and sends one POST after one click when the session is known at mount', async () => {
    let calls = 0;
    server.use(
      signedOut,
      http.post('/api/auth/link', () => {
        calls += 1;
        return new HttpResponse(null, { status: 204 });
      }),
      ...homeHandlers(),
    );
    // `LinkLogin` mounts only once `/me` has settled, so `status` is never `loading` for it.
    const { router, user } = renderWithApp(
      [
        {
          element: <StrictModeShell />,
          children: [
            {
              element: (
                <AuthProvider>
                  <AfterSession />
                </AuthProvider>
              ),
              children: [
                { path: 'login', element: <p>login</p> },
                { index: true, element: <p>home</p> },
              ],
            },
          ],
        },
      ],
      { route: '/login#link=ll_x' },
    );
    await new Promise((r) => setTimeout(r, 200));
    expect(calls).toBe(0);
    expect(screen.getAllByRole('button', { name: 'Sign in with the link' })).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Sign in with the link' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/'));
    await new Promise((r) => setTimeout(r, 200));
    expect(calls).toBe(1);
  });

  it('/login without a fragment goes to Home', async () => {
    server.use(signedOut);
    const { router } = renderWithApp(routes, { route: '/login' });
    await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(router.state.location.pathname).toBe('/');
  });
});
