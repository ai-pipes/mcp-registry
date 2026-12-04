import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { UsersPage } from './UsersPage.tsx';

describe('UsersPage', () => {
  it('disables a user after confirmation', async () => {
    let body: unknown;
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          {
            id: 'u2',
            name: 'Boris',
            email: 'b@example.com',
            role: 'member',
            groups: ['mcp-users'],
            disabled: false,
            createdAt: '2026-10-01T10:00:00Z',
            lastLoginAt: null,
            accessSuspendedAt: null,
            kind: 'person',
            sub: 'boris',
          },
        ]),
      ),
      http.post('/api/users/u2/disabled', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    await user.click(await screen.findByRole('button', { name: 'Disable' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(
      within(dialog).getByText(
        'Their sessions end, their tokens are revoked and their connections to services are deleted; after enabling they connect again.',
      ),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Disable' }));
    await waitFor(() => expect(body).toEqual({ disabled: true }));
  });

  it("shows a person's tokens and revokes one after confirmation", async () => {
    const token = {
      id: 't1',
      name: 'laptop',
      prefix: 'sk_abcd',
      createdAt: '2026-10-01T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null as string | null,
      expiresAt: '2099-01-01T00:00:00Z',
    };
    const calls: string[] = [];
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          {
            id: 'u2',
            name: 'Boris',
            email: null,
            role: 'member',
            groups: [],
            disabled: false,
            createdAt: '2026-10-01T10:00:00Z',
            lastLoginAt: null,
            accessSuspendedAt: null,
            kind: 'person',
            sub: 'boris',
          },
        ]),
      ),
      http.get('/api/users/u2/tokens', () => HttpResponse.json([token])),
      http.delete('/api/tokens/t1', () => {
        calls.push('DELETE /api/tokens/t1');
        token.revokedAt = '2026-12-01T00:00:00Z';
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    await user.click(await screen.findByRole('button', { name: 'Tokens' }));
    expect(await screen.findByText('laptop')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(calls).toEqual(['DELETE /api/tokens/t1']));
    expect(await screen.findByText('Revoked')).toBeTruthy();
  });

  it('marks a person whose access a refused sign-in suspended', async () => {
    const person = {
      email: null,
      role: 'member',
      groups: [],
      disabled: false,
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: '2026-10-02T10:00:00Z',
      kind: 'person',
      sub: 'someone',
    };
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          { ...person, id: 'u1', name: 'Anna', accessSuspendedAt: '2026-10-03T10:00:00Z' },
          { ...person, id: 'u2', name: 'Boris', accessSuspendedAt: null },
        ]),
      ),
    );
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const anna = (await screen.findByText('Anna')).closest('tr')!;
    const boris = screen.getByText('Boris').closest('tr')!;
    expect(within(anna).getByText('Suspended')).toBeTruthy();
    expect(within(boris).queryByText('Suspended')).toBeNull();
  });
});
