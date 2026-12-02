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

describe('serverErrorField', () => {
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
