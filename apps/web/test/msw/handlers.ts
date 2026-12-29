import type {
  ErrorBody,
  ExpiringServiceTokens,
  FailingServers,
  FolderView,
  MeResponse,
  ServerView,
  SkillSetChoices,
  SkillSetEntry,
} from '@mcp/contracts';
import { HttpResponse, http } from 'msw';
import { setupServer } from 'msw/node';
import { artifactAccess, folderView } from '../fixtures.ts';

/** `ErrorBody` JSON response, as the server sends for every non-2xx. */
export function errorResponse(status: number, code: string, message = code) {
  const body: ErrorBody = { error: { code, message } };
  return HttpResponse.json(body, { status });
}

/** The msw server shared by all web tests (started in test/setup.ts); tests add `server.use(...)`. */
export const server = setupServer(
  // Default: SSO is configured; tests for a server without it override this.
  http.get('/api/auth/methods', () => HttpResponse.json({ oidc: true, links: true })),
  // The account panel shows the gateway version; tests that care override this.
  http.get('/api/version', () => HttpResponse.json({ version: '0.0.0-test' })),
  // Artifact, diff and review pages ask for the content checks; a clean version shows nothing.
  http.get('/api/artifacts/:kind/:slug/checks', () =>
    HttpResponse.json({ high: 0, warnings: 0, findings: [] }),
  ),
  // What an administrator's artifact page adds: who sees it, and the people to check. A member's
  // page must not ask (AccessPanel.test.tsx).
  http.get('/api/artifacts/:kind/:slug/access', () => HttpResponse.json(artifactAccess())),
  http.get('/api/users', () => HttpResponse.json([])),
  // The menu's numbers and who sees Reviews, asked on every page under the shell: nothing waits
  // and no folder to review. Tests about them override. These stubs also answer a request nobody
  // expects: a member without the right must not ask for `/api/reviews`, and useMenuCounts.test.tsx
  // ("neither sees it nor asks for the queue") proves it.
  http.get('/api/connections', () => HttpResponse.json([])),
  http.get('/api/reviews', () => HttpResponse.json([])),
  http.get('/api/folders', () => HttpResponse.json([])),
);

/** Stubs `GET /api/auth/me` as a signed-in user (member by default); an older server sends no `mcpUrl`. */
export function signIn(role: MeResponse['role'] = 'member', userId = 'u1', mcpUrl?: string) {
  const me: MeResponse = { userId, name: 'Anna', role, groups: [], ...(mcpUrl && { mcpUrl }) };
  server.use(http.get('/api/auth/me', () => HttpResponse.json(me)));
}

/** Answers `GET /api/folders` with `folders` whatever `status` is asked. */
export function foldersHandler(folders: FolderView[] = [folderView()]) {
  return http.get('/api/folders', () => HttpResponse.json(folders));
}

/** What Home, the page after a sign-in, asks for besides the menu: nothing is there yet. */
export function homeHandlers() {
  return [
    ...['/api/catalog', '/api/oauth/grants', '/api/tokens', '/api/skill-set'].map((path) =>
      http.get(path, () => HttpResponse.json([])),
    ),
    http.get('/api/usage', () => HttpResponse.json({ hasCalls: false, days: [], servers: [] })),
  ];
}

/** What the problems of the gateway are read from: nothing is wrong, and there is no server. */
export function problemHandlers({
  servers = [],
  failing = [],
  tokens = [],
}: { servers?: ServerView[]; failing?: FailingServers; tokens?: ExpiringServiceTokens } = {}) {
  return [
    http.get('/api/servers', () => HttpResponse.json(servers)),
    http.get('/api/calls/failing', () => HttpResponse.json(failing)),
    http.get('/api/users/expiring-tokens', () => HttpResponse.json(tokens)),
  ];
}

/**
 * What every artifact page reads besides the artifact itself: the caller's folder rights, the
 * skills their agents get and their choices. Spread into `server.use(...)`; a later one overrides.
 */
export function artifactPageHandlers(
  folders: FolderView[] = [folderView()],
  choices: SkillSetChoices = { skills: [], folders: [], hidden: [] },
  set: SkillSetEntry[] = [],
) {
  return [
    foldersHandler(folders),
    http.get('/api/skill-set', () => HttpResponse.json(set)),
    http.get('/api/skill-set/choices', () => HttpResponse.json(choices)),
  ];
}
