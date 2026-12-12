import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

/** `POST /api/users/:id/disabled` for a person or a service account; `toasts` name what changed. */
export function useSetDisabled(toasts: { disabled: string; enabled: string }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, disabled }: { id: string; disabled: boolean }) =>
      api.post(`/api/users/${encodeURIComponent(id)}/disabled`, { disabled }),
    onSuccess: (_, { id, disabled }) => {
      notify.success(disabled ? toasts.disabled : toasts.enabled);
      // Disabling revokes the tokens too.
      void client.invalidateQueries({ queryKey: queryKeys.userTokens(id) });
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

/** `POST /api/users/:id/unlink`: an admin takes a person back from the identity provider. */
export function useUnlink() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.post(`/api/users/${encodeURIComponent(id)}/unlink`),
    onSuccess: () => {
      notify.success(strings.users.unlinkedToast);
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

/** An admin revokes one of `userId`'s tokens (`DELETE /api/tokens/:id`). */
export function useRevokeUserToken(userId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => {
      notify.success(strings.tokens.revokedToast);
      return client.invalidateQueries({ queryKey: queryKeys.userTokens(userId) });
    },
  });
}
