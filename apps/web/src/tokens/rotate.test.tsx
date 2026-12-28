import type { TokenSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { expectSetupOfEveryAgent } from '../../test/tokenDialog.ts';
import { TokensPage } from './TokensPage.tsx';

const SECRET = 'sk_newSECRETSECRET';

function token(id: string, patch: Partial<TokenSummary> = {}): TokenSummary {
  return {
    id,
    name: `tok-${id}`,
    prefix: `sk_${id}`,
    createdAt: '2026-10-01T10:00:00Z',
    lastUsedAt: null,
    revokedAt: null,
    expiresAt: '2099-01-01T00:00:00Z',
    ...patch,
  };
}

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

describe('Rotate on /tokens', () => {
  it('shows the hidden characters of a name, on the page and in the dialogs', async () => {
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([token('a', { name: 'lap\u202Etop' })])),
    );
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Rotate token lapU+202Etop' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rotate token "lapU+202Etop"?' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getAllByRole('cell')[0]?.textContent).toBe('lapU+202Etop');
    await user.click(screen.getByRole('button', { name: 'Revoke' }));
    const question = await screen.findByRole('alertdialog');
    expect(question.textContent).toContain('Token "lapU+202Etop" will stop working');
  });

  it('offers Rotate only for live tokens', async () => {
    server.use(
      http.get('/api/tokens', () =>
        HttpResponse.json([
          token('a'),
          token('b', { revokedAt: '2026-10-02T10:00:00Z' }),
          token('c', { expiresAt: '2020-01-01T00:00:00Z' }),
        ]),
      ),
    );
    renderPage();
    expect(await screen.findByRole('button', { name: 'Rotate token tok-a' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Rotate token tok-b' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Rotate token tok-c' })).toBeNull();
  });

  it('sends the window (24 by default), shows the new token once and forgets it', async () => {
    let posted: unknown;
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([token('a')])),
      http.post('/api/tokens/a/rotate', async ({ request }) => {
        posted = await request.json();
        return HttpResponse.json(
          { id: 'n', prefix: 'sk_newS', token: SECRET, expiresAt: '2027-01-28T10:00:00.000Z' },
          { status: 201 },
        );
      }),
    );
    const { user, queryClient } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Rotate token tok-a' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByLabelText('Old token keeps working for (hours)')).toHaveProperty(
      'value',
      '24',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    expect(posted).toEqual({ graceHours: 24 });
    await expectSetupOfEveryAgent(user, dialog, SECRET, ADDRESS);
    const cached = JSON.stringify(
      queryClient
        .getMutationCache()
        .getAll()
        .map((m) => m.state.data),
    );
    expect(cached).not.toContain('SECRETSECRET');

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByDisplayValue(SECRET)).toBeNull());
    expect(document.body.textContent).not.toContain('SECRETSECRET');
  });

  it('keeps the new value on screen when the refreshed list shows the old token dead', async () => {
    let rotated = false;
    server.use(
      http.get('/api/tokens', () =>
        HttpResponse.json([
          rotated ? token('a', { expiresAt: '2020-01-01T00:00:00Z' }) : token('a'),
        ]),
      ),
      http.post('/api/tokens/a/rotate', () => {
        rotated = true;
        return HttpResponse.json(
          { id: 'n', prefix: 'sk_newS', token: SECRET, expiresAt: '2027-01-28T10:00:00.000Z' },
          { status: 201 },
        );
      }),
    );
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Rotate token tok-a' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('Old token keeps working for (hours)');
    await user.clear(field);
    await user.type(field, '0');
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
    // The list refresh shows the old token expired: its row has no Rotate button any more.
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Rotate token tok-a' })).toBeNull(),
    );
    expect(screen.getByText('Expired')).toBeTruthy();
    expect(screen.getByLabelText('Token')).toHaveProperty('value', SECRET);
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByDisplayValue(SECRET)).toBeNull());
  });

  it('refuses a window outside 0..720 before sending, and shows the server refusal', async () => {
    let calls = 0;
    server.use(
      http.get('/api/tokens', () => HttpResponse.json([token('a')])),
      http.post('/api/tokens/a/rotate', () => {
        calls += 1;
        return HttpResponse.json(
          { error: { code: 'invalid_request', message: 'graceHours: must be from 0 to 720' } },
          { status: 422 },
        );
      }),
    );
    const { user } = renderPage();
    await user.click(await screen.findByRole('button', { name: 'Rotate token tok-a' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('Old token keeps working for (hours)');
    const refusedLocally = async (typed: string) => {
      await user.clear(field);
      if (typed !== '') await user.type(field, typed);
      await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
      expect(within(dialog).getByText('Enter a whole number of hours from 0 to 720')).toBeTruthy();
    };
    await refusedLocally('721');
    await refusedLocally('-1');
    await refusedLocally('1.5');
    await refusedLocally('');
    expect(calls).toBe(0);
    await user.clear(field);
    await user.type(field, '0');
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
    const text = await within(dialog).findByText('graceHours: must be from 0 to 720');
    expect(field.getAttribute('aria-describedby')).toContain(text.id);
    expect(calls).toBe(1);
  });
});
