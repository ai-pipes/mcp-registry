import { MeResponse } from '@mcp/contracts';
import { skipToken, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { createContext, use, useEffect, useMemo, type ReactNode } from 'react';
import { api, onUnauthorized } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import {
  clearAllDrafts,
  clearOtherUsersDrafts,
  freezeDrafts,
  unfreezeDrafts,
} from '@/editor/draft.ts';

export interface Auth {
  me: MeResponse | null;
  status: 'loading' | 'signed-in' | 'signed-out';
  /** `/me` failed for a reason other than 401: `status` is `signed-out`, but the session state is unknown. */
  sessionUnknown: boolean;
  /** The person was signed in and the server answered 401; not after they signed out themselves. */
  sessionEnded: boolean;
  /** Ends the session on the server, then drops everything cached. */
  logout: () => Promise<void>;
}

const ME_KEY = ['auth', 'me'] as const;
/** Kept beside `me`, so that both change together. */
const ENDED_KEY = ['auth', 'ended'] as const;

/** Where the person is signing out: a 401 that comes meanwhile is what they asked for. */
const signingOut = new WeakSet<QueryClient>();

/**
 * Drops every cached query of the previous session except those of the AuthProvider (it observes
 * them; removing one would detach the observer), then sets `me`.
 */
function resetSession(queryClient: QueryClient, me: MeResponse | null) {
  queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== ME_KEY[0] });
  queryClient.setQueryData(ME_KEY, me);
}

/**
 * Ends the session(s) on the server (`path` is a POST route that answers 204), then drops everything
 * cached, which shows the sign-in page. A 401 means the session was already gone. Editor drafts
 * are frozen from the start and removed on success: the next person on the tab must not see them.
 * (A 401 elsewhere only shows the sign-in page and keeps them: an expired session loses no work.)
 */
export async function endSession(queryClient: QueryClient, path: string): Promise<void> {
  freezeDrafts();
  signingOut.add(queryClient);
  try {
    await queryClient.cancelQueries();
    try {
      await api.post(path);
    } catch (e) {
      if (!isApiError(e) || e.status !== 401) {
        // The session may still be alive: show the real state and let the caller report.
        unfreezeDrafts();
        await queryClient.refetchQueries({ queryKey: ME_KEY });
        throw e;
      }
    }
    // Again: a signed-in `/me` answering while the request ran has unfrozen them.
    freezeDrafts();
    clearAllDrafts();
    resetSession(queryClient, null);
  } finally {
    signingOut.delete(queryClient);
  }
}

/**
 * The signed-in user, or null: a 401 from `/me` means "signed out", not an error. A signed-in
 * answer lets editor drafts be written again (after a sign-out froze them) and removes drafts
 * another person left on this tab.
 */
async function fetchMe(queryClient: QueryClient): Promise<MeResponse | null> {
  try {
    const me = await api.get('/api/auth/me', MeResponse);
    clearOtherUsersDrafts(me.userId);
    unfreezeDrafts();
    queryClient.setQueryData(ENDED_KEY, false);
    return me;
  } catch (e) {
    if (isApiError(e) && e.status === 401) return null;
    throw e;
  }
}

/** After a sign-in that happened outside this provider: drops the old session's cache and reloads `me`. */
export async function reloadSession(queryClient: QueryClient): Promise<void> {
  queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== ME_KEY[0] });
  await queryClient.invalidateQueries({ queryKey: ME_KEY });
}

/**
 * Asks anew who is signed in, for a page on which that matters: another tab may have signed in as
 * somebody else. Only then is what was cached for the earlier person dropped. Null after a 401, which
 * has ended the session here as any 401 does; throws when there is no answer. One attempt: somebody
 * is waiting for it.
 */
export async function recheckSession(queryClient: QueryClient): Promise<MeResponse | null> {
  const me = await fetchMe(queryClient);
  if (me === null) return null;
  const before = queryClient.getQueryData<MeResponse | null>(ME_KEY);
  if (before?.userId === me.userId) queryClient.setQueryData(ME_KEY, me);
  else resetSession(queryClient, me);
  return me;
}

const AuthContext = createContext<Auth | null>(null);

/**
 * Session state for the whole app. Sign-in is a full-page redirect to the OIDC provider, so there is no
 * login call here: a 401 from any API call just flips the state to signed-out, and the guard
 * shows the login page.
 */
export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: ME_KEY,
    queryFn: ({ client }) => fetchMe(client),
    staleTime: Infinity,
    // Offline it fails instead of waiting: who is signed in is then unknown, not as it was before.
    networkMode: 'always',
    refetchOnReconnect: true, // which that mode turns off
  });
  const ended = useQuery({ queryKey: ENDED_KEY, queryFn: skipToken, initialData: false });

  useEffect(
    () =>
      onUnauthorized(() => {
        // With nobody signed in, as on the first opening, no session has ended.
        if (queryClient.getQueryData(ME_KEY) != null && !signingOut.has(queryClient)) {
          queryClient.setQueryData(ENDED_KEY, true);
        }
        resetSession(queryClient, null);
      }),
    [queryClient],
  );

  const me = query.data ?? null;
  const sessionUnknown = query.isError;
  const status: Auth['status'] = query.isPending ? 'loading' : me ? 'signed-in' : 'signed-out';
  const sessionEnded = status === 'signed-out' && ended.data === true;

  const value = useMemo<Auth>(
    () => ({
      me,
      status,
      sessionUnknown,
      sessionEnded,
      logout: () => endSession(queryClient, '/api/auth/logout'),
    }),
    [me, status, sessionUnknown, sessionEnded, queryClient],
  );

  return <AuthContext value={value}>{children}</AuthContext>;
}

export function useAuth(): Auth {
  const auth = use(AuthContext);
  if (!auth) throw new Error('useAuth must be used inside <AuthProvider>');
  return auth;
}
