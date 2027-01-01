import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, delay, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { TokenSummary } from '@mcp/contracts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { expectSetupOfEveryAgent } from '../../test/tokenDialog.ts';
import { expiringSoon, newestByName } from './lifetime.ts';
import { TokensPage } from './TokensPage.tsx';

const ADDRESS = 'https://tools.example.com/gateway/mcp';

function renderPage() {
  signIn('member', 'u1', ADDRESS);
  return renderWithApp(
    <AuthProvider>
      <TokensPage />
    </AuthProvider>,
    { route: '/tokens' },
  );
}

async function openDialog() {
  server.use(http.get('/api/tokens', () => HttpResponse.json([])));
  const view = renderPage();
  await view.user.click(await screen.findByRole('button', { name: 'Create a token' }));
  const dialog = await screen.findByRole('dialog');
  await view.user.type(within(dialog).getByLabelText('Name'), 'ci');
  return { ...view, dialog };
}

function rowOf(name: string): HTMLElement {
  const row = screen.getByText(name).closest('tr');
  if (row === null) throw new Error(`no row for ${name}`);
  return row;
}

describe('TokensPage', () => {
  it('shows the new token once, with the connect command, and forgets it on close', async () => {
    let tokens: unknown[] = [];
    server.use(
      http.get('/api/tokens', () => HttpResponse.json(tokens)),
      http.post('/api/tokens', async () => {
        tokens = [
          {
            id: 't1',
            name: 'laptop',
            prefix: 'sk_abcd',
            createdAt: '2026-10-30T10:00:00Z',
            lastUsedAt: null,
            revokedAt: null,
            expiresAt: '2027-01-28T10:00:00.000Z',
          },
        ];
        return HttpResponse.json(
          {
            id: 't1',
            prefix: 'sk_abcd',
            token: 'sk_abcdSECRETSECRET',
            expiresAt: '2027-01-28T10:00:00.000Z',
          },
          { status: 201 },
        );
      }),
    );
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Create a token' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'laptop');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));

    expect(await within(dialog).findByLabelText('Token')).toHaveProperty(
      'value',
      'sk_abcdSECRETSECRET',
    );
    await expectSetupOfEveryAgent(user, dialog, 'sk_abcdSECRETSECRET', ADDRESS);

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByDisplayValue('sk_abcdSECRETSECRET')).toBeNull());
    expect(await screen.findByText('sk_abcd…')).toBeTruthy();
    expect(document.body.textContent).not.toContain('SECRETSECRET');
  });

  it('closes on Done while the list refresh is still pending', async () => {
    let listCalls = 0;
    server.use(
      http.get('/api/tokens', async () => {
        listCalls += 1;
        if (listCalls > 1) await delay('infinite');
        return HttpResponse.json([]);
      }),
      http.post('/api/tokens', () =>
        HttpResponse.json(
          {
            id: 't1',
            prefix: 'sk_abcd',
            token: 'sk_abcdSECRETSECRET',
            expiresAt: '2027-01-28T10:00:00.000Z',
          },
          { status: 201 },
        ),
      ),
    );
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Create a token' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'laptop');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByLabelText('Token')).toBeTruthy();
    await waitFor(() => expect(listCalls).toBe(2));

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.body.textContent).not.toContain('SECRETSECRET');
  });

  describe('expiry', () => {
    const now = new Date('2026-12-01T00:00:00Z');
    const day = 24 * 60 * 60 * 1000;
    function token(id: string, over: Partial<TokenSummary>): TokenSummary {
      return {
        id,
        name: `tok-${id}`,
        prefix: `sk_${id}`,
        createdAt: '2026-11-01T00:00:00Z',
        lastUsedAt: null,
        revokedAt: null,
        expiresAt: new Date(now.getTime() + 30 * day).toISOString(),
        ...over,
      };
    }
    const inDays = (days: number) => new Date(now.getTime() + days * day).toISOString();

    it('newestByName keeps the newest live token of each name, with the last use of them all', () => {
      const list = [
        token('old', { name: 'ci', lastUsedAt: '2026-11-05T00:00:00Z' }),
        token('new', { name: 'ci', createdAt: '2026-11-04T00:00:00Z' }),
        token('dead', {
          name: 'ci',
          createdAt: '2026-11-06T00:00:00Z',
          lastUsedAt: '2026-11-07T00:00:00Z',
          revokedAt: '2026-11-08T00:00:00Z',
        }),
        token('other', { name: 'laptop' }),
      ];
      const kept = newestByName(list, new Date('2026-11-10T00:00:00Z'));
      expect(kept.map((x) => [x.id, x.lastUsedAt])).toEqual([
        ['new', '2026-11-05T00:00:00Z'],
        ['other', null],
      ]);
    });

    it('expiringSoon keeps live tokens that expire within 14 days', () => {
      const list = [
        token('a', { expiresAt: inDays(13) }),
        token('b', { expiresAt: inDays(15) }),
        token('c', { expiresAt: inDays(5), revokedAt: '2026-11-20T00:00:00Z' }),
        token('d', { expiresAt: inDays(-1) }),
      ];
      expect(expiringSoon(list, now).map((x) => x.id)).toEqual(['a']);
    });

    it('sends days when entered', async () => {
      let body: unknown;
      server.use(
        http.post('/api/tokens', async ({ request }) => {
          body = await request.json();
          return HttpResponse.json(
            { id: 't1', prefix: 'sk_abcd', token: 'sk_x', expiresAt: inDays(30) },
            { status: 201 },
          );
        }),
      );
      const { user, dialog } = await openDialog();
      await user.type(within(dialog).getByLabelText('Works for, days'), '30');
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      await within(dialog).findByLabelText('Token');
      expect(body).toEqual({ name: 'ci', days: 30 });
    });

    it('omits days when the field is empty', async () => {
      let body: unknown;
      server.use(
        http.post('/api/tokens', async ({ request }) => {
          body = await request.json();
          return HttpResponse.json(
            { id: 't1', prefix: 'sk_abcd', token: 'sk_x', expiresAt: inDays(90) },
            { status: 201 },
          );
        }),
      );
      const { user, dialog } = await openDialog();
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      await within(dialog).findByLabelText('Token');
      expect(body).toEqual({ name: 'ci' });
    });

    it('shows the server 422 under the days field', async () => {
      server.use(
        http.post('/api/tokens', () =>
          HttpResponse.json(
            { error: { code: 'invalid_request', message: 'days: must be from 1 to 90' } },
            { status: 422 },
          ),
        ),
      );
      const { user, dialog } = await openDialog();
      await user.type(within(dialog).getByLabelText('Works for, days'), '500');
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
      const text = await within(dialog).findByText('Must be from 1 to 90');
      const field = within(dialog).getByLabelText('Works for, days');
      expect(field.getAttribute('aria-describedby')?.split(' ')).toContain(text.id);
      await waitFor(() => expect(document.activeElement).toBe(field));
    });

    describe('with a fixed clock', () => {
      beforeEach(() => {
        // Only Date is faked: msw and TanStack Query keep their real timers.
        vi.useFakeTimers({ toFake: ['Date'], now });
      });
      afterEach(() => {
        vi.useRealTimers();
      });

      it('lists the expiry, the state and how many expire soon', async () => {
        const list = [
          token('a', { expiresAt: inDays(3) }),
          token('b', { expiresAt: inDays(10) }),
          token('c', { expiresAt: inDays(-1) }),
          token('d', { expiresAt: inDays(60) }),
        ];
        server.use(http.get('/api/tokens', () => HttpResponse.json(list)));
        const { user } = renderPage();
        expect(await screen.findByRole('columnheader', { name: 'Expires' })).toBeTruthy();
        await user.click(screen.getByRole('button', { name: 'Show 1 old token' }));
        const time = rowOf('tok-a').querySelector(`time[datetime="${inDays(3)}"]`);
        expect(time).not.toBeNull();
        expect(time?.textContent).toBeTruthy();
        expect(within(rowOf('tok-c')).getByText('Expired')).toBeTruthy();
        expect(screen.getAllByText('Active')).toHaveLength(1);
        expect(screen.getAllByText('Expires soon')).toHaveLength(2);
        expect(screen.getByText('2 tokens expire within 14 days')).toBeTruthy();
      });

      it('reads Revoked, not Expired, for a revoked token whose expiry is past', async () => {
        server.use(
          http.get('/api/tokens', () =>
            HttpResponse.json([
              token('r', { expiresAt: inDays(-5), revokedAt: '2026-11-20T00:00:00Z' }),
            ]),
          ),
        );
        const { user } = renderPage();
        await user.click(await screen.findByRole('button', { name: 'Show 1 old token' }));
        await screen.findByText('tok-r');
        const row = within(rowOf('tok-r'));
        expect(row.getByText('Revoked')).toBeTruthy();
        expect(row.queryByText('Expired')).toBeNull();
      });
    });
  });
});
