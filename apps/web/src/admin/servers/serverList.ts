import { SYNC_NEEDS_CONNECTION, type AccessInput, type ServerView } from '@mcp/contracts';
import { LOCALE } from '@/lib/locale.ts';
import { strings } from '@/strings.ts';

const t = strings.servers.list;

/** The tabs of the page of a server. The first one is the page without `?tab=`. */
export const SERVER_TABS = ['tools', 'access', 'settings'] as const;
export type ServerTab = (typeof SERVER_TABS)[number];

/** The address of the page of a server. */
export const serverPath = (slug: string, tab?: Exclude<ServerTab, 'tools'>): string =>
  `/admin/servers/${encodeURIComponent(slug)}${tab === undefined ? '' : `?tab=${tab}`}`;

export type ServerState = 'working' | 'needsKey' | 'failed' | 'needsSignIn' | 'notUpdated' | 'off';

/** The first thing that is true of a server: a server that is off is only that. */
export function serverState(s: ServerView): ServerState {
  if (s.status === 'disabled') return 'off';
  // No call works without the shared key, whatever the last update of the tools said. An OAuth client
  // may have no secret at all, so a missing one says nothing.
  if (s.auth.kind === 'shared_secret' && !s.secretSet) return 'needsKey';
  // The server itself is fine: it waits for an administrator who is signed in to it.
  if (s.lastSyncError === SYNC_NEEDS_CONNECTION) return 'needsSignIn';
  if (s.lastSyncError) return 'failed';
  return s.lastSyncAt ? 'working' : 'notUpdated';
}

/** The host and port of an address; an address without one is shown as it is. */
export function serverHost(url: string): string {
  return (URL.canParse(url) && new URL(url).host) || url;
}

// One more group is cut to three names and "2 more": it never says "and 1 more".
const MAX_GROUPS = 4;

/** Groups by name, a long list cut: "a, b, c and 2 more", in parts as `serverAudience`. */
export function groupNames(groups: readonly string[]): string[] {
  const shown = groups.length > MAX_GROUPS ? groups.slice(0, MAX_GROUPS - 1) : groups;
  const hidden = groups.length - shown.length;
  const parts = shown.map((group, i) => (i < shown.length - 1 ? `${group},` : group));
  if (hidden > 0) parts.push(t.and, t.more(hidden));
  return parts;
}

/**
 * Groups by name, a long list cut, then people as a number: the list of servers does not have their
 * names. A sentence in parts to join with spaces: a line should break only between them.
 */
export function serverAudience(access: AccessInput): string[] {
  if (access.kind === 'all') return [t.everyone];
  const { groups, users = [] } = access;
  const parts = groupNames(groups);
  if (users.length > 0) {
    if (parts.length > 0) parts.push(`${parts.pop()},`);
    parts.push(t.people(users.length));
  }
  return parts;
}

const EVERYONE = 'everyone';
// The prefix keeps a group named "everyone" apart from what is for everyone.
const groupValue = (group: string) => `g:${group}`;

/** Whether an access is for the choice `value` of `audienceOptions`. */
export const isForAudience = (access: AccessInput, value: string): boolean =>
  access.kind === 'all'
    ? value === EVERYONE
    : access.groups.some((group) => groupValue(group) === value);

// Only a name that reads like the choice for everyone needs to say that it is a group.
const groupLabel = (group: string) =>
  group.toLowerCase() === t.everyone.toLowerCase() ? t.group(group) : group;

/** The choices of the access filter: everyone, then the groups the rows of a list name. */
export function audienceOptions(
  rows: readonly { access: AccessInput }[],
): { value: string; label: string }[] {
  const groups = new Set(
    rows.flatMap(({ access }) => (access.kind === 'groups' ? access.groups : [])),
  );
  return [
    { value: EVERYONE, label: t.everyone },
    ...[...groups]
      .toSorted((a, b) => a.localeCompare(b, LOCALE))
      .map((group) => ({ value: groupValue(group), label: groupLabel(group) })),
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
      (f.access === '' || isForAudience(s.access, f.access)) &&
      (f.auth === '' || s.auth.kind === f.auth),
  );
}
