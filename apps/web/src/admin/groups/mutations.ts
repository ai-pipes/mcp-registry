import { LocalGroup } from '@mcp/contracts';
import {
  useIsMutating,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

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

const MEMBERS = ['groups', 'members'];

/** `PUT /api/groups/:id/members` replaces them all. */
export function useSetMembers(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: MEMBERS,
    mutationFn: (userIds: string[]) => api.put(`${groupUrl(id)}/members`, { userIds }),
    onSuccess: () => {
      notify.success(t.membersSavedToast);
      return invalidate(client);
    },
  });
}

export const useSavingMembers = () => useIsMutating({ mutationKey: MEMBERS }) > 0;

export function useDeleteGroup() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(groupUrl(id)),
    onSuccess: () => {
      notify.success(t.deletedToast);
      // Not waited for: the question and the panel close before the group goes from the list.
      void invalidate(client);
    },
  });
}
