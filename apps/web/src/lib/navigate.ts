/** Full-page navigation to an external URL (the OAuth authorize page); a seam for tests. */
export function redirectTo(url: string): void {
  if (!/^https?:\/\//i.test(url)) throw new Error('refusing to redirect to a non-http(s) URL');
  window.location.assign(url);
}

/**
 * Sends the browser to the MCP client's redirect URI (with the code, or `error=access_denied`).
 * The server registers only loopback http and https redirect URIs, so anything that is not an
 * absolute http(s) URL (a script scheme, a custom app scheme) is refused. A script navigation,
 * since CSP `form-action 'self'` would block a form submit to the client.
 */
export function followClientRedirect(url: string): void {
  if (!/^https?:\/\/[^\s]/i.test(url)) throw new Error('refusing to redirect to this URL');
  window.location.assign(url);
}
