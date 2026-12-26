import { SYNC_NEEDS_CONNECTION, type ServerView } from '@mcp/contracts';
import { strings } from '@/strings.ts';

const t = strings.servers.list;

export type ServerState = 'working' | 'failed' | 'needsSignIn' | 'notUpdated' | 'off';

/** The first thing that is true of a server: a server that is off is only that. */
export function serverState(s: ServerView): ServerState {
  if (s.status === 'disabled') return 'off';
  // The server itself is fine: it waits for an administrator who is signed in to it.
  if (s.lastSyncError === SYNC_NEEDS_CONNECTION) return 'needsSignIn';
  if (s.lastSyncError) return 'failed';
  return s.lastSyncAt ? 'working' : 'notUpdated';
}

/** The host and port of an address; an address without one is shown as it is. */
export function serverHost(url: string): string {
  return (URL.canParse(url) && new URL(url).host) || url;
}

/** Groups by name, then people as a number: the list of servers does not have their names. */
export function serverAudience(access: ServerView['access']): string {
  if (access.kind === 'all') return t.everyone;
  const people = access.users?.length ?? 0;
  return [...access.groups, ...(people > 0 ? [t.people(people)] : [])].join(', ');
}

const EVERYONE = 'everyone';
// The prefix keeps a group named "everyone" apart from the servers open to everyone.
const groupValue = (group: string) => `g:${group}`;

const audienceValues = ({ access }: ServerView): string[] =>
  access.kind === 'all' ? [EVERYONE] : access.groups.map(groupValue);

/** The choices of the access filter: everyone, then the groups the servers name. */
export function audienceOptions(
  servers: readonly ServerView[],
): { value: string; label: string }[] {
  const groups = new Set(
    servers.flatMap(({ access }) => (access.kind === 'groups' ? access.groups : [])),
  );
  return [
    { value: EVERYONE, label: t.everyone },
    ...[...groups]
      .toSorted((a, b) => a.localeCompare(b, strings.format.locale))
      .map((group) => ({ value: groupValue(group), label: group })),
  ];
}

/** The servers that match the search and every filter, in their order; an empty filter is any. */
export function filterServers(
  servers: readonly ServerView[],
  f: { q: string; state: string; access: string; auth: string },
): ServerView[] {
  const q = f.q.trim().toLowerCase();
  return servers.filter(
    (s) =>
      [s.name, s.description, s.slug, serverHost(s.url)].some((text) =>
        text.toLowerCase().includes(q),
      ) &&
      (f.state === '' || serverState(s) === f.state) &&
      (f.access === '' || audienceValues(s).includes(f.access)) &&
      (f.auth === '' || s.auth.kind === f.auth),
  );
}
