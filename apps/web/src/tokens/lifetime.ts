import type { TokenSummary } from '@mcp/contracts';

const DAY_MS = 24 * 60 * 60 * 1000;

/** Tokens within this many days of their expiry are called out on the pages. */
const EXPIRING_SOON_DAYS = 14;

function later(a: string | null, b: string | null): string | null {
  if (a === null || b === null) return a ?? b;
  return Date.parse(a) > Date.parse(b) ? a : b;
}

/** A token that still works: not revoked and not expired. */
export function isLive(token: TokenSummary, now: Date): boolean {
  return token.revokedAt === null && new Date(token.expiresAt).getTime() > now.getTime();
}

/**
 * The newest live token of each name, with the last use of all live ones of that name. A rotation
 * leaves the replaced token alive for a while: it is the same agent, and needs no renewal.
 */
export function newestByName(tokens: TokenSummary[], now: Date): TokenSummary[] {
  const newest = new Map<string, TokenSummary>();
  for (const token of tokens.filter((t) => isLive(t, now))) {
    const other = newest.get(token.name);
    if (!other) {
      newest.set(token.name, token);
      continue;
    }
    const kept = Date.parse(token.createdAt) > Date.parse(other.createdAt) ? token : other;
    const lastUsedAt = later(token.lastUsedAt, other.lastUsedAt);
    newest.set(token.name, { ...kept, lastUsedAt });
  }
  return [...newest.values()];
}

/** Live tokens (not revoked, not expired) that expire within 14 days. */
export function expiringSoon(tokens: TokenSummary[], now: Date): TokenSummary[] {
  return tokens.filter(
    (token) =>
      isLive(token, now) &&
      new Date(token.expiresAt).getTime() - now.getTime() <= EXPIRING_SOON_DAYS * DAY_MS,
  );
}

/** Those that need a renewal: a token that a newer one of its name has replaced does not. */
export const toRenew = (tokens: TokenSummary[], now: Date): TokenSummary[] =>
  expiringSoon(newestByName(tokens, now), now);

/** Whole days until the expiry: 0 on the last one. */
export function daysLeft(expiresAt: string, now: Date): number {
  return Math.floor((Date.parse(expiresAt) - now.getTime()) / DAY_MS);
}
