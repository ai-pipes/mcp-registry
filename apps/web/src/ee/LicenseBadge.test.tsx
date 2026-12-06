// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { errorResponse, server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { LicenseBadge } from './LicenseBadge.tsx';

const as = (role: 'admin' | 'member') =>
  server.use(
    http.get('/api/auth/me', () =>
      HttpResponse.json({ userId: 'u1', name: 'Anna', role, groups: [] }),
    ),
  );

const view = (over: Record<string, unknown>) => ({
  edition: 'ee',
  status: 'valid',
  customer: 'Acme Ltd',
  seats: 50,
  seatsUsed: 7,
  expiresAt: '2027-03-01T00:00:00Z',
  trial: false,
  features: [],
  ...over,
});

const mount = () =>
  renderWithApp(
    <AuthProvider>
      <LicenseBadge />
    </AuthProvider>,
  );

describe('LicenseBadge', () => {
  it('a valid licence shows the customer and the seats', async () => {
    as('admin');
    server.use(http.get('/api/license', () => HttpResponse.json(view({}))));
    mount();
    expect(await screen.findByText('Enterprise licence: Acme Ltd')).toBeTruthy();
    expect(screen.getByText('7 of 50 seats')).toBeTruthy();
  });

  it('grace shows the day the grace period ends (14 days after expiry)', async () => {
    as('admin');
    server.use(
      http.get('/api/license', () =>
        HttpResponse.json(view({ status: 'grace', expiresAt: '2027-03-01T00:00:00Z' })),
      ),
    );
    mount();
    expect(await screen.findByText('Licence expired, grace period until 2027-03-15')).toBeTruthy();
  });

  it.each(['expired', 'none', 'invalid'])('%s shows core features only', async (status) => {
    as('admin');
    server.use(
      http.get('/api/license', () =>
        HttpResponse.json(view({ status, customer: null, seats: null, expiresAt: null })),
      ),
    );
    mount();
    expect(await screen.findByText('Core features only')).toBeTruthy();
  });

  it('shows nothing for a member and does not ask', async () => {
    as('member');
    let asked = false;
    server.use(
      http.get('/api/license', () => {
        asked = true;
        return errorResponse(403, 'forbidden');
      }),
    );
    const { container } = mount();
    await new Promise((r) => setTimeout(r, 50));
    expect(container.textContent).toBe('');
    expect(asked).toBe(false);
  });

  it('shows nothing when an admin gets 403', async () => {
    as('admin');
    server.use(http.get('/api/license', () => errorResponse(403, 'forbidden')));
    const { container } = mount();
    await new Promise((r) => setTimeout(r, 100));
    expect(container.textContent).toBe('');
  });
});
