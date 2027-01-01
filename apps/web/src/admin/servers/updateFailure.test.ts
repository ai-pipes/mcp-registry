import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';
import { expect, it } from 'vite-plus/test';
import { failureRemedy } from './updateFailure.ts';

const NO_SECRET = 'The server secret is not set';
const REJECTED = 'Upstream rejected the credentials (HTTP 401)';

it.each<[string, ServerView['auth']['kind'], ReturnType<typeof failureRemedy>]>([
  [SYNC_NEEDS_CONNECTION, 'oauth_user', 'signIn'],
  [SYNC_NEEDS_CONNECTION, 'pat_user', 'signIn'],
  // Another way of signing in was chosen since: there is nowhere to sign in.
  [SYNC_NEEDS_CONNECTION, 'shared_secret', 'retry'],
  [SYNC_NEEDS_CONNECTION, 'none', 'retry'],
  // The refused key is the administrator's own.
  [REJECTED, 'oauth_user', 'signIn'],
  [REJECTED, 'pat_user', 'signIn'],
  [REJECTED, 'shared_secret', 'settings'],
  [REJECTED, 'none', 'settings'],
  // The key is there by now: without it the page asks for it whatever the failure.
  [NO_SECRET, 'shared_secret', 'retry'],
  // The secret of the OAuth client is there.
  [NO_SECRET, 'oauth_user', 'settings'],
  // The settings of these have no secret: the failure is from before the kind was changed.
  [NO_SECRET, 'pat_user', 'retry'],
  [NO_SECRET, 'none', 'retry'],
  ['Could not reach the upstream', 'shared_secret', 'retry'],
  ['Internal sync error', 'pat_user', 'retry'],
  ['something else about the server secret', 'shared_secret', 'retry'],
  ['', 'none', 'retry'],
])('"%s" with %s: %s', (text, kind, remedy) => {
  expect(failureRemedy(text, kind)).toBe(remedy);
});
