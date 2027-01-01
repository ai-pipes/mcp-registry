import { ServerView, type UpdateServerRequest } from '@mcp/contracts';
import { useQueryClient } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { serverQuery } from '@/api/queries.ts';
import type { PartOf } from './useServerPart.ts';

/** How an edit of a part ended, when the server has not refused it. */
export type PartSaved =
  | { is: 'saved'; server: ServerView }
  /** Somebody else changed the part. Nothing was written over it. */
  | { is: 'changed'; error: Error }
  /** The part is the same, but the version moved twice. */
  | { is: 'contested'; error: Error }
  /** The answer was lost (`isAnswerLost`), and the server does not have the change so far. */
  | { is: 'unanswered'; error: Error }
  /** The server could not be read after a failure. `stored` is false when the version was refused. */
  | { is: 'unread'; stored: false | 'maybe'; error: Error };

const isConflict = (e: unknown) => isApiError(e) && e.code === 'server_conflict';
/** A 4xx wrote nothing. After any other failure the change may be stored all the same. */
const isRefusal = (e: unknown) => isApiError(e) && e.status >= 400 && e.status < 500;

interface PartToSave<V> extends PartOf<V> {
  value: V;
  /** The request for an edit of `server`, with its other parts and its version. */
  body: (server: ServerView) => UpdateServerRequest;
}

/**
 * Saves one part of a server over `base`. When another part has changed since, it is sent once more
 * over the latest version. Throws what the server refused. The latest answer is in the query of the
 * server at the end.
 */
export function useSavePart(slug: string) {
  const client = useQueryClient();
  const query = serverQuery(slug);

  async function readAgain(): Promise<ServerView> {
    // A request that is under way may be older than the edit.
    await client.cancelQueries({ queryKey: query.queryKey, exact: true });
    return client.fetchQuery({ ...query, staleTime: 0 });
  }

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
      client.setQueryData(query.queryKey, server);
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
