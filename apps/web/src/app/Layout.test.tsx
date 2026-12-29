import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import type { RouteObject } from 'react-router';
import { describe, expect, it, vi } from 'vite-plus/test';
import { openAccount } from '../../test/account.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { useUnsavedChanges } from '@/lib/unsavedChanges.ts';
import { Layout } from './Layout.tsx';
import { routes } from './routes.tsx';
import { SECTIONS, type Mode } from './sections.ts';

/** The real shell around any address: what the pages show and ask for is not the matter here. */
const shell = (page = <h1>Page</h1>): RouteObject[] => [
  {
    element: (
      <AuthProvider>
        <RequireAuth />
      </AuthProvider>
    ),
    children: [{ element: <Layout />, children: [{ path: '*', element: page }] }],
  },
];

const bar = () => screen.findByRole('banner');
const labels = (links: HTMLElement[]) => links.map((l) => l.textContent);

describe('top bar', () => {
  it('an administrator switches between the modes', async () => {
    signIn('admin');
    const { user, router } = renderWithApp(shell(), { route: '/admin/users' });
    const banner = await bar();
    const modes = within(banner).getByRole('group', { name: 'Mode' });
    const mode = (name: string) => within(modes).getByRole('button', { name });
    const sections = () =>
      labels(
        within(within(banner).getByRole('navigation', { name: 'Navigation' })).getAllByRole('link'),
      );
    expect(mode('Manage').getAttribute('aria-pressed')).toBe('true');
    expect(mode('My work').getAttribute('aria-pressed')).toBe('false');
    expect(sections()).toEqual(['Overview', 'Servers', 'People', 'Team skills', 'Activity']);

    await user.click(mode('My work'));
    expect(router.state.location.pathname).toBe('/');
    expect(mode('My work').getAttribute('aria-pressed')).toBe('true');
    expect(sections()).toEqual(['Home', 'Tools', 'Library', 'Reviews', 'My agents']);

    await user.click(mode('Manage'));
    expect(router.state.location.pathname).toBe('/admin');
  });

  it('highlights the section and its page', async () => {
    signIn('admin');
    renderWithApp(shell(), { route: '/admin/users' });
    const banner = await bar();
    const people = within(banner).getByRole('link', { name: 'People' });
    expect(people.getAttribute('aria-current')).toBe('page');
    expect(within(banner).getByRole('link', { name: 'Servers' }).hasAttribute('aria-current')).toBe(
      false,
    );
    const pages = screen.getByRole('navigation', { name: 'People' });
    expect(labels(within(pages).getAllByRole('link'))).toEqual([
      'People',
      'Service accounts',
      'Groups',
    ]);
    expect(within(pages).getByRole('link', { name: 'People' }).getAttribute('aria-current')).toBe(
      'page',
    );
    expect(within(pages).getByRole('link', { name: 'Groups' }).hasAttribute('aria-current')).toBe(
      false,
    );
  });

  it.each([
    ['/admin/groups', 'People', 'Groups', 'page'],
    ['/admin/service-accounts/1', 'People', 'Service accounts', 'true'],
    ['/admin/folders/team', 'Library', 'Folders', 'true'],
    ['/skills/pdf/history', 'Library', 'Skills', 'true'],
  ])('%s is inside %s', async (route, section, page, current) => {
    signIn('admin');
    renderWithApp(shell(), { route });
    const link = within(await bar()).getByRole('link', { name: section });
    expect(link.getAttribute('aria-current')).toBe('true');
    const pages = screen.getByRole('navigation', { name: section });
    expect(within(pages).getByRole('link', { name: page }).getAttribute('aria-current')).toBe(
      current,
    );
  });

  it.each(['/admin', '/admin/servers', '/'])(
    'a section of one page has no row of links: %s',
    async (route) => {
      signIn('admin');
      renderWithApp(shell(), { route });
      await bar();
      expect(screen.getAllByRole('navigation')).toHaveLength(1);
    },
  );

  it.each([
    ['/', 'Home', 'page'],
    ['/catalog', 'Tools', 'page'],
    ['/skills/pdf', 'Library', 'true'],
    ['/admin', 'Overview', 'page'],
    // Below the start of Manage, and not a part of it.
    ['/admin/servers', 'Servers', 'page'],
    ['/admin/servers/jira', 'Servers', 'true'],
  ])('at %s only %s is highlighted', async (route, name, current) => {
    signIn('admin');
    renderWithApp(shell(), { route });
    const nav = within(await bar()).getByRole('navigation', { name: 'Navigation' });
    const highlighted = within(nav)
      .getAllByRole('link')
      .filter((link) => link.hasAttribute('aria-current'));
    expect(labels(highlighted)).toEqual([name]);
    expect(highlighted[0]!.getAttribute('aria-current')).toBe(current);
  });

  it('an unknown address highlights nothing', async () => {
    signIn();
    renderWithApp(shell(), { route: '/nope' });
    await bar();
    expect(document.querySelectorAll('[aria-current]')).toHaveLength(0);
  });

  it.each([
    ['admin', '/admin/audit', '/admin'],
    ['admin', '/tokens', '/'],
    // Manage is not theirs, whatever address they typed.
    ['member', '/admin/audit', '/'],
  ] as const)('the name of an %s at %s leads to %s', async (role, route, home) => {
    signIn(role);
    renderWithApp(shell(), { route });
    const name = within(await bar()).getByRole('link', { name: 'MCP Registry' });
    expect(name.getAttribute('href')).toBe(home);
  });

  it('a member has no modes, and no row of a section that is not theirs', async () => {
    signIn();
    renderWithApp(shell(), { route: '/admin/users' });
    const banner = await bar();
    expect(within(banner).queryByRole('group', { name: 'Mode' })).toBeNull();
    expect(screen.queryByText('Manage')).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'People' })).toBeNull();
    expect(within(banner).getByRole('link', { name: 'Tools' })).toBeTruthy();
  });

  it('"Skip to content" moves the focus to the page and leaves the address alone', async () => {
    signIn();
    const { user, router } = renderWithApp(shell(), { route: '/catalog' });
    await bar();
    await user.tab();
    expect(document.activeElement?.textContent).toBe('Skip to content');
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(screen.getByRole('main'));
    expect(router.state.location.hash).toBe('');
  });
});

