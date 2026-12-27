import { StartConnectResponse } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { redirectTo } from '@/lib/navigate.ts';
import { rememberSignInPlace, type SignInPlace } from './signInPlace.ts';

/**
 * Whose connections are managed: the REST base (`/api/connections` for the signed-in person,
 * `/api/users/:id/connections` for an admin managing a service account) and the query key of
 * their list, refreshed after every attempt to change it: an error may come after the change was made.
 */
export interface ConnectionsTarget {
  base: string;
  listKey: readonly unknown[];
}

/** The signed-in person's own. */
export const ownConnections: ConnectionsTarget = {
  base: '/api/connections',
  listKey: queryKeys.connections,
};

const serverPath = (target: ConnectionsTarget, server: string) =>
  `${target.base}/${encodeURIComponent(server)}`;

const always = () => true;

/**
 * Asks for the service's sign-in page and leaves for it, unless `wanted` says by then that the
 * person changed their mind. `place`: where on Home that is, to come back there.
 */
export function useStartConnect(
  target: ConnectionsTarget,
  wanted: () => boolean = always,
  place?: SignInPlace,
) {
  return useMutation({
    mutationFn: async (server: string) => {
      const { url } = await api.post(
        `${serverPath(target, server)}/start`,
        undefined,
        StartConnectResponse,
      );
      if (!wanted()) return;
      rememberSignInPlace(place);
      redirectTo(url);
    },
  });
}

/**
 * Saves a personal token. A mutation holds what it was called with, here the token: `gcTime: 0`
 * drops it as soon as nothing observes it, so the caller resets it after the answer.
 * It ends with the answer: the list is asked again on its own, however long that takes.
 */
export function useSavePat(target: ConnectionsTarget) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ server, token }: { server: string; token: string }) =>
      api.put(`${serverPath(target, server)}/pat`, { token }),
    gcTime: 0,
    onSettled: () => void client.invalidateQueries({ queryKey: target.listKey }),
  });
}

/** Ends with the answer, as `useSavePat` does. */
export function useDisconnect(target: ConnectionsTarget) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (server: string) => api.delete(serverPath(target, server)),
    onSettled: () => void client.invalidateQueries({ queryKey: target.listKey }),
  });
}
