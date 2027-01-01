import { UpdateServerRequest, type ServerView, type UserSummary } from '@mcp/contracts';
import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys, useServer } from '@/api/queries.ts';
import { cached } from '../../../test/cached.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { silentConnections } from '../../../test/silentConnections.ts';
import { ServerForm } from './ServerForm.tsx';

const noop = () => {};

/** The form over the latest answer, as on its page. */
function Loaded() {
  const { data } = useServer('gitea');
  return data ? <ServerForm server={data} onSaved={noop} /> : null;
}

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

/** A gateway with the server as it is now: an edit of another version is refused. */
function gateway(now: ServerView) {
  const sent: unknown[] = [];
  server.use(
    http.get('/api/servers/gitea', () => HttpResponse.json(now)),
    http.put('/api/servers/gitea', async ({ request }) => {
      const body = UpdateServerRequest.parse(await request.json());
      sent.push(body);
      return body.version === now.version
        ? HttpResponse.json({ ...now, ...body, version: (now.version ?? 0) + 1 })
        : errorResponse(409, 'server_conflict', 'server "gitea" was changed meanwhile');
    }),
  );
  return sent;
}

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

  it('a failing /secret after a successful PUT invalidates the servers, this one and its tools', async () => {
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
    queryClient.setQueryData(queryKeys.servers, []);
    queryClient.setQueryData(queryKeys.failingServers, []);
    queryClient.setQueryData(['servers', 'gitea'], serverView());
    queryClient.setQueryData(['servers', 'gitea', 'tools'], []);
    await user.type(screen.getByLabelText('Secret value'), 'new');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByRole('alert');
    expect(queryClient.getQueryState(queryKeys.servers)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(queryKeys.failingServers)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(['servers', 'gitea'])?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(['servers', 'gitea', 'tools'])?.isInvalidated).toBe(true);
  });

  it.each([
    ['saved', () => new HttpResponse(null, { status: 204 }), 'Server saved'],
    ['refused', () => errorResponse(500, 'boom'), 'Could not save the server'],
  ])('a typed secret is in no cache once it is %s', async (_how, answer, told) => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    let asked = false;
    server.use(
      http.put('/api/servers/gitea', () => HttpResponse.json(sharedView())),
      http.put('/api/servers/gitea/secret', async () => {
        asked = true;
        await held;
        return answer();
      }),
    );
    const { user, queryClient } = renderWithApp(
      <ServerForm server={sharedView()} onSaved={noop} />,
    );
    await user.type(screen.getByLabelText('Secret value'), 'typed-value-1');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(asked).toBe(true));
    expect(cached(queryClient)).toContain('typed-value-1'); // not vacuous: it is there while sent
    release();
    await screen.findByText(told);
    await waitFor(() => expect(cached(queryClient)).not.toContain('typed-value-1'));
    // The form is still open, so nothing but the form itself has dropped it.
    expect(screen.getByLabelText('Secret value')).toBeTruthy();
  });

  it("a new server's secret is in no cache when the form is left before the answer", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    let asked = false;
    server.use(
      http.post('/api/servers', async () => {
        asked = true;
        await held;
        return HttpResponse.json(sharedView(), { status: 201 });
      }),
    );
    const { user, queryClient, unmount } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('URL'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('radio', { name: 'Shared secret' }));
    await user.type(screen.getByLabelText('Secret value'), 'typed-value-1');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(asked).toBe(true));
    expect(cached(queryClient)).toContain('typed-value-1');
    unmount();
    release();
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toEqual([]));
  });

  describe('over a version that is not the latest', () => {
    it('settings changed by another are not written over: it asks to reload', async () => {
      const sent = gateway(serverView({ version: 1, description: 'Theirs' }));
      const { user } = renderWithApp(
        <ServerForm server={serverView({ version: 0 })} onSaved={noop} />,
      );
      await user.type(screen.getByLabelText('Name'), ' two');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      const alert = await screen.findByRole('alert');
      expect(alert.textContent).toContain('This server was changed by someone else');
      expect(sent).toHaveLength(1);
      expect(screen.getByLabelText('Name')).toHaveProperty('value', 'Gitea two');
    });

    it('the access changed by another is kept, and the settings are saved', async () => {
      const access = { kind: 'groups' as const, groups: ['analytics'] };
      const sent = gateway(serverView({ version: 1, access }));
      const { user } = renderWithApp(
        <ServerForm server={serverView({ version: 0 })} onSaved={noop} />,
      );
      await user.type(screen.getByLabelText('Name'), ' two');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await screen.findByText('Server saved');
      expect(sent.at(-1)).toMatchObject({ name: 'Gitea two', access, version: 1 });
    });

    it('settings that another changed while the form was open are not written over', async () => {
      const now = serverView({ version: 1, description: 'Theirs' });
      const sent = gateway(now);
      server.use(
        http.get('/api/servers/gitea', () => HttpResponse.json(serverView({ version: 0 })), {
          once: true,
        }),
      );
      const { user, queryClient } = renderWithApp(<Loaded />);
      await user.type(await screen.findByLabelText('Name'), ' two');
      await queryClient.refetchQueries({ queryKey: queryKeys.server('gitea') });
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect((await screen.findByRole('alert')).textContent).toContain('changed by someone else');
      expect(sent).toMatchObject([{ version: 0 }]);
    });

    it('the own settings that were stored without an answer are nobody else’s', async () => {
      const first = serverView({ version: 0 });
      let now = first;
      let broken = false;
      const sent: unknown[] = [];
      server.use(
        http.get('/api/servers/gitea', () =>
          broken ? HttpResponse.error() : HttpResponse.json(now),
        ),
        http.put('/api/servers/gitea', async ({ request }) => {
          const body = UpdateServerRequest.parse(await request.json());
          sent.push(body.version);
          now = serverView({ name: body.name, version: (now.version ?? 0) + 1 });
          if (sent.length > 1) return HttpResponse.json(now);
          broken = true;
          return errorResponse(500, 'internal');
        }),
      );
      const { user, queryClient } = renderWithApp(<Loaded />);
      await user.type(await screen.findByLabelText('Name'), ' two');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await screen.findByRole('alert');
      broken = false;
      await queryClient.refetchQueries({ queryKey: queryKeys.server('gitea') });
      await user.type(screen.getByLabelText('Name'), ' three');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await screen.findByText('Server saved');
      expect(sent).toEqual([0, 1]);
    });

    it('nor when the server tells no version', async () => {
      const sent = gateway(serverView({ description: 'Theirs' }));
      server.use(
        http.get('/api/servers/gitea', () => HttpResponse.json(serverView()), { once: true }),
      );
      const { user, queryClient } = renderWithApp(<Loaded />);
      await user.type(await screen.findByLabelText('Name'), ' two');
      await queryClient.refetchQueries({ queryKey: queryKeys.server('gitea') });
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect((await screen.findByRole('alert')).textContent).toContain('changed by someone else');
      expect(sent).toEqual([]);
    });
  });

  it.each([
    ['whose answer was lost', () => HttpResponse.error()],
    ['whose answer is not understood', () => HttpResponse.json({ ok: true })],
    ['that failed in the server', () => errorResponse(500, 'internal')],
  ])('a save %s is not said to have failed while nobody knows', async (_, respond) => {
    server.use(
      http.get('/api/servers/gitea', () => HttpResponse.error()),
      http.put('/api/servers/gitea', respond),
    );
    const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('the server may or may not be saved');
    expect(alert.textContent).not.toContain('Could not save');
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

    /** Takes the edit of the server and a new one. */
    function capture() {
      const sent: { body?: unknown } = {};
      const take = async ({ request }: { request: Request }) => {
        sent.body = await request.json();
        return HttpResponse.json(serverView());
      };
      server.use(
        http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'mcp-users'])),
        http.get('/api/users', () => HttpResponse.json([anna])),
        http.put('/api/servers/gitea', take),
        http.post('/api/servers', take),
      );
      return sent;
    }

    /** The form of a new server with all but the access. */
    async function create() {
      const sent = capture();
      const { user } = renderWithApp(<ServerForm onSaved={noop} />);
      await user.type(screen.getByLabelText('Slug'), 'gitea');
      await user.type(screen.getByLabelText('Name'), 'Gitea');
      await user.type(screen.getByLabelText('URL'), 'https://gitea.example/mcp');
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      return { user, sent };
    }

    it('shows and sends what happens to new tools', async () => {
      const sent = capture();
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

    it('says before the first sync that a new server starts empty', () => {
      renderWithApp(<ServerForm onSaved={noop} />);
      expect(screen.getByText(/the server starts with no visible tools/)).toBeTruthy();
    });

    it('sends only groups when nobody is named: no users key', async () => {
      const { user, sent } = await create();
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

    it.each(['Groups', 'People'])('Escape in %s takes nobody out', async (name) => {
      const { user } = await create();
      await user.type(screen.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
      await user.keyboard('{Escape}');
      await user.type(screen.getByRole('combobox', { name: 'People' }), 'An');
      await user.click(await screen.findByRole('option', { name: /Anna/ }));
      await user.keyboard('{Escape}');
      act(() => screen.getByRole('combobox', { name }).focus());
      await user.keyboard('{Escape}{Escape}');
      expect(screen.getByRole('button', { name: 'Remove group dev' })).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Remove Anna' })).toBeTruthy();
    });

    it('keeps a group typed freely (an IdP group nobody has yet)', async () => {
      const { user, sent } = await create();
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
      const { user, sent } = await create();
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

    it('is not in the form of a server that exists, which sends the latest one with its version', async () => {
      const sent = capture();
      const { user } = renderWithApp(
        <ServerForm
          server={serverView({
            access: { kind: 'groups', groups: ['mcp-users'], users: [anna.id] },
            version: 0,
          })}
          onSaved={noop}
        />,
      );
      expect(screen.queryByRole('radio', { name: 'Groups and people only' })).toBeNull();
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(sent.body).toBeDefined());
      expect(sent.body).toMatchObject({
        access: { kind: 'groups', groups: ['mcp-users'], users: [anna.id] },
        version: 0,
      });
    });

    it('a refusal about the access of a server that exists is told over the form', async () => {
      server.use(
        http.put('/api/servers/gitea', () =>
          errorResponse(422, 'invalid_access', 'list at most 100 people'),
        ),
      );
      const { user } = renderWithApp(<ServerForm server={serverView()} onSaved={noop} />);
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect((await screen.findByRole('alert')).textContent).toContain('list at most 100 people');
    });

    it('refuses neither groups nor people before sending', async () => {
      const { user } = await create();
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('List at least one group or person')).toBeTruthy();
    });

    it('the server refusing an unknown person is shown under the people field', async () => {
      const ghost = '22222222-2222-4222-8222-222222222222';
      const { user } = await create();
      server.use(
        http.post('/api/servers', () =>
          errorResponse(422, 'invalid_access', `unknown user ${ghost}`),
        ),
      );
      await user.type(screen.getByRole('combobox', { name: 'Groups' }), 'dev{Enter}');
      await user.keyboard('{Escape}');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      const people = screen.getByRole('combobox', { name: 'People' });
      await waitFor(() => expect(people.getAttribute('aria-invalid')).toBe('true'));
      expect(
        document.getElementById(people.getAttribute('aria-describedby')?.split(' ')[0] ?? '')
          ?.textContent,
      ).toBe(`unknown user ${ghost}`);
    });
  });

  it('a saved server makes the servers and their failures out of date', async () => {
    server.use(http.put('/api/servers/gitea', () => HttpResponse.json(serverView())));
    const { user, queryClient } = renderWithApp(
      <ServerForm server={serverView()} onSaved={noop} />,
    );
    const keys = [queryKeys.servers, queryKeys.failingServers];
    for (const key of keys) queryClient.setQueryData(key, []);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Server saved');
    expect(keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)).toEqual([true, true]);
  });

  it('saving a server asks for the connections again', async () => {
    server.use(http.put('/api/servers/gitea', () => HttpResponse.json(serverView())));
    const { user, queryClient } = renderWithApp(
      <ServerForm server={serverView()} onSaved={noop} />,
    );
    queryClient.setQueryData(['connections'], []);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(queryClient.getQueryState(['connections'])?.isInvalidated).toBe(true),
    );
  });

  it('a save does not wait for the connections of the menu', async () => {
    server.use(http.put('/api/servers/gitea', () => HttpResponse.json(serverView())));
    let saved = false;
    const { user } = renderWithApp(
      <>
        {silentConnections()}
        <ServerForm server={serverView()} onSaved={() => (saved = true)} />
      </>,
    );
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Server saved')).toBeTruthy();
    expect(saved).toBe(true);
  });

  it('a refusal does not wait for the connections of the menu', async () => {
    server.use(
      http.get('/api/servers/gitea', () => HttpResponse.json(serverView())),
      http.put('/api/servers/gitea', () => errorResponse(409, 'server_conflict', 'changed')),
    );
    const { user } = renderWithApp(
      <>
        {silentConnections()}
        <ServerForm server={serverView()} onSaved={noop} />
      </>,
    );
    await user.type(screen.getByLabelText('Name'), ' two');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toBeTruthy();
  });
});
