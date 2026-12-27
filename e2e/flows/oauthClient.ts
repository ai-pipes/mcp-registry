// The client's side of a sign-in through the gateway's own OAuth server, as the flows play it.
import { createHash, randomBytes } from 'node:crypto';
import type { APIResponse, Page } from '@playwright/test';

const base64url = (b: Buffer) => b.toString('base64url');

/** A PKCE pair (RFC 7636, S256) and a state, made here as a client makes them. */
export function pkce() {
  const verifier = base64url(randomBytes(32));
  const challenge = base64url(createHash('sha256').update(verifier).digest());
  return { verifier, challenge, state: base64url(randomBytes(16)) };
}

export function authorizeURL(
  base: string,
  client: { clientId: string; redirectUri: string },
  p: { challenge: string; state: string },
): string {
  const q = new URLSearchParams({
    response_type: 'code',
    client_id: client.clientId,
    redirect_uri: client.redirectUri,
    code_challenge: p.challenge,
    code_challenge_method: 'S256',
    state: p.state,
    scope: 'mcp',
    resource: `${base}/mcp`,
  });
  return `${base}/oauth/authorize?${q.toString()}`;
}

/** The JSON body of an answer, as an unknown value read by `at`. */
export async function body(res: APIResponse): Promise<unknown> {
  const parsed: unknown = JSON.parse(await res.text());
  return parsed;
}

/** The value at `path` in `v` (undefined when a step is not an object or an array). */
export function at(v: unknown, ...path: (string | number)[]): unknown {
  let cur = v;
  for (const key of path) {
    if (typeof cur !== 'object' || cur === null) return undefined;
    const next: unknown = Reflect.get(cur, key);
    cur = next;
  }
  return cur;
}

/** The string at `path` in `v`, or a failure. */
export function stringAt(v: unknown, ...path: (string | number)[]): string {
  const x = at(v, ...path);
  if (typeof x !== 'string') throw new Error(`no string at ${path.join('.')}`);
  return x;
}

/**
 * The decision's answer carries the client's redirect URI and the page leaves for it at once: its
 * body may be lost to that navigation by design (it is listed, and it is read by the page first).
 */
export function allowDecisionLoss(
  guard: { allowLostBody: (p: Page, m: string, path: RegExp, why: string) => void },
  page: Page,
) {
  guard.allowLostBody(
    page,
    'POST',
    /^\/api\/oauth\/authorization\/decision$/,
    "the page navigates to the client's redirect URI the answer carries",
  );
}
