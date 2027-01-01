import type { LocalGroup, PersonServers, UserSummary } from '@mcp/contracts';
import { strings } from '@/strings.ts';
import { groupsOf } from './people.ts';

const t = strings.users.why;

/**
 * Why a person or a service account may use a server, or may not. The server has decided; this only
 * puts its answer into words. `person.local` are the groups of the gateway they are in.
 */
export function whyText(
  { status, access, reasons }: PersonServers[number],
  person: { managed: boolean; id: string; local: string[] },
): string {
  if (status === 'disabled') return t.off;
  const through: string[] = [];
  let named = false;
  for (const { kind, group } of reasons) {
    switch (kind) {
      case 'admin':
        return t.admin;
      case 'everyone':
        return t.everyone;
      case 'group':
        if (group) through.push(group);
        break;
      case 'named':
        named = true;
        break;
    }
  }
  if (through.length > 0) return t.through(through, named);
  if (named) return t.named;
  if (access.kind === 'all') return t.noReason;
  const { groups, users = [] } = access;
  // They would be let in, were their groups not the provider's alone.
  if (
    person.managed &&
    (users.includes(person.id) || groups.some((group) => person.local.includes(group)))
  ) {
    return t.providerOnly;
  }
  return groups.length > 0 ? t.notIn(groups) : t.notNamed;
}

/**
 * `whyText` by what is known: who manages the person decides which groups count, and only the groups
 * of the gateway tell who is in them. Without that a denial has no reason of its own.
 */
export function whyOf(
  server: PersonServers[number],
  user: UserSummary,
  {
    userKnown,
    groups,
  }: {
    /** `user` is of the latest answer. */
    userKnown: boolean;
    /** The groups of the gateway, unless they are out of date. */
    groups: LocalGroup[] | undefined;
  },
): string {
  const { access, allowed, status } = server;
  const managed = user.directoryManaged === true;
  const certain =
    allowed ||
    status === 'disabled' ||
    (userKnown &&
      (!managed ||
        groups !== undefined ||
        access.kind === 'all' ||
        !access.groups.some((group) => group.startsWith('local:'))));
  if (!certain) return t.noAccess;
  return whyText(server, { managed, id: user.id, local: groupsOf(user, groups ?? []).local });
}
