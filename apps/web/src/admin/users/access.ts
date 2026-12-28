import type { PersonServers } from '@mcp/contracts';
import { strings } from '@/strings.ts';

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
