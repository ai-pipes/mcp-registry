import { SyncResult, type ServerView } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.servers.page;

const pathOf = (slug: string) => `/api/servers/${encodeURIComponent(slug)}`;

function useRefresh() {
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
  const refresh = useRefresh();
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

/**
 * "Update tools". The server records most failures, and its record then takes the place of the answer:
 * `failure` is gone as soon as the server tells of another attempt. Until then it stays, also while the
 * next attempt runs. One that is not recorded does not go for the success of a scheduled update, which
 * may be older than it.
 */
export function useUpdateTools({ slug, lastSyncAt, lastSyncError }: ServerView) {
  const refresh = useRefresh();
  const [last, setLast] = useState<(UpdateFailure & { before: string | null }) | null>(null);
  const { mutate, isPending } = useMutation({
    mutationFn: (_before: string | null) => api.post(`${pathOf(slug)}/sync`, undefined, SyncResult),
    onSuccess: async (r) => {
      setLast(null);
      notify.success(t.updated(r.added, r.changed, r.removed));
      await refresh();
    },
    onError: (error, before) => {
      setLast((failed) => ({ error, before, n: (failed?.n ?? 0) + 1 }));
      void refresh();
    },
  });
  const replaced =
    last !== null && last.before !== lastSyncAt && (lastSyncError || isRecorded(last.error));
  const failure: UpdateFailure | null = replaced ? null : last;
  return { update: () => mutate(lastSyncAt), updating: isPending, failure };
}
