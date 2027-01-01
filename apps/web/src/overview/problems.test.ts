import {
  SYNC_NEEDS_CONNECTION,
  type ExpiringServiceTokens,
  type FailingServers,
} from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { serverView } from '../../test/fixtures.ts';
import { overviewView, toProblems, type OverviewView, type Problem } from './problems.ts';

const NOW = new Date('2026-12-10T12:00:00Z');
const day = (n: number) => new Date(NOW.getTime() + n * 24 * 60 * 60 * 1000).toISOString();

const working = (slug: string, over: Parameters<typeof serverView>[0] = {}) =>
  serverView({ slug, name: slug, lastSyncAt: day(0), ...over });
const off = (slug: string, over = {}) => working(slug, { status: 'disabled', ...over });
const broken = (slug: string) => working(slug, { lastSyncError: 'boom' });
const needsSignIn = (slug: string) => working(slug, { lastSyncError: SYNC_NEEDS_CONNECTION });
const needsKey = (slug: string) =>
  working(slug, { auth: { kind: 'shared_secret', header: 'X-Key', template: '{secret}' } });
const notUpdated = (slug: string) => working(slug, { lastSyncAt: null });

const failing = (server: string): FailingServers[number] => ({
  server,
  calls: 40,
  failed: 30,
  reason: 'timeout',
});

const token = (tokenId: string, expiresAt: string): ExpiringServiceTokens[number] => ({
  tokenId,
  userId: 's1',
  userName: 'CI Bot',
  name: tokenId,
  expiresAt,
  lastUsedAt: null,
});

/** The kind of each problem and what it is about. */
const brief = (problems: Problem[]) =>
  problems.map((p) => `${p.kind} ${'server' in p ? p.server.slug : p.token.tokenId}`);

describe('toProblems', () => {
  it('orders by kind, then by the name of the server or by the expiry', () => {
    const problems = toProblems({
      servers: [
        notUpdated('n'),
        needsSignIn('s'),
        needsKey('k'),
        working('calls-b'),
        working('fine'),
        working('x', { name: 'calls-a' }),
        broken('b'),
        broken('A'),
      ],
      // The server's order: the most failures first.
      failing: [failing('calls-b'), failing('x')],
      tokens: [
        token('later', day(9)),
        token('soon', day(1)),
        token('gone', day(-1)),
        token('long-gone', day(-9)),
      ],
      now: NOW,
    });
    expect(brief(problems)).toEqual([
      'key k',
      'sync A',
      'sync b',
      'signIn s',
      'calls x',
      'calls calls-b',
      'tokenExpired long-gone',
      'tokenExpired gone',
      'notUpdated n',
      'tokenExpires soon',
      'tokenExpires later',
    ]);
  });

  it('says how many calls failed and why', () => {
    const jira = working('jira');
    expect(toProblems({ servers: [jira], failing: [failing('jira')], now: NOW })).toEqual([
      { kind: 'calls', server: jira, calls: 40, failed: 30, reason: 'timeout' },
    ]);
  });

  it.each([
    ['a missing key', needsKey('jira'), ['key jira']],
    ['a failed update', broken('jira'), ['sync jira']],
    ['a missing sign-in', needsSignIn('jira'), ['signIn jira']],
    // Red before yellow.
    ['no update yet', notUpdated('jira'), ['calls jira']],
  ])('a server has one row: failing calls and %s', (_, server, rows) => {
    expect(brief(toProblems({ servers: [server], failing: [failing('jira')], now: NOW }))).toEqual(
      rows,
    );
  });

  it('leaves out a server that is off, whatever is wrong with it', () => {
    const servers = [
      off('failed', { lastSyncError: 'boom' }),
      off('signIn', { lastSyncError: SYNC_NEEDS_CONNECTION }),
      off('never', { lastSyncAt: null }),
      off('calls'),
    ];
    expect(toProblems({ servers, failing: [failing('calls')], now: NOW })).toEqual([]);
  });

  it('leaves out a failing server that is not in the list', () => {
    expect(toProblems({ servers: [working('a')], failing: [failing('gone')], now: NOW })).toEqual(
      [],
    );
  });

  it('what is not there adds nothing', () => {
    expect(toProblems({ now: NOW })).toEqual([]);
    expect(toProblems({ failing: [failing('jira')], now: NOW })).toEqual([]);
    expect(brief(toProblems({ tokens: [token('t', day(1))], now: NOW }))).toEqual([
      'tokenExpires t',
    ]);
  });

  it('a token has expired at the moment of its expiry', () => {
    const at = new Date(NOW.getTime() + 1).toISOString();
    const tokens = [token('later', at), token('now', NOW.toISOString())];
    expect(brief(toProblems({ tokens, now: NOW }))).toEqual([
      'tokenExpired now',
      'tokenExpires later',
    ]);
  });

  it('does not reorder what it was given', () => {
    const servers = [broken('b'), broken('a')];
    toProblems({ servers, now: NOW });
    expect(servers.map((s) => s.slug)).toEqual(['b', 'a']);
  });
});

describe('overviewView', () => {
  const on = [working('a'), off('b')];
  const problems = toProblems({ tokens: [token('t', day(-1)), token('u', day(1))], now: NOW });

  it.each<[string, Parameters<typeof overviewView>[0], OverviewView]>([
    ['no servers, before the rest is here', { servers: [], loading: true }, { kind: 'noServers' }],
    ['no servers, the rest failed', { servers: [], loading: false }, { kind: 'noServers' }],
    ['nothing yet', { loading: true }, { kind: 'loading' }],
    ['the rest still loading', { servers: on, loading: true }, { kind: 'loading' }],
    ['the servers not known', { problems, loading: false }, { kind: 'unknown' }],
    ['the problems not known', { servers: on, loading: false }, { kind: 'unknown' }],
    [
      'all off, the problems not known',
      { servers: [off('a')], loading: false },
      { kind: 'unknown' },
    ],
    ['problems', { servers: on, problems, loading: false }, { kind: 'problems', count: 2 }],
    [
      'all off, and a token has expired',
      { servers: [off('a')], problems, loading: false },
      { kind: 'problems', count: 2 },
    ],
    ['all off', { servers: [off('a')], problems: [], loading: false }, { kind: 'allOff' }],
    ['nothing wrong', { servers: on, problems: [], loading: false }, { kind: 'calm' }],
  ])('%s', (_, from, view) => {
    expect(overviewView(from)).toEqual(view);
  });
});
