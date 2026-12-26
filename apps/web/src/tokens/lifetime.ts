import type { TokenSummary } from '@mcp/contracts';

const DAY_MS = 24 * 60 * 60 * 1000;

/** Tokens within this many days of their expiry are called out on the pages. */
const EXPIRING_SOON_DAYS = 14;

/** A token that still works: not revoked and not expired. */
export function isLive(token: TokenSummary, now: Date): boolean {
  return token.revokedAt === null && new Date(token.expiresAt).getTime() > now.getTime();
}

/** Live tokens (not revoked, not expired) that expire within 14 days. */
export function expiringSoon(tokens: TokenSummary[], now: Date): TokenSummary[] {
  return tokens.filter(
    (token) =>
      isLive(token, now) &&
      new Date(token.expiresAt).getTime() - now.getTime() <= EXPIRING_SOON_DAYS * DAY_MS,
  );
}

/** Whole days until the expiry: 0 on the last one. */
export function daysLeft(expiresAt: string, now: Date): number {
  return Math.floor((Date.parse(expiresAt) - now.getTime()) / DAY_MS);
}
