import {
  AdminToolList,
  AuthMethods,
  BridgeStatus,
  CatalogResponse,
  ConnectionSummary,
  KnownGroups,
  LocalGroupList,
  RegistryAgentList,
  ServerList,
  ServerView,
  TokenSummary,
  UserSummary,
} from '@mcp/contracts';
import { useQuery } from '@tanstack/react-query';
import { z } from 'zod';
import { api } from './client.ts';

export const queryKeys = {
  authMethods: ['auth', 'methods'] as const,
  tokens: ['tokens'] as const,
  connections: ['connections'] as const,
  catalog: ['catalog'] as const,
  servers: ['servers'] as const,
  server: (slug: string) => ['servers', slug] as const,
  tools: (slug: string) => ['servers', slug, 'tools'] as const,
  users: ['users'] as const,
  userTokens: (id: string) => ['users', id, 'tokens'] as const,
  userConnections: (id: string) => ['users', id, 'connections'] as const,
  groups: ['groups'] as const,
  knownGroups: ['groups', 'known'] as const,
  ecosystem: ['ecosystem'] as const,
  bridge: ['ecosystem', 'bridge'] as const,
  registryAgents: ['ecosystem', 'agents'] as const,
};

/**
 * The server's sign-in methods (public). No retry: the sign-in page and the link handler each treat
 * a failed answer as their safe default. `enabled` lets a caller ask only when it needs the answer.
 */
export const useAuthMethods = ({ enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.authMethods,
    queryFn: () => api.get('/api/auth/methods', AuthMethods),
    retry: false,
    enabled,
  });

/** An admin's view of one service account's connections. */
export const useUserConnections = (id: string, { enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.userConnections(id),
    enabled,
    queryFn: () =>
      api.get(`/api/users/${encodeURIComponent(id)}/connections`, z.array(ConnectionSummary)),
  });

/** An admin's view of one person's (or service account's) tokens. */
export const useUserTokens = (id: string) =>
  useQuery({
    queryKey: queryKeys.userTokens(id),
    queryFn: () => api.get(`/api/users/${encodeURIComponent(id)}/tokens`, z.array(TokenSummary)),
  });

export const useTokens = () =>
  useQuery({
    queryKey: queryKeys.tokens,
    queryFn: () => api.get('/api/tokens', z.array(TokenSummary)),
  });
export const useConnections = () =>
  useQuery({
    queryKey: queryKeys.connections,
    queryFn: () => api.get('/api/connections', z.array(ConnectionSummary)),
  });
export const useCatalog = () =>
  useQuery({
    queryKey: queryKeys.catalog,
    queryFn: () => api.get('/api/catalog', CatalogResponse),
  });
export const useServers = () =>
  useQuery({ queryKey: queryKeys.servers, queryFn: () => api.get('/api/servers', ServerList) });
export const useServer = (slug: string) =>
  useQuery({
    queryKey: queryKeys.server(slug),
    queryFn: () => api.get(`/api/servers/${encodeURIComponent(slug)}`, ServerView),
  });
export const useTools = (slug: string) =>
  useQuery({
    queryKey: queryKeys.tools(slug),
    queryFn: () => api.get(`/api/servers/${encodeURIComponent(slug)}/tools`, AdminToolList),
  });
export const useUsers = () =>
  useQuery({
    queryKey: queryKeys.users,
    queryFn: () => api.get('/api/users', z.array(UserSummary)),
  });
/** The local groups with their members (admin). */
export const useGroups = () =>
  useQuery({ queryKey: queryKeys.groups, queryFn: () => api.get('/api/groups', LocalGroupList) });
/** The group names worth suggesting in the server form: local ones and those people have (admin). */
export const useKnownGroups = () =>
  useQuery({
    queryKey: queryKeys.knownGroups,
    queryFn: () => api.get('/api/groups/known', KnownGroups),
  });
/**
 * How often the bridge is read again: often while the registry has something to answer, slowly
 * afterwards (a server added later gets its need by an event), never without a bridge.
 */
export function bridgePollInterval(bridge: BridgeStatus | undefined): number | false {
  if (!bridge?.configured) return false;
  const waiting =
    bridge.state === 'pending' ||
    bridge.cardStatus === 'pending' ||
    bridge.needs.some((n) => !n.approved);
  return waiting ? 5000 : 60_000;
}
/** The gateway as an agent of the agents registry (admin). */
export const useBridge = () =>
  useQuery({
    queryKey: queryKeys.bridge,
    queryFn: () => api.get('/api/ecosystem/bridge', BridgeStatus),
    // The registry's approval arrives on its own.
    refetchInterval: (query) => bridgePollInterval(query.state.data),
  });
/** The agents of the agents registry, for an `a2a` server (admin). */
export const useRegistryAgents = () =>
  useQuery({
    queryKey: queryKeys.registryAgents,
    retry: false,
    queryFn: () => api.get('/api/ecosystem/agents', RegistryAgentList),
  });
