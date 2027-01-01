import { ServerView, type UpdateServerRequest } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { serverQuery } from '@/api/queries.ts';
import { isNewer, type PartOf } from './useServerPart.ts';

/** How an edit of a part ended, when the server has not refused it. */
export type PartSaved =
  /** `server` has the part; the query of the server may hold a newer one by now. */
  | { is: 'saved'; server: ServerView }
  /** Somebody else changed the part. Nothing was written over it. */
  | { is: 'changed'; error: Error }
  /** The part is the same, but the version moved twice. */
  | { is: 'contested'; error: Error }
  /** The answer was lost (`isAnswerLost`), and the server does not have the change so far. */
  | { is: 'unanswered'; error: Error }
  /** The server could not be read after a failure. `stored` is false when the version was refused. */
  | { is: 'unread'; stored: false | 'maybe'; error: Error };

export const isConflict = (e: unknown) => isApiError(e) && e.code === 'server_conflict';
/** A 4xx wrote nothing. After any other failure the change may be stored all the same. */
export const isRefusal = (e: unknown) => isApiError(e) && e.status >= 400 && e.status < 500;

interface PartToSave<V> extends PartOf<V> {
  value: V;
  /** The request for an edit of `server`, with its other parts and its version. */
  body: (server: ServerView) => UpdateServerRequest;
}

/** Reads a server again, past what the page holds. */
export function useReadServer(slug: string) {
  const client = useQueryClient();
  const query = serverQuery(slug);
  return async (): Promise<ServerView> => {
    // A request that is under way may be older than the edit.
    await client.cancelQueries({ queryKey: query.queryKey, exact: true });
    return client.fetchQuery({ ...query, staleTime: 0 });
  };
}

/**
 * Saves one part of a server over `base`. When another part has changed since, it is sent once more
 * over the latest version. Throws what the server refused. The latest answer is in the query of the
 * server at the end.
 */
export function useSavePart(slug: string) {
  const client = useQueryClient();
  const query = serverQuery(slug);

  const readAgain = useReadServer(slug);

  return async function save<V>(
    base: ServerView,
    part: PartToSave<V>,
    again = false,
  ): Promise<PartSaved> {
    const { read, same, value, body } = part;
    try {
      const url = `/api/servers/${encodeURIComponent(slug)}`;
      const server = await api.put(url, body(base), ServerView);
      // Nor may one that is under way take the place of this answer.
      await client.cancelQueries({ queryKey: query.queryKey, exact: true });
      // And a newer one that came first stays.
      if (!isNewer(client.getQueryData<ServerView>(query.queryKey), server)) {
        client.setQueryData(query.queryKey, server);
      }
      return { is: 'saved', server };
    } catch (e) {
      const conflict = isConflict(e);
      if (!(e instanceof Error) || (!conflict && isRefusal(e))) throw e;
      let now: ServerView;
      try {
        now = await readAgain();
      } catch {
        return { is: 'unread', stored: conflict ? false : 'maybe', error: e };
      }
      if (same(read(now), value)) return { is: 'saved', server: now };
      if (!same(read(now), read(base))) return { is: 'changed', error: e };
      if (isAnswerLost(e)) return { is: 'unanswered', error: e };
      if (!conflict) throw e;
      return again ? { is: 'contested', error: e } : save(now, part, true);
    }
  };
}

/** What a tab says of an edit that was not saved, or may not have been. */
export interface EndTexts {
  notConfirmed: string;
  notStored: string;
  notKnown: string;
  notSaved: string;
  conflictUnread: string;
}

/** Settles an edit that did not end well; the answer is what to tell, unless the bar of the change does. */
export function toldOf(
  outcome: Exclude<PartSaved, { is: 'saved' }>,
  { sending, contest }: { sending: (value: undefined) => void; contest: () => void },
  t: EndTexts,
): { title: string; text: string } | undefined {
  if (outcome.is === 'unanswered') return { title: t.notConfirmed, text: t.notStored };
  if (outcome.is === 'unread' && outcome.stored === 'maybe') {
    return { title: t.notConfirmed, text: t.notKnown };
  }
  // What was sent is not there: the same, when it comes, is somebody else's.
  sending(undefined);
  if (outcome.is === 'contested') contest();
  return outcome.is === 'unread' ? { title: t.notSaved, text: t.conflictUnread } : undefined;
}
