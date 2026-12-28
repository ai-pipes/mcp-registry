import type { LocalGroup, LocalGroupMember, ServerView, UserSummary } from '@mcp/contracts';
import { LOCALE } from '@/lib/locale.ts';
import { byName } from '../users/people.ts';

/** `provider`: at least one person has it, from the provider or from the operator's setup. `accounts`: only service accounts do. */
export type Keeper = 'gateway' | 'provider' | 'accounts';

export interface GroupRow {
  name: string;
  keeper: Keeper;
  /** Of a group of the gateway only. */
  id?: string;
  /** Those of a group of the gateway come with it, so they are known without the users. */
  members: LocalGroupMember[];
  /** Those whose access names the group. */
  servers: ServerView[];
}

/** Every group that the gateway keeps or that somebody has, by name, and so are its members. */
export function groupRows(
  users: UserSummary[],
  local: LocalGroup[],
  servers: ServerView[],
): GroupRow[] {
  const rows = new Map<string, Omit<GroupRow, 'servers'>>(
    local.map(({ id, name, members }) => [name, { name, keeper: 'gateway', id, members }]),
  );
  for (const user of users.toSorted(byName)) {
    for (const name of new Set(user.groups)) {
      const row = rows.get(name) ?? { name, keeper: 'accounts', members: [] };
      // Nobody but the gateway says who is in a group of its own.
      if (row.keeper === 'gateway') continue;
      row.members.push(user);
      if (user.kind === 'person') row.keeper = 'provider';
      rows.set(name, row);
    }
  }
  return Array.from(rows.values(), (row) => ({
    ...row,
    servers: servers.filter(
      ({ access }) => access.kind === 'groups' && access.groups.includes(row.name),
    ),
  })).toSorted((a, b) => a.name.localeCompare(b.name, LOCALE));
}

/** The groups that match the search and the filter; an empty filter is any. */
export function filterGroups(rows: GroupRow[], f: { q: string; kept: string }): GroupRow[] {
  const q = f.q.trim().toLowerCase();
  return rows.filter(
    ({ name, keeper }) => name.toLowerCase().includes(q) && (f.kept === '' || keeper === f.kept),
  );
}
