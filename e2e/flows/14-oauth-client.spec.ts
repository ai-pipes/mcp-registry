// Scenario 14: an MCP client signs a person in through the gateway's own OAuth server. The client
// is registered (RFC 7591) with a loopback redirect URI served by the control process; the browser
// opens the authorization URL, the person signs in by link and decides on the consent page, and the
// browser lands on the client's redirect URI. The client's side (the token exchange, /mcp) is made
// outside the browser, with Playwright's request context, as a real client would.
//
// The access and refresh tokens are registered with the guard: no response the browser received
// carries them. The authorization code is not: it reaches the client in the redirect URI's query by
// the protocol (the browser's own navigation to /cb carries it), which the guard's URL scan would
// rightly report; it is single-use instead, which the flow checks.
import { createHash, randomBytes } from 'node:crypto';
import type { APIRequestContext, APIResponse, Page } from '@playwright/test';
import {
  expect,
  strings,
  test,
  control,
  getStacks,
  newPerson,
  signInWith,
  shellReady,
  leave,
  openDocument,
} from './fixtures.ts';

const o = strings.oauth;

const base64url = (b: Buffer) => b.toString('base64url');

/** A PKCE pair (RFC 7636, S256) and a state, made here as a client makes them. */
function pkce() {
  const verifier = base64url(randomBytes(32));
  const challenge = base64url(createHash('sha256').update(verifier).digest());
  return { verifier, challenge, state: base64url(randomBytes(16)) };
}

