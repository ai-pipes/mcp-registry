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

  it("shows each person's subject under their name", async () => {
    const person = {
      email: null,
      role: 'member',
      groups: [],
      disabled: false,
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'person',
    };
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          { ...person, id: 'u1', name: 'Anna', sub: '6f1c2a90-oid-of-anna' },
          { ...person, id: 'u2', name: 'Boris', sub: '00u1boris' },
        ]),
      ),
    );
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const anna = (await screen.findByText('Anna')).closest('tr')!;
    const boris = screen.getByText('Boris').closest('tr')!;
    const sub = within(anna).getByText('6f1c2a90-oid-of-anna');
    expect(sub.getAttribute('title')).toBe('Subject (sub)');
    expect(within(boris).getByText('00u1boris')).toBeTruthy();
    expect(within(anna).queryByText('00u1boris')).toBeNull();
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

  it('blocks a person the identity provider keeps, and unblocks a blocked one', async () => {
    const bodies: Array<{ id: string; body: unknown }> = [];
    const person = {
      email: null,
      role: 'member',
      groups: ['mcp-users'],
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'person',
      directoryManaged: true,
    };
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          { ...person, id: 'u1', name: 'Anna', sub: 'anna', disabled: false, blocked: false },
          { ...person, id: 'u2', name: 'Boris', sub: 'boris', disabled: true, blocked: true },
          {
            ...person,
            id: 'u3',
            name: 'Clara',
            sub: 'clara',
            disabled: false,
            directoryManaged: false,
            blocked: false,
          },
        ]),
      ),
      http.post('/api/users/:id/disabled', async ({ params, request }) => {
        bodies.push({ id: String(params.id), body: await request.json() });
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    const anna = (await screen.findByText('Anna')).closest('tr')!;
    const boris = screen.getByText('Boris').closest('tr')!;
    const clara = screen.getByText('Clara').closest('tr')!;
    expect(within(anna).getByText('Managed by IdP')).toBeTruthy();
    expect(within(clara).queryByText('Managed by IdP')).toBeNull();
    expect(within(clara).getByRole('button', { name: 'Disable' })).toBeTruthy();
    expect(within(anna).queryByRole('button', { name: 'Disable' })).toBeNull();
    expect(within(boris).getByText('Blocked')).toBeTruthy();

    await user.click(within(anna).getByRole('button', { name: 'Block' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(
      within(dialog).getByText(
        'Blocks access until an admin unblocks it. The identity provider cannot lift a block.',
      ),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Block' }));
    await waitFor(() => expect(bodies).toEqual([{ id: 'u1', body: { disabled: true } }]));

    await user.click(within(boris).getByRole('button', { name: 'Unblock' }));
    await waitFor(() =>
      expect(bodies).toEqual([
        { id: 'u1', body: { disabled: true } },
        { id: 'u2', body: { disabled: false } },
      ]),
    );
  });

  it('unlinks a linked person after confirming, and offers it only for linked people', async () => {
    const unlinked: string[] = [];
    const person = {
      email: null,
      role: 'member',
      groups: ['mcp-users'],
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'person',
      disabled: false,
      blocked: false,
    };
    server.use(
      http.get('/api/users', () =>
        HttpResponse.json([
          { ...person, id: 'u1', name: 'Anna', sub: 'anna', directoryManaged: true, linked: true },
          // Linked while the directory mode is off: not managed, still unlinkable.
          {
            ...person,
            id: 'u2',
            name: 'Boris',
            sub: 'boris',
            directoryManaged: false,
            linked: true,
            blocked: true,
          },
          {
            ...person,
            id: 'u3',
            name: 'Clara',
            sub: 'clara',
            directoryManaged: false,
            linked: false,
          },
        ]),
      ),
      http.post('/api/users/:id/unlink', ({ params }) => {
        unlinked.push(String(params.id));
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    const anna = (await screen.findByText('Anna')).closest('tr')!;
    const boris = screen.getByText('Boris').closest('tr')!;
    const clara = screen.getByText('Clara').closest('tr')!;
    expect(
      within(clara).queryByRole('button', { name: 'Unlink from identity provider' }),
    ).toBeNull();
    expect(within(boris).getByRole('button', { name: 'Disable' })).toBeTruthy();
    expect(within(boris).queryByText('Blocked')).toBeNull();
    expect(
      within(boris).getByRole('button', { name: 'Unlink from identity provider' }),
    ).toBeTruthy();

    await user.click(within(anna).getByRole('button', { name: 'Unlink from identity provider' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Unlink Anna from the identity provider?')).toBeTruthy();
    expect(
      within(dialog).getByText(
        'The gateway will manage this person from now on; if the identity provider provisions them again they are linked again.',
      ),
    ).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    await waitFor(() => expect(unlinked).toEqual(['u1']));
    expect(await screen.findByText('Unlinked')).toBeTruthy();
  });
});
