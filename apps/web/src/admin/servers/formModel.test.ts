import { describe, expect, it } from 'vite-plus/test';
import { build, initialState, serverErrorField } from './formModel.ts';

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
  const base = { ...initialState(), name: 'Gitea', url: 'https://gitea.example/mcp' };
  const id = '11111111-1111-4111-8111-111111111111';

  it('sends users only when someone is named', () => {
    const groupsOnly = build({ ...base, accessKind: 'groups', groups: ['eng'] }, 'edit');
    expect(groupsOnly.ok && groupsOnly.body['access']).toEqual({ kind: 'groups', groups: ['eng'] });
    const withUsers = build({ ...base, accessKind: 'groups', users: [id] }, 'edit');
    expect(withUsers.ok && withUsers.body['access']).toEqual({
      kind: 'groups',
      groups: [],
      users: [id],
    });
  });

  it('adds the group still typed in the input, once', () => {
    const built = build(
      { ...base, accessKind: 'groups', groups: ['eng'], groupsDraft: ' eng ' },
      'edit',
    );
    expect(built.ok && built.body['access']).toEqual({ kind: 'groups', groups: ['eng'] });
  });

  it('nobody and no group is an error under the groups field', () => {
    const built = build({ ...base, accessKind: 'groups' }, 'edit');
    expect(built.ok ? null : built.errors.groups).toBe('List at least one group or person');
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
