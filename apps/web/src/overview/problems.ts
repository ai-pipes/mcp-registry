import type {
  CallOutcome,
  ExpiringServiceTokens,
  FailingServers,
  ServerView,
} from '@mcp/contracts';
import { serverState } from '@/admin/servers/serverList.ts';
import { LOCALE } from '@/lib/locale.ts';

type FailingServer = FailingServers[number];
type ExpiringServiceToken = ExpiringServiceTokens[number];

/** Something an administrator must look at. */
export type Problem =
  /** The key that everyone shares is not there. */
  | { kind: 'key'; server: ServerView }
  /** The last update of its tools failed. */
  | { kind: 'sync'; server: ServerView }
  /** Its tools cannot be updated: the update has no administrator's sign-in to use. */
  | { kind: 'signIn'; server: ServerView }
  | { kind: 'calls'; server: ServerView; calls: number; failed: number; reason: CallOutcome }
  | { kind: 'tokenExpired'; token: ExpiringServiceToken }
  /** Its tools have never been loaded. */
  | { kind: 'notUpdated'; server: ServerView }
  | { kind: 'tokenExpires'; token: ExpiringServiceToken };

/** What is broken now, then what will be or has not begun to work. */
const PLACE: Record<Problem['kind'], number> = {
  key: 0,
  sync: 1,
  signIn: 2,
  calls: 3,
  tokenExpired: 4,
  notUpdated: 5,
  tokenExpires: 6,
};

function byPlace(a: Problem, b: Problem): number {
  if (a.kind !== b.kind) return PLACE[a.kind] - PLACE[b.kind];
  if ('server' in a && 'server' in b) return a.server.name.localeCompare(b.server.name, LOCALE);
  if ('token' in a && 'token' in b) {
    return Date.parse(a.token.expiresAt) - Date.parse(b.token.expiresAt);
  }
  return 0;
}

/** At most one for a server, the most direct cause: calls also fail because of the others. */
function serverProblem(server: ServerView, failing: FailingServer | undefined): Problem[] {
  const state = serverState(server);
  if (state === 'off') return [];
  if (state === 'needsKey') return [{ kind: 'key', server }];
  if (state === 'failed') return [{ kind: 'sync', server }];
  if (state === 'needsSignIn') return [{ kind: 'signIn', server }];
  if (failing) {
    const { calls, failed, reason } = failing;
    return [{ kind: 'calls', server, calls, failed, reason }];
  }
  return state === 'notUpdated' ? [{ kind: 'notUpdated', server }] : [];
}

/**
 * The problems of the gateway, the worst first. An answer that is not there adds nothing: the result
 * is then partial, and an empty one does not mean that nothing is wrong. A failing server that is
 * not among `servers` is left out: it may have been removed since.
 */
export function toProblems({
  servers = [],
  failing = [],
  tokens = [],
  now,
}: {
  servers?: ServerView[] | undefined;
  failing?: FailingServer[] | undefined;
  tokens?: ExpiringServiceToken[] | undefined;
  now: Date;
}): Problem[] {
  const failures = new Map(failing.map((f) => [f.server, f]));
  return [
    ...servers.flatMap((server) => serverProblem(server, failures.get(server.slug))),
    ...tokens.map((token): Problem => ({
      kind: Date.parse(token.expiresAt) > now.getTime() ? 'tokenExpires' : 'tokenExpired',
      token,
    })),
  ].toSorted(byPlace);
}

/** What the page says first. */
export type OverviewView =
  | { kind: 'loading' | 'unknown' | 'noServers' | 'allOff' | 'calm' }
  | { kind: 'problems'; count: number };

/** `undefined` means not known (`Loaded.known`), and nothing is claimed that rests on it. */
export function overviewView({
  servers,
  problems,
  loading,
}: {
  servers?: ServerView[] | undefined;
  problems?: Problem[] | undefined;
  loading: boolean;
}): OverviewView {
  // Rests on the servers alone, so it does not wait for the rest.
  if (servers?.length === 0) return { kind: 'noServers' };
  if (loading) return { kind: 'loading' };
  if (!servers || !problems) return { kind: 'unknown' };
  // Before "all off": a token expires whether the servers are on or not.
  if (problems.length > 0) return { kind: 'problems', count: problems.length };
  return { kind: servers.every((s) => serverState(s) === 'off') ? 'allOff' : 'calm' };
}
