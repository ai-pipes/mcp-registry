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
    onSuccess: (_, { disabled }) => {
      notify.success(disabled ? toasts.disabled : toasts.enabled);
      // The tokens fall with the users: disabling revokes them too.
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

/** An admin revokes a token of a person or a service account (`DELETE /api/tokens/:id`). */
export function useRevokeUserToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => {
      notify.success(strings.tokens.revokedToast);
      return client.invalidateQueries({ queryKey: queryKeys.anyUserTokens });
    },
  });
}
