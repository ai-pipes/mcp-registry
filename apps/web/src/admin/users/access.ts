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
  const has = (kind: string) => reasons.some((reason) => reason.kind === kind);
  if (has('admin')) return t.admin;
  if (has('everyone')) return t.everyone;
  if (reasons.length > 0) {
    const groups = reasons.flatMap(({ kind, group }) => (kind === 'group' && group ? [group] : []));
    if (groups.length > 0) return t.through(groups, has('named'));
    return has('named') ? t.named : t.other;
  }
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