function authorizeURL(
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

/** tools/list on /mcp with a bearer, from outside the browser. */
function toolsList(request: APIRequestContext, base: string, bearer: string) {
  return request.post(`${base}/mcp`, {
    headers: {
      Authorization: `Bearer ${bearer}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    },
    data: { jsonrpc: '2.0', id: 1, method: 'tools/list' },
  });
}

/** The JSON body of an answer, as an unknown value read by `at`. */
async function body(res: APIResponse): Promise<unknown> {
  const parsed: unknown = JSON.parse(await res.text());
  return parsed;
}

/** The value at `path` in `v` (undefined when a step is not an object or an array). */
function at(v: unknown, ...path: (string | number)[]): unknown {
  let cur = v;
  for (const key of path) {
    if (typeof cur !== 'object' || cur === null) return undefined;
    const next: unknown = Reflect.get(cur, key);
    cur = next;
  }
  return cur;
}

/** The string at `path` in `v`, or a failure. */
function stringAt(v: unknown, ...path: (string | number)[]): string {
  const x = at(v, ...path);
  if (typeof x !== 'string') throw new Error(`no string at ${path.join('.')}`);
  return x;
}

/** The issuer the gateway's authorization server metadata names. */
async function issuerOf(request: APIRequestContext, base: string): Promise<string> {
  const res = await request.get(`${base}/.well-known/oauth-authorization-server`);
  expect(res.status()).toBe(200);
  return stringAt(await body(res), 'issuer');
}

/**
 * The decision's answer carries the client's redirect URI and the page leaves for it at once: its
 * body may be lost to that navigation by design (it is listed, and it is read by the page first).
 */
function allowDecisionLoss(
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

test('an MCP client gets a code through sign-in and consent, its token opens /mcp, and revoking it on the Tokens page ends it', async ({
  page,
  request,
  guard,
}) => {
  allowDecisionLoss(guard, page);
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const issuer = await issuerOf(request, base);
  const suffix = Math.random().toString(36).slice(2, 8);
  const clientName = `Flow Client ${suffix}`;
  const client = await control.oauthClient('plain', clientName);
  expect(client.redirectUri).toMatch(/^http:\/\/127\.0\.0\.1:\d+\/cb$/);
  const person = await newPerson('plain', `OAuth Person ${suffix}`, false);
  const p = pkce();

  // The client opens the authorization URL; signed out, the person sees the sign-in page there.
  await openDocument(page, authorizeURL(base, client, p));
  await expect(page).toHaveURL(/\/consent\?request=/);
  await expect(page.getByRole('heading', { name: strings.login.title })).toBeVisible();

  // Signing in by link in the same tab continues with the consent page of that request.
  const code = person.link.split('#link=')[1];
  if (code !== undefined) guard.secret(code, 'the sign-in link code');
  await openDocument(page, person.link);
  await page.getByRole('button', { name: strings.login.switchConfirm }).click();
  await expect(
    page.getByRole('heading', { level: 1, name: o.consentTitle(clientName) }),
  ).toBeVisible();
  await expect(page.getByText(o.signedInAs(person.name))).toBeVisible();
  await expect(page.getByText(o.redirectsTo(new URL(client.redirectUri).host))).toBeVisible();

  // Allow: the browser goes to the client's redirect URI with the code, the state and the issuer.
  await leave(page, () => page.getByRole('button', { name: o.allow }).click());
  await page.waitForURL((u) => u.href.startsWith(`${client.redirectUri}?`));
  await expect(page.getByRole('heading', { name: 'E2E client' })).toBeVisible();
  const cb = await control.lastCallback(client.clientId);
  expect(cb.error).toBe('');
  expect(cb.state).toBe(p.state);
  expect(cb.iss).toBe(issuer);
  expect(issuer).toBe(base);
  expect(cb.code).toMatch(/^oac_[A-Za-z0-9_-]{20,}$/);
  expect(new URL(page.url()).searchParams.get('code')).toBe(cb.code); // what the browser carried

  // The client exchanges the code (with its verifier) for the pair.
  const exchange = () =>
    request.post(`${base}/oauth/token`, {
      form: {
        grant_type: 'authorization_code',
        code: cb.code,
        redirect_uri: client.redirectUri,
        client_id: client.clientId,
        code_verifier: p.verifier,
        resource: `${base}/mcp`,
      },
    });
  const tokenRes = await exchange();
  expect(tokenRes.status()).toBe(200);
  const tokens = await body(tokenRes);
  const access = stringAt(tokens, 'access_token');
  const refresh = stringAt(tokens, 'refresh_token');
  guard.secret(access, 'the OAuth access token');
  guard.secret(refresh, 'the OAuth refresh token');
  expect(access).toMatch(/^oat_[A-Za-z0-9_-]{20,}$/);
  expect(refresh).toMatch(/^ort_[A-Za-z0-9_-]{20,}$/);
  expect(at(tokens, 'token_type')).toBe('Bearer');
  expect(at(tokens, 'scope')).toBe('mcp');
  // The code is single-use.
  expect((await exchange()).status()).toBe(400);

  // The access token opens /mcp.
  const listed = await toolsList(request, base, access);
  expect(listed.status()).toBe(200);
  const listedTools = at(await body(listed), 'result', 'tools');
  if (!Array.isArray(listedTools)) throw new Error('tools/list answered no tools');
  const names = listedTools.map((t: unknown) => stringAt(t, 'name')).toSorted();
  // The four meta-tools and the three skill tools (CHANGELOG, Unreleased: /mcp lists seven tools).
  expect(names).toEqual([
    'call_tool',
    'describe_tool',
    'get_skill',
    'list_folders',
    'list_servers',
    'search_skills',
    'search_tools',
  ]);
  expect((await toolsList(request, base, `${access}x`)).status()).toBe(401); // negative control

  const grants = await control.audit('plain', { actor: person.sub, action: 'oauth.grant' });
  expect(grants).toHaveLength(1);

  // The Tokens page lists the client under "Connected clients"; Revoke asks first.
  await openDocument(page, `${base}/tokens`);
  await shellReady(page);
  const section = page.getByRole('region', { name: o.clients.title });
  const row = section.getByRole('row', { name: new RegExp(clientName) });
  await expect(row).toBeVisible();
  await row.getByRole('button', { name: o.clients.revoke }).click();
  const confirm = page.getByRole('alertdialog');
  await expect(confirm.getByText(o.clients.revokeDescription(clientName))).toBeVisible();
  await confirm.getByRole('button', { name: o.clients.revoke }).click();
  await expect(page.getByText(o.clients.revokedToast)).toBeVisible();
  await expect(section.getByText(o.clients.empty)).toBeVisible();

  // The same access token is refused now, with the challenge that points a client at the metadata;
  // the refresh token is dead too.
  const refused = await toolsList(request, base, access);
  expect(refused.status()).toBe(401);
  expect(refused.headers()['www-authenticate']).toContain(
    `resource_metadata="${base}/.well-known/oauth-protected-resource/mcp"`,
  );
  const renewed = await request.post(`${base}/oauth/token`, {
    form: { grant_type: 'refresh_token', refresh_token: refresh, client_id: client.clientId },
  });
  expect(renewed.status()).toBe(400);
  expect(at(await body(renewed), 'error')).toBe('invalid_grant');

  const revokes = await control.audit('plain', { actor: person.sub, action: 'oauth.revoke' });
  expect(revokes).toHaveLength(1);
});

test('Deny sends the browser back to the client with access_denied and the same state, and issues nothing', async ({
  page,
  request,
  guard,
}) => {
  allowDecisionLoss(guard, page);
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const issuer = await issuerOf(request, base);
  const suffix = Math.random().toString(36).slice(2, 8);
  const clientName = `Denied Client ${suffix}`;
  const client = await control.oauthClient('plain', clientName);
  const person = await newPerson('plain', `Careful Person ${suffix}`, false);
  const p = pkce();

  // Already signed in, the person goes straight to the consent page.
  await signInWith(page, person.link);
  await openDocument(page, authorizeURL(base, client, p));
  await expect(
    page.getByRole('heading', { level: 1, name: o.consentTitle(clientName) }),
  ).toBeVisible();
  await leave(page, () => page.getByRole('button', { name: o.deny }).click());
  await page.waitForURL((u) => u.href.startsWith(`${client.redirectUri}?`));
  await expect(page.getByRole('heading', { name: 'E2E client' })).toBeVisible();
  expect(await control.lastCallback(client.clientId)).toEqual({
    code: '',
    state: p.state,
    iss: issuer,
    error: 'access_denied',
  });

  expect(await control.audit('plain', { actor: person.sub, action: 'oauth.deny' })).toHaveLength(1);
  expect(await control.audit('plain', { actor: person.sub, action: 'oauth.grant' })).toHaveLength(
    0,
  );

  // Nothing to revoke: the Tokens page has no connected client.
  await openDocument(page, `${base}/tokens`);
  await shellReady(page);
  await expect(
    page.getByRole('region', { name: o.clients.title }).getByText(o.clients.empty),
  ).toBeVisible();
});
