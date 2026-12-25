import type { ConnectionSummary, TokenSummary, UserSummary } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { redirectTo } from '@/lib/navigate.ts';
import { strings } from '@/strings.ts';
import { server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { parseGroups } from './groups.ts';
import { ServiceAccountPage } from './ServiceAccountPage.tsx';
import { UsersPage } from './UsersPage.tsx';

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

const agent: UserSummary = {
  ...bot,
  id: 's2',
  name: 'agent-7',
  sub: 'svc-agent-7',
  ecosystemManaged: true,
  ecosystemGroups: ['ar:ops'],
};

vi.mock('@/lib/navigate.ts', () => ({ redirectTo: vi.fn() }));

const SECRET = 'sk_abcdSECRETSECRET';

const botConnections: ConnectionSummary[] = [
  { server: 'gitea', name: 'Gitea', authKind: 'oauth_user', status: 'missing' },
  { server: 'tracker', name: 'Tracker', authKind: 'pat_user', status: 'ready' },
];

function renderAccountPage() {
  return renderWithApp(<ServiceAccountPage />, {
    route: '/admin/service-accounts/s1',
    path: '/admin/service-accounts/:id',
  });
}

describe('parseGroups', () => {
  it('splits on commas, trims and drops empty entries', () => {
    expect(parseGroups(' ops, deploy ,, ')).toEqual(['ops', 'deploy']);
    expect(parseGroups('')).toEqual([]);
  });
});

describe('UsersPage with service accounts', () => {
  it('lists people and service accounts apart, by kind', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([person, bot])));
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const section = await screen.findByRole('region', { name: 'Service accounts' });
    const people = screen.getAllByRole('table')[0]!;
    expect(within(people).getByText('Boris')).toBeTruthy();
    expect(within(people).queryByText('CI Bot')).toBeNull();
    expect(within(section).queryByText('Boris')).toBeNull();
    const row = within(section).getByText('CI Bot').closest('tr')!;
    expect(within(row).getByText('svc-ci-bot')).toBeTruthy();
    expect(within(row).getByText('ops')).toBeTruthy();
    expect(within(row).getByText('Active')).toBeTruthy();
    expect(within(row).getByRole('link', { name: 'CI Bot' }).getAttribute('href')).toBe(
      '/admin/service-accounts/s1',
    );
  });

  it('shows an empty section when there are no service accounts', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([person])));
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const section = await screen.findByRole('region', { name: 'Service accounts' });
    expect(within(section).getByText('No service accounts yet')).toBeTruthy();
    expect(within(section).queryByRole('table')).toBeNull();
  });

  it('creates one with its groups and opens its page', async () => {
    let body: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([person])),
      http.post('/api/users/service-accounts', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(bot, { status: 201 });
      }),
    );
    const { user, router } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(within(dialog).getByText('Enter a name')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Name'), '  CI Bot ');
    await user.type(within(dialog).getByLabelText('Groups'), 'ops, ');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(body).toEqual({ name: 'CI Bot', groups: ['ops'] }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/admin/service-accounts/s1'));
  });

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
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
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
  beforeEach(() => {
    server.use(http.get('/api/users/s1/connections', () => HttpResponse.json([])));
  });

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
    expect(screen.getByLabelText('Groups')).toHaveProperty('value', 'ops');
    expect(await screen.findByText('sk_abcd…')).toBeTruthy();
  });

  it('says not found for a person or an unknown id', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([person])));
    renderWithApp(<ServiceAccountPage />, {
      route: '/admin/service-accounts/u1',
      path: '/admin/service-accounts/:id',
    });
    expect(await screen.findByText('Service account not found')).toBeTruthy();
  });

  it('saves the groups typed as one line', async () => {
    let body: unknown;
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.put('/api/users/s1/groups', async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderAccountPage();
    const input = await screen.findByLabelText('Groups');
    await user.clear(input);
    await user.type(input, 'dev, qa,');
    await user.click(screen.getByRole('button', { name: 'Save groups' }));
    await waitFor(() => expect(body).toEqual({ groups: ['dev', 'qa'] }));
    expect(await screen.findByText('Groups saved')).toBeTruthy();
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
    await user.click(await screen.findByRole('button', { name: 'Create token' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'deploy');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    expect(posted).toEqual({ name: 'deploy' });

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
    await user.click(await screen.findByRole('button', { name: 'Rotate token ci' }));
    const dialog = await screen.findByRole('dialog');
    const field = within(dialog).getByLabelText('Old token keeps working for (hours)');
    await user.clear(field);
    await user.type(field, '2');
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }));
    expect(await within(dialog).findByLabelText('Token')).toHaveProperty('value', SECRET);
    expect(posted).toEqual({ graceHours: 2 });
  });

  it('disables it after confirmation', async () => {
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
    await user.click(await screen.findByRole('button', { name: 'Disable' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Disable service account "CI Bot"?')).toBeTruthy();
    expect(body).toBeUndefined();
    await user.click(within(dialog).getByRole('button', { name: 'Disable' }));
    await waitFor(() => expect(body).toEqual({ disabled: true }));
    expect(await screen.findByText('Service account disabled')).toBeTruthy();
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
  it('lists the account connections in their own section', async () => {
    useBot();
    renderAccountPage();
    const section = await screen.findByRole('region', { name: 'Connections' });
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
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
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
        { path: '/admin/users', element: <UsersPage /> },
        { path: '/admin/service-accounts/:id', element: <ServiceAccountPage /> },
      ],
      { route: '/admin/users' },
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
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'CI Bot');
    await user.type(within(dialog).getByLabelText('Groups'), 'x'.repeat(201));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    const groups = within(dialog).getByLabelText('Groups');
    await waitFor(() => expect(groups.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(groups, 'a group name has at most 200 characters')).toBeTruthy();
    expect(within(dialog).queryByRole('alert')).toBeNull();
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
    const { user } = renderWithApp(<UsersPage />, { route: '/admin/users' });
    await user.click(await screen.findByRole('button', { name: 'New service account' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), '!!!');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    const name = within(dialog).getByLabelText('Name');
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(name, 'service account name must contain a letter or digit')).toBeTruthy();
  });

  it('shows a refused group under the Groups field of the account page', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
      http.put('/api/users/s1/groups', groupRefusal),
    );
    const { user } = renderAccountPage();
    const input = await screen.findByLabelText('Groups');
    await user.type(input, ', ' + 'x'.repeat(201));
    await user.click(screen.getByRole('button', { name: 'Save groups' }));
    await waitFor(() => expect(input.getAttribute('aria-invalid')).toBe('true'));
    expect(describedBy(input, 'a group name has at most 200 characters')).toBeTruthy();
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
        'The connection was not saved: the service account was disabled while it was being connected.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/Your session expired/)).toBeNull();
    await waitFor(() => expect(router.state.location.search).toBe(''));
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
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
        'The server is not available to this service account, or the account was disabled.',
      ),
    ).toBeTruthy();
  });
});

