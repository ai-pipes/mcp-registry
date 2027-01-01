import { useKnownGroups } from '@/api/queries.ts';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { Notice } from './Notice.tsx';

const t = strings.servers.page.access;

/** Under the groups that are picked: those nobody is known to be in. They can be saved. */
export function UnknownGroups({ picked }: { picked: string[] }) {
  const { known } = useLoaded(useKnownGroups());
  const unknown = known ? picked.filter((group) => !known.includes(group)) : [];
  return <Notice>{unknown.length > 0 && <VisibleText text={t.knowsNobody(unknown)} />}</Notice>;
}
