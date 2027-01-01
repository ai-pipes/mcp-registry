import { SYNC_NEEDS_CONNECTION } from '@mcp/contracts';
import { expect, it } from 'vite-plus/test';
import { failureRemedy } from './updateFailure.ts';

it.each([
  [SYNC_NEEDS_CONNECTION, 'signIn'],
  ['The server secret is not set', 'settings'],
  ['Upstream rejected the credentials (HTTP 401)', 'settings'],
  ['Could not reach the upstream', 'retry'],
  ['Internal sync error', 'retry'],
  ['something else about the server secret', 'retry'],
  ['', 'retry'],
])('"%s": %s', (text, remedy) => {
  expect(failureRemedy(text)).toBe(remedy);
});
