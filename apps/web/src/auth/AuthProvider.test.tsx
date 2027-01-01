import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { draftKey, freezeDrafts, saveDraft, unfreezeDrafts, type Draft } from '@/editor/draft.ts';
import { openAccount } from '../../test/account.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const KEY = draftKey('skill', 'demo');
const draft: Draft = { user: 'u1', slug: 'demo', message: 'wip', files: [], reupload: [] };

// A page that requests nothing: the shell alone.
const QUIET = '/nowhere';

const draftKeys = () => Object.keys(sessionStorage).filter((k) => k.startsWith('draft:'));

afterEach(() => {
  sessionStorage.clear();
  unfreezeDrafts();
});

describe('drafts and the session', () => {
  it('sign-out clears every stored draft and freezes further writes', async () => {
    signIn();
    server.use(http.post('/api/auth/logout', () => new HttpResponse(null, { status: 204 })));
    saveDraft(KEY, draft);
    saveDraft(draftKey('subagent'), draft);
    sessionStorage.setItem('other', 'x');
    const { user } = renderWithApp(routes, { route: QUIET });
    await openAccount(user);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(draftKeys()).toEqual([]);
    expect(sessionStorage.getItem('other')).toBe('x');
    // An editor unmounting after the sign-out must not write its draft back.
    saveDraft(KEY, draft);
    expect(draftKeys()).toEqual([]);
  });

  it('sign out everywhere clears the drafts too', async () => {
    signIn();
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([])),
      http.get('/api/oauth/grants', () => HttpResponse.json([])),
      http.post('/api/auth/logout-all', () => new HttpResponse(null, { status: 204 })),
    );
    saveDraft(KEY, draft);
    const { user } = renderWithApp(routes, { route: '/tokens' });
    await user.click(await screen.findByRole('button', { name: 'Sign out everywhere' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(draftKeys()).toEqual([]);
  });

  it('a failed sign-out keeps the drafts and lets them be written', async () => {
    signIn();
    server.use(http.post('/api/auth/logout', () => errorResponse(500, 'internal')));
    saveDraft(KEY, draft);
    const { user } = renderWithApp(routes, { route: QUIET });
    await openAccount(user);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(draftKeys()).toEqual([KEY]);
    sessionStorage.clear();
    saveDraft(KEY, draft);
    expect(draftKeys()).toEqual([KEY]);
  });

  it('an expired session (401) keeps the drafts', async () => {
    signIn();
    server.use(
      http.get('/api/tokens', () => errorResponse(401, 'unauthenticated')),
      http.get('/api/oauth/grants', () => errorResponse(401, 'unauthenticated')),
    );
    saveDraft(KEY, draft);
    renderWithApp(routes, { route: '/tokens' });
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(draftKeys()).toEqual([KEY]);
    saveDraft(draftKey('skill', 'other'), draft);
    expect(draftKeys()).toHaveLength(2);
  });

  it('a signed-in me unfreezes drafts', async () => {
    signIn();
    freezeDrafts();
    renderWithApp(routes, { route: QUIET });
    expect(await screen.findByRole('button', { name: 'Anna, account' })).toBeTruthy();
    await waitFor(() => {
      saveDraft(KEY, draft);
      expect(draftKeys()).toEqual([KEY]);
    });
  });

  it('sign-out freezes again before clearing: a /me answer during the request cannot unfreeze', async () => {
    signIn();
    server.use(
      http.post('/api/auth/logout', () => {
        unfreezeDrafts(); // what a signed-in /me answering meanwhile does
        return new HttpResponse(null, { status: 204 });
      }),
    );
    saveDraft(KEY, draft);
    const { user } = renderWithApp(routes, { route: QUIET });
    await openAccount(user);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    saveDraft(KEY, draft);
    expect(draftKeys()).toEqual([]);
  });

  it('a sign-in removes the drafts another user left on this tab', async () => {
    signIn('member', 'u1');
    saveDraft(KEY, draft);
    saveDraft(draftKey('subagent'), { ...draft, user: 'u2' });
    renderWithApp(routes, { route: QUIET });
    expect(await screen.findByRole('button', { name: 'Anna, account' })).toBeTruthy();
    await waitFor(() => expect(draftKeys()).toEqual([KEY]));
  });
});

const ended = () => screen.queryByText(/Your session ended\./);
const signInLink = () => screen.findByRole('link', { name: 'Sign in with SSO' });
const pressSignOut = async (user: UserEvent) => {
  await openAccount(user);
  await user.click(screen.getByRole('button', { name: 'Sign out' }));
};

describe('a session that ended', () => {
  it('is told when the server answers 401 to somebody who was signed in', async () => {
    signIn();
    server.use(
      http.get('/api/tokens', () => errorResponse(401, 'unauthenticated')),
      http.get('/api/oauth/grants', () => errorResponse(401, 'unauthenticated')),
    );
    renderWithApp(routes, { route: '/tokens' });
    await signInLink();
    expect(ended()?.textContent).toBe('Your session ended. Sign in again to go on from this page.');
  });

  it('is not told to somebody who was not signed in', async () => {
    server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
    renderWithApp(routes, { route: '/tokens' });
    await signInLink();
    expect(ended()).toBeNull();
    expect(document.activeElement).toBe(document.body);
  });

  it.each([204, 401])('is not told after "Sign out" that was answered %i', async (status) => {
    signIn();
    server.use(
      http.post('/api/auth/logout', () =>
        status === 204
          ? new HttpResponse(null, { status })
          : errorResponse(status, 'unauthenticated'),
      ),
    );
    const { user } = renderWithApp(routes, { route: QUIET });
    await pressSignOut(user);
    await signInLink();
    expect(ended()).toBeNull();
    // The page went with the focus in it.
    const title = screen.getByRole('heading', { level: 1, name: 'Sign in to MCP Registry' });
    await waitFor(() => expect(document.activeElement).toBe(title));
  });

  it('is not told when "Sign out" worked but its answer was lost', async () => {
    signIn();
    const { user } = renderWithApp(routes, { route: QUIET });
    await openAccount(user);
    server.use(
      http.post('/api/auth/logout', () => HttpResponse.error()),
      http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')),
    );
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    await signInLink();
    expect(ended()).toBeNull();
  });

  it('is told again after a "Sign out" that failed', async () => {
    signIn();
    server.use(http.post('/api/auth/logout', () => errorResponse(500, 'internal')));
    const { user, queryClient } = renderWithApp(routes, { route: QUIET });
    await pressSignOut(user);
    await screen.findByRole('alert');
    server.use(http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated')));
    await queryClient.refetchQueries({ queryKey: ['auth', 'me'] });
    await signInLink();
    expect(ended()).toBeTruthy();
  });

  it('is forgotten with the next sign-in', async () => {
    signIn();
    server.use(
      http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated'), { once: true }),
      http.post('/api/auth/logout', () => new HttpResponse(null, { status: 204 })),
    );
    const { user, queryClient } = renderWithApp(routes, { route: QUIET });
    await signInLink();
    const askAgain = () => queryClient.refetchQueries({ queryKey: ['auth', 'me'] });
    await askAgain(); // signed in
    await screen.findByRole('button', { name: 'Anna, account' });
    server.use(
      http.get('/api/auth/me', () => errorResponse(401, 'unauthenticated'), { once: true }),
    );
    await askAgain();
    await signInLink();
    expect(ended()).toBeTruthy();
    await askAgain(); // signed in once more
    await pressSignOut(user);
    await signInLink();
    expect(ended()).toBeNull();
  });
});
