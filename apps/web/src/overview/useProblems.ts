import type { ExpiringServiceTokens, FailingServers, ServerView } from '@mcp/contracts';
import { useExpiringTokens, useFailingServers, useServers } from '@/api/queries.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';
import { toProblems, type Problem } from './problems.ts';

/**
 * What is wrong with the gateway, for an administrator. `shown` is made of whatever is there, also
 * out of date; `known` only of three answers whose last request succeeded, and what a page claims
 * rests on it. While it is not `enabled` it asks for nothing, and nothing is known or loading.
 */
export function useProblems({ enabled }: { enabled: boolean }): {
  servers: Loaded<ServerView[]>;
  failing: Loaded<FailingServers>;
  tokens: Loaded<ExpiringServiceTokens>;
  shown: Problem[];
  known: Problem[] | undefined;
  loading: boolean;
} {
  const servers = useLoaded(useServers({ enabled }));
  const failing = useLoaded(useFailingServers({ enabled }));
  const tokens = useLoaded(useExpiringTokens({ enabled }));
  const parts = { servers, failing, tokens };
  if (!enabled) return { ...parts, shown: [], known: undefined, loading: false };
  const shown = toProblems({
    servers: servers.data,
    failing: failing.data,
    tokens: tokens.data,
    now: new Date(),
  });
  return {
    ...parts,
    shown,
    // What is known is what is shown: `known` of an answer is its `data`.
    known: servers.known && failing.known && tokens.known && shown,
    loading: servers.loading || failing.loading || tokens.loading,
  };
}
