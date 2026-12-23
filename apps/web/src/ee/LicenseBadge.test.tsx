// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { screen, waitFor } from '@testing-library/react';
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
  expiresAt: '2027-03-01T00:00:00Z',
  expiresSoon: false,
  graceEndsAt: '2027-03-15T00:00:00Z',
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
  it('a valid licence shows the customer and nothing else', async () => {
    as('admin');
    server.use(http.get('/api/license', () => HttpResponse.json(view({}))));
    mount();
    expect(await screen.findByText('Enterprise licence: Acme Ltd')).toBeTruthy();
    expect(screen.queryByText(/2027-03-01/)).toBeNull();
  });

  const audit = { features: ['audit_export'] };
  it.each([
    ['ends soon', { expiresSoon: true }, 'Ends on 2027-03-01: renew it'],
    ['a trial ends soon', { expiresSoon: true, trial: true }, 'Trial ends on 2027-03-01'],
    [
      'grace with audit export',
      { status: 'grace', ...audit },
      'Audit records stop being sent after that',
    ],
    ['a paid licence lapsed', { status: 'expired' }, 'Licence expired: renew it'],
    [
      'lapsed with audit export',
      { status: 'expired', ...audit },
      'Audit records are kept and sent after the renewal',
    ],
  ])('%s', async (_, over, text) => {
    as('admin');
    server.use(http.get('/api/license', () => HttpResponse.json(view(over))));
    mount();
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it('grace shows the day the grace period ends (`graceEndsAt`)', async () => {
    as('admin');
    server.use(http.get('/api/license', () => HttpResponse.json(view({ status: 'grace' }))));
    mount();
    expect(await screen.findByText('Licence expired, grace period until 2027-03-15')).toBeTruthy();
  });

  it.each([
    ['expired', true],
    ['none', false],
    ['invalid', false],
  ])('%s (trial: %s) shows core features only', async (status, trial) => {
    as('admin');
    server.use(
      http.get('/api/license', () =>
        HttpResponse.json(
          view({ status, trial, customer: null, expiresAt: null, graceEndsAt: null }),
        ),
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
    const { container, queryClient } = mount();
    // The session is loaded and nothing is in flight: the badge had its chance to ask.
    await waitFor(() => expect(queryClient.getQueryData(['auth', 'me'])).toBeTruthy());
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(container.textContent).toBe('');
    expect(asked).toBe(false);
  });

  it('shows nothing when an admin gets 403', async () => {
    as('admin');
    server.use(http.get('/api/license', () => errorResponse(403, 'forbidden')));
    const { container, queryClient } = mount();
    // Wait until the 403 has been handled, not for a fixed time.
    await waitFor(() => expect(queryClient.getQueryState(['license'])?.status).toBe('error'));
    expect(container.textContent).toBe('');
  });
});
