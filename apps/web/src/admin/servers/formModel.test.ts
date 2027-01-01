import type { ServerView } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import {
  bodyOf,
  build,
  differing,
  initialState,
  secretResetReason,
  serverErrorField,
  SETTINGS,
  timeoutMsOf,
  type FormState,
} from './formModel.ts';

describe('build', () => {
  it('sends the OAuth endpoints and client ID trimmed, like the URL', () => {
    const f = {
      ...initialState(),
      slug: 'hub',
      name: 'Hub',
      url: 'https://hub.example/mcp',
      kind: 'oauth_user' as const,
      authorizeUrl: ' https://idp.example/authorize ',
      tokenUrl: ' https://idp.example/token ',
      revokeUrl: ' https://idp.example/revoke ',
      clientId: ' cid ',
      scopes: 'read',
    };
    const built = build(f, 'create');
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.body['auth']).toMatchObject({
      oauth: {
        authorizeUrl: 'https://idp.example/authorize',
        tokenUrl: 'https://idp.example/token',
        revokeUrl: 'https://idp.example/revoke',
        clientId: 'cid',
      },
    });
  });
});

describe('build: access', () => {
  const base = {
    ...initialState(),
    slug: 'gitea',
    name: 'Gitea',
    url: 'https://gitea.example/mcp',
  };
  const id = '11111111-1111-4111-8111-111111111111';

  it('sends users only when someone is named', () => {
    const groupsOnly = build({ ...base, accessKind: 'groups', groups: ['eng'] }, 'create');
    expect(groupsOnly.ok && groupsOnly.body['access']).toEqual({ kind: 'groups', groups: ['eng'] });
    const withUsers = build({ ...base, accessKind: 'groups', users: [id] }, 'create');
    expect(withUsers.ok && withUsers.body['access']).toEqual({
      kind: 'groups',
      groups: [],
      users: [id],
    });
  });

  it('adds the group still typed in the input, once', () => {
    const built = build(
      { ...base, accessKind: 'groups', groups: ['eng'], groupsDraft: ' eng ' },
      'create',
    );
    expect(built.ok && built.body['access']).toEqual({ kind: 'groups', groups: ['eng'] });
  });

  it('nobody and no group is an error under the groups field', () => {
    const built = build({ ...base, accessKind: 'groups' }, 'create');
    expect(built.ok ? null : built.errors.groups).toBe('List at least one group or person');
  });
});

const createErrors = (slug: string) => {
  const f = { ...initialState(), slug, name: 'Gitea', url: 'https://gitea.example/mcp' };
  const built = build(f, 'create');
  return built.ok ? null : built.errors;
};

describe('build: the prefix', () => {
  it.each(['gt', 'a1', 'my-server', 'a'.repeat(32), ' gitea '])('takes %j', (slug) =>
    expect(createErrors(slug)).toBeNull(),
  );

  it.each(['', 'g', 'My Server', '1c', '-a', 'a_b', 'a.b', 'a'.repeat(33)])(
    'refuses %j as the server does',
    (slug) =>
      expect(createErrors(slug)).toEqual({
        slug: '2 to 32 lowercase letters, digits and dashes, starting with a letter',
      }),
  );
});

const sameSettings = (a: ServerView, b: ServerView) =>
  SETTINGS.same(SETTINGS.read(a), SETTINGS.read(b));

const oauth = (extraAuthorizeParams: Record<string, string>) =>
  serverView({
    auth: {
      kind: 'oauth_user',
      header: 'A',
      template: '{secret}',
      oauth: {
        authorizeUrl: 'https://a.example/a',
        tokenUrl: 'https://a.example/t',
        clientId: 'c',
        scopes: [],
        extraAuthorizeParams,
      },
    },
  });

