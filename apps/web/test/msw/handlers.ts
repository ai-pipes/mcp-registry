import type { ErrorBody, FolderView } from '@mcp/contracts';
import { HttpResponse, http } from 'msw';
import { setupServer } from 'msw/node';
import { folderView } from '../fixtures.ts';

/** `ErrorBody` JSON response, as the server sends for every non-2xx. */
export function errorResponse(status: number, code: string, message = code) {
  const body: ErrorBody = { error: { code, message } };
  return HttpResponse.json(body, { status });
}

/** The msw server shared by all web tests (started in test/setup.ts); tests add `server.use(...)`. */
export const server = setupServer(
  // Default: SSO is configured; tests for a server without it override this.
  http.get('/api/auth/methods', () => HttpResponse.json({ oidc: true, links: true })),
  // The sidebar shows the gateway version; tests that care override this.
  http.get('/api/version', () => HttpResponse.json({ version: '0.0.0-test' })),
);

/** Stubs `GET /api/auth/me` as a signed-in user (member by default). */
export function signIn(role: 'admin' | 'member' = 'member', userId = 'u1') {
  server.use(
    http.get('/api/auth/me', () => HttpResponse.json({ userId, name: 'Anna', role, groups: [] })),
  );
}

/** Answers `GET /api/folders` with `folders` whatever `status` is asked. */
export function foldersHandler(folders: FolderView[] = [folderView()]) {
  return http.get('/api/folders', () => HttpResponse.json(folders));
}
