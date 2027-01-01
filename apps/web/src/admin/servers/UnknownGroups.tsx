import { useKnownGroups } from '@/api/queries.ts';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { Notice } from './Notice.tsx';

const t = strings.servers.page.access;

/** The gateway lists no more names than this (its `KnownGroupsMax`): there may be others then. */
const KNOWN_GROUPS_MAX = 1000;

/** Under the groups that are picked: those nobody with a working account is known to be in. They can be saved. */
export function UnknownGroups({ picked }: { picked: string[] }) {
  const { known } = useLoaded(useKnownGroups());
  const all = known && known.length < KNOWN_GROUPS_MAX ? known : undefined;
  const unknown = all ? picked.filter((group) => !all.includes(group)) : [];
  return <Notice>{unknown.length > 0 && <VisibleText text={t.knowsNobody(unknown)} />}</Notice>;
}