describe('an edit', () => {
  const saved = serverView({ access: { kind: 'groups', groups: ['dev'] }, version: 0 });

  it('of the settings says nothing of the access and the version', () => {
    const built = build(initialState(saved), 'edit');
    expect(built.ok && Object.keys(built.body)).not.toContain('access');
    expect(built.ok && Object.keys(built.body)).not.toContain('version');
  });

  it('sends all of the saved server with its version, 0 too, and nothing it does not have', () => {
    const { name, description, url, auth, access, timeoutMs, dailyLimit } = saved;
    const all = { name, description, url, auth, access, timeoutMs, dailyLimit };
    expect(bodyOf(saved)).toEqual({ ...all, version: 0 });
    expect(Object.keys(bodyOf(serverView()))).not.toContain('version');
    expect(bodyOf({ ...saved, newTools: 'hide' })).toEqual({
      ...all,
      version: 0,
      newTools: 'hide',
    });
  });

  it('has the same settings whatever the access, the status and the order of the names', () => {
    const other = { kind: 'all' as const };
    expect(sameSettings(saved, { ...saved, access: other, version: 4, status: 'disabled' })).toBe(
      true,
    );
    expect(sameSettings(oauth({ a: '1', b: '2' }), oauth({ b: '2', a: '1' }))).toBe(true);
    expect(sameSettings(oauth({ a: '1' }), oauth({ a: '2' }))).toBe(false);
    expect(sameSettings(saved, { ...saved, dailyLimit: 1 })).toBe(false);
    // An older replica does not tell it, and shows new tools.
    expect(sameSettings(saved, { ...saved, newTools: 'show' })).toBe(true);
    expect(sameSettings(saved, { ...saved, newTools: 'hide' })).toBe(false);
  });
});

describe('serverErrorField', () => {
  it('puts an unknown person under the people field and other access errors under groups', () => {
    expect(serverErrorField('invalid_access', 'unknown user abc')).toEqual({
      field: 'users',
      text: 'unknown user abc',
    });
    expect(serverErrorField('invalid_access', 'list at least one group or person')).toEqual({
      field: 'groups',
      text: 'list at least one group or person',
    });
  });

  it('puts a reserved header name under the header field, whatever the name contains', () => {
    for (const name of ['X-Forwarded-For', 'X-Forwarded-Secret', 'Proxy-Template']) {
      const text = `header name ${name} is reserved`;
      expect(serverErrorField('invalid_auth', text)).toEqual({ field: 'header', text });
    }
    const template = 'header template must contain {secret} and be a single line';
    expect(serverErrorField('invalid_auth', template)).toEqual({
      field: 'template',
      text: template,
    });
  });
});

describe('the timeout in seconds', () => {
  it.each([
    ['120', 120_000],
    ['1.5', 1500],
    [' 1.001 ', 1001],
    ['2.', 2000],
    ['', undefined],
    ['abc', NaN],
    ['1,5', NaN],
    ['1e2', NaN],
    ['-5', NaN],
    ['1.0001', NaN],
  ])('"%s" is %s ms', (seconds, ms) => {
    expect(timeoutMsOf(seconds)).toBe(ms);
  });

  it.each([
    [120_000, '120'],
    [1500, '1.5'],
    [1001, '1.001'],
    [600_000, '600'],
  ])('%s ms are shown as %s, and nothing changes by that', (timeoutMs, seconds) => {
    const view = serverView({ timeoutMs });
    expect(initialState(view).timeoutSeconds).toBe(seconds);
    const built = build(initialState(view), 'edit');
    expect(built.ok && built.body.timeoutMs).toBe(timeoutMs);
  });

  it.each(['0.5', '601', 'abc', '1,5', '600.001'])('%s is refused in seconds', (timeoutSeconds) => {
    const built = build({ ...initialState(serverView()), timeoutSeconds }, 'edit');
    expect(built.ok ? null : built.errors).toEqual({
      timeoutMs: 'From 1 to 600 seconds, with at most three decimals',
    });
  });

  it.each([
    ['invalid_request', 'timeoutMs: must be an integer from 1000 to 600000'],
    ['invalid_server', 'timeout must be 1-3600000 ms'],
  ])('a refusal of the server (%s) is in seconds too', (code, message) => {
    expect(serverErrorField(code, message)).toEqual({
      field: 'timeoutMs',
      text: 'From 1 to 600 seconds, with at most three decimals',
    });
  });
});

