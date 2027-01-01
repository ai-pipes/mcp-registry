import type { ConnectionSummary, TokenSummary, UserSummary } from '@mcp/contracts';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { redirectTo } from '@/lib/navigate.ts';
import { queryKeys } from '@/api/queries.ts';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { errorResponse, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { expectSetupOfEveryAgent } from '../../../test/tokenDialog.ts';
import { ServiceAccountPage } from './ServiceAccountPage.tsx';
import { ServiceAccountsPage } from './ServiceAccountsPage.tsx';

const base = {
  email: null,
  role: 'member',
  disabled: false,
  createdAt: '2026-10-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
} as const;

const person: UserSummary = {
  ...base,
  id: 'u1',
  name: 'Boris',
  groups: ['mcp-users'],
  kind: 'person',
  sub: 'boris',
};

const bot: UserSummary = {
  ...base,
  id: 's1',
  name: 'CI Bot',
  groups: ['ops'],
  kind: 'service',
  sub: 'svc-ci-bot',
};

vi.mock('@/lib/navigate.ts', () => ({ redirectTo: vi.fn() }));

const SECRET = 'sk_abcdSECRETSECRET';

const newToken = () =>
  HttpResponse.json(
    { id: 't2', prefix: 'sk_efgh', token: SECRET, expiresAt: '2099-01-01T00:00:00Z' },
    { status: 201 },
  );
const noContent = () => new HttpResponse(null, { status: 204 });

const botConnections: ConnectionSummary[] = [
  { server: 'gitea', name: 'Gitea', authKind: 'oauth_user', status: 'missing' },
  { server: 'tracker', name: 'Tracker', authKind: 'pat_user', status: 'ready' },
];

/** What the panels of the page ask for besides the tokens. */
const pageHandlers = () => [
  http.get('/api/users/s1/servers', () => HttpResponse.json([])),
  http.get('/api/users/s1/connections', () => HttpResponse.json([])),
  http.get('/api/groups', () => HttpResponse.json([])),
  http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'ops', 'dev'])),
  http.get('/api/calls/summary', () =>
    HttpResponse.json({ days: [], outcomes: [], servers: [], callers: [] }),
  ),
];

const ADDRESS = 'https://tools.example.com/gateway/mcp';

function renderAccountPage() {
  signIn('admin', 'u1', ADDRESS);
  return renderWithApp(
    <AuthProvider>
      <ServiceAccountPage />
    </AuthProvider>,
    { route: '/admin/service-accounts/s1', path: '/admin/service-accounts/:id' },
  );
}

/** What the list asks for besides the accounts. */
const listHandlers = () => [
  http.get('/api/groups', () => HttpResponse.json([])),
  http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'ops', 'dev'])),
  http.get('/api/users/expiring-tokens', () => HttpResponse.json([])),
];

