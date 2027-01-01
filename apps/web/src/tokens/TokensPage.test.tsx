import type { OAuthGrantSummary, TokenSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { formatDay, formatShortDate, formatShortDateTime, unbroken } from '@/lib/format.ts';
import { cached } from '../../test/cached.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { TokensPage } from './TokensPage.tsx';

const DAY = 24 * 60 * 60 * 1000;
const inDays = (days: number) => new Date(Date.now() + days * DAY).toISOString();
const SECRET = 'sk_newSECRETSECRET';
const CREATED = { id: 'n', prefix: 'sk_n', token: SECRET, expiresAt: inDays(90) };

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
const grant = (clientName: string): OAuthGrantSummary => ({
  id: `of-${clientName}`,
  clientName,
  clientUri: null,
  startedAt: '2025-12-01T10:00:00Z',
  lastUsedAt: '2025-12-04T10:00:00Z',
});

const serveTokens = (tokens: TokenSummary[]) =>
  server.use(http.get('/api/tokens', () => HttpResponse.json(tokens)));
const serveAgents = (...names: string[]) =>
  server.use(http.get('/api/oauth/grants', () => HttpResponse.json(names.map(grant))));
const fail = (path: string) => server.use(http.get(path, () => errorResponse(500, 'internal')));
const turnOff = () =>
  server.use(http.get('/api/oauth/grants', () => errorResponse(404, 'not_found')));

beforeEach(() => {
  signIn('member', 'u1', 'https://tools.example.com/mcp');
  serveTokens([]);
  serveAgents();
});

const open = () =>
  renderWithApp(
    <AuthProvider>
      <TokensPage />
    </AuthProvider>,
    { route: '/tokens' },
  );
const refetch = (
  { queryClient }: ReturnType<typeof open>,
  key: (typeof queryKeys)['tokens' | 'grants'],
) => act(() => queryClient.refetchQueries({ queryKey: key }));

const page = () => screen.getByRole('group', { name: 'My agents' });
const agents = () => screen.findByRole('region', { name: 'Signed in through the browser' });
const tokens = () => screen.findByRole('region', { name: 'Tokens' });
const button = (name: string | RegExp) => screen.findByRole('button', { name });
/** The last column but the buttons of the row. */
const expires = async (name: string) =>
  within(await screen.findByRole('row', { name: new RegExp(`sk_${name}`) })).getAllByRole('cell')[3]
    ?.textContent;
const confirm = async (user: ReturnType<typeof open>['user'], label: string) =>
  user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: label }));
const focusIsOn = (element: HTMLElement) =>
  waitFor(() => expect(document.activeElement).toBe(element));

describe('the bar about tokens that expire soon', () => {
  it('names the only one with its day, and renews it', async () => {
    const expiresAt = inDays(5);
    const old = token('ci', { expiresAt });
    serveTokens([old, token('laptop')]);
    server.use(
      http.post('/api/tokens/ci/rotate', () => {
        serveTokens([
          token('n', { name: 'ci', createdAt: inDays(0) }),
          { ...old, expiresAt: inDays(1) },
        ]);
        return HttpResponse.json(CREATED, { status: 201 });
      }),
    );
    const { user, queryClient } = open();
    const text = await screen.findByText(`Token “ci” expires on ${formatDay(expiresAt)}`);
    expect(text.textContent).toContain(unbroken(formatDay(expiresAt)));
    const status = text.closest<HTMLElement>('[role="status"]')!;
    await user.click(within(status).getByRole('button', { name: 'Renew token ci' }));
    const dialog = await screen.findByRole('dialog', { name: 'Renew token “ci”?' });
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    // The bar goes, and the value stays until the person is done with it.
    await waitFor(() => expect(screen.queryByText(/^Token “ci” expires/)).toBeNull());
    expect(within(dialog).getByLabelText('Token')).toHaveProperty('value', SECRET);
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await focusIsOn(page());
    expect(cached(queryClient).includes('SECRETSECRET')).toBe(false);
    expect(document.body.textContent.includes('SECRETSECRET')).toBe(false);
  });

  it('counts several', async () => {
    serveTokens([token('a', { expiresAt: inDays(3) }), token('b', { expiresAt: inDays(4) })]);
    open();
    const status = (await screen.findByText('2 tokens expire within 14 days')).closest<HTMLElement>(
      '[role="status"]',
    )!;
    expect(within(status).queryByRole('button')).toBeNull();
  });

  it('is silent about a token that a newer one of its name replaced, as its row is', async () => {
    serveTokens([
      token('old', { name: 'ci', expiresAt: inDays(1) }),
      token('new', { name: 'ci', createdAt: inDays(-1) }),
    ]);
    open();
    expect(await screen.findAllByText('Active')).toHaveLength(2);
    expect(screen.queryByText('Expires soon')).toBeNull();
    expect(screen.queryByText(/expire/)).toBeNull();
  });

  it('shows the hidden characters of a name', async () => {
    serveTokens([token('a', { name: 'c\u200Bi', expiresAt: inDays(3) })]);
    open();
    expect(await screen.findByText(/^Token “cU\+200Bi” expires on /)).toBeTruthy();
  });
});