describe('the other numbers and the secret', () => {
  it.each(['0', '1.5', 'many', '100001', '0x10'])(
    'a daily limit of %s is refused',
    (dailyLimit) => {
      const built = build({ ...initialState(serverView()), dailyLimit }, 'edit');
      expect(built.ok ? null : built.errors).toEqual({
        dailyLimit: 'Enter a whole number from 1 to 100,000',
      });
    },
  );

  it('a secret of spaces is refused before anything is sent', () => {
    const built = build({ ...initialState(serverView()), secret: '  ' }, 'edit');
    expect(built.ok ? null : built.errors).toHaveProperty('secret');
  });
});

describe('a refusal about the OAuth application', () => {
  it.each([
    ['extra authorize parameter "scope" is not allowed', 'params'],
    ['OAuth client id is required', 'clientId'],
  ])('%s is under %s', (text, field) => {
    expect(serverErrorField('invalid_auth', text)).toEqual({ field, text });
  });
});

const of = (view: ServerView, over: Partial<FormState> = {}) => ({
  ...initialState(view),
  ...over,
});
const key = (over: Partial<ServerView> = {}) =>
  serverView({
    auth: { kind: 'shared_secret', header: 'Authorization', template: 'Bearer {secret}' },
    secretSet: true,
    ...over,
  });

describe('differing', () => {
  it('names the settings by the labels of their fields', () => {
    const view = key();
    expect(differing(of(view), of(view, { name: ' Gitea ', secret: 'x', slug: 'y' }))).toEqual([]);
    expect(
      differing(
        of(view),
        of(view, { url: 'https://b.example', dailyLimit: '5', hideNewTools: true }),
      ),
    ).toEqual(['Address', 'Calls a day for each person', 'Hide new tools until I check them']);
    expect(differing(of(view), of(view, { kind: 'none' }))).toEqual(['How people sign in']);
    const app = oauth({ a: '1' });
    expect(
      differing(of(app), of(app, { params: [], revokeUrl: 'https://a.example/r', scopes: 'x' })),
    ).toEqual(['Scopes', 'Revoke address', 'Extra parameters of the authorize address']);
  });

  it('takes an address without the tabs and line breaks that no address keeps', () => {
    const view = { ...oauth({}), secretSet: true };
    const typed = of(view, {
      url: ` ${view.url.replace('://', '://\t')}\n`,
      authorizeUrl: `${of(view).authorizeUrl}\r\n`,
      tokenUrl: of(view).tokenUrl.replace('://', '://\t'),
    });
    expect(differing(of(view), typed)).toEqual([]);
    expect(secretResetReason(view, typed)).toBeNull();
    expect(build(typed, 'edit')).toMatchObject({ ok: true, body: { url: view.url } });
  });

  it('takes what is not a number for a change', () => {
    const view = key();
    expect(SETTINGS.same(of(view), of(view, { dailyLimit: 'many' }))).toBe(false);
    expect(SETTINGS.same(of(view), of(view, { timeoutSeconds: 'long' }))).toBe(false);
  });
});

describe('secretResetReason', () => {
  const app = { ...oauth({}), secretSet: true };
  it.each<[string, ServerView, Partial<FormState>, string | null]>([
    ['nothing', key(), { header: 'X', name: 'B' }, null],
    ['the address of a shared key', key(), { url: 'https://b.example' }, 'url'],
    ['the way of signing in', key(), { kind: 'none' }, 'kind'],
    ['no secret', key({ secretSet: false }), { url: 'https://b.example' }, null],
    ['the address of an OAuth server', app, { url: 'https://b.example', scopes: 'x' }, null],
    ['the token address', app, { tokenUrl: 'https://b.example' }, 'oauth'],
    ['the revoke address', app, { revokeUrl: 'https://b.example' }, 'oauth'],
    ['the client ID', app, { clientId: 'other' }, 'oauth'],
  ])('a change of %s', (_, view, over, reason) => {
    expect(secretResetReason(view, of(view, over))).toBe(reason);
  });
});
