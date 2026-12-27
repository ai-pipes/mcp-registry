import {
  AdminToolList,
  AuthMethods,
  CatalogResponse,
  ConnectionSummary,
  KnownGroups,
  LocalGroupList,
  OAuthGrantList,
  ServerList,
  ServerView,
  TokenSummary,
  UsageResponse,
  UserSummary,
} from '@mcp/contracts';
import { useQuery } from '@tanstack/react-query';
import { z } from 'zod';
import { api } from './client.ts';
import { isApiError } from './errors.ts';

export const queryKeys = {
  authMethods: ['auth', 'methods'] as const,
  tokens: ['tokens'] as const,
  grants: ['oauth', 'grants'] as const,
  connections: ['connections'] as const,
  catalog: ['catalog'] as const,
  /** In whatever time zone. */
  anyUsage: ['usage'] as const,
  usage: (zone: string) => ['usage', zone] as const,
  servers: ['servers'] as const,
  server: (slug: string) => ['servers', slug] as const,
  tools: (slug: string) => ['servers', slug, 'tools'] as const,
  users: ['users'] as const,
  userTokens: (id: string) => ['users', id, 'tokens'] as const,
  userConnections: (id: string) => ['users', id, 'connections'] as const,
  groups: ['groups'] as const,
  knownGroups: ['groups', 'known'] as const,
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

/**
 * `poll` of the queries below: asked again this often while the tab is visible, also after a failure.
 * Every request keeps the session alive, so a page that polls stops with `useIdleStop`.
 */
const POLL_MS = 5_000;

export const useTokens = ({ poll = false }: { poll?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.tokens,
    queryFn: () => api.get('/api/tokens', z.array(TokenSummary)),
    refetchInterval: poll && POLL_MS,
  });
/**
 * MCP clients the person allowed through the consent page. Null: with `MCP_OAUTH=off` the server has
 * no `/api/oauth/grants` (404). That is an answer, not a failure, and it stays fresh: no page asks
 * again while the cache holds it, not even with `poll`.
 */
export const useGrants = ({ poll = false }: { poll?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.grants,
    queryFn: async () => {
      try {
        return await api.get('/api/oauth/grants', OAuthGrantList);
      } catch (error) {
        if (isApiError(error) && error.status === 404) return null;
        throw error;
      }
    },
    staleTime: ({ state }) => (state.data === null ? Infinity : 0),
    refetchInterval: ({ state }) => poll && state.data !== null && POLL_MS,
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
const usageOf = (zone: string) =>
  api.get(`/api/usage?tz=${encodeURIComponent(zone)}`, UsageResponse);
/** The person's own calls of the last seven days, in the days of the browser's time zone, or of UTC. */
export const useUsage = ({ poll = false }: { poll?: boolean } = {}) => {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return useQuery({
    queryKey: queryKeys.usage(zone),
    queryFn: async () => {
      try {
        return await usageOf(zone);
      } catch (error) {
        // A browser may name a zone that the server does not know, and would do so for ever.
        if (zone !== 'UTC' && isApiError(error) && error.status === 422) return usageOf('UTC');
        throw error;
      }
    },
    refetchInterval: poll && POLL_MS,
  });
};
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
