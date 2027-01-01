import type { TokenSummary, UserSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { unbroken } from '@/lib/format.ts';
import { cached } from '../../../test/cached.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { TokensPanel } from './TokensPanel.tsx';

const DAY = 24 * 60 * 60 * 1000;
const inDays = (days: number) => new Date(Date.now() + days * DAY).toISOString();
const SECRET = 'sk_newSECRETSECRET';

const token = (id: string, over: Partial<TokenSummary> = {}): TokenSummary => ({
  id,
  name: id,
  prefix: `sk_${id}`,
  createdAt: inDays(-30),
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: inDays(60),
  ...over,
});
const REVOKED = token('gone', { revokedAt: inDays(-2) });
const EXPIRED = token('late', { expiresAt: inDays(-3) });
const BOT = { id: 'u1', kind: 'service' as const, name: 'deploy-bot' };

const PATH = '/api/users/u1/tokens';
const answer = (tokens: TokenSummary[]) =>
  server.use(http.get(PATH, () => HttpResponse.json(tokens)));
const fail = () => server.use(http.get(PATH, () => errorResponse(500, 'internal')));
function open(tokens: TokenSummary[], user: Partial<UserSummary> = {}, known = true) {
  answer(tokens);
  signIn('admin', 'admin', 'https://tools.example.com/mcp');
  return renderWithApp(
    <AuthProvider>
      <TokensPanel user={userSummary(user)} known={known} />
    </AuthProvider>,
  );
}
const refetch = ({ queryClient }: ReturnType<typeof open>) =>
  act(() => queryClient.refetchQueries({ queryKey: queryKeys.userTokens('u1') }));
const row = (name: string) => screen.findByRole('row', { name: new RegExp(`sk_${name}…`) });
const state = async (name: string) => within(await row(name)).getAllByRole('cell')[1]?.textContent;
const lastUsed = async (name: string) =>
  within(await row(name)).getAllByRole('cell')[2]?.textContent;
const panel = () => screen.getByRole('region', { name: 'Tokens' });

describe('TokensPanel', () => {
  it('shows the tokens that work, and says who is not here', async () => {
    open([token('laptop'), REVOKED, EXPIRED]);
    expect(await state('laptop')).toBe('Active');
    expect(
      screen.getByText(
        'Agents connected through the browser have no token and are not listed here.',
      ),
    ).toBeTruthy();
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Name',
      'State',
      'Last used',
      'Expires',
      'Actions',
    ]);
    const cells = within(await row('laptop')).getAllByRole('cell');
    expect(cells[0]?.textContent).toMatch(/^laptopsk_laptop… created /);
    expect(cells[2]?.textContent).toBe('Never');
    expect(screen.getAllByRole('row')).toHaveLength(2);
    // Those are for service accounts.
    expect(screen.queryByRole('button', { name: /Renew|Create/ })).toBeNull();
  });

  it('keeps the old tokens behind a button that counts them', async () => {
    const { user } = open([token('laptop'), REVOKED, EXPIRED]);
    const show = await screen.findByRole('button', { name: 'Show 2 old tokens' });
    expect(show.getAttribute('aria-expanded')).toBe('false');
    await user.click(show);
    expect(await state('gone')).toMatch(/^Revoked/);
    expect(await state('late')).toBe('Expired');
    expect(within(await row('gone')).queryByRole('button')).toBeNull();
    const hide = screen.getByRole('button', { name: 'Hide old tokens' });
    expect(document.activeElement).toBe(hide);
    await user.click(hide);
    expect(screen.getAllByRole('row')).toHaveLength(2);
  });

  it('says that no token works', async () => {
    const { user } = open([REVOKED]);
    expect(await screen.findByText('No tokens that work')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Show 1 old token' }));
    expect(await state('gone')).toMatch(/^Revoked/);
  });

  it('without any token has no button for the old ones', async () => {
    open([]);
    expect(await screen.findByText('No tokens that work')).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('revokes an expired token after a confirmation, and keeps the focus in the panel', async () => {
    const { user } = open([token('laptop'), EXPIRED]);
    let revoked = '';
    server.use(
      http.delete('/api/tokens/:id', ({ params }) => {
        revoked = String(params['id']);
        answer([token('laptop'), { ...EXPIRED, revokedAt: inDays(0) }]);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    await user.click(await screen.findByRole('button', { name: 'Show 1 old token' }));
    await user.click(screen.getByRole('button', { name: 'Revoke token late' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Revoke token “late”?' });
    expect(
      within(dialog).getByText('It has expired already and will be marked as revoked.'),
    ).toBeTruthy();
    expect(revoked).toBe('');
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(revoked).toBe('late');
    expect(await state('late')).toMatch(/^Revoked/);
    expect(await screen.findByText('Token revoked')).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(panel()));
  });

  it('shows a refusal to revoke in the dialog', async () => {
    const { user } = open([token('laptop')]);
    server.use(http.delete('/api/tokens/:id', () => errorResponse(500, 'internal', 'Broken')));
    const revoke = await screen.findByRole('button', { name: 'Revoke token laptop' });
    await user.click(revoke);
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('An agent that uses it stops working at once.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(document.activeElement).toBe(revoke));
  });

  it('warns of a token that expires soon, unless a newer one of its name replaces it', async () => {
    open([
      token('alone', { expiresAt: inDays(5) }),
      token('replaced', { name: 'deploy', expiresAt: inDays(1) }),
      token('fresh', { name: 'deploy', createdAt: inDays(-1) }),
      token('later', { expiresAt: inDays(15) }),
    ]);
    expect(await state('alone')).toBe('Expires soon');
    expect(await state('replaced')).toBe('Active');
    expect(await state('fresh')).toBe('Active');
    expect(await state('later')).toBe('Active');
  });

  it('does not call the tokens of who was refused active', async () => {
    open([token('laptop'), token('soon', { expiresAt: inDays(2) })], { accessSuspendedAt: 'x' });
    expect(await state('laptop')).toBe('Does not work now');
    expect(await state('soon')).toBe('Does not work now');
  });

  it('shows hidden characters of a name', async () => {
    const { user } = open([token('odd', { name: 'lap\u200Btop' })]);
    expect((await row('odd')).textContent).toContain('lapU+200Btop');
    await user.click(screen.getByRole('button', { name: /^Revoke token/ }));
    expect((await screen.findByRole('alertdialog')).textContent).toContain('lapU+200Btop');
  });
});

describe('TokensPanel of a service account', () => {
  it('rotates a live token and creates one, and forgets both values', async () => {
    const { user, queryClient } = open([token('deploy'), EXPIRED], BOT);
    const created = { id: 'n', prefix: 'sk_n', token: SECRET, expiresAt: inDays(90) };
    server.use(
      http.post('/api/tokens/deploy/rotate', () => HttpResponse.json(created, { status: 201 })),
      http.post(PATH, () => HttpResponse.json(created, { status: 201 })),
    );
    expect(await row('deploy')).toBeTruthy();
    expect(screen.queryByText(/connected through the browser/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Show 1 old token' }));
    expect(screen.queryByRole('button', { name: 'Renew token late' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Revoke token late' }));
    const question = await screen.findByRole('alertdialog', { name: 'Revoke token “late”?' });
    expect(question.textContent).toContain('It has expired already');
    expect(question.textContent).not.toContain('stops working');
    await user.click(within(question).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());

    await user.click(screen.getByRole('button', { name: 'Renew token deploy' }));
    let dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    await user.click(screen.getByRole('button', { name: 'Create a token' }));
    dialog = await screen.findByRole('dialog', { name: 'New token' });
    await user.type(within(dialog).getByLabelText('Name'), 'nightly');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(cached(queryClient).includes('SECRETSECRET')).toBe(false);
    expect(document.body.textContent.includes('SECRETSECRET')).toBe(false);
  });

  it('offers neither when it is off', async () => {
    open([token('deploy')], { ...BOT, disabled: true });
    expect(await state('deploy')).toBe('Does not work now');
    expect(screen.queryByRole('button', { name: /Renew|Create/ })).toBeNull();
    expect(screen.getByRole('button', { name: 'Revoke token deploy' })).toBeTruthy();
  });
});

describe('TokensPanel without the latest answer', () => {
  it('says that it is loading, not that no token works', async () => {
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    open([]);
    server.use(http.get(PATH, () => held.then(() => HttpResponse.json([token('laptop')]))));
    expect(await within(panel()).findByText('Loading…')).toBeTruthy();
    expect(screen.queryByText('No tokens that work')).toBeNull();
    send();
    expect(await row('laptop')).toBeTruthy();
    expect(screen.queryByText('Loading…')).toBeNull();
  });

  it('says that the tokens could not be loaded, and tries again', async () => {
    const { user } = open([]);
    fail();
    expect(await screen.findByText('The tokens could not be loaded')).toBeTruthy();
    expect(screen.queryByText('No tokens that work')).toBeNull();
    answer([token('laptop')]);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await row('laptop')).toBeTruthy();
    expect(document.activeElement).toBe(panel());
  });

  it('keeps the rows, and does not say that no token works', async () => {
    const view = open([token('laptop'), token('ci', { lastUsedAt: '2025-12-25T12:00:00Z' })]);
    expect(await lastUsed('laptop')).toBe('Never');
    fail();
    await refetch(view);
    expect(await screen.findByText('The tokens may be out of date')).toBeTruthy();
    expect(await state('laptop')).toBe('Active');
    // It may have been used since: "never" would be a reason to revoke it.
    expect(await lastUsed('laptop')).toBe('Not known');
    expect(await lastUsed('ci')).toContain(unbroken('Dec 25, 2025'));
    answer([REVOKED]);
    await refetch(view);
    expect(await screen.findByText('No tokens that work')).toBeTruthy();
    fail();
    await refetch(view);
    expect(await screen.findByText('None that work in the earlier list')).toBeTruthy();
    expect(screen.queryByText('No tokens that work')).toBeNull();
    expect(screen.getByRole('button', { name: 'Show 1 old token' })).toBeTruthy();
  });

  it('does not say that they do not work now when the account may have changed', async () => {
    open([token('laptop')], { accessSuspendedAt: 'x' }, false);
    expect(await state('laptop')).toBe('Not known');
  });
});
