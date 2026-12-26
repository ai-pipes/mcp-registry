import type { OAuthGrantSummary, TokenSummary } from '@mcp/contracts';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { createElement, type ReactNode } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../test/msw/handlers.ts';
import { useGrants } from '../api/queries.ts';
import type { Service, ServiceState } from '../tools/services.ts';
import { headline, pickServices, toAgents, type Agent, type Headline } from './overview.ts';

const NOW = new Date('2026-12-10T12:00:00Z');
const day = (n: number) => new Date(NOW.getTime() + n * 24 * 60 * 60 * 1000).toISOString();

const grant = (id: string, lastUsedAt: string): OAuthGrantSummary => ({
  id,
  clientName: `program ${id}`,
  clientUri: null,
  startedAt: day(-30),
  lastUsedAt,
});

const token = (id: string, over: Partial<TokenSummary> = {}): TokenSummary => ({
  id,
  name: `token ${id}`,
  prefix: 'sk_abcd',
  createdAt: day(-30),
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: day(60),
  ...over,
});

const service = (slug: string, state: ServiceState): Service => ({
  slug,
  name: slug,
  description: '',
  tools: [],
  state,
});

const ids = (agents: Agent[]) => agents.map((a) => a.id);

describe('toAgents', () => {
  it('lists the allowed programs, then the tokens', () => {
    const agents = toAgents([grant('g', day(-2))], [token('t', { lastUsedAt: day(-1) })], NOW);
    expect(agents).toEqual([
      { id: 'browser:g', name: 'program g', via: 'browser', lastUsedAt: day(-2) },
      { id: 'token:t', name: 'token t', via: 'token', lastUsedAt: day(-1) },
    ]);
  });

  it('keeps the ids apart when both kinds have the same one', () => {
    const agents = toAgents([grant('1', day(-1))], [token('1')], NOW);
    expect(new Set(ids(agents)).size).toBe(2);
  });

  it('leaves out revoked and expired tokens', () => {
    const tokens = [
      token('revoked', { revokedAt: day(-1) }),
      token('expired', { expiresAt: day(-1) }),
      token('expiring-now', { expiresAt: day(0) }),
      token('live'),
    ];
    expect(ids(toAgents([], tokens, NOW))).toEqual(['token:live']);
  });

  it('puts the last used first within each kind, and the never used at the end', () => {
    const agents = toAgents(
      [grant('old', day(-9)), grant('new', day(-1))],
      [token('never'), token('old', { lastUsedAt: day(-5) }), token('new', { lastUsedAt: day(0) })],
      NOW,
    );
    expect(ids(agents)).toEqual([
      'browser:new',
      'browser:old',
      'token:new',
      'token:old',
      'token:never',
    ]);
  });

  it('gives the expiry only of a token that expires within 14 days', () => {
    const agents = toAgents(
      [],
      [token('soon', { expiresAt: day(14) }), token('later', { expiresAt: day(15) })],
      NOW,
    );
    expect(agents.map((a) => [a.id, a.expiresAt])).toEqual([
      ['token:soon', day(14)],
      ['token:later', undefined],
    ]);
    expect(agents[1]).not.toHaveProperty('expiresAt');
  });

  it('gives the agents of the list that is loaded', () => {
    expect(ids(toAgents(undefined, [token('t')], NOW))).toEqual(['token:t']);
    expect(ids(toAgents([grant('g', day(-1))], undefined, NOW))).toEqual(['browser:g']);
    expect(toAgents(undefined, undefined, NOW)).toEqual([]);
  });
});

const of = (
  services: Service[] | undefined,
  agents: Agent[] | undefined,
  loading = false,
): Headline => headline({ services, agents, loading });

describe('headline', () => {
  const agent: Agent = { id: 'token:t', name: 't', via: 'token', lastUsedAt: null };
  const ready = service('ready', 'ready');
  const shared = service('shared', 'shared');
  const missing = service('missing', 'missing');
  const expired = service('expired', 'expired');
  const unknown = service('unknown', 'unknown');

  it.each<[string, Service[] | undefined, Agent[] | undefined]>([
    ['the services', undefined, [agent]],
    ['the agents', [ready], undefined],
    ['the rest of the agents', [missing], [agent]],
  ])('says that it is loading while %s are awaited', (_name, services, agents) => {
    expect(of(services, agents, true)).toEqual({ kind: 'loading' });
  });

  it.each<[string, Agent[] | undefined, boolean]>([
    ['no agent', [], false],
    ['agents', [agent], false],
    ['agents not known', undefined, false],
    ['agents that still load', undefined, true],
  ])('says that there are no services, with %s', (_name, agents, loading) => {
    expect(of([], agents, loading)).toEqual({ kind: 'noServices' });
  });

  it('asks for a first agent, whatever the services wait for', () => {
    expect(of([missing, unknown], [])).toEqual({ kind: 'firstAgent' });
  });

  it('asks to sign in to the services that wait for it', () => {
    expect(of([ready, missing, shared, expired], [agent])).toEqual({
      kind: 'signIn',
      services: [missing, expired],
    });
  });

  it('is ready when every service is ready or shared', () => {
    expect(of([ready, shared], [agent])).toEqual({ kind: 'ready' });
  });

  it.each<[string, Service[] | undefined, Agent[] | undefined]>([
    ['the services are not known', undefined, []],
    ['the agents are not known', [missing], undefined],
    ['a state is not known', [missing, unknown], [agent]],
  ])('claims nothing when %s', (_name, services, agents) => {
    expect(of(services, agents)).toEqual({ kind: 'unknown' });
  });
});

const slugs = (services: Service[]) => services.map((s) => s.slug);

describe('pickServices', () => {
  const list = [
    service('a', 'ready'),
    service('b', 'missing'),
    service('c', 'shared'),
    service('d', 'expired'),
    service('e', 'unknown'),
    service('f', 'ready'),
    service('g', 'missing'),
  ];
  it('takes first those that wait for a sign-in, then the others, six in all', () => {
    expect(slugs(pickServices(list))).toEqual(['b', 'd', 'g', 'a', 'c', 'e']);
  });

  it('takes no more than asked for', () => {
    expect(slugs(pickServices(list, 2))).toEqual(['b', 'd']);
  });

  it('takes all of a shorter list', () => {
    expect(slugs(pickServices(list.slice(0, 2)))).toEqual(['b', 'a']);
  });
});

function ask(status: number) {
  const asked = { times: 0 };
  server.use(
    http.get('/api/oauth/grants', () => {
      asked.times += 1;
      return HttpResponse.json({ error: { code: 'x', message: 'x' } }, { status });
    }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: 2, retryDelay: 0 } } });
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useGrants(), { wrapper });
  return { result, asked };
}

describe('useGrants', () => {
  it('answers null, asked once, when sign-in through the browser is off (404)', async () => {
    const { result, asked } = ask(404);
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBeNull();
    expect(asked.times).toBe(1);
  });

  it("fails on another error, after the app's retries", async () => {
    const { result, asked } = ask(500);
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(asked.times).toBe(3);
  });
});
