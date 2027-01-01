import type { UserSummary } from '@mcp/contracts';
import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { cached } from '../../../test/cached.ts';
import { serverView } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { silentConnections } from '../../../test/silentConnections.ts';
import { ServerForm } from './ServerForm.tsx';

const noop = () => {};

const sharedView = () =>
  serverView({
    auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
    secretSet: true,
  });
describe('ServerForm', () => {
  it('client-side schema errors appear under the field', async () => {
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('Address'), 'not-a-url');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const field = screen.getByLabelText('Address');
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
    await user.type(screen.getByLabelText('Address'), 'https://yt.example.com/mcp');
    await user.click(screen.getByRole('radio', { name: 'Their own account' }));
    await user.type(
      screen.getByLabelText('Authorize address'),
      'https://hub.example.com/authorize',
    );
    await user.type(screen.getByLabelText('Token address'), 'https://hub.example.com/token');
    expect(screen.queryByText(/^Go on without one/)).toBeNull();
    await user.type(screen.getByLabelText('Client ID'), 'cid');
    expect(screen.getByText(/^Go on without one/)).toBeTruthy();
    await user.type(screen.getByLabelText('Client secret'), 'csecret');
    expect(screen.queryByText(/^Go on without one/)).toBeNull();
    await user.type(screen.getByLabelText('Scopes'), 'YouTrack Hub');
    await user.click(screen.getByRole('button', { name: 'More OAuth settings' }));
    await user.click(screen.getByRole('button', { name: 'Add a parameter' }));
    await user.type(screen.getByLabelText('Name 1'), 'access_type');
    await user.type(screen.getByLabelText('Value 1'), 'offline');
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
    await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('radio', { name: 'A shared key' }));
    await user.type(screen.getByLabelText('Key'), 'typed-value-1');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(asked).toBe(true));
    expect(cached(queryClient)).toContain('typed-value-1');
    unmount();
    release();
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toEqual([]));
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
    await user.type(screen.getByLabelText('Address'), 'https://yt.example.com/mcp');
    await user.click(screen.getByRole('radio', { name: 'Their own account' }));
    await user.type(
      screen.getByLabelText('Authorize address'),
      'https://hub.example.com/authorize',
    );
    await user.type(screen.getByLabelText('Token address'), 'https://hub.example.com/token');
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

    /** Takes a new server. */
    function capture() {
      const sent: { body?: unknown } = {};
      const take = async ({ request }: { request: Request }) => {
        sent.body = await request.json();
        return HttpResponse.json(serverView());
      };
      server.use(
        http.get('/api/groups/known', () => HttpResponse.json(['local:ops', 'mcp-users'])),
        http.get('/api/users', () => HttpResponse.json([anna])),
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
      await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
      await user.click(screen.getByRole('radio', { name: 'Groups and people only' }));
      return { user, sent };
    }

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

  it('a new server makes the servers and their failures out of date', async () => {
    server.use(http.post('/api/servers', () => HttpResponse.json(serverView(), { status: 201 })));
    let saved = false;
    const { user, queryClient } = renderWithApp(
      <>
        {silentConnections()}
        <ServerForm onSaved={() => (saved = true)} />
      </>,
    );
    const keys = [queryKeys.servers, queryKeys.failingServers];
    for (const key of keys) queryClient.setQueryData(key, []);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Server created');
    // It does not wait for the connections of the menu.
    expect(saved).toBe(true);
    expect(keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)).toEqual([true, true]);
  });

  it('sends what becomes of new tools', async () => {
    let body: unknown;
    server.use(
      http.post('/api/servers', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json(serverView({}), { status: 201 });
      }),
    );
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('switch', { name: 'Hide new tools until I check them' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(body).toMatchObject({ newTools: 'hide' }));
  });

  it('a secret is in no cache once the server was refused, with the form still open', async () => {
    server.use(http.post('/api/servers', () => errorResponse(409, 'slug_taken', 'slug is taken')));
    const { user, queryClient } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('radio', { name: 'A shared key' }));
    await user.type(screen.getByLabelText('Key'), 'typed-and-refused');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(screen.getByLabelText('Slug').getAttribute('aria-invalid')).toBe('true'),
    );
    await waitFor(() => expect(cached(queryClient).includes('typed-and-refused')).toBe(false));
  });

  it('a header that is refused is shown, though its part was folded', async () => {
    server.use(
      http.post('/api/servers', () =>
        errorResponse(422, 'invalid_auth', 'header name Host is reserved'),
      ),
    );
    const { user } = renderWithApp(<ServerForm onSaved={noop} />);
    await user.type(screen.getByLabelText('Slug'), 'gitea');
    await user.type(screen.getByLabelText('Name'), 'Gitea');
    await user.type(screen.getByLabelText('Address'), 'https://gitea.example/mcp');
    await user.click(screen.getByRole('radio', { name: 'Their own token' }));
    expect(screen.queryByLabelText('Header')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect((await screen.findByLabelText('Header')).getAttribute('aria-invalid')).toBe('true');
  });
});
