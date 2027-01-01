import { screen } from '@testing-library/react';
import { userEvent } from '@testing-library/user-event';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { LoginPage } from './LoginPage.tsx';

const COMMAND = 'mcp-registry login-link <sub>';
// The pieces of a command are elements of their own.
const command = () =>
  [...document.querySelectorAll('code')].find((c) => c.textContent?.startsWith('mcp-registry'))
    ?.textContent;

const ended = () => screen.queryByText(/Your session ended\./)?.textContent;

describe('LoginPage', () => {
  it('without OIDC shows the command and no SSO button', async () => {
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: true })),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    const hint = await screen.findByText(/Single sign-on is not set up here\./);
    expect(hint.textContent).toBe(
      'Single sign-on is not set up here. You sign in with a one-time link. Whoever runs this gateway makes it on the server with this command:',
    );
    expect(command()).toBe(COMMAND);
    expect(document.body.textContent).toContain(
      '<sub> is the ID of the person. Open the link in this browser. It works once.',
    );
    // The link leads to Home, not to the page that was asked for.
    expect(screen.queryByText(/come back here/)).toBeNull();
    expect(screen.queryByRole('link', { name: 'Sign in with SSO' })).toBeNull();
  });

  it('with links disabled shows no command', async () => {
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: false })),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    expect(await screen.findByText('Nobody can sign in now.')).toBeTruthy();
    expect(command()).toBeUndefined();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('with OIDC is unchanged', async () => {
    renderWithApp(<LoginPage returnTo="/tokens" />);
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2Ftokens');
    expect(command()).toBeUndefined();
  });

  it('copies the command as it is written', async () => {
    const user = userEvent.setup(); // puts a clipboard in place
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: true })),
    );
    renderWithApp(<LoginPage returnTo="/" />);
    await user.click(await screen.findByRole('button', { name: /^Copy: / }));
    expect(await screen.findByRole('button', { name: /^Copied: / })).toBeTruthy();
    expect(await navigator.clipboard.readText()).toBe(COMMAND);
  });

  it('is busy and offers nothing until the way to sign in is known', async () => {
    server.use(
      http.get('/api/auth/methods', async () => {
        await delay('infinite');
        return HttpResponse.json({ oidc: true, links: true });
      }),
    );
    renderWithApp(<LoginPage returnTo="/" sessionEnded />);
    expect(screen.getByRole('main').getAttribute('aria-busy')).toBe('true');
    expect(screen.getByText('Loading…')).toBeTruthy();
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });

  describe('a session that ended', () => {
    it('goes on from the page through the provider', async () => {
      renderWithApp(<LoginPage returnTo="/tokens" sessionEnded />);
      await screen.findByRole('link', { name: 'Sign in with SSO' });
      expect(ended()).toBe('Your session ended. Sign in again to go on from this page.');
    });

    it('is read out with the title, which takes the focus', async () => {
      renderWithApp(<LoginPage returnTo="/tokens" sessionEnded />);
      const title = await screen.findByRole('heading', {
        level: 1,
        description: 'Your session ended. Sign in again to go on from this page.',
      });
      expect(document.activeElement).toBe(title);
    });

    it('moves no focus on a first opening', async () => {
      renderWithApp(<LoginPage returnTo="/tokens" />);
      await screen.findByRole('link', { name: 'Sign in with SSO' });
      expect(document.activeElement).toBe(document.body);
    });

    it('promises no return where a link is the way in', async () => {
      server.use(
        http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: true })),
      );
      renderWithApp(<LoginPage returnTo="/tokens" sessionEnded />);
      await screen.findByText(/Single sign-on is not set up here\./);
      expect(ended()).toBe('Your session ended. Sign in again.');
    });

    it('asks for no sign-in where nobody can sign in', async () => {
      server.use(
        http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: false })),
      );
      renderWithApp(<LoginPage returnTo="/tokens" sessionEnded />);
      await screen.findByText('Nobody can sign in now.');
      expect(ended()).toBe('Your session ended.');
    });

    it('gives way to the refusal of a sign-in', async () => {
      renderWithApp(<LoginPage returnTo="/" sessionEnded />, { route: '/?loginError=disabled' });
      expect((await screen.findByRole('alert')).textContent).toContain('You could not sign in');
      expect(ended()).toBeUndefined();
    });
  });

  it.each([
    ['/', '/'],
    ['/catalog?show=need', '/catalog?show=need'],
    ['https://evil.example', '/'],
    ['//evil.example', '/'],
    ['/\\evil.example', '/'],
    ['/\t/evil.example', '/'],
  ])('after a sign-in %j leads to %s', async (returnTo, target) => {
    renderWithApp(<LoginPage returnTo={returnTo} />);
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe(
      `/api/auth/login?returnTo=${encodeURIComponent(target)}`,
    );
  });

  it('shows the SSO button when the methods request fails, without asking again', async () => {
    let asked = 0;
    server.use(
      http.get('/api/auth/methods', () => {
        asked++;
        return HttpResponse.json({ code: 'internal' }, { status: 500 });
      }),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(asked).toBe(1);
  });

  it.each([
    ['invalid_state', 'The sign-in took too long or was interrupted. Try again.'],
    [
      'not_allowed',
      'Your account is not in a group that may sign in. Ask your administrator for access.',
    ],
    ['disabled', 'An administrator turned off your account.'],
    [
      'forbidden',
      'Your identity provider suspended your access. Ask your administrator to restore your groups there.',
    ],
    ['idp_unavailable', 'The sign-in provider does not answer. Try again later.'],
    ['invalid_link', 'This link is not valid, has expired or was already used. Ask for a new one.'],
    [
      'no_answer',
      'The gateway did not answer. The link may have been used: open it again or ask for a new one.',
    ],
    ['rate_limited', 'Too many failed attempts. Wait a minute and try again.'],
    ['oidc_not_configured', 'Single sign-on is not set up on this gateway.'],
    // POST /api/auth/link answers not_found only with LOGIN_LINKS=off.
    ['not_found', 'Sign-in links are turned off on this gateway.'],
    ['internal', 'The gateway failed to sign you in. Try again later.'],
    ['made_up', 'The sign-in failed. Try again.'],
    ['toString', 'The sign-in failed. Try again.'],
  ])('says why a sign-in was refused: %s', async (code, text) => {
    renderWithApp(<LoginPage returnTo="/" />, { route: `/?loginError=${code}` });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toBe(`You could not sign in${text}`);
  });
});