describe('agents that signed in through the browser', () => {
  it('lists them and revokes one after a question', async () => {
    serveAgents('Claude', 'Cursor');
    const deleted: string[] = [];
    server.use(
      http.delete('/api/oauth/grants/:id', ({ params }) => {
        deleted.push(String(params['id']));
        serveAgents('Cursor');
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    const revoke = await button('Revoke Claude');
    const cells = within(screen.getByRole('row', { name: /Claude/ })).getAllByRole('cell');
    expect(cells[1]?.textContent).toBe(unbroken('Dec 1, 2025'));
    expect(cells[2]?.textContent).toMatch(/^Dec\s4,\s2025/);
    await user.click(revoke);
    expect(await screen.findByRole('alertdialog', { name: 'Revoke Claude?' })).toBeTruthy();
    await confirm(user, 'Cancel');
    await focusIsOn(revoke);
    expect(deleted).toEqual([]);
    await user.click(revoke);
    await confirm(user, 'Revoke');
    expect(await screen.findByText('Claude revoked')).toBeTruthy();
    expect(deleted).toEqual(['of-Claude']);
    await focusIsOn(await agents());
    expect(within(await agents()).getAllByRole('row')).toHaveLength(2);
  });

  it('says that there is none after the last one is revoked, and keeps the focus', async () => {
    serveAgents('Claude');
    server.use(
      http.delete('/api/oauth/grants/:id', () => {
        serveAgents();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await user.click(await button('Revoke Claude'));
    await confirm(user, 'Revoke');
    expect(await screen.findByText('None. Choose “Connect an agent” to add one.')).toBeTruthy();
    await focusIsOn(await agents());
  });

  it('shows a refusal to revoke in the question', async () => {
    serveAgents('Claude');
    server.use(http.delete('/api/oauth/grants/:id', () => errorResponse(500, 'internal')));
    const { user } = open();
    await user.click(await button('Revoke Claude'));
    await confirm(user, 'Revoke');
    expect(await within(screen.getByRole('alertdialog')).findByRole('alert')).toBeTruthy();
  });

  it('shows the hidden characters of a name', async () => {
    serveAgents('Cla\u202Eude');
    server.use(http.delete('/api/oauth/grants/:id', () => new HttpResponse(null, { status: 204 })));
    const { user } = open();
    await user.click(await button('Revoke ClaU+202Eude'));
    expect(screen.getByRole('row', { name: /ClaU\+202Eude/, hidden: true })).toBeTruthy();
    expect(await screen.findByRole('alertdialog', { name: 'Revoke ClaU+202Eude?' })).toBeTruthy();
    await confirm(user, 'Revoke');
    expect(await screen.findByText('ClaU+202Eude revoked')).toBeTruthy();
  });

  it('are not on the page when the server does not let them in', async () => {
    turnOff();
    const { user } = open();
    expect(await screen.findByText('No tokens yet.')).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Signed in through the browser' })).toBeNull(),
    );
    expect(screen.queryByRole('alert')).toBeNull();
    await user.click(await button('Connect an agent'));
    const dialog = await screen.findByRole('dialog', { name: 'Connect an agent' });
    expect(within(dialog).getByLabelText('Name')).toBeTruthy();
    expect(
      within(dialog).queryByRole('button', { name: 'Sign in through the browser instead' }),
    ).toBeNull();
  });
});

describe('each list on its own', () => {
  it('the tokens could not be loaded, the agents are there', async () => {
    serveAgents('Claude');
    fail('/api/tokens');
    const { user } = open();
    expect(await screen.findByText('Your tokens could not be loaded')).toBeTruthy();
    expect(await button('Revoke Claude')).toBeTruthy();
    expect(screen.queryByText(/^No tokens/)).toBeNull();
    serveTokens([token('laptop')]);
    await user.click(await button('Try again'));
    expect(await button('Renew token laptop')).toBeTruthy();
    await focusIsOn(await tokens());
  });

  it('the agents could not be loaded, the tokens are there', async () => {
    serveTokens([token('laptop')]);
    fail('/api/oauth/grants');
    const { user } = open();
    expect(await screen.findByText('These agents could not be loaded')).toBeTruthy();
    expect(await button('Renew token laptop')).toBeTruthy();
    expect(screen.queryByText(/^None/)).toBeNull();
    // Whether it is on is not known: the way through the browser is offered, as on Home.
    await user.click(await button('Connect an agent'));
    expect(
      await screen.findByRole('button', { name: 'My agent has no browser, use a token' }),
    ).toBeTruthy();
  });

  it('the agents may no longer be seen: the rows go, and nothing is denied', async () => {
    serveAgents('Claude');
    const view = open();
    await button('Revoke Claude');
    server.use(http.get('/api/oauth/grants', () => errorResponse(403, 'forbidden')));
    await refetch(view, queryKeys.grants);
    expect(await screen.findByText('These agents could not be loaded')).toBeTruthy();
    expect(screen.queryByText('Claude')).toBeNull();
    expect(within(await agents()).queryByText(/^None/)).toBeNull();
  });

  it('a failed refresh keeps what is shown and denies nothing', async () => {
    serveTokens([token('laptop', { expiresAt: inDays(5) })]);
    serveAgents('Claude');
    const view = open();
    await screen.findByText(/^Token “laptop” expires on /);
    await button('Revoke Claude');
    fail('/api/tokens');
    fail('/api/oauth/grants');
    await refetch(view, queryKeys.tokens);
    await refetch(view, queryKeys.grants);
    expect(await screen.findByText('Your tokens may be out of date')).toBeTruthy();
    expect(await screen.findByText('These agents may be out of date')).toBeTruthy();
    expect(screen.getByText(/^Token “laptop” expires on /)).toBeTruthy();
    expect(await screen.findAllByRole('button', { name: 'Renew token laptop' })).toHaveLength(2);
    expect(await button('Revoke Claude')).toBeTruthy();
  });

  it('an old empty answer is not "None"', async () => {
    const view = open();
    expect(await screen.findByText('No tokens yet.')).toBeTruthy();
    expect(await screen.findByText(/^None\. /)).toBeTruthy();
    fail('/api/tokens');
    fail('/api/oauth/grants');
    await refetch(view, queryKeys.tokens);
    await refetch(view, queryKeys.grants);
    expect(await screen.findByText('None that work in the earlier list.')).toBeTruthy();
    expect(await screen.findByText('None in the earlier list.')).toBeTruthy();
    expect(screen.queryByText(/^None\. /)).toBeNull();
    expect(screen.queryByText('No tokens yet.')).toBeNull();
  });
});

describe('the list of tokens', () => {
  const EXPIRED = token('late', { expiresAt: inDays(-3) });
  const REVOKED = token('gone', { revokedAt: inDays(-2) });

  it('keeps the old ones behind a button: an expired one can be revoked, a revoked one not', async () => {
    serveTokens([EXPIRED, REVOKED]);
    const { user } = open();
    expect(await screen.findByText('No tokens that work.')).toBeTruthy();
    await user.click(await button('Show 2 old tokens'));
    expect(await button('Revoke token late')).toBeTruthy();
    expect(within(screen.getByRole('row', { name: /sk_gone/ })).queryByRole('button')).toBeNull();
  });

  it('says what a revoke does: to one that works, and to one that has expired', async () => {
    serveTokens([token('laptop'), EXPIRED]);
    const { user } = open();
    await user.click(await button('Revoke token laptop'));
    let question = await screen.findByRole('alertdialog');
    expect(within(question).getByText('An agent that uses it stops working at once.')).toBeTruthy();
    await confirm(user, 'Cancel');
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await user.click(await button('Show 1 old token'));
    await user.click(await button('Revoke token late'));
    question = await screen.findByRole('alertdialog', { name: 'Revoke token “late”?' });
    expect(
      within(question).getByText('It has expired already and will be marked as revoked.'),
    ).toBeTruthy();
    expect(within(question).queryByText(/stops working/)).toBeNull();
  });

  it('shows the hour of an expiry within a day', async () => {
    const [today, later] = [inDays(0.5), inDays(3)];
    serveTokens([token('today', { expiresAt: today }), token('later', { expiresAt: later })]);
    open();
    expect(await expires('today')).toBe(unbroken(formatShortDateTime(today)));
    expect(await expires('later')).toBe(unbroken(formatShortDate(later)));
  });

  it('keeps the focus when the last one is revoked', async () => {
    serveTokens([token('laptop')]);
    server.use(
      http.delete('/api/tokens/:id', ({ params }) => {
        serveTokens([token(String(params['id']), { revokedAt: inDays(0) })]);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = open();
    await user.click(await button('Revoke token laptop'));
    expect(await screen.findByRole('alertdialog', { name: 'Revoke token “laptop”?' })).toBeTruthy();
    await confirm(user, 'Revoke');
    expect(await screen.findByText('Token revoked')).toBeTruthy();
    expect(await screen.findByText('No tokens that work.')).toBeTruthy();
    await focusIsOn(await tokens());
  });

  it('keeps the focus when the row goes after the window of its new token', async () => {
    const old = token('ci');
    serveTokens([old]);
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    server.use(
      http.post('/api/tokens/ci/rotate', () => {
        server.use(
          http.get('/api/tokens', async () => {
            await held;
            return HttpResponse.json([{ ...old, expiresAt: inDays(-1) }]);
          }),
        );
        return HttpResponse.json(CREATED, { status: 201 });
      }),
    );
    const { user } = open();
    const renew = await button('Renew token ci');
    await user.click(renew);
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }));
    await within(dialog).findByLabelText('Token');
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await focusIsOn(renew);
    send();
    expect(await screen.findByText('No tokens that work.')).toBeTruthy();
    await focusIsOn(await tokens());
  });
});

it('a new token is gone when another person signs in', async () => {
  server.use(http.post('/api/tokens', () => HttpResponse.json(CREATED, { status: 201 })));
  const { user, queryClient } = open();
  await user.click(await button('Create a token'));
  const dialog = await screen.findByRole('dialog', { name: 'New token' });
  await user.type(within(dialog).getByLabelText('Name'), 'laptop');
  await user.click(within(dialog).getByRole('button', { name: 'Create' }));
  await within(dialog).findByLabelText('Token');
  signIn('member', 'u2', 'https://tools.example.com/mcp');
  await act(() => queryClient.refetchQueries({ queryKey: ['auth', 'me'] }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.queryByLabelText('Token')).toBeNull();
});
