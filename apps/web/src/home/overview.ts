import type { OAuthGrantSummary, TokenSummary } from '@mcp/contracts';
import type { Service } from '../tools/services.ts';
import { expiringSoon, newestByName } from '../tokens/lifetime.ts';

export interface Agent {
  id: string;
  name: string;
  /** `browser`: a program the person allowed on the consent page. */
  via: 'browser' | 'token';
  lastUsedAt: string | null;
  /** Set only when the token expires soon. */
  expiresAt?: string;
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
  }));
  const newest = newestByName(tokens ?? [], now);
  const soon = new Set(expiringSoon(newest, now).map((t) => t.id));
  const live = newest.map((t): Agent => {
    const agent: Agent = {
      id: `token:${t.id}`,
      name: t.name,
      via: 'token',
      lastUsedAt: t.lastUsedAt,
    };
    if (soon.has(t.id)) agent.expiresAt = t.expiresAt;
    return agent;
  });
  return [...byLastUse(programs), ...byLastUse(live)];
}

export type Headline =
  | { kind: 'loading' | 'unknown' | 'noServices' | 'firstAgent' | 'ready' }
  | { kind: 'signIn'; services: Service[] };

export const needsSignIn = ({ state }: Service) => state === 'missing' || state === 'expired';

/** `undefined` means not known, and the headline claims nothing that rests on it. */
export function headline({
  services,
  agents,
  loading,
}: {
  services: Service[] | undefined;
  agents: Agent[] | undefined;
  loading: boolean;
}): Headline {
  // Rests on the services alone, so it does not wait for the agents.
  if (services?.length === 0) return { kind: 'noServices' };
  if (loading) return { kind: 'loading' };
  if (services === undefined) return { kind: 'unknown' };
  if (agents === undefined) return { kind: 'unknown' };
  if (agents.length === 0) return { kind: 'firstAgent' };
  if (services.some((s) => s.state === 'unknown')) return { kind: 'unknown' };
  const waiting = services.filter(needsSignIn);
  return waiting.length > 0 ? { kind: 'signIn', services: waiting } : { kind: 'ready' };
}

/**
 * Those that wait for a sign-in first, then the others, each in the order given. The service `keep`
 * is among them in any case, if need be as the last one.
 */
export function pickServices(services: Service[], limit = 6, keep?: string): Service[] {
  const ordered = [...services.filter(needsSignIn), ...services.filter((s) => !needsSignIn(s))];
  const kept = ordered.slice(limit).find(({ slug }) => slug === keep);
  return kept ? [...ordered.slice(0, limit - 1), kept] : ordered.slice(0, limit);
}