describe('New service account', () => {
  beforeEach(() => server.use(...listHandlers()));

  it('creates one with its groups and opens its page', async () => {
    let body: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([person])),
      http.post('/api/users/service-accounts', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(bot, { status: 201 });
      }),
    );
    const { user, router } = renderWithApp(<ServiceAccountsPage />, {
      route: '/admin/service-accounts',
    });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(within(dialog).getByText('Enter a name')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Name'), '  CI Bot ');
    const groups = within(dialog).getByRole('combobox', { name: 'Groups' });
    await user.click(groups);
    expect(screen.queryByRole('option', { name: 'local:ops' })).toBeNull();
    await user.click(await screen.findByRole('option', { name: 'ops' }));
    // Typed, but not added.
    await user.type(groups, ' qa ');
    await user.click(create(dialog));
    await waitFor(() => expect(body).toEqual({ name: 'CI Bot', groups: ['ops', 'qa'] }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/service-accounts/s1'));
  });

  it.each(['local:ops{Enter}', ' local:ops', 'Local:ops{Enter}', ' LOCAL:ops'])(
    'refuses a group of the gateway: "%s"',
    async (text) => {
      let asked = false;
      server.use(
        http.get('/api/users', () => HttpResponse.json([person])),
        http.post('/api/users/service-accounts', () => {
          asked = true;
          return HttpResponse.json(bot, { status: 201 });
        }),
      );
      const { user } = renderWithApp(<ServiceAccountsPage />, { route: '/admin/service-accounts' });
      await user.click(await screen.findByRole('button', { name: 'New service account' }));
      const dialog = await screen.findByRole('dialog');
      await user.type(within(dialog).getByLabelText('Name'), 'CI Bot');
      const groups = within(dialog).getByRole('combobox', { name: 'Groups' });
      await user.type(groups, text);
      await user.click(create(dialog));
      await waitFor(() => expect(groups.getAttribute('aria-invalid')).toBe('true'));
      expect(describedBy(groups, 'Its members are changed on the Groups page')).toBeTruthy();
      expect(asked).toBe(false);
      await user.type(groups, 'x');
      expect(groups.getAttribute('aria-invalid')).toBeNull();
    },
  );

  it('shows the server refusal in the dialog', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([person])),
      http.post('/api/users/service-accounts', () =>
        HttpResponse.json(
          {
            error: {
              code: 'service_account_exists',
              message: 'a service account named "CI Bot" already exists',
            },
          },
          { status: 409 },
        ),
      ),
    );
    const { user } = renderWithApp(<ServiceAccountsPage />, { route: '/admin/service-accounts' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'CI Bot');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(
      await within(dialog).findByText('This name is already in use. Choose another.'),
    ).toBeTruthy();
  });
});

