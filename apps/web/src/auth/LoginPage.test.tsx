import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { LoginPage } from './LoginPage.tsx';

describe('LoginPage', () => {
  it('without OIDC shows the command and no SSO button', async () => {
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: true })),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    const hint = await screen.findByText(/Single sign-on is not configured\. Sign in with/);
    expect(hint.textContent).toBe(
      'Single sign-on is not configured. Sign in with a one-time link created on the server:',
    );
    const command = screen.getByText('mcp-registry login-link <sub>');
    expect(command.tagName).toBe('CODE');
    expect(screen.queryByRole('link', { name: 'Sign in with SSO' })).toBeNull();
  });

  it('with links disabled shows no command', async () => {
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ oidc: false, links: false })),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    expect(await screen.findByText('Sign-in links are disabled on this server.')).toBeTruthy();
    expect(screen.queryByText('mcp-registry login-link <sub>')).toBeNull();
  });

  it('with OIDC is unchanged', async () => {
    renderWithApp(<LoginPage returnTo="/tokens" />);
    const link = await screen.findByRole('link', { name: 'Sign in with SSO' });
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2Ftokens');
    expect(screen.queryByText('mcp-registry login-link <sub>')).toBeNull();
  });

  it('names Google when it is the provider', async () => {
    server.use(
      http.get('/api/auth/methods', () =>
        HttpResponse.json({ oidc: true, links: true, google: true }),
      ),
    );
    renderWithApp(<LoginPage returnTo="/tokens" />, { route: '/?loginError=not_allowed' });
    const link = await screen.findByRole('link', { name: 'Sign in with Google' });
    expect(screen.getByRole('alert').textContent).toContain('This Google account is not allowed');
    expect(link.getAttribute('href')).toBe('/api/auth/login?returnTo=%2Ftokens');
    expect(screen.queryByText(/single sign-on/)).toBeNull();
  });

  it('shows the SSO button when the methods request fails', async () => {
    server.use(
      http.get('/api/auth/methods', () => HttpResponse.json({ code: 'internal' }, { status: 500 })),
    );
    renderWithApp(<LoginPage returnTo="/catalog" />);
    expect(
      await screen.findByRole('link', { name: 'Sign in with SSO' }, { timeout: 500 }),
    ).toBeTruthy();
  });

  it('shows the oidc_not_configured error text', async () => {
    renderWithApp(<LoginPage returnTo="/" />, { route: '/?loginError=oidc_not_configured' });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Single sign-on is not configured on this server.');
  });

  it('says sign-in links are disabled when the link was refused as not_found', async () => {
    // POST /api/auth/link answers not_found only with LOGIN_LINKS=off.
    renderWithApp(<LoginPage returnTo="/" />, { route: '/?loginError=not_found' });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Sign-in links are disabled on this server.');
  });
});
