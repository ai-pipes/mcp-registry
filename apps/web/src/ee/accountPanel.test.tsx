// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
import { within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { expect, it, vi } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { openAccount } from '../../test/account.ts';
import { server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

// The tests resolve `@edition` to the core; this one puts in what VITE_EDITION=ee would.
vi.mock('@edition', () => import('./index.ts'));

it('the account panel of the enterprise edition shows the licence', async () => {
  signIn('admin');
  server.use(
    http.get('/api/license', () =>
      HttpResponse.json({
        edition: 'ee',
        status: 'valid',
        customer: 'Acme Ltd',
        seats: null,
        seatsUsed: 7,
        expiresAt: '2027-03-01T00:00:00Z',
        graceEndsAt: '2027-03-15T00:00:00Z',
        trial: false,
        features: [],
      }),
    ),
  );
  const { user } = renderWithApp(routes, { route: '/nowhere' });
  const panel = await openAccount(user);
  expect(await within(panel).findByText('Enterprise licence: Acme Ltd')).toBeTruthy();
});
