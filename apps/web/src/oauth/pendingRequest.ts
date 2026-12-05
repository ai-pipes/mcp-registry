const KEY = 'mcp.oauthRequest';

/** How long a remembered request is believed: the server keeps a pending authorization 10 minutes. */
const REQUEST_TTL_MS = 10 * 60 * 1000;

/** The consent request a signed-out visitor arrived with, kept for a sign-in by link. */
export function rememberRequest(id: string): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ id, at: Date.now() }));
  } catch {
    // storage unavailable: the person starts the connection again
  }
}

/** Drops whatever is remembered. */
export function forgetRequest(): void {
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // nothing to drop
  }
}

/** Takes the remembered request out (used at most once); null when none or older than the TTL. */
export function takeRequest(): string | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    sessionStorage.removeItem(KEY);
    if (raw === null) return null;
    const stored: unknown = JSON.parse(raw);
    if (typeof stored !== 'object' || stored === null) return null;
    const { id, at } = stored as { id?: unknown; at?: unknown };
    if (typeof id !== 'string' || id === '' || typeof at !== 'number') return null;
    if (Date.now() - at > REQUEST_TTL_MS) return null;
    return id;
  } catch {
    return null;
  }
}