describe('ServiceAccountPage', () => {
  beforeEach(() => server.use(...pageHandlers()));

  it('shows its sub, groups and tokens', async () => {
    const token: TokenSummary = {
      id: 't1',
      name: 'ci',
      prefix: 'sk_abcd',
      createdAt: '2026-10-01T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null,
      expiresAt: '2099-01-01T00:00:00Z',
    };
    server.use(
      http.get('/api/users', () => HttpResponse.json([person, bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([token])),
    );
    renderAccountPage();
    expect(await screen.findByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
    expect(screen.getByText('svc-ci-bot')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'ops' })).toBeTruthy();
    expect(await screen.findByText('sk_abcd…')).toBeTruthy();
  });

  it('says not found for an unknown id, and leads a person to their own page', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([person])));
    const { router } = renderWithApp(
      [
        { path: '/admin/service-accounts/:id', element: <ServiceAccountPage /> },
        { path: '/admin/users/:id', element: <p>The page of a person</p> },
      ],
      { route: '/admin/service-accounts/nobody' },
    );
    expect(await screen.findByText('Service account not found')).toBeTruthy();
    await act(() => router.navigate('/admin/service-accounts/u1'));
    expect(await screen.findByText('The page of a person')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/admin/users/u1');
  });

  it('starts with the tokens, then the sign-ins to services and the servers', async () => {
    useBot();
    renderAccountPage();
    await screen.findByText('Gitea');
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Tokens',
      'Sign-ins to services',
      'Servers',
      'Last 7 days',
      'Groups',
      'Account',
    ]);
  });

  it('shows a new token once and keeps it out of the query cache', async () => {
    let tokens: TokenSummary[] = [];
    let posted: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json(tokens)),
      http.post('/api/users/s1/tokens', async ({ request }) => {
        posted = await request.json();
        tokens = [
          {
            id: 't1',
            name: 'deploy',
            prefix: 'sk_abcd',
            createdAt: '2026-10-30T10:00:00Z',
            lastUsedAt: null,
            revokedAt: null,
            expiresAt: '2027-01-28T10:00:00.000Z',
          },
        ];
        return HttpResponse.json(
          { id: 't1', prefix: 'sk_abcd', token: SECRET, expiresAt: '2027-01-28T10:00:00.000Z' },
          { status: 201 },
        );
      }),
    );
    const { user, queryClient } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Create a token' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'deploy');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    expect(posted).toEqual({ name: 'deploy' });
    await expectSetupOfEveryAgent(user, dialog, SECRET, ADDRESS);

    const cached = JSON.stringify([
      queryClient
        .getQueryCache()
        .getAll()
        .map((q) => q.state.data),
      queryClient
        .getMutationCache()
        .getAll()
        .map((m) => m.state.data),
    ]);
    expect(cached).not.toContain('SECRETSECRET');

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(screen.queryByDisplayValue(SECRET)).toBeNull());
    expect(await screen.findByText('sk_abcd…')).toBeTruthy();
    expect(document.body.textContent).not.toContain('SECRETSECRET');
  });

  it('rotates a token of the account through its id', async () => {
    const live: TokenSummary = {
      id: 't1',
      name: 'ci',
      prefix: 'sk_abcd',
      createdAt: '2026-10-01T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null,
      expiresAt: '2099-01-01T00:00:00Z',
    };
    let posted: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([live])),
      http.post('/api/tokens/t1/rotate', async ({ request }) => {
        posted = await request.json();
        return HttpResponse.json(
          { id: 't2', prefix: 'sk_abcd', token: SECRET, expiresAt: '2027-01-28T10:00:00.000Z' },
          { status: 201 },
        );
      }),
    );
    const { user } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Renew token ci' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('The old token keeps working for, hours');
    await user.clear(field);
    await user.type(field, '2');
    await user.click(within(dialog).getByRole('button', { name: 'Renew' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    expect(posted).toEqual({ graceHours: 2 });
  });

  it.each([
    ['Create a token', 'Create', 'dialog'],
    ['Renew token ci', 'Renew', 'dialog'],
    ['Revoke token ci', 'Revoke', 'alertdialog'],
    ['Turn off', 'Turn off', 'alertdialog'],
  ])('"%s" makes the tokens that expire soon out of date', async (open, confirm, role) => {
    const live: TokenSummary = {
      id: 't1',
      name: 'ci',
      prefix: 'sk_abcd',
      createdAt: '2026-10-01T10:00:00Z',
      lastUsedAt: null,
      revokedAt: null,
      expiresAt: '2099-01-01T00:00:00Z',
    };
    let asked = 0;
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => {
        asked += 1;
        return HttpResponse.json([live]);
      }),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
      http.post('/api/users/s1/tokens', newToken),
      http.post('/api/tokens/t1/rotate', newToken),
      http.delete('/api/tokens/t1', noContent),
      http.post('/api/users/s1/disabled', noContent),
    );
    const { user, queryClient } = renderAccountPage();
    await screen.findByText('sk_abcd…');
    queryClient.setQueryData(queryKeys.expiringTokens, []);
    await user.click(screen.getByRole('button', { name: open }));
    const dialog = await screen.findByRole(role);
    const name = within(dialog).queryByLabelText('Name');
    if (name) await user.type(name, 'deploy');
    await user.click(within(dialog).getByRole('button', { name: confirm }));
    await waitFor(() =>
      expect(queryClient.getQueryState(queryKeys.expiringTokens)?.isInvalidated).toBe(true),
    );
    // And the list on the page is read again.
    await waitFor(() => expect(asked).toBe(2));
  });

  it('turns it off after confirmation', async () => {
    let body: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.post('/api/users/s1/disabled', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Turn off' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Turn off CI Bot?')).toBeTruthy();
    expect(body).toBeUndefined();
    await user.click(within(dialog).getByRole('button', { name: 'Turn off' }));
    await waitFor(() => expect(body).toEqual({ disabled: true }));
    expect(await screen.findByText('The service account is turned off')).toBeTruthy();
  });
});

function useBot() {
  server.use(
    http.get('/api/users', () => HttpResponse.json([bot])),
    http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
    http.get('/api/users/s1/connections', () => HttpResponse.json(botConnections)),
  );
}

