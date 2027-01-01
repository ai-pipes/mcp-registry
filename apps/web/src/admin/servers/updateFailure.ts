import { SYNC_NEEDS_CONNECTION } from '@mcp/contracts';

/** The failures whose cause is the key that the settings of a server hold. */
const KEY_FAILURES = new Set([
  'The server secret is not set',
  'Upstream rejected the credentials (HTTP 401)',
]);

/** What to do about a failed update of the tools, by the server's text; `retry` for any other. */
export function failureRemedy(text: string): 'signIn' | 'settings' | 'retry' {
  if (text === SYNC_NEEDS_CONNECTION) return 'signIn';
  return KEY_FAILURES.has(text) ? 'settings' : 'retry';
}
