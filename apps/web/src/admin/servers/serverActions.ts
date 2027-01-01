import { SyncResult, type ServerView } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.servers.page;

const pathOf = (slug: string) => `/api/servers/${encodeURIComponent(slug)}`;

/** Makes out of date what an edit of a server changes. */
export function useRefreshServers() {
  const client = useQueryClient();
  return () => {
    // Which services wait for the administrator: the number in the menu. The buttons do not wait for it.
    void client.invalidateQueries({ queryKey: queryKeys.connections });
    // The lists of servers, this one and its tools.
    return client.invalidateQueries({ queryKey: queryKeys.servers });
  };
}

/** Turns the server on or off. */
export function useSetStatus(slug: string) {
  const refresh = useRefreshServers();
  return useMutation({
    mutationFn: (status: ServerView['status']) => api.post(`${pathOf(slug)}/status`, { status }),
    onSuccess: async (_, status) => {
      notify.success(t.statusChanged[status]);
      await refresh();
    },
  });
}

const isRecorded = (error: Error) =>
  isApiError(error) && (error.code === 'sync_failed' || error.code === 'needs_connection');

/** An update of the tools that failed just now. */
export interface UpdateFailure {
  error: Error;
  /** Which failure in a row it is. */
  n: number;
}

interface LastFailure extends UpdateFailure {
  /**
   * The time of the last update as the page had it before. For a refusal it is then the one of the
   * first answer after it: an update from before the refusal says nothing about it.
   */
  before: string | null;
  /** When that first answer is awaited: how old the page was at the refusal. */
  pageFrom: number | undefined;
}

/**
 * "Update tools". The server records most failures, and its record then takes the place of the answer:
 * `failure` is gone as soon as the server tells of another attempt. Until then it stays, also while the
 * next attempt runs. An update whose answer was lost goes on in the server and may still work. A
 * refusal that is not recorded goes with an update made after it.
 */
export function useUpdateTools(
  { slug, lastSyncAt, lastSyncError }: ServerView,
  /** When the server was read, in ms. */
  updatedAt: number,
) {
  const client = useQueryClient();
  const refresh = useRefreshServers();
  const [last, setLast] = useState<LastFailure | null>(null);
  if (last?.pageFrom !== undefined && updatedAt > last.pageFrom) {
    // A record of a failure is shown in its place at once.
    const before = lastSyncError ? last.before : lastSyncAt;
    setLast({ ...last, before, pageFrom: undefined });
  }
  const { mutate, isPending } = useMutation({
    mutationFn: (_before: string | null) => api.post(`${pathOf(slug)}/sync`, undefined, SyncResult),
    onSuccess: async (r) => {
      setLast(null);
      notify.success(t.updated(r.added, r.changed, r.removed));
      await refresh();
    },
    onError: (error, before) => {
      const read = client.getQueryState(queryKeys.server(slug))?.dataUpdatedAt ?? 0;
      const pageFrom = isRecorded(error) || isAnswerLost(error) ? undefined : read;
      setLast((failed) => ({ error, before, pageFrom, n: (failed?.n ?? 0) + 1 }));
      void refresh();
    },
  });
  const failure: UpdateFailure | null = last?.before === lastSyncAt ? last : null;
  return { update: () => mutate(lastSyncAt), updating: isPending, failure };
}
