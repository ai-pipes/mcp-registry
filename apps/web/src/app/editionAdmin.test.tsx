import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vite-plus/test';
import { server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { routes } from './routes.tsx';

// An edition that adds one admin menu entry and one admin route.
vi.mock('@edition', async () => {
  const { StarIcon } = await import('lucide-react');
  const { createElement } = await import('react');
  return {
    SidebarFooter: () => null,
    adminNav: [{ to: '/admin/x', label: 'Extra page', icon: StarIcon }],
    adminRoutes: [{ path: 'x', element: createElement('h1', null, 'Extra admin page') }],
  };
});

const me = (role: 'admin' | 'member') =>
  http.get('/api/auth/me', () =>
    HttpResponse.json({ userId: 'u1', name: 'Anna', role, groups: [] }),
  );

describe('an edition adds admin pages', () => {
  it('shows the entry to an admin after Audit', async () => {
    server.use(me('admin'));
    renderWithApp(routes, { route: '/admin/x' });
    const extra = await screen.findByRole('link', { name: 'Extra page' });
    const audit = screen.getByRole('link', { name: 'Audit' });
    expect(audit.compareDocumentPosition(extra) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('renders the route for an admin', async () => {
    server.use(me('admin'));
    renderWithApp(routes, { route: '/admin/x' });
    expect(await screen.findByText('Extra admin page')).toBeTruthy();
  });

  it('hides the entry and denies the route to a member', async () => {
    server.use(me('member'));
    renderWithApp(routes, { route: '/admin/x' });
    expect(await screen.findByText('Access denied')).toBeTruthy();
    expect(screen.queryByText('Extra admin page')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Extra page' })).toBeNull();
  });
});
