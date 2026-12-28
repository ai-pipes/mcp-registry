import { LocalGroup } from '@mcp/contracts';
import {
  useIsMutating,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { useLayoutEffect, useRef } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { describeError } from '@/components/ErrorAlert.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import type { GroupRow } from './groupRows.ts';

const t = strings.groups;

const groupUrl = (id: string) => `/api/groups/${encodeURIComponent(id)}`;

/** What people can use hangs under the users, and depends on the groups. */
const invalidate = (client: QueryClient) =>
  Promise.all(
    [queryKeys.groups, queryKeys.users].map((queryKey) => client.invalidateQueries({ queryKey })),
  );

export function useCreateGroup() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: { name: string }) => api.post('/api/groups', body, LocalGroup),
    onSuccess: () => {
      notify.success(t.createdToast);
      return invalidate(client);
    },
  });
}

/** The server's own words on a list of members that it refuses (422). */
export const refusedMembers = (error: unknown): string | undefined =>
  isApiError(error) && error.status === 422 ? error.message : undefined;

/**
 * Tells of a failure in a toast once the panel, which would show it, is closed: Back closes it while
 * the answer is on its way. `open` is false already while the panel goes.
 */
function useLateFailure(open: boolean, text: (reason: string) => string) {
  const shown = useRef(false);
  useLayoutEffect(() => {
    shown.current = open;
    return () => {
      shown.current = false;
    };
  }, [open]);
  return (error: unknown) => {
    if (!shown.current) notify.error(text(refusedMembers(error) ?? describeError(error)));
  };
}

const membersKey = (id: string) => ['groups', 'members', id];

/** `PUT /api/groups/:id/members` replaces them all. */
export function useSetMembers(id: string, { name }: GroupRow, open: boolean) {
  const client = useQueryClient();
  const onError = useLateFailure(open, (reason) => t.membersNotSaved(visibleText(name), reason));
  return useMutation({
    mutationKey: membersKey(id),
    onError,
    mutationFn: (userIds: string[]) => api.put(`${groupUrl(id)}/members`, { userIds }),
    onSuccess: () => {
      notify.success(t.membersSavedToast);
      return invalidate(client);
    },
  });
}

export const useSavingMembers = (id = '') => useIsMutating({ mutationKey: membersKey(id) }) > 0;

export function useDeleteGroup({ name }: GroupRow, open: boolean) {
  const client = useQueryClient();
  const onError = useLateFailure(open, (reason) => t.notDeleted(visibleText(name), reason));
  return useMutation({
    mutationFn: (id: string) => api.delete(groupUrl(id)),
    onError,
    onSuccess: () => {
      notify.success(t.deletedToast);
      // Not waited for: the question and the panel close before the group goes from the list.
      void invalidate(client);
    },
  });
}
