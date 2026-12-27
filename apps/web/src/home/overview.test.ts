import type { OAuthGrantSummary, TokenSummary, UsageResponse } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { reviewItem } from '../../test/fixtures.ts';
import type { Service, ServiceState } from '../tools/services.ts';
import {
  guideSteps,
  headline,
  mainReason,
  pickServices,
  toAgents,
  toNeeds,
  view,
  type Agent,
  type Headline,
  type Need,
  type View,
} from './overview.ts';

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
      { id: 'browser:g', name: 'program g', via: 'browser', lastUsedAt: day(-2), seen: true },
      { id: 'token:t', name: 'token t', via: 'token', lastUsedAt: day(-1), seen: true },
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

  it('the server has seen an allowed program, and a token only once it was used', () => {
    const tokens = [token('used', { lastUsedAt: day(-1) }), token('created')];
    const agents = toAgents([grant('g', day(-2))], tokens, NOW);
    expect(agents.map((a) => [a.id, a.seen])).toEqual([
      ['browser:g', true],
      ['token:used', true],
      ['token:created', false],
    ]);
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
  const agent: Agent = { id: 'token:t', name: 't', via: 'token', lastUsedAt: null, seen: false };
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

describe('toNeeds', () => {
  const none = { services: [], tokens: [], reviews: [], now: NOW };

  it('an expired sign-in is one, a service never connected is not', () => {
    const services = (['missing', 'expired', 'ready', 'shared', 'unknown'] as const).map((s) =>
      service(s, s),
    );
    expect(toNeeds({ ...none, services })).toEqual([{ kind: 'signIn', service: services[1] }]);
  });

  it('live tokens that expire within 14 days are, the soonest first', () => {
    const tokens = [
      token('later', { expiresAt: day(15) }),
      token('fortnight', { expiresAt: day(14) }),
      token('tomorrow', { expiresAt: day(1) }),
      token('expired', { expiresAt: day(-1) }),
      token('revoked', { expiresAt: day(1), revokedAt: day(-1) }),
    ];
    expect(toNeeds({ ...none, tokens })).toEqual([
      { kind: 'token', token: tokens[2] },
      { kind: 'token', token: tokens[1] },
    ]);
  });

  it('a token replaced by a newer one is none', () => {
    const tokens = [
      token('old', { name: 'laptop', expiresAt: day(1) }),
      token('new', { name: 'laptop', createdAt: day(-1) }),
    ];
    expect(toNeeds({ ...none, tokens })).toEqual([]);
  });

  it('lists the sign-ins, the tokens, then every review', () => {
    const reviews = Array.from({ length: 7 }, () => reviewItem());
    const needs = toNeeds({
      services: [service('a', 'expired')],
      tokens: [token('t', { expiresAt: day(1) })],
      reviews,
      now: NOW,
    });
    expect(needs?.map((n) => n.kind)).toEqual(['signIn', 'token', ...reviews.map(() => 'review')]);
  });

  it.each(['services', 'tokens', 'reviews'] as const)('are not known without the %s', (part) => {
    const all = { ...none, services: [service('a', 'expired')] };
    expect(toNeeds({ ...all, [part]: undefined })).toBeUndefined();
  });
});

const usage = (over: Partial<UsageResponse> = {}): UsageResponse => ({
  hasCalls: true,
  days: [],
  servers: [],
  ...over,
});

describe('view', () => {
  const agent: Agent = { id: 'token:t', name: 't', via: 'token', lastUsedAt: null, seen: false };
  const need: Need = { kind: 'signIn', service: service('expired', 'expired') };
  const newcomer = usage({ hasCalls: false });
  const calm = {
    services: [service('a', 'ready'), service('b', 'shared')],
    agents: [agent],
    usage: usage(),
    needs: [],
    loading: false,
  };
  type Data = Parameters<typeof view>[0];

  it.each<[string, Partial<Data>, View]>([
    ['nothing waits', {}, { kind: 'calm' }],
    ['a service was never connected', { services: [service('m', 'missing')] }, { kind: 'calm' }],
    ['something waits', { needs: [need] }, { kind: 'needs', count: 1 }],
    [
      'more waits than a page lists',
      { needs: Array.from({ length: 12 }, () => need) },
      { kind: 'needs', count: 12 },
    ],
    ['no agent is left', { agents: [], needs: [need] }, { kind: 'noAgent' }],
    ['there was never a call', { usage: newcomer, agents: [], needs: [need] }, { kind: 'guide' }],
    ['an agent has made no call yet', { usage: newcomer }, { kind: 'guide' }],
    ['a part still loads', { usage: newcomer, loading: true }, { kind: 'loading' }],
    [
      'there are no services, whatever else loads',
      { services: [], agents: undefined, usage: undefined, needs: undefined, loading: true },
      { kind: 'noServices' },
    ],
    [
      'there are no services for a newcomer',
      { services: [], usage: newcomer },
      { kind: 'noServices' },
    ],
  ])('%s', (_name, data, expected) => {
    expect(view({ ...calm, ...data })).toEqual(expected);
  });

  it.each<[string, Partial<Data>]>([
    ['the services', { services: undefined }],
    ['the services of a newcomer', { services: undefined, usage: newcomer }],
    ['the agents', { agents: undefined }],
    ['the agents of a newcomer', { agents: undefined, usage: newcomer }],
    ['the needs', { needs: undefined }],
    ['the state of a service', { services: [service('u', 'unknown')] }],
    [
      'the state of a service beside a need',
      { services: [service('u', 'unknown')], needs: [need] },
    ],
  ])('claims nothing without %s', (_name, data) => {
    expect(view({ ...calm, ...data })).toEqual({ kind: 'unknown' });
  });

  it.each<[string, Partial<Data>, View]>([
    ['no agent', { agents: [] }, { kind: 'noAgent' }],
    ['needs', { needs: [need] }, { kind: 'needs', count: 1 }],
    ['nothing that waits', {}, { kind: 'calm' }],
  ])(
    'without the statistics there is no guide, only what is known: %s',
    (_name, data, expected) => {
      expect(view({ ...calm, ...data, usage: undefined })).toEqual(expected);
    },
  );

  it('neither the guide nor "no agent" waits for the needs to be known', () => {
    const data = { ...calm, needs: undefined, agents: [] };
    expect(view({ ...data, usage: newcomer })).toEqual({ kind: 'guide' });
    expect(view(data)).toEqual({ kind: 'noAgent' });
  });

  it('a person whose tokens have all expired has no agent', () => {
    const agents = toAgents([], [token('t', { expiresAt: day(-1), lastUsedAt: day(-2) })], NOW);
    expect(view({ ...calm, agents })).toEqual({ kind: 'noAgent' });
  });
});

const steps = (agents: Agent[], states: ServiceState[], skippedServices = false) =>
  guideSteps({ agents, services: states.map((s) => service(s, s)), skippedServices });

describe('guideSteps', () => {
  const [created] = toAgents([], [token('t')], NOW);

  it('the agent is connected once the server has seen one', () => {
    expect(steps([], []).agent).toBe(false);
    expect(steps([created!], []).agent).toBe(false);
    expect(steps([created!, { ...created!, id: 'token:u', seen: true }], []).agent).toBe(true);
  });

  it.each<[ServiceState[], boolean]>([
    [['ready', 'shared'], true],
    [['ready', 'missing'], false],
    [['expired'], false],
    [['unknown'], false],
  ])('the services %j are done: %s', (states, done) => {
    expect(steps([], states).services).toBe(done);
  });

  it('the services are done when skipped', () => {
    expect(steps([], ['missing'], true)).toEqual({ agent: false, services: true });
  });
});

const row = (server: string, failed: number, signIn = 0, timeout = 0) => ({
  server,
  calls: 20,
  failed,
  signIn,
  timeout,
});

/** The failures of the week are told by the days: the list of servers may be cut. */
const failures = (failed: number, ...servers: UsageResponse['servers']) =>
  usage({
    days: [
      { day: '2026-12-09', calls: 50, failed: failed - 1 },
      { day: '2026-12-10', calls: 50, failed: 1 },
    ],
    servers,
  });

/** A week of failed calls of one service. */
const split = (signIn: number, timeout: number) =>
  failures(signIn + timeout, row('jira', signIn + timeout, signIn, timeout));

describe('mainReason', () => {
  const jira = service('jira', 'expired');
  const docs = service('docs', 'missing');

  it('names nothing without a failure', () => {
    const none = usage({
      days: [{ day: '2026-12-10', calls: 5, failed: 0 }],
      servers: [row('jira', 0)],
    });
    expect(mainReason(none, [jira])).toBeNull();
    expect(mainReason(usage(), [jira])).toBeNull();
  });

  it.each([
    [10, 5, true],
    [11, 5, false],
  ])('of %i failures %i for a sign-in: named %s', (failed, signIn, named) => {
    const expected = named ? { kind: 'signIn', service: jira, count: signIn } : null;
    expect(mainReason(failures(failed, row('jira', failed, signIn)), [jira])).toEqual(expected);
  });

  it.each([
    [10, 5, true],
    [11, 5, false],
  ])('of %i failures %i for the time, over all services: named %s', (failed, timeout, named) => {
    const u = failures(failed, row('jira', failed - 2, 0, timeout - 2), row('hidden', 2, 0, 2));
    expect(mainReason(u, [jira])).toEqual(named ? { kind: 'timeout', count: timeout } : null);
  });

  it('counts the failures of servers that are not in the list', () => {
    expect(mainReason(failures(100, row('jira', 10, 10)), [jira])).toBeNull();
  });

  it.each<[ServiceState, boolean]>([
    ['expired', true],
    ['missing', true],
    ['ready', false],
    ['shared', false],
    ['unknown', false],
  ])('a sign-in that is %s now is a reason: %s', (state, named) => {
    const now = service('jira', state);
    const reason = mainReason(failures(4, row('jira', 4, 4)), [now]);
    expect(reason).toEqual(named ? { kind: 'signIn', service: now, count: 4 } : null);
  });

  it('names no service that the person does not see', () => {
    expect(mainReason(failures(8, row('', 4, 4), row('hidden', 4, 4)), [jira])).toBeNull();
  });

  it('takes the service with the most failures, not the most used one', () => {
    const u = failures(6, row('docs', 3, 3), row('jira', 3, 3));
    expect(mainReason(u, [jira, docs])).toEqual({ kind: 'signIn', service: docs, count: 3 });
    const more = failures(7, row('docs', 3, 3), row('jira', 4, 4));
    expect(mainReason(more, [jira, docs])).toEqual({ kind: 'signIn', service: jira, count: 4 });
  });

  it('the greater of the two reasons, a sign-in when they are equal', () => {
    expect(mainReason(split(3, 3), [jira])).toEqual({ kind: 'signIn', service: jira, count: 3 });
    expect(mainReason(split(3, 4), [jira])).toEqual({ kind: 'timeout', count: 4 });
  });
});
