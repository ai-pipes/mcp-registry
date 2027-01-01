import type { ServerView } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import { bodyOf, build, initialState, serverErrorField, SETTINGS } from './formModel.ts';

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
