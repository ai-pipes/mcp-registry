import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';

type AuthKind = ServerView['auth']['kind'];

/** The kinds with which everyone signs in for themselves, the administrator who updates the tools too. */
export const isPersonal = (kind: AuthKind): kind is 'oauth_user' | 'pat_user' =>
  kind === 'oauth_user' || kind === 'pat_user';

/**
 * What to do about a failed update of the tools, by the server's text; `retry` for any other. The
 * failure may be older than the kind of sign-in.
 */
export function failureRemedy(text: string, kind: AuthKind): 'signIn' | 'settings' | 'retry' {
  switch (text) {
    case SYNC_NEEDS_CONNECTION:
      return isPersonal(kind) ? 'signIn' : 'retry';
    case 'Upstream rejected the credentials (HTTP 401)':
      return isPersonal(kind) ? 'signIn' : 'settings';
    case 'The server secret is not set':
      // A shared key that is still missing is a state of the server (`serverState`), not this failure.
      return kind === 'oauth_user' ? 'settings' : 'retry';
    default:
      return 'retry';
  }
}