describe('Accounts managed by the agents registry', () => {
  it('marks them in the list of service accounts', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([bot, agent])));
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const section = await screen.findByRole('region', { name: 'Service accounts' });
    const managed = within(section).getByText('agent-7').closest('tr')!;
    expect(within(managed).getByText(strings.serviceAccounts.ecosystemManagedBadge)).toBeTruthy();
    const manual = within(section).getByText('CI Bot').closest('tr')!;
    expect(within(manual).queryByText(strings.serviceAccounts.ecosystemManagedBadge)).toBeNull();
  });

  it('shows their ar: groups read-only next to the editable own groups', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...agent, id: 's1' }])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
    );
    const { user } = renderAccountPage();
    expect(await screen.findByText(strings.serviceAccounts.ecosystemManagedBadge)).toBeTruthy();
    const term = screen.getByText(strings.serviceAccounts.ecosystemGroupsLabel);
    expect(term.nextElementSibling?.textContent).toBe('ar:ops');
    const own = screen.getByLabelText<HTMLInputElement>('Groups');
    expect(own.value).toBe('ops');
    await user.type(own, ', deploy');
    expect(own.value).toBe('ops, deploy');
  });

  it('shows nothing of the registry for an account made by hand', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([bot])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
    );
    renderAccountPage();
    expect(await screen.findByRole('heading', { name: 'CI Bot' })).toBeTruthy();
    expect(screen.queryByText(strings.serviceAccounts.ecosystemManagedBadge)).toBeNull();
    expect(screen.queryByText(strings.serviceAccounts.ecosystemGroupsLabel)).toBeNull();
  });
});

describe("the agent's state from the agents registry", () => {
  const suspended: UserSummary = { ...agent, ecosystemState: 'suspended' };
  const retired: UserSummary = { ...agent, id: 's3', name: 'agent-8', ecosystemState: 'retired' };
  const active: UserSummary = { ...agent, id: 's4', name: 'agent-9', ecosystemState: 'active' };
  const { ecosystemSuspendedBadge, ecosystemRetiredBadge } = strings.ecosystem;

  it('marks suspended and retired agents in the list', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([suspended, retired, active])));
    renderWithApp(<UsersPage />, { route: '/admin/users' });
    const row = (await screen.findByText('agent-7')).closest('tr')!;
    expect(within(row).getByText(ecosystemSuspendedBadge)).toBeTruthy();
    const gone = screen.getByText('agent-8').closest('tr')!;
    expect(within(gone).getByText(ecosystemRetiredBadge)).toBeTruthy();
    const fine = screen.getByText('agent-9').closest('tr')!;
    expect(within(fine).queryByText(ecosystemSuspendedBadge)).toBeNull();
    expect(within(fine).queryByText(ecosystemRetiredBadge)).toBeNull();
  });

  it("marks a suspended agent on the account's page", async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([{ ...suspended, id: 's1' }])),
      http.get('/api/users/s1/tokens', () => HttpResponse.json([])),
      http.get('/api/users/s1/connections', () => HttpResponse.json([])),
      http.get('/api/groups/known', () => HttpResponse.json([])),
    );
    renderAccountPage();
    expect(await screen.findByText(ecosystemSuspendedBadge)).toBeTruthy();
  });
});
