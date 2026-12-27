import type { OAuthGrantSummary, ReviewItem, TokenSummary, UsageResponse } from '@mcp/contracts';
import { signInExpired, type Service } from '../tools/services.ts';
import { expiringSoon, newestByName } from '../tokens/lifetime.ts';
import { totals } from '../components/calls/bar.ts';

export interface Agent {
  id: string;
  name: string;
  /** `browser`: a program the person allowed on the consent page. */
  via: 'browser' | 'token';
  lastUsedAt: string | null;
  /** The server has seen it: it signed in through the browser, or its token was used. */
  seen: boolean;
}

/** Last used first, never used last. */
function byLastUse(agents: Agent[]): Agent[] {
  const at = ({ lastUsedAt }: Agent) => (lastUsedAt === null ? 0 : Date.parse(lastUsedAt));
  return agents.toSorted((a, b) => at(b) - at(a));
}

/**
 * The allowed programs, then the live tokens, one for each name. A list that is not loaded adds nothing: the result is
 * then partial, and an empty one does not mean that the person has no agents.
 */
export function toAgents(
  grants: OAuthGrantSummary[] | undefined,
  tokens: TokenSummary[] | undefined,
  now: Date,
): Agent[] {
  const programs = (grants ?? []).map((g): Agent => ({
    id: `browser:${g.id}`,
    name: g.clientName,
    via: 'browser',
    lastUsedAt: g.lastUsedAt,
    seen: true,
  }));
  const live = newestByName(tokens ?? [], now).map((t): Agent => ({
    id: `token:${t.id}`,
    name: t.name,
    via: 'token',
    lastUsedAt: t.lastUsedAt,
    seen: t.lastUsedAt !== null,
  }));
  return [...byLastUse(programs), ...byLastUse(live)];
}

const needsSignIn = ({ state }: Service) => state === 'missing' || signInExpired(state);

/** Something only the person can do. */
export type Need =
  /** All problems of the gateway are one: an administrator goes to Overview. */
  | { kind: 'gateway'; count: number }
  | { kind: 'signIn'; service: Service }
  | { kind: 'token'; token: TokenSummary }
  | { kind: 'review'; review: ReviewItem };

/**
 * All that waits for the person: the problems of the gateway, expired sign-ins, tokens that expire
 * soon (the soonest first), reviews. A service the person never connected is none. Undefined while
 * one of these is not known; a person who may not review is known to have no `reviews`, a member no
 * `problems`.
 */
export function toNeeds(from: {
  services: Service[];
  tokens: TokenSummary[];
  reviews: ReviewItem[];
  problems: number;
  now: Date;
}): Need[];
export function toNeeds(from: {
  services: Service[] | undefined;
  tokens: TokenSummary[] | undefined;
  reviews: ReviewItem[] | undefined;
  problems: number | undefined;
  now: Date;
}): Need[] | undefined;
export function toNeeds({
  services,
  tokens,
  reviews,
  problems,
  now,
}: {
  services: Service[] | undefined;
  tokens: TokenSummary[] | undefined;
  reviews: ReviewItem[] | undefined;
  problems: number | undefined;
  now: Date;
}): Need[] | undefined {
  if (!services || !tokens || !reviews || problems === undefined) return undefined;
  const soon = expiringSoon(newestByName(tokens, now), now).toSorted(
    (a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt),
  );
  return [
    ...(problems > 0 ? [{ kind: 'gateway' as const, count: problems }] : []),
    ...services
      .filter(({ state }) => signInExpired(state))
      .map((service): Need => ({ kind: 'signIn', service })),
    ...soon.map((token): Need => ({ kind: 'token', token })),
    ...reviews.map((review): Need => ({ kind: 'review', review })),
  ];
}

/** What Home says first. */
export type View =
  | { kind: 'loading' | 'unknown' | 'noServices' | 'guide' | 'noAgent' | 'calm' }
  | { kind: 'needs'; count: number };

/**
 * `undefined` means not known (`Loaded.known`), and nothing is claimed that rests on it. Only the
 * guide rests on `usage`: without it nobody can tell whether the person is new.
 */
export function view({
  services,
  agents,
  usage,
  needs,
  loading,
}: {
  services?: Service[] | undefined;
  agents?: Agent[] | undefined;
  usage?: UsageResponse | undefined;
  needs?: Need[] | undefined;
  loading: boolean;
}): View {
  // Rests on the services alone, so it does not wait for the rest.
  if (services?.length === 0) return { kind: 'noServices' };
  if (loading) return { kind: 'loading' };
  if (!services || !agents) return { kind: 'unknown' };
  if (usage && !usage.hasCalls) return { kind: 'guide' };
  if (agents.length === 0) return { kind: 'noAgent' };
  if (!needs || services.some((s) => s.state === 'unknown')) return { kind: 'unknown' };
  return needs.length > 0 ? { kind: 'needs', count: needs.length } : { kind: 'calm' };
}

/** Which steps of the guide are done. A token that was created but never used connects nothing. */
export function guideSteps({
  agents,
  services,
  skippedServices,
}: {
  agents: Agent[];
  services: Service[];
  skippedServices: boolean;
}): { agent: boolean; services: boolean } {
  return {
    agent: agents.some(({ seen }) => seen),
    services:
      skippedServices || services.every(({ state }) => state === 'ready' || state === 'shared'),
  };
}

/**
 * What at least half of the week's failures come from, or null. A sign-in is named only while the
 * service still waits for it, and only a service the person sees: the log also has names an agent
 * made up and services that are hidden from the person.
 */
export function mainReason(
  usage: UsageResponse,
  services: Service[],
): { kind: 'signIn'; service: Service; count: number } | { kind: 'timeout'; count: number } | null {
  const { failed } = totals(usage);
  if (failed === 0) return null;
  const isMain = (count: number) => count * 2 >= failed;

  const waiting = new Map(services.filter(needsSignIn).map((s) => [s.slug, s]));
  for (const { server, signIn } of usage.servers) {
    const service = waiting.get(server);
    if (service && isMain(signIn)) return { kind: 'signIn', service, count: signIn };
  }
  const timeouts = usage.servers.reduce((sum, { timeout }) => sum + timeout, 0);
  return isMain(timeouts) ? { kind: 'timeout', count: timeouts } : null;
}
