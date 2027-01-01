import {
  AdminToolList,
  AuditList,
  AuthMethods,
  CallsSummary,
  CatalogResponse,
  ConnectionSummary,
  ExpiringServiceTokens,
  FailingServers,
  KnownGroups,
  LocalGroupList,
  OAuthGrantList,
  PersonServers,
  ServerList,
  ServerView,
  TokenSummary,
  UsageResponse,
  UserSummary,
} from '@mcp/contracts';
import { queryOptions, useQuery } from '@tanstack/react-query';
import { z, type ZodType } from 'zod';
import { api } from './client.ts';
import { strings } from '../strings.ts';
import { ApiError, isApiError } from './errors.ts';

export const queryKeys = {
  authMethods: ['auth', 'methods'] as const,
  tokens: ['tokens'] as const,
  grants: ['oauth', 'grants'] as const,
  connections: ['connections'] as const,
  catalog: ['catalog'] as const,
  /** In whatever time zone. */
  anyUsage: ['usage'] as const,
  usage: (zone: string) => ['usage', zone] as const,
  callsSummary: (zone: string) => ['callsSummary', zone] as const,
  lastChanges: (actions: readonly string[]) => ['audit', 'last', actions] as const,
  servers: ['servers'] as const,
  /** Falls with `servers`. Null is no slug, so this is the key of no server. */
  failingServers: ['servers', null, 'failing'] as const,
  server: (slug: string) => ['servers', slug] as const,
  tools: (slug: string) => ['servers', slug, 'tools'] as const,
  users: ['users'] as const,
  /** The tokens of whatever person or service account, and those that expire soon. */
  anyUserTokens: ['users', 'tokens'] as const,
  userTokens: (id: string) => ['users', 'tokens', id] as const,
  expiringTokens: ['users', 'tokens', 'expiring'] as const,
  userServers: (id: string) => ['users', id, 'servers'] as const,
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

/** What one person or service account can use, and why (admin). */
export const useUserServers = (id: string, { enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.userServers(id),
    enabled,
    queryFn: () => api.get(`/api/users/${encodeURIComponent(id)}/servers`, PersonServers),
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

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone;
/** Calls counted by the days of `zone`, or of UTC. */
async function byDays<T>(path: string, schema: ZodType<T>, zone: string): Promise<T> {
  const daysOf = (tz: string) => api.get(`${path}?tz=${encodeURIComponent(tz)}`, schema);
  try {
    return await daysOf(zone);
  } catch (error) {
    // A browser may name a zone that the server does not know, and would do so for ever.
    if (zone !== 'UTC' && isApiError(error) && error.status === 422) return daysOf('UTC');
    throw error;
  }
}
/** The person's own calls of the last seven days, in the days of the browser's time zone, or of UTC. */
export const useUsage = ({ poll = false }: { poll?: boolean } = {}) => {
  const zone = browserZone();
  return useQuery({
    queryKey: queryKeys.usage(zone),
    queryFn: () => byDays('/api/usage', UsageResponse, zone),
    refetchInterval: poll && POLL_MS,
  });
};

/** What an overview of the gateway is asked for stays fresh this long: it need not be exact to the second. */
const OVERVIEW_FRESH_MS = 60_000;

/** Everyone's calls of the last seven days (admin), in days as `useUsage` has them. */
export const useCallsSummary = () => {
  const zone = browserZone();
  return useQuery({
    queryKey: queryKeys.callsSummary(zone),
    queryFn: () => byDays('/api/calls/summary', CallsSummary, zone),
    staleTime: OVERVIEW_FRESH_MS,
  });
};
/** The servers whose calls fail (admin). */
export const useFailingServers = ({ enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.failingServers,
    queryFn: () => api.get('/api/calls/failing', FailingServers),
    staleTime: OVERVIEW_FRESH_MS,
    enabled,
  });
/** The tokens of service accounts that expire soon or have expired lately (admin). */
export const useExpiringTokens = ({ enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.expiringTokens,
    queryFn: () => api.get('/api/users/expiring-tokens', ExpiringServiceTokens),
    staleTime: OVERVIEW_FRESH_MS,
    enabled,
  });

const LAST_CHANGES = 5;
/**
 * The last records of the audit log with one of the `actions` (admin). Any page may add one, so they
 * are asked for at every visit. A replica of the release before ignores the filter: what it says of
 * other actions is left out, and nothing but that is no answer.
 */
export const useLastChanges = (actions: readonly string[]) =>
  useQuery({
    queryKey: queryKeys.lastChanges(actions),
    queryFn: async () => {
      const q = new URLSearchParams({ actions: actions.join(','), limit: String(LAST_CHANGES) });
      const entries = await api.get(`/api/audit?${q.toString()}`, AuditList);
      const wanted = entries.filter(({ action }) => actions.includes(action));
      if (entries.length > 0 && wanted.length === 0) {
        throw new ApiError(200, 'bad_response', strings.errors.badResponse);
      }
      return wanted;
    },
    staleTime: OVERVIEW_FRESH_MS,
    refetchOnMount: 'always',
  });

export const useServers = ({ enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.servers,
    queryFn: () => api.get('/api/servers', ServerList),
    enabled,
  });
export const serverQuery = (slug: string) =>
  queryOptions({
    queryKey: queryKeys.server(slug),
    queryFn: () => api.get(`/api/servers/${encodeURIComponent(slug)}`, ServerView),
  });
export const useServer = (slug: string) => useQuery(serverQuery(slug));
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
export const useGroups = ({ enabled = true }: { enabled?: boolean } = {}) =>
  useQuery({
    queryKey: queryKeys.groups,
    queryFn: () => api.get('/api/groups', LocalGroupList),
    enabled,
  });
/** The group names worth suggesting in the server form: local ones and those people have (admin). */
export const useKnownGroups = () =>
  useQuery({
    queryKey: queryKeys.knownGroups,
    queryFn: () => api.get('/api/groups/known', KnownGroups),
  });
