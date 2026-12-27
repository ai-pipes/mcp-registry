const KEY = 'mcp-sign-in-place';

/** Longer than the server waits for an answer of the service: a late one is refused, and that is told. */
const BELIEVED_MS = 30 * 60_000;

const PLACES = ['home', 'guide'] as const;
/** A part of Home where a sign-in at the service's own page began. Tools is where all others end. */
export type SignInPlace = (typeof PLACES)[number];

/** Drops what is remembered. */
export function forgetSignInPlace(): void {
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // Nothing is remembered then.
  }
}

/** Right before the page leaves for the service. Undefined: elsewhere, so an earlier place is over. */
export function rememberSignInPlace(place: SignInPlace | undefined): void {
  forgetSignInPlace();
  if (!place) return;
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ place, at: Date.now() }));
  } catch {
    // The person comes back to Tools.
  }
}

/** Where the sign-in that is being answered began. A word of ours, never an address to go to. */
export function signInPlace(): SignInPlace | null {
  try {
    const stored: unknown = JSON.parse(sessionStorage.getItem(KEY) ?? 'null');
    if (typeof stored !== 'object' || stored === null) return null;
    const { place, at } = stored as { place?: unknown; at?: unknown };
    if (typeof at !== 'number' || Math.abs(Date.now() - at) > BELIEVED_MS) return null;
    return PLACES.find((p) => p === place) ?? null;
  } catch {
    return null;
  }
}