describe('ServiceAccountPage connections', () => {
  beforeEach(() => server.use(...pageHandlers()));

  it('lists the account connections in their own section', async () => {
    useBot();
    renderAccountPage();
    const section = await screen.findByRole('region', { name: 'Sign-ins to services' });
    expect(await within(section).findByText('Gitea')).toBeTruthy();
    expect(within(section).getByText('Not connected')).toBeTruthy();
    expect(within(section).getByText('Connected')).toBeTruthy();
  });

  it('"Connect" starts the account connect and sends the browser to the provider', async () => {
    useBot();
    let called = false;
    server.use(
      http.post('/api/users/s1/connections/gitea/start', () => {
        called = true;
        return HttpResponse.json({ url: 'https://idp.example.com/authorize?x=1' });
      }),
    );
    const { user } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Connect Gitea' }));
    await waitFor(() =>
      expect(redirectTo).toHaveBeenCalledWith('https://idp.example.com/authorize?x=1'),
    );
    expect(called).toBe(true);
  });

  it('saves a token for a pat_user server and disconnects after confirmation', async () => {
    useBot();
    let body: unknown;
    let deleted = false;
    server.use(
      http.put('/api/users/s1/connections/tracker/pat', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
      http.delete('/api/users/s1/connections/tracker', () => {
        deleted = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderAccountPage();
    await user.type(await screen.findByLabelText('Token for Tracker'), 'bot-pat');
    await user.click(screen.getByRole('button', { name: 'Save token for Tracker' }));
    await waitFor(() => expect(body).toEqual({ token: 'bot-pat' }));
    await user.click(screen.getByRole('button', { name: 'Disconnect Tracker' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    await waitFor(() => expect(deleted).toBe(true));
  });

  it('shows the hidden characters of a service in its buttons, questions and toasts', async () => {
    useBot();
    const name = 'Tra\u202Ecker';
    server.use(
      http.get('/api/users/s1/connections', () =>
        HttpResponse.json([
          { server: 'gitea', name, authKind: 'oauth_user', status: 'missing' },
          { server: 'github', name, authKind: 'oauth_user', status: 'expired' },
          { server: 'tracker', name, authKind: 'pat_user', status: 'ready' },
        ]),
      ),
      http.put('/api/users/s1/connections/tracker/pat', noContent),
      http.delete('/api/users/s1/connections/tracker', noContent),
    );
    signIn('admin', 'u1', ADDRESS);
    const { user } = renderWithApp(
      <AuthProvider>
        <ServiceAccountPage />
      </AuthProvider>,
      {
        route: '/admin/service-accounts/s1?connected=gitea',
        path: '/admin/service-accounts/:id',
      },
    );
    expect(await screen.findByText('TraU+202Ecker connected')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Connect TraU+202Ecker' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Reconnect TraU+202Ecker' })).toBeTruthy();
    await user.type(screen.getByLabelText('Token for TraU+202Ecker'), 'bot-pat');
    await user.click(screen.getByRole('button', { name: 'Save token for TraU+202Ecker' }));
    expect(await screen.findByText('Token for TraU+202Ecker saved')).toBeTruthy();
    const leave = screen.getAllByRole('button', { name: 'Disconnect TraU+202Ecker' });
    await user.click(leave.at(-1)!);
    const dialog = await screen.findByRole('alertdialog', { name: /TraU\+202Ecker/ });
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    expect(await screen.findByText('TraU+202Ecker disconnected')).toBeTruthy();
  });

  it('Disconnect ends with the answer, and the focus stays in the row', async () => {
    useBot();
    let send!: (rows: ConnectionSummary[]) => void;
    const refreshed = new Promise<ConnectionSummary[]>((resolve) => (send = resolve));
    const tracker = { server: 'tracker', name: 'Tracker', authKind: 'pat_user' } as const;
    server.use(
      http.delete('/api/users/s1/connections/tracker', () => {
        server.use(
          http.get('/api/users/s1/connections', async () => HttpResponse.json(await refreshed)),
        );
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Disconnect Tracker' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    expect(await screen.findByText('Tracker disconnected')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    const button = screen.getByRole('button', { name: 'Disconnect Tracker' });
    await waitFor(() => expect(document.activeElement).toBe(button));
    send([{ ...tracker, status: 'missing' }]);
    await waitFor(() => expect(button.isConnected).toBe(false));
    const row = screen.getByRole('row', { name: /Tracker/ });
    expect(within(row).getByText('Not connected')).toBeTruthy();
    expect(row.contains(document.activeElement)).toBe(true);
  });

  it('Cancel gives the focus to Disconnect, also when the click did not', async () => {
    useBot();
    const { user } = renderAccountPage();
    const button = await screen.findByRole('button', { name: 'Disconnect Tracker' });
    // Safari does not focus a button on a click; `user.click` would.
    fireEvent.click(button);
    const dialog = await screen.findByRole('alertdialog');
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button));
  });

  it('a refresh faster than the closing of the question leaves the focus in the row', async () => {
    useBot();
    server.use(
      http.delete('/api/users/s1/connections/tracker', () => {
        server.use(
          http.get('/api/users/s1/connections', () =>
            HttpResponse.json([{ ...botConnections[1], status: 'missing' }]),
          ),
        );
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderAccountPage();
    const button = await screen.findByRole('button', { name: 'Disconnect Tracker' });
    await user.click(button);
    const dialog = await screen.findByRole('alertdialog');
    // The closing animation lasts until the test ends it.
    let finish!: () => void;
    const finished = new Promise<void>((resolve) => (finish = resolve));
    Object.defineProperty(dialog, 'getAnimations', { value: () => [{ finished }] });
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    await waitFor(() => expect(button.isConnected).toBe(false));
    finish();
    await waitFor(() => expect(dialog.isConnected).toBe(false));
    const row = screen.getByRole('row', { name: /Tracker/ });
    await waitFor(() => expect(row.contains(document.activeElement)).toBe(true));
  });

  it('a saved token leaves its field, a refused one stays there and in nothing else', async () => {
    useBot();
    const PAT = '/api/users/s1/connections/tracker/pat';
    server.use(http.put(PAT, () => errorResponse(500, 'internal')));
    const { user, queryClient } = renderAccountPage();
    const field = await screen.findByLabelText('Token for Tracker');
    const hint = document.getElementById(field.getAttribute('aria-describedby') ?? '');
    expect(hint?.textContent).toBe('It is not shown again after saving.');
    await user.type(field, 'bot-pat{Enter}');
    expect(await screen.findByRole('alert')).toBeTruthy();
    const mutations = () => queryClient.getMutationCache().getAll();
    await waitFor(() =>
      expect(JSON.stringify(mutations().map((m) => m.state))).not.toContain('bot-pat'),
    );
    expect(screen.getByRole('alert')).toBeTruthy();
    expect(field).toHaveProperty('value', 'bot-pat');
    server.use(http.put(PAT, () => new HttpResponse(null, { status: 204 })));
    await user.click(screen.getByRole('button', { name: 'Save token for Tracker' }));
    expect(await screen.findByText('Token for Tracker saved')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(field).toHaveProperty('value', '');
  });

  it('a refused Disconnect shows the state the server has now, and keeps the refusal', async () => {
    useBot();
    server.use(
      http.delete('/api/users/s1/connections/tracker', () => {
        server.use(
          http.get('/api/users/s1/connections', () =>
            HttpResponse.json([{ ...botConnections[1], status: 'missing' }]),
          ),
        );
        return errorResponse(500, 'internal');
      }),
    );
    const { user } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Disconnect Tracker' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    // Behind the question, so hidden from the accessibility tree.
    const row = screen.getByRole('row', { name: /Tracker/, hidden: true });
    expect(await within(row).findByText('Not connected')).toBeTruthy();
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(row.contains(document.activeElement)).toBe(true));
  });

  it('a refused token stays in its field when the list cannot be refreshed either', async () => {
    useBot();
    const { user } = renderAccountPage();
    const field = await screen.findByLabelText('Token for Tracker');
    let asked = false;
    server.use(
      http.put('/api/users/s1/connections/tracker/pat', () => errorResponse(500, 'internal')),
      http.get('/api/users/s1/connections', () => {
        asked = true;
        return errorResponse(500, 'internal');
      }),
    );
    await user.type(field, 'bot-pat{Enter}');
    // The refusal, and the list that may be out of date.
    await waitFor(() => expect(screen.getAllByRole('alert')).toHaveLength(2));
    expect(asked).toBe(true);
    expect(field.isConnected).toBe(true);
    expect(field).toHaveProperty('value', 'bot-pat');
  });

  it('?connected= after the callback shows a toast and cleans the query string', async () => {
    useBot();
    const { router } = renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/s1?connected=gitea',
      path: '/admin/service-accounts/:id',
    });
    expect(await screen.findByText('Gitea connected')).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe(''));
  });

  it('?error= after the callback shows the error text', async () => {
    useBot();
    const { router } = renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/s1?error=exchange_failed',
      path: '/admin/service-accounts/:id',
    });
    expect(await screen.findByText(/^The provider refused the connection\./)).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe(''));
  });

  it('has no connections section for a disabled account', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...bot, disabled: true }])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
    );
    renderAccountPage();
    expect(await screen.findByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Sign-ins to services' })).toBeNull();
  });
});