describe('account panel', () => {
  it('shows the name, the role and the version', async () => {
    signIn('admin');
    server.use(http.get('/api/version', () => HttpResponse.json({ version: '1.2.3' })));
    const { user } = renderWithApp(shell());
    const panel = await openAccount(user);
    expect(within(panel).getByText('Anna')).toBeTruthy();
    expect(within(panel).getByText('admin')).toBeTruthy();
    expect(await within(panel).findByText('v1.2.3')).toBeTruthy();
  });

  it('shows no version when the request fails', async () => {
    signIn();
    server.use(http.get('/api/version', () => errorResponse(500, 'internal')));
    const { user, queryClient } = renderWithApp(shell());
    const panel = await openAccount(user);
    await waitFor(() => expect(queryClient.getQueryState(['version'])?.status).toBe('error'));
    expect(within(panel).getByRole('button', { name: 'Sign out' })).toBeTruthy();
    expect(within(panel).queryByText(/^v\d/)).toBeNull();
  });

  it('a long version does not add inline styles', async () => {
    signIn();
    server.use(http.get('/api/version', () => HttpResponse.json({ version: '1.10.12-rc.1' })));
    const { user } = renderWithApp(shell());
    const panel = await openAccount(user);
    const line = await within(panel).findByText('v1.10.12-rc.1');
    expect(line.hasAttribute('style')).toBe(false);
    expect(document.querySelectorAll('style').length).toBe(0);
  });

  it('closes when the browser goes back', async () => {
    signIn();
    const { user, router } = renderWithApp(shell(), { route: '/catalog' });
    await bar();
    await act(() => router.navigate('/tokens'));
    await openAccount(user);
    await act(() => router.navigate(-1));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('holds the theme', async () => {
    signIn();
    const { user } = renderWithApp(shell());
    const panel = await openAccount(user);
    expect(within(panel).getByRole('radiogroup', { name: 'Theme' })).toBeTruthy();
  });
});

/** A page holding unsaved changes. */
function DirtyPage() {
  useUnsavedChanges(true);
  return <h1>Editing</h1>;
}

/** Counts the sign-outs and answers them. */
function countLogouts(answer: () => Response = () => new HttpResponse(null, { status: 204 })) {
  const seen = { calls: 0 };
  server.use(
    http.post('/api/auth/logout', () => {
      seen.calls += 1;
      return answer();
    }),
  );
  return seen;
}

describe('sign out', () => {
  it('signs out at once when nothing is unsaved', async () => {
    signIn();
    const seen = countLogouts();
    const { user } = renderWithApp(shell());
    const panel = await openAccount(user);
    await user.click(within(panel).getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(seen.calls).toBe(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('a refusal is shown in the panel and is gone when it opens again', async () => {
    signIn();
    countLogouts(() => errorResponse(500, 'internal'));
    const { user } = renderWithApp(shell());
    const panel = await openAccount(user);
    await user.click(within(panel).getByRole('button', { name: 'Sign out' }));
    expect(await within(panel).findByRole('alert')).toBeTruthy();

    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(within(await openAccount(user)).queryByRole('alert')).toBeNull();
  });

  it('a refusal that comes after the panel was closed opens it; one request at a time', async () => {
    signIn();
    let calls = 0;
    const answer: { send?: () => void } = {};
    const waiting = new Promise<void>((resolve) => {
      answer.send = resolve;
    });
    server.use(
      http.post('/api/auth/logout', async () => {
        calls += 1;
        await waiting;
        return errorResponse(500, 'internal');
      }),
    );
    const { user, router } = renderWithApp(shell(), { route: '/catalog' });
    const signOut = (panel: HTMLElement) =>
      user.click(within(panel).getByRole('button', { name: 'Sign out' }));
    await signOut(await openAccount(user));
    await waitFor(() => expect(calls).toBe(1));
    // Another page closes the panel, and the request goes on.
    await act(() => router.navigate('/tokens'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await signOut(await openAccount(user));
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    answer.send?.();
    const panel = await screen.findByRole('dialog', { name: 'Anna' });
    expect(within(panel).getByRole('alert')).toBeTruthy();
    expect(calls).toBe(1);
  });

  it('a refusal after the question about unsaved changes is shown in the panel too', async () => {
    signIn();
    countLogouts(() => errorResponse(500, 'internal'));
    const { user } = renderWithApp(shell(<DirtyPage />));
    const panel = await openAccount(user);
    await user.click(within(panel).getByRole('button', { name: 'Sign out' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Sign out' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(await within(panel).findByRole('alert')).toBeTruthy();
  });

  it('with unsaved changes asks first; Cancel keeps the session', async () => {
    signIn();
    const seen = countLogouts();
    const { user } = renderWithApp(shell(<DirtyPage />));
    const panel = await openAccount(user);
    await user.click(within(panel).getByRole('button', { name: 'Sign out' }));
    let dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Leave without saving?')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(seen.calls).toBe(0);
    expect(screen.getByRole('heading', { name: 'Editing' })).toBeTruthy();

    // The panel is still there, with the focus back on its button.
    const again = within(screen.getByRole('dialog', { name: 'Anna' })).getByRole('button', {
      name: 'Sign out',
    });
    await waitFor(() => expect(document.activeElement).toBe(again));
    await user.click(again);
    dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Sign in with SSO' })).toBeTruthy();
    expect(seen.calls).toBe(1);
  });
});

async function openMenu(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: 'Open menu' }));
  return screen.findByRole('dialog', { name: 'Menu' });
}

describe('phone menu', () => {
  it('closes when the window grows past it, and the focus stays in the bar', async () => {
    signIn('admin');
    const original = window.matchMedia;
    const asked = new Map<string, MediaQueryList>();
    window.matchMedia = (media) => {
      const list = original(media);
      asked.set(media, list);
      return list;
    };
    try {
      const { user } = renderWithApp(shell(), { route: '/admin/servers' });
      await openMenu(user);
      act(() => {
        const grown = Object.assign(new Event('change'), { matches: true });
        asked.get('(min-width: 980px)')?.dispatchEvent(grown);
      });
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      await waitFor(() =>
        expect(document.activeElement).toBe(screen.getByRole('link', { name: 'MCP Registry' })),
      );
    } finally {
      window.matchMedia = original;
    }
  });

  it.each([
    ['work', '/catalog'],
    ['manage', '/admin/servers'],
  ] as [Mode, string][])('holds every section of %s and its pages', async (mode, route) => {
    signIn('admin');
    const { user } = renderWithApp(shell(), { route });
    const menu = await openMenu(user);
    const nav = within(menu).getByRole('navigation', { name: 'Navigation' });
    const shown = within(nav)
      .getAllByRole('link')
      .map((l) => `${l.textContent} ${l.getAttribute('href')}`);
    const expected: string[] = [];
    for (const section of SECTIONS.filter((x) => x.mode === mode)) {
      const [first, ...more] = section.pages;
      expected.push(`${section.label} ${first.to}`);
      if (more.length > 0) expected.push(...section.pages.map((p) => `${p.label} ${p.to}`));
    }
    expect(shown).toEqual(expected);
  });

  it('closes when a page is opened, the current one too', async () => {
    signIn('admin');
    const { user, router } = renderWithApp(shell(), { route: '/admin/servers' });
    let menu = await openMenu(user);
    await user.click(within(menu).getByRole('link', { name: 'Audit' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.pathname).toBe('/admin/audit');

    menu = await openMenu(user);
    const audit = within(menu).getByRole('link', { name: 'Audit' });
    expect(audit.getAttribute('aria-current')).toBe('page');
    await user.click(audit);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('switches the mode and closes', async () => {
    signIn('admin');
    const { user, router } = renderWithApp(shell(), { route: '/admin/servers' });
    const menu = await openMenu(user);
    await user.click(within(menu).getByRole('button', { name: 'My work' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.pathname).toBe('/');
  });

  it('closes when the browser goes back', async () => {
    signIn('admin');
    const { user, router } = renderWithApp(shell(), { route: '/admin/servers' });
    await bar();
    await act(() => router.navigate('/admin/audit'));
    await openMenu(user);
    await act(() => router.navigate(-1));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('a member sees no modes in it', async () => {
    signIn();
    const { user } = renderWithApp(shell(), { route: '/catalog' });
    const menu = await openMenu(user);
    expect(within(menu).queryByRole('group', { name: 'Mode' })).toBeNull();
    expect(screen.queryByText('Manage')).toBeNull();
  });

  it('Escape returns the focus to its button', async () => {
    signIn();
    const { user } = renderWithApp(shell(), { route: '/catalog' });
    await openMenu(user);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Open menu' })),
    );
  });
});

describe('scroll position', () => {
  it('a navigation to a new route starts at the top of the window', async () => {
    signIn();
    const scrollTo = vi.fn();
    window.scrollTo = scrollTo as typeof window.scrollTo;
    const { user, router } = renderWithApp(routes, { route: '/catalog' });
    await user.click(await screen.findByRole('link', { name: 'My agents' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/tokens'));
    await waitFor(() => expect(scrollTo).toHaveBeenCalledWith(0, 0));
  });
});
