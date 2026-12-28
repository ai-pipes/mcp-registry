import type { LocalGroup, UserSummary } from '@mcp/contracts';
import { LOCALE } from '@/lib/locale.ts';
import { strings } from '@/strings.ts';

export type PersonState = 'active' | 'refused' | 'blocked' | 'offByProvider' | 'off';

/** The strongest thing that is true of a person or a service account. */
export function personState(user: UserSummary): PersonState {
  const managed = user.directoryManaged === true;
  // A block outlives the directory mode, and does nothing without it.
  if (managed && user.blocked === true) return 'blocked';
  if (user.disabled) return managed ? 'offByProvider' : 'off';
  return user.accessSuspendedAt === null ? 'active' : 'refused';
}

/** Why the provider gives them no access: what brings it back differs for whom it manages. */
export const refusalOf = (user: UserSummary) =>
  strings.users.refusal[user.directoryManaged === true ? 'managed' : 'signIn'];

/**
 * The groups by who keeps them. `own` came with a sign-in, from the directory or from the operator's
 * setup, and the API does not say which; those of a service account are set on it. `local` are kept by the gateway and come only with the list of groups.
 */
export function groupsOf(
  user: UserSummary,
  local: LocalGroup[],
): { own: string[]; local: string[] } {
  return {
    own: user.groups,
    local: local
      .filter(({ members }) => members.some(({ id }) => id === user.id))
      .map(({ name }) => name),
  };
}

/** The same people with all of their groups in `groups`, for the lists. */
export const withAllGroups = (users: UserSummary[], local: LocalGroup[]): UserSummary[] =>
  users.map((user) => {
    const groups = groupsOf(user, local);
    return { ...user, groups: [...groups.own, ...groups.local] };
  });

export function personPath({ id, kind }: Pick<UserSummary, 'id' | 'kind'>): string {
  return `/admin/${kind === 'service' ? 'service-accounts' : 'users'}/${encodeURIComponent(id)}`;
}

/** By name, then by what tells namesakes apart under it: the email, or the sub without one. */
export const byName = (a: UserSummary, b: UserSummary): number =>
  a.name.localeCompare(b.name, LOCALE) ||
  (a.email ?? a.sub).localeCompare(b.email ?? b.sub, LOCALE);

/** The choice "No group" of the filter. */
export const NO_GROUP = '-';

export function groupOptions(users: UserSummary[]): { value: string; label: string }[] {
  const names = [...new Set(users.flatMap(({ groups }) => groups))];
  return [
    { value: NO_GROUP, label: strings.users.noGroup },
    ...names
      .toSorted((a, b) => a.localeCompare(b, LOCALE))
      .map((name) => ({ value: name, label: name })),
  ];
}

export interface PeopleFilter {
  q: string;
  state: string;
  role: string;
  group: string;
  /** `provider` or `gateway`. */
  managed: string;
}

/** Those who match the search and every filter, in their order; an empty filter is any. */
export function filterPeople(rows: UserSummary[], f: PeopleFilter): UserSummary[] {
  const q = f.q.trim().toLowerCase();
  return rows.filter(
    (user) =>
      [user.name, user.email ?? '', user.sub].some((text) => text.toLowerCase().includes(q)) &&
      (f.state === '' || personState(user) === f.state) &&
      (f.role === '' || user.role === f.role) &&
      (f.group === '' ||
        (f.group === NO_GROUP ? user.groups.length === 0 : user.groups.includes(f.group))) &&
      (f.managed === '' || (f.managed === 'provider') === (user.directoryManaged === true)),
  );
}
