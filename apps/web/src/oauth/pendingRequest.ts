const KEY = 'mcp.oauthRequest';

/** The consent request a signed-out visitor arrived with, kept for a sign-in by link. */
export function rememberRequest(id: string): void {
  try {
    sessionStorage.setItem(KEY, id);
  } catch {
    // storage unavailable: the person starts the connection again
  }
}

/** Takes the remembered request out (it is used at most once). */
export function takeRequest(): string | null {
  try {
    const id = sessionStorage.getItem(KEY);
    sessionStorage.removeItem(KEY);
    return id !== null && id !== '' ? id : null;
  } catch {
    return null;
  }
}
