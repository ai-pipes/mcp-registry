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
import type { APIRequestContext } from '@playwright/test';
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
  toolsList,
} from './fixtures.ts';
import { allowDecisionLoss, at, authorizeURL, body, pkce, stringAt } from './oauthClient.ts';

const o = strings.oauth;

/** The issuer the gateway's authorization server metadata names. */
async function issuerOf(request: APIRequestContext, base: string): Promise<string> {
  const res = await request.get(`${base}/.well-known/oauth-authorization-server`);
  expect(res.status()).toBe(200);
  return stringAt(await body(res), 'issuer');
}

test('an MCP client gets a code through sign-in and consent, its token opens /mcp, and revoking it on My agents ends it', async ({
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
  await expect(page.getByText(person.name, { exact: true })).toBeVisible();
  await expect(page.getByText(new URL(client.redirectUri).host, { exact: true })).toBeVisible();
  await expect(page.getByText(o.unverifiedTitle)).toBeVisible();

  // Allow: the browser goes to the client's redirect URI with the code, the state and the issuer.
  await leave(page, () => page.getByRole('button', { name: o.allow }).click());
  await page.waitForURL((u) => u.href.startsWith(`${client.redirectUri}?`));
  await expect(page.getByRole('heading', { name: 'E2E client' })).toBeVisible();
  const cb = await control.lastCallback(client.clientId);
  expect(cb.error).toBe('');
  expect(cb.state).toBe(p.state);
  expect(cb.iss).toBe(issuer);
  expect(issuer).toBe(base);
  expect(/^oac_[A-Za-z0-9_-]{20,}$/.test(cb.code), 'the code has its form').toBe(true);
  const carried = new URL(page.url()).searchParams.get('code');
  expect(carried === cb.code, 'the browser carried the code').toBe(true);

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
  expect(/^oat_[A-Za-z0-9_-]{20,}$/.test(access), 'the access token has its form').toBe(true);
  expect(/^ort_[A-Za-z0-9_-]{20,}$/.test(refresh), 'the refresh token has its form').toBe(true);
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

  // My agents lists the client among those that signed in through the browser; Revoke asks first.
  await openDocument(page, `${base}/tokens`);
  await shellReady(page);
  const section = page.getByRole('region', { name: o.agents.title });
  const row = section.getByRole('row', { name: new RegExp(clientName) });
  await expect(row).toBeVisible();
  await row.getByRole('button', { name: o.agents.revokeAria(clientName) }).click();
  const confirm = page.getByRole('alertdialog', { name: o.agents.revokeTitle(clientName) });
  await expect(confirm.getByText(o.agents.revokeDescription)).toBeVisible();
  await confirm.getByRole('button', { name: o.agents.revoke }).click();
  await expect(page.getByText(o.agents.revokedToast(clientName))).toBeVisible();
  await expect(section.getByText(o.agents.none)).toBeVisible();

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

  // Nothing to revoke: My agents has no such agent.
  await openDocument(page, `${base}/tokens`);
  await shellReady(page);
  await expect(
    page.getByRole('region', { name: o.agents.title }).getByText(o.agents.none),
  ).toBeVisible();
});