/** A promise and the function that settles it. */
function deferred() {
  let settle: (() => void) | undefined;
  const promise = new Promise<void>((r) => {
    settle = r;
  });
  return { promise, resolve: () => settle?.() };
}

/** The element `input` names in `aria-describedby` that says `text`. */
function describedBy(input: HTMLElement, text: string) {
  const ids = (input.getAttribute('aria-describedby') ?? '').split(' ').filter(Boolean);
  return ids.map((id) => document.getElementById(id)?.textContent ?? '').find((t) => t === text);
}

const groupRefusal = () =>
  HttpResponse.json(
    { error: { code: 'invalid_input', message: 'a group name has at most 200 characters' } },
    { status: 422 },
  );

describe('service account forms and pages', () => {
  beforeEach(() => server.use(...pageHandlers(), ...listHandlers()));

  it('opens the new account page without a "not found" while the list reloads', async () => {
    let created = false;
    const { promise: held, resolve: release } = deferred();
    server.use(
      http.get('/api/users', async () => {
        if (!created) return HttpResponse.json([person]);
        await held;
        return HttpResponse.json([person, bot]);
      }),
      http.post('/api/users/service-accounts', () => {
        created = true;
        return HttpResponse.json(bot, { status: 201 });
      }),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
    );
    const { user, router } = renderWithApp(
      [
        { path: '/admin/service-accounts', element: <ServiceAccountsPage /> },
        { path: '/admin/service-accounts/:id', element: <ServiceAccountPage /> },
      ],
      { route: '/admin/service-accounts' },
    );
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'CI Bot');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/service-accounts/s1'));
    expect(await screen.findByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
    expect(screen.queryByText('Service account not found')).toBeNull();
    release();
  });

  it('shows a refused group under the Groups field of the dialog', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([person])),
      http.post('/api/users/service-accounts', groupRefusal),
    );
    const { user } = renderWithApp(<ServiceAccountsPage />, { route: '/admin/service-accounts' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'CI Bot');
    const groups = within(dialog).getByRole('combobox', { name: 'Groups' });
    await user.type(groups, 'x');
    await user.click(create(dialog));
    await waitFor(() => expect(groups.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(groups, 'a group name has at most 200 characters')).toBeTruthy();
    expect(within(dialog).queryByRole('alert')).toBeNull();
    // Another set of groups has not been refused.
    await user.type(groups, 'y');
    expect(groups.getAttribute('aria-invalid')).toBeNull();
  });

  it('shows a refused name under the Name field of the dialog', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([person])),
      http.post('/api/users/service-accounts', () =>
        HttpResponse.json(
          {
            error: {
              code: 'invalid_input',
              message: 'service account name must contain a letter or digit',
            },
          },
          { status: 422 },
        ),
      ),
    );
    const { user } = renderWithApp(<ServiceAccountsPage />, { route: '/admin/service-accounts' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), '!!!');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    const name = within(dialog).getByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(name, 'service account name must contain a letter or digit')).toBeTruthy();
    // It is not about the groups: a change there does not answer it.
    await user.type(within(dialog).getByRole('combobox', { name: 'Groups' }), 'qa');
    expect(name.getAttribute('aria-invalid')).toBe('true');
  });

  it('shows a connect error that comes back for a disabled account', async () => {
    let asked = false;
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...bot, disabled: true }])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => {
        asked = true;
        return HttpResponse.json([]);
      }),
    );
    const { router } = renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/s1?error=unauthenticated',
      path: '/admin/service-accounts/:id',
    });
    expect(
      await screen.findByText(
        'The connection was not saved: the service account was turned off while it was being connected.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/Your session ended/)).toBeNull();
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(screen.queryByRole('region', { name: 'Sign-ins to services' })).toBeNull();
    expect(asked).toBe(false);
  });

  it('clears ?connected= for a disabled account, whose list is not read', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...bot, disabled: true }])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
    );
    const { router } = renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/s1?connected=gitea',
      path: '/admin/service-accounts/:id',
    });
    expect(await screen.findByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
    await waitFor(() => expect(router.state.location.search).toBe(''));
  });

  it('says on the account page that the account, not the session, refused the connection', async () => {
    useBot();
    renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/s1?error=not_found',
      path: '/admin/service-accounts/:id',
    });
    expect(
      await screen.findByText(
        'The server is not available to this service account, or the account was turned off.',
      ),
    ).toBeTruthy();
  });
});

