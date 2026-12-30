import type { UserSummary } from '@mcp/contracts';
import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServerForm } from './ServerForm.tsx';

const noop = () => {};

const sharedView = () =>
  serverView({
    auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
    secretSet: true,
  });
const oauthView = () =>
  serverView({
    auth: {
      kind: 'oauth_user',
      header: 'Authorization',
      template: 'Bearer {secret}',
      oauth: {
        authorizeUrl: 'https://idp.example/authorize',
        tokenUrl: 'https://idp.example/token',
        clientId: 'cid',
        scopes: ['read'],
      },
    },
    secretSet: true,
  });

describe('ServerForm', () => {
  it('auth kind decides the fields: oauth vs shared/pat vs none', async () => {
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    expect(screen.queryByLabelText('Header')).toBeNull();

    await user.click(screen.getByRole('radio', { name: 'Shared secret' }));
    expect(screen.getByLabelText('Header')).toBeTruthy();
    expect(screen.getByLabelText('Value template')).toBeTruthy();
    expect(screen.getByLabelText('Secret value')).toBeTruthy();
    expect(screen.queryByLabelText('Authorize URL')).toBeNull();

    await user.click(screen.getByRole('radio', { name: 'User token (PAT)' }));
    expect(screen.getByLabelText('Header')).toBeTruthy();
    expect(screen.queryByLabelText('Secret value')).toBeNull();
    expect(screen.queryByLabelText('Client secret')).toBeNull();

    await user.click(screen.getByRole('radio', { name: 'User OAuth' }));
    for (const label of ['Authorize URL', 'Token URL', 'Client ID', 'Client secret', 'Scopes']) {
      expect(screen.getByLabelText(label)).toBeTruthy();
    }
    expect(screen.getByLabelText('Header')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Add parameter' })).toBeTruthy();
  });

  it('an OAuth server shows the callback URL to register, ready to copy', async () => {
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.click(screen.getByRole('radio', { name: 'User token (PAT)' }));
    expect(screen.queryByLabelText('Callback URL')).toBeNull();

    await user.click(screen.getByRole('radio', { name: 'User OAuth' }));
    const url = `${window.location.origin}/api/connections/callback`;
    const field = screen.getByLabelText<HTMLInputElement>('Callback URL');
    expect(field.value).toBe(url);
    expect(field.readOnly).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Copy: Callback URL' }));
    expect(await navigator.clipboard.readText()).toBe(url);
  });

  it('with secretSet the secret shows "set" and an empty input', () => {
    renderWithApp(
      <ServerForm
        server={serverView({
          auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
          secretSet: true,
        })}
        onSaved={noop}
      />,
    );
    expect(screen.getByText('set')).toBeTruthy();
    expect(screen.getByLabelText('Secret value')).toHaveProperty('value', '');
  });

  it('warns that changing the auth kind clears the stored secret', async () => {
    const { user } = renderWithApp(
      <ServerForm
        server={serverView({
          auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
          secretSet: true,
        })}
        onSaved={noop}
      />,
    );
    expect(screen.queryByText(/resets the stored secret/)).toBeNull();
    await user.click(screen.getByRole('radio', { name: 'No authorization' }));
    expect(screen.getByText(/resets the stored secret/)).toBeTruthy();
  });

  it('warns before saving that changing the URL of a shared-secret server clears the secret', async () => {
    const { user } = renderWithApp(<ServerForm server={sharedView()} onSaved={noop} />);
    expect(screen.queryByText(/clears the stored secret/)).toBeNull();
    const url = screen.getByLabelText('URL');
    await user.clear(url);
    await user.type(url, 'https://new.example/mcp');
    expect(screen.getByText(/Changing the URL clears the stored secret/)).toBeTruthy();
    // typing the secret again in the same save keeps it: no warning then
    await user.type(screen.getByLabelText('Secret value'), 'again');
    expect(screen.queryByText(/clears the stored secret/)).toBeNull();
  });

  it('warns for the token URL, revoke URL or client ID of an OAuth server, not for other fields', async () => {
    const { user } = renderWithApp(<ServerForm server={oauthView()} onSaved={noop} />);
    await user.type(screen.getByLabelText('Name'), ' 2');
    await user.type(screen.getByLabelText('Authorize URL'), '2');
    await user.type(screen.getByLabelText('URL'), '2');
    expect(screen.queryByText(/clears the stored client secret/)).toBeNull();
    await user.type(screen.getByLabelText('Client ID'), '2');
    expect(screen.getByText(/clears the stored client secret/)).toBeTruthy();
  });

  it('after saving a change that cleared the secret it says the secret must be entered again', async () => {
    let saved = false;
    server.use(
      http.put('/api/servers/gitea', () => {
        saved = true;
        return HttpResponse.json(
          serverView({ ...sharedView(), url: 'https://new.example/mcp', secretSet: false }),
        );
      }),
    );
    const { user } = renderWithApp(<ServerForm server={sharedView()} onSaved={noop} />);
    const url = screen.getByLabelText('URL');
    await user.clear(url);
    await user.type(url, 'https://new.example/mcp');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(saved).toBe(true));
    expect(await screen.findByText(/The stored secret was cleared/)).toBeTruthy();
  });

  it('after an auth-kind change the "address changed" notice is not shown', async () => {
    server.use(
      http.put('/api/servers/gitea', () =>
        HttpResponse.json(serverView({ ...oauthView(), secretSet: false })),
      ),
    );
    const { user } = renderWithApp(<ServerForm server={sharedView()} onSaved={noop} />);
    await user.click(screen.getByRole('radio', { name: 'User OAuth' }));
    await user.type(screen.getByLabelText('Authorize URL'), 'https://idp.example/authorize');
    await user.type(screen.getByLabelText('Token URL'), 'https://idp.example/token');
    await user.type(screen.getByLabelText('Client ID'), 'cid');
    await user.type(screen.getByLabelText('Scopes'), 'read');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Server saved');
    expect(screen.queryByText(/The stored secret was cleared/)).toBeNull();
  });

  it('a secret entered with the address change is saved and no re-entry notice shows', async () => {
    server.use(
      http.put('/api/servers/gitea', () =>
        HttpResponse.json(serverView({ ...sharedView(), secretSet: false })),
      ),
      http.put('/api/servers/gitea/secret', () => new HttpResponse(null, { status: 204 })),
    );
    const { user } = renderWithApp(<ServerForm server={sharedView()} onSaved={noop} />);
    const url = screen.getByLabelText('URL');
    await user.clear(url);
    await user.type(url, 'https://new.example/mcp');
    await user.type(screen.getByLabelText('Secret value'), 'again');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Server saved');
    expect(screen.queryByText(/The stored secret was cleared/)).toBeNull();
  });

  it('client-side schema errors appear under the field', async () => {
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('URL'), 'not-a-url');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const field = screen.getByLabelText('URL');
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(
      document.getElementById(field.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
        ?.textContent,
    ).toBeTruthy();
  });

  it('creates an oauth server with scopes and extra params, secret in the body', async () => {
    let body: unknown;
    server.use(
      http.post('/api/servers', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(serverView({ slug: 'yt' }), { status: 201 });
      }),
    );
    let saved = '';
    const { user } = renderWithApp(<ServerForm onSaved={(s) => (saved = s.slug)} />);
    await user.type(screen.getByLabelText('Slug'), 'yt');
    await user.type(screen.getByLabelText('Name'), 'YouTrack');
    await user.type(screen.getByLabelText('URL'), 'https://yt.example.com/mcp');
    await user.click(screen.getByRole('radio', { name: 'User OAuth' }));
    await user.type(screen.getByLabelText('Authorize URL'), 'https://hub.example.com/authorize');
    await user.type(screen.getByLabelText('Token URL'), 'https://hub.example.com/token');
    expect(screen.queryByText(/^No client secret/)).toBeNull();
    await user.type(screen.getByLabelText('Client ID'), 'cid');
    expect(screen.getByText(/^No client secret/)).toBeTruthy();
    await user.type(screen.getByLabelText('Client secret'), 'csecret');
    expect(screen.queryByText(/^No client secret/)).toBeNull();
    await user.type(screen.getByLabelText('Scopes'), 'YouTrack Hub');
    await user.click(screen.getByRole('button', { name: 'Add parameter' }));
    await user.type(screen.getByLabelText('Parameter key 1'), 'access_type');
    await user.type(screen.getByLabelText('Parameter value 1'), 'offline');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(saved).toBe('yt'));
    expect(body).toMatchObject({
      slug: 'yt',
      secret: 'csecret',
      auth: {
        kind: 'oauth_user',
        header: 'Authorization',
        template: 'Bearer {secret}',
        oauth: {
          clientId: 'cid',
          scopes: ['YouTrack', 'Hub'],
          extraAuthorizeParams: { access_type: 'offline' },
        },
      },
    });
  });

  it('a failing /secret after a successful PUT invalidates the server and its tools', async () => {
    server.use(
      http.put('/api/servers/gitea', () => HttpResponse.json(serverView())),
      http.put('/api/servers/gitea/secret', () => errorResponse(500, 'boom')),
    );
    const { user, queryClient } = renderWithApp(
      <ServerForm
        server={serverView({
          auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
        })}
        onSaved={noop}
      />,
    );
    queryClient.setQueryData(['servers', 'gitea'], serverView());
    queryClient.setQueryData(['servers', 'gitea', 'tools'], []);
    await user.type(screen.getByLabelText('Secret value'), 'new');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByRole('alert');
    expect(queryClient.getQueryState(['servers', 'gitea'])?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(['servers', 'gitea', 'tools'])?.isInvalidated).toBe(true);
  });

  it('a server changed by another admin meanwhile (409 server_conflict) asks to reload', async () => {
    server.use(
      http.put('/api/servers/gitea', () =>
        errorResponse(409, 'server_conflict', 'server "gitea" was changed meanwhile'),
      ),
    );
    const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('This server was changed by someone else');
  });

  it('the server rejection of a reserved header name is shown under the header field', async () => {
    server.use(
      http.put('/api/servers/gitea', () =>
        errorResponse(422, 'invalid_auth', 'header name X-Forwarded-For is reserved'),
      ),
    );
    const { user } = renderWithApp(
      <ServerForm
        server={serverView({
          auth: { kind: 'shared_secret', header: 'X-Forwarded-For', template: '{secret}' },
          secretSet: true,
        })}
        onSaved={noop}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const header = screen.getByLabelText('Header');
    await waitFor(() => expect(header.getAttribute('aria-invalid')).toBe('true'));
    expect(
      document.getElementById(header.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
        ?.textContent,
    ).toBe('header name X-Forwarded-For is reserved');
  });

  it('the server rejection of the openid scope is shown under the scopes field', async () => {
    server.use(
      http.post('/api/servers', () =>
        errorResponse(422, 'invalid_auth', 'the openid scope is not supported for upstream OAuth'),
      ),
    );
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'yt');
    await user.type(screen.getByLabelText('Name'), 'YouTrack');
    await user.type(screen.getByLabelText('URL'), 'https://yt.example.com/mcp');
    await user.click(screen.getByRole('radio', { name: 'User OAuth' }));
    await user.type(screen.getByLabelText('Authorize URL'), 'https://hub.example.com/authorize');
    await user.type(screen.getByLabelText('Token URL'), 'https://hub.example.com/token');
    await user.type(screen.getByLabelText('Client ID'), 'cid');
    await user.type(screen.getByLabelText('Scopes'), 'openid');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const scopes = await screen.findByLabelText('Scopes');
    await waitFor(() => expect(scopes.getAttribute('aria-invalid')).toBe('true'));
    expect(
      document.getElementById(scopes.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
        ?.textContent,
    ).toContain('openid');
  });

  describe('access by groups and people', () => {
    const anna: UserSummary = {
      id: '11111111-1111-4111-8111-111111111111',
      name: 'Anna',
      email: null,
      role: 'member',
      groups: [],
      disabled: false,
      createdAt: '2026-10-01T10:00:00Z',
      lastLoginAt: null,
      accessSuspendedAt: null,
      kind: 'person',
      sub: 'anna',
    };

    function capturePut() {
      const sent: { body?: unknown } = {};
      server.use(
        http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'mcp-users'])),
        http.get('/api/users', () => HttpResponse.json([anna])),
        http.put('/api/servers/gitea', async ({ request }) => {
          sent.body = await request.json();
          return HttpResponse.json(serverView());
        }),
      );
      return sent;
    }

    it('shows and sends what happens to new tools', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(
        <ServerForm server={serverView({ newTools: 'hide' })} onSaved={noop} />,
      );
      const hideNew = screen.getByRole('checkbox', { name: 'Hide new tools' });
      expect(hideNew.getAttribute('aria-checked')).toBe('true');
      await user.click(hideNew);
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('newTools', 'show');
    });

    it('opens a server to the agents ecosystem, closed by default', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      const open = screen.getByRole('checkbox', { name: 'Open to the agents ecosystem' });
      expect(open.getAttribute('aria-checked')).toBe('false');
      expect(screen.getByText(/Servers open to everyone are not open to agents/)).toBeTruthy();
      await user.click(open);
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('openToEcosystem', true);
    });

    it('a server with personal credentials cannot be opened to the ecosystem', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(
        <ServerForm server={serverView({ openToEcosystem: true })} onSaved={noop} />,
      );
      const open = screen.getByRole('checkbox', { name: 'Open to the agents ecosystem' });
      expect(open.getAttribute('aria-checked')).toBe('true');
      const assertClosedFor = async (kind: string) => {
        await user.click(screen.getByRole('radio', { name: kind }));
        expect(open.getAttribute('aria-disabled')).toBe('true');
        expect(open.getAttribute('aria-checked')).toBe('false');
      };
      await assertClosedFor('User OAuth');
      await assertClosedFor('User token (PAT)');
      expect(
        screen.getByText('Servers with personal credentials cannot be open to agents.'),
      ).toBeTruthy();
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('openToEcosystem', false);
    });

    it('says before the first sync that a new server starts empty', () => {
      renderWithApp(<ServerForm onSaved={noop} />);
      expect(screen.getByText(/the server starts with no visible tools/)).toBeTruthy();
    });

    it('sends only groups when nobody is named: no users key', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      await user.click(screen.getByRole('combobox', { name: 'Groups' }));
      await user.click(await screen.findByRole('option', { name: 'local:ops' }));
      await user.keyboard('{Escape}');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('access', {
        kind: 'groups',
        groups: ['local:ops'],
      });
    });

    it('keeps a group typed freely (an IdP group nobody has yet)', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      const groups = screen.getByRole('combobox', { name: 'Groups' });
      // Typed and deleted again: not a group.
      await user.type(groups, 'x{Backspace}');
      await user.type(groups, 'Platform Team{Enter}');
      expect(screen.getByRole('button', { name: 'Remove group Platform Team' })).toBeTruthy();
      // A name still in the input when saving is kept too.
      await user.type(groups, 'release');
      // The open list hides the rest of the page from the accessibility tree; a click still lands.
      await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('access', {
        kind: 'groups',
        groups: ['Platform Team', 'release'],
      });
    });

    it('sends the people picked as access.users, with or without groups', async () => {
      const sent = capturePut();
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      await user.type(screen.getByRole('combobox', { name: 'People' }), 'An');
      await user.click(await screen.findByRole('option', { name: /Anna/ }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toHaveProperty('access', {
        kind: 'groups',
        groups: [],
        users: [anna.id],
      });
    });

    it('shows the people and groups a server grants when editing', async () => {
      capturePut();
      renderWithApp(
        <ServerForm
          server={serverView({
            access: { kind: 'groups', groups: ['mcp-users'], users: [anna.id] },
          })}
          onSaved={noop}
        />,
      );
      expect(screen.getByText('mcp-users')).toBeTruthy();
      expect(await screen.findByText('Anna')).toBeTruthy();
    });

    it('refuses neither groups nor people before sending', async () => {
      capturePut();
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('List at least one group or person')).toBeTruthy();
    });

    it('the server refusing an unknown person is shown under the people field', async () => {
      const ghost = '22222222-2222-4222-8222-222222222222';
      server.use(
        http.get('/api/groups/known', () => HttpResponse.json([])),
        http.get('/api/users', () => HttpResponse.json([anna])),
        http.put('/api/servers/gitea', () =>
          errorResponse(422, 'invalid_access', `unknown user ${ghost}`),
        ),
      );
      const { user } = renderWithApp(
        <ServerForm
          server={serverView({ access: { kind: 'groups', groups: [], users: [ghost] } })}
          onSaved={noop}
        />,
      );
      await user.click(screen.getByRole('button', { name: 'Save' }));
      const people = screen.getByRole('combobox', { name: 'People' });
      await waitFor(() => expect(people.getAttribute('aria-invalid')).toBe('true'));
      expect(
        document.getElementById(people.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
          ?.textContent,
      ).toBe(`unknown user ${ghost}`);
    });
  });
});

