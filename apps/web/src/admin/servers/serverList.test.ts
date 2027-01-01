import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../../test/fixtures.ts';
import {
  audienceOptions,
  filterServers,
  serverAudience,
  serverHost,
  serverPath,
  serverState,
} from './serverList.ts';

const ANNA = '00000000-0000-4000-8000-00000000000a';
const OLEG = '00000000-0000-4000-8000-00000000000b';
const at = '2026-12-23T21:40:00Z';
const groups = (names: string[], users?: string[]): ServerView['access'] => ({
  kind: 'groups',
  groups: names,
  ...(users && { users }),
});

const key: ServerView['auth'] = { kind: 'shared_secret', header: 'X-Key', template: '{secret}' };

describe('serverState', () => {
  it.each([
    ['off', { status: 'disabled', lastSyncAt: at, lastSyncError: 'boom' }],
    ['off', { status: 'disabled', auth: key }],
    ['needsKey', { lastSyncAt: at, auth: key }],
    ['needsKey', { lastSyncAt: null, auth: key }],
    // Whatever the last update said: no call works without the key.
    ['needsKey', { lastSyncAt: at, lastSyncError: 'boom', auth: key }],
    ['working', { lastSyncAt: at, auth: key, secretSet: true }],
    ['needsSignIn', { lastSyncAt: at, lastSyncError: SYNC_NEEDS_CONNECTION }],
    ['failed', { lastSyncAt: at, lastSyncError: 'boom' }],
    ['notUpdated', { lastSyncAt: null }],
    ['working', { lastSyncAt: at }],
  ] satisfies [string, Partial<ServerView>][])('is %s', (state, overrides) => {
    expect(serverState(serverView(overrides))).toBe(state);
  });

  it('an OAuth client without a secret may be one that has none', () => {
    const auth: ServerView['auth'] = {
      kind: 'oauth_user',
      header: 'Authorization',
      template: 'Bearer {secret}',
      oauth: {
        authorizeUrl: 'https://id.example/authorize',
        tokenUrl: 'https://id.example/token',
        clientId: 'gateway',
        scopes: [],
      },
    };
    expect(serverState(serverView({ auth, lastSyncAt: at }))).toBe('working');
  });
});

describe('serverHost', () => {
  it.each([
    ['https://gitea.example.com:8443/mcp', 'gitea.example.com:8443'],
    ['oops', 'oops'],
    ['mailto:someone', 'mailto:someone'],
  ])('%s is shown as %s', (url, host) => {
    expect(serverHost(url)).toBe(host);
  });
});

const teams = (n: number) =>
  Array.from({ length: n }, (_, i) => `team-${String(i + 1).padStart(2, '0')}`);

describe('serverAudience', () => {
  it.each([
    ['Everyone', { kind: 'all' }],
    ['a, b', groups(['a', 'b'])],
    ['a, 2 people', groups(['a'], [ANNA, OLEG])],
    ['1 person', groups([], [ANNA])],
    ['a, b, c, d', groups(['a', 'b', 'c', 'd'])],
    ['a, b, c and 2 more', groups(['a', 'b', 'c', 'd', 'e'])],
    ['team-01, team-02, team-03 and 27 more', groups(teams(30))],
    ['a, b, c and 2 more, 2 people', groups(['a', 'b', 'c', 'd', 'e'], [ANNA, OLEG])],
  ] satisfies [string, ServerView['access']][])('is %s', (text, access) => {
    expect(serverAudience(access).join(' ')).toBe(text);
  });

  it('keeps a name with its comma, and a number with its word, in one part', () => {
    expect(serverAudience(groups(['Core team', 'b', 'c', 'd', 'e'], [ANNA, OLEG]))).toEqual([
      'Core team,',
      'b,',
      'c',
      'and',
      '2 more,',
      '2 people',
    ]);
  });
});

const servers = [
  serverView({
    slug: 'zeta',
    name: 'Gitea',
    description: 'Code',
    url: 'https://code.example.com/mcp',
    lastSyncAt: at,
    access: groups(['ops', 'dev'], [ANNA]),
  }),
  serverView({
    slug: 'alpha',
    name: 'Alpha',
    description: 'Our GIT hosting',
    url: 'https://a.example.com/mcp',
    auth: { kind: 'pat_user', header: 'Authorization', template: '{secret}' },
  }),
  serverView({
    slug: 'git-mirror',
    name: 'Mirror',
    description: '',
    url: 'https://m.example.com/mcp',
    access: groups(['everyone', 'dev']),
  }),
  serverView({
    slug: 'beta',
    name: 'Beta',
    description: '',
    url: 'https://git.example.com/mcp',
    lastSyncAt: at,
  }),
  serverView({ slug: 'jira', name: 'Jira', description: 'Issues', url: 'https://j.example.com' }),
];
const any = { q: '', state: '', access: '', auth: '' };
const found = (f: Partial<typeof any>) =>
  filterServers(servers, { ...any, ...f }).map((s) => s.slug);

describe('audienceOptions', () => {
  it('offers everyone, then each group of the list once, in alphabetical order', () => {
    expect(audienceOptions(servers)).toEqual([
      { value: 'everyone', label: 'Everyone' },
      { value: 'g:dev', label: 'dev' },
      { value: 'g:everyone', label: 'everyone (group)' },
      { value: 'g:ops', label: 'ops' },
    ]);
  });

  it('marks only a group whose name reads like the choice for everyone', () => {
    const access = groups(['Everyone', 'everyone', 'everyone-else']);
    expect(audienceOptions([serverView({ access })])).toEqual([
      { value: 'everyone', label: 'Everyone' },
      { value: 'g:everyone', label: 'everyone (group)' },
      { value: 'g:Everyone', label: 'Everyone (group)' },
      { value: 'g:everyone-else', label: 'everyone-else' },
    ]);
  });
});

describe('filterServers', () => {
  it('keeps every server in its order without a filter', () => {
    expect(found({})).toEqual(['zeta', 'alpha', 'git-mirror', 'beta', 'jira']);
    expect(found({ q: '  ' })).toHaveLength(5);
  });

  it('searches the name, the description, the slug and the host', () => {
    expect(found({ q: ' GIT ' })).toEqual(['zeta', 'alpha', 'git-mirror', 'beta']);
  });

  it('does not search the rest of the address', () => {
    expect(found({ q: 'mcp' })).toEqual([]);
  });

  it('filters by state and by sign-in', () => {
    expect(found({ state: 'working' })).toEqual(['zeta', 'beta']);
    expect(found({ auth: 'pat_user' })).toEqual(['alpha']);
    expect(found({ state: 'working', q: 'beta' })).toEqual(['beta']);
  });

  it('tells a group named "everyone" from the servers open to everyone', () => {
    expect(found({ access: 'everyone' })).toEqual(['alpha', 'beta', 'jira']);
    expect(found({ access: 'g:everyone' })).toEqual(['git-mirror']);
    expect(found({ access: 'g:dev' })).toEqual(['zeta', 'git-mirror']);
  });
});

it('the address of a server and of its tabs', () => {
  expect(serverPath('a&b=c d')).toBe('/admin/servers/a%26b%3Dc%20d');
  expect(serverPath('gitea', 'access')).toBe('/admin/servers/gitea?tab=access');
  expect(serverPath('gitea', 'settings')).toBe('/admin/servers/gitea?tab=settings');
});