/** Records what is saved. */
function recordGroups(respond: () => Response = noContent) {
  const sent: unknown[] = [];
  server.use(
    http.put('/api/users/s1/groups', async ({ request }) => {
      sent.push(await request.json());
      return respond();
    }),
  );
  return sent;
}

async function openGroups() {
  const view = renderAccountPage();
  await view.user.click(await screen.findByRole('button', { name: 'Change' }));
  const dialog = await screen.findByRole('dialog');
  return { ...view, dialog, field: within(dialog).getByRole('combobox', { name: 'Groups' }) };
}

/** An open list of groups hides the rest from the accessibility tree; a click still lands. */
const create = (dialog: HTMLElement) =>
  within(dialog).getByRole('button', { name: 'Create', hidden: true });
const save = (dialog: HTMLElement) =>
  within(dialog).getByRole('button', { name: 'Save', hidden: true });

describe('the groups of an account', () => {
  beforeEach(() => {
    server.use(...pageHandlers());
    useBot();
  });

  it('saves the picked groups together with a name that was typed but not added', async () => {
    const sent = recordGroups();
    const { user, dialog, field } = await openGroups();
    expect(within(dialog).getByText('Groups of CI Bot')).toBeTruthy();
    await user.type(field, 'dev{Enter}');
    await user.type(field, ' qa ');
    await user.click(save(dialog));
    expect(await screen.findByText('Groups saved')).toBeTruthy();
    expect(sent).toEqual([{ groups: ['ops', 'dev', 'qa'] }]);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const button = screen.getByRole('button', { name: 'Change' });
    await waitFor(() => expect(document.activeElement).toBe(button));
  });

  it('saves a name that is still being typed', async () => {
    const sent = recordGroups();
    const { user, dialog, field } = await openGroups();
    await user.type(field, 'qa');
    fireEvent.submit(dialog.querySelector('form')!);
    await waitFor(() => expect(sent).toEqual([{ groups: ['ops', 'qa'] }]));
  });

  it('removes a group', async () => {
    const sent = recordGroups();
    const { user, dialog } = await openGroups();
    await user.click(within(dialog).getByRole('button', { name: 'Remove group ops' }));
    await user.click(save(dialog));
    await waitFor(() => expect(sent).toEqual([{ groups: [] }]));
  });

  it.each(['local:ops{Enter}', ' local:ops', 'Local:ops{Enter}', ' LOCAL:ops'])(
    'refuses a group of the gateway: "%s"',
    async (text) => {
      const sent = recordGroups();
      const { user, dialog, field } = await openGroups();
      await user.type(field, text);
      await user.click(save(dialog));
      await waitFor(() => expect(field.getAttribute('aria-invalid')).toBe('true'));
      expect(describedBy(field, 'Its members are changed on the Groups page')).toBeTruthy();
      expect(sent).toEqual([]);
      expect(dialog.isConnected).toBe(true);
    },
  );

  it('does not suggest the groups of the gateway', async () => {
    const { user, field } = await openGroups();
    await user.click(field);
    expect(await screen.findByRole('option', { name: 'dev' })).toBeTruthy();
    expect(screen.queryByRole('option', { name: 'local:ops' })).toBeNull();
  });

  it('shows a group the server refused under the field', async () => {
    recordGroups(groupRefusal);
    const { user, dialog, field } = await openGroups();
    await user.type(field, 'x');
    await user.click(save(dialog));
    await waitFor(() => expect(field.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(field, 'a group name has at most 200 characters')).toBeTruthy();
    expect(within(dialog).queryByRole('alert')).toBeNull();
    // Another set of groups has not been refused.
    await user.type(field, 'y');
    expect(field.getAttribute('aria-invalid')).toBeNull();
  });

  it('shows another failure in the dialog, and forgets it with the text', async () => {
    recordGroups(() => errorResponse(500, 'internal'));
    const { user, dialog, field } = await openGroups();
    await user.type(field, 'qa{Enter}');
    await user.click(save(dialog));
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Change' }));
    const again = await screen.findByRole('dialog');
    expect(within(again).queryByRole('alert')).toBeNull();
    expect(within(again).queryByRole('button', { name: 'Remove group qa' })).toBeNull();
  });
});

describe('ServiceAccountPage of an account that changes', () => {
  beforeEach(() => {
    server.use(...pageHandlers());
    useBot();
  });

  it('a token shown once does not follow to the next account', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot, { ...bot, id: 's2', name: 'Other' }])),
      http.get('/api/users/s2/:part', () => HttpResponse.json([])),
      http.post('/api/users/s1/tokens', newToken),
    );
    const { user, router } = renderAccountPage();
    await user.click(await screen.findByRole('button', { name: 'Create a token' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'deploy');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    await act(() => router.navigate('/admin/service-accounts/s2'));
    expect(await screen.findByRole('heading', { level: 1, name: 'Other' })).toBeTruthy();
    expect(screen.queryByDisplayValue(SECRET)).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('turned off elsewhere: the refused list of sign-ins brings the state, not an error', async () => {
    const { promise: held, resolve: release } = deferred();
    const { queryClient } = renderAccountPage();
    await screen.findByText('Gitea');
    server.use(
      http.get('/api/users', () =>
        held.then(() => HttpResponse.json([{ ...bot, disabled: true }])),
      ),
      http.get('/api/users/s1/connections', () => errorResponse(404, 'not_found')),
    );
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.userConnections('s1') }));
    const section = screen.getByRole('region', { name: 'Sign-ins to services' });
    await waitFor(() => expect(within(section).queryByText('Gitea')).toBeNull());
    expect(within(section).getByText('Loading…')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    release();
    expect(await screen.findByText('Turned off')).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Sign-ins to services' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows the refused list of an account that is on', async () => {
    server.use(http.get('/api/users/s1/connections', () => errorResponse(404, 'not_found')));
    renderAccountPage();
    const section = await screen.findByRole('region', { name: 'Sign-ins to services' });
    expect((await within(section).findByRole('alert')).textContent).toContain(
      'The sign-ins to services could not be loaded',
    );
    expect(screen.getByRole('heading', { level: 1, name: 'CI Bot' })).toBeTruthy();
  });

  it('says why it does not work, and turns it on', async () => {
    let on = false;
    const sent: unknown[] = [];
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...bot, disabled: !on }])),
      http.post('/api/users/s1/disabled', async ({ request }) => {
        sent.push(await request.json());
        on = true;
        return noContent();
      }),
    );
    const { user } = renderAccountPage();
    expect(
      await screen.findByText(
        'Its tokens were revoked and its sign-ins to services were deleted. Once it is turned on, create a new token and connect the services again.',
      ),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Create a token' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Turn on' }));
    expect(await screen.findByText('The service account is turned on')).toBeTruthy();
    expect(sent).toEqual([{ disabled: false }]);
    expect(await screen.findByRole('button', { name: 'Create a token' })).toBeTruthy();
  });
});
