import type { CallsSummary, LocalGroup, PersonServers, TokenSummary } from '@mcp/contracts';
import { QueryClient, QueryClientProvider, type QueryKey } from '@tanstack/react-query';
import { GroupsPanel } from '@/admin/users/GroupsPanel.tsx';
import { ServersPanel } from '@/admin/users/ServersPanel.tsx';
import { TokensPanel } from '@/admin/users/TokensPanel.tsx';
import { WeekPanel } from '@/admin/users/WeekPanel.tsx';
import { queryKeys } from '@/api/queries.ts';
import { userSummary } from '../test/fixtures.ts';

const SIGNED_IN = '2026-12-22T10:05:00Z';
const ANNA = userSummary({
  id: 'anna',
  name: 'Anna Kovaleva',
  groups: ['mcp-users', 'developers', 'a-very-long-name-of-a-group-from-the-provider'],
  lastLoginAt: SIGNED_IN,
});
const ELENA = userSummary({
  id: 'elena',
  name: 'Elena Orlova',
  groups: ['mcp-users'],
  directoryManaged: true,
  lastLoginAt: SIGNED_IN,
  accessSuspendedAt: '2026-12-24T10:05:00Z',
});
const BOT = userSummary({
  id: 'deploy-bot',
  name: 'deploy-bot',
  kind: 'service',
  groups: ['developers'],
});

type PersonServer = PersonServers[number];
const server = (name: string, over: Partial<PersonServer> = {}): PersonServer => ({
  slug: name.toLowerCase(),
  name,
  status: 'active',
  access: { kind: 'groups', groups: ['developers'] },
  allowed: true,
  reasons: [{ kind: 'group', group: 'developers' }],
  tools: 4,
  toolCount: 4,
  ...over,
});
const closed = { allowed: false, reasons: [], tools: 0 };
const SERVERS: PersonServers = [
  server('GitLab', { tools: 48, toolCount: 48 }),
  server('Jira', { access: { kind: 'all' }, reasons: [{ kind: 'everyone' }], toolCount: 5 }),
  server('Notion', { ...closed, access: { kind: 'groups', groups: ['analytics'] } }),
  server('Vault', { ...closed, access: { kind: 'groups', groups: ['local:ops'] } }),
  server('Old wiki', { ...closed, status: 'disabled' }),
  ...['Confluence', 'GitHub', 'Grafana', 'Linear', 'Sentry', 'Slack'].map((name) => server(name)),
];

const token = (name: string, over: Partial<TokenSummary> = {}): TokenSummary => ({
  id: name,
  name,
  prefix: 'sk_p02k',
  createdAt: '2026-11-02T10:00:00Z',
  lastUsedAt: '2026-12-25T17:10:00Z',
  revokedAt: null,
  expiresAt: '2027-03-04T10:00:00Z',
  ...over,
});
const TOKENS = [
  token('laptop'),
  token('deploy', { expiresAt: '2026-12-31T20:00:00Z' }),
  token('old-script', { revokedAt: '2026-11-14T10:00:00Z' }),
  token('nightly', { expiresAt: '2026-12-02T10:00:00Z' }),
];
const OPS: LocalGroup = {
  id: 'ops',
  name: 'local:ops',
  members: [{ id: 'elena', name: 'Elena Orlova', kind: 'person' }],
  createdAt: '2026-11-02T10:00:00Z',
};
const week = (callers: CallsSummary['callers']): CallsSummary => ({
  days: [],
  outcomes: [],
  servers: [],
  callers,
});

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
type Answers = [key: QueryKey, data: unknown][];
const answers = (
  id: string,
  servers: PersonServers,
  tokens: TokenSummary[],
  callers: CallsSummary['callers'],
): Answers => [
  [queryKeys.userServers(id), servers],
  [queryKeys.userTokens(id), tokens],
  [queryKeys.callsSummary(zone), week(callers)],
  [queryKeys.groups, [OPS]],
];

/** A cache that has every answer, so nothing is asked for. With `failed` the last request failed. */
function filled(given: Answers, failed = false): QueryClient {
  const client = new QueryClient({
    defaultOptions: {
      queries: { staleTime: Infinity, retryOnMount: false, refetchOnMount: false },
    },
  });
  for (const [queryKey, data] of given) {
    if (data !== undefined) client.setQueryData(queryKey, data);
    if (failed) {
      client
        .getQueryCache()
        .build(client, { queryKey })
        .setState({ status: 'error', error: new Error('internal') });
    }
  }
  return client;
}

const EXAMPLES = [
  {
    user: ANNA,
    client: filled(answers('anna', SERVERS, TOKENS, [{ userId: 'anna', calls: 1047, failed: 31 }])),
  },
  { user: ELENA, client: filled(answers('elena', SERVERS.slice(0, 5), TOKENS.slice(0, 1), [])) },
  { user: BOT, client: filled(answers('deploy-bot', SERVERS.slice(0, 5), TOKENS, [])) },
  {
    user: { ...BOT, id: 'backup-bot', disabled: true },
    client: filled(answers('backup-bot', SERVERS.slice(0, 3), TOKENS.slice(2), [])),
  },
  {
    // Out of date.
    user: { ...ANNA, id: 'old' },
    known: false,
    client: filled(
      answers('old', SERVERS.slice(0, 3), [], [{ userId: 'old', calls: 7, failed: 0 }]),
      true,
    ),
  },
  {
    // Not loaded at all.
    user: { ...ANNA, id: 'none', groups: [] },
    client: filled(
      answers('none', [], [], []).map(([key]) => [key, undefined]),
      true,
    ),
  },
];

const ignore = () => {};

/** What the pages of a person and of a service account share, in its states. */
export function AccountPanels() {
  return EXAMPLES.map(({ user, client, known = true }) => (
    <QueryClientProvider key={user.id} client={client}>
      <div
        data-account={user.id}
        className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]"
      >
        <div className="flex min-w-0 flex-col gap-6">
          <ServersPanel user={user} known={known} />
          <TokensPanel user={user} known={known} />
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <WeekPanel user={user} />
          <GroupsPanel user={user} known={known} onChange={ignore} />
        </div>
      </div>
    </QueryClientProvider>
  ));
}