const AGENT = '0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f';

const agents = {
  agents: [
    {
      id: AGENT,
      label: 'URL Content Extractor',
      protocol: '1.0',
      acceptsDelegated: true,
      skills: [{ id: 'extract-content', name: 'Extract content' }],
    },
    {
      id: '0198f0a2-7b1c-7c3e-9a10-000000000002',
      label: 'Closed agent',
      protocol: '1.0',
      acceptsDelegated: false,
      skills: [],
    },
  ],
};

const a2aView = () =>
  serverView({
    slug: 'extractor',
    name: 'Extractor',
    url: 'http://extractor:8000/a2a',
    access: { kind: 'groups', groups: ['dev'] },
    kind: 'a2a',
    agentId: AGENT,
  });

const serveAgents = () => {
  server.use(
    http.get('/api/ecosystem/agents', () => HttpResponse.json(agents)),
    http.get('/api/groups/known', () => HttpResponse.json(['dev'])),
  );
};

describe('ServerForm for an agent (a2a)', () => {
  it('a2a hides URL and auth and sends kind and agentId', async () => {
    serveAgents();
    let body: unknown;
    server.use(
      http.post('/api/servers', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(a2aView(), { status: 201 });
      }),
    );
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.click(screen.getByRole('radio', { name: 'Agent (A2A)' }));
    expect(screen.queryByLabelText('URL')).toBeNull();
    expect(screen.queryByRole('radio', { name: 'Shared secret' })).toBeNull();
    await user.type(screen.getByLabelText('Slug'), 'extractor');
    await user.type(screen.getByLabelText('Name'), 'Extractor');
    await user.click(screen.getByRole('combobox', { name: 'Agent' }));
    const closed = await screen.findByRole('option', { name: /Closed agent/ });
    expect(closed.getAttribute('aria-disabled')).toBe('true');
    await user.click(screen.getByRole('option', { name: 'URL Content Extractor' }));
    await user.type(screen.getByLabelText('Groups'), 'dev{Enter}');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(body).toEqual({
        slug: 'extractor',
        name: 'Extractor',
        description: '',
        kind: 'a2a',
        agentId: AGENT,
        access: { kind: 'groups', groups: ['dev'] },
        timeoutMs: 120_000,
        dailyLimit: null,
        newTools: 'show',
      }),
    );
  });

  it('a2a offers groups only', async () => {
    serveAgents();
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    expect(screen.getByRole('radio', { name: 'Everyone' })).toBeTruthy();
    await user.click(screen.getByRole('radio', { name: 'Agent (A2A)' }));
    expect(screen.queryByRole('radio', { name: 'Everyone' })).toBeNull();
    expect(screen.getByLabelText('Groups')).toBeTruthy();
    expect(screen.queryByLabelText('Open to the agents ecosystem')).toBeNull();
  });

  it('asks to pick an agent before sending', async () => {
    serveAgents();
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.click(screen.getByRole('radio', { name: 'Agent (A2A)' }));
    await user.type(screen.getByLabelText('Slug'), 'extractor');
    await user.type(screen.getByLabelText('Name'), 'Extractor');
    await user.type(screen.getByLabelText('Groups'), 'dev{Enter}');
    // An unhandled POST would fail the test.
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Pick the agent the server calls.')).toBeTruthy();
  });

  it('says why the agents cannot be listed', async () => {
    server.use(
      http.get('/api/ecosystem/agents', () => errorResponse(409, 'bridge_not_ready')),
      http.get('/api/groups/known', () => HttpResponse.json([])),
    );
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.click(screen.getByRole('radio', { name: 'Agent (A2A)' }));
    expect((await screen.findByRole('alert')).textContent).toContain('bridge is not ready');
  });

  it('an edit keeps the kind and agent and sends no URL or auth', async () => {
    let body: unknown;
    server.use(
      http.get('/api/groups/known', () => HttpResponse.json([])),
      http.put('/api/servers/extractor', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(a2aView());
      }),
    );
    const { user } = renderWithApp(<ServerForm server={a2aView()} onSaved={noop} />);
    expect(screen.queryByRole('radio', { name: 'MCP server' })).toBeNull();
    expect(screen.queryByLabelText('URL')).toBeNull();
    expect(screen.getByText(AGENT)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(body).toMatchObject({ kind: 'a2a', agentId: AGENT }));
    expect(body).not.toHaveProperty('url');
    expect(body).not.toHaveProperty('auth');
    expect(body).not.toHaveProperty('openToEcosystem');
  });
});
