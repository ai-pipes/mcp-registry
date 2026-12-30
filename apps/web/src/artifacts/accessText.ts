import type { AccessInput, AccessReason, ArtifactAccess } from '@mcp/contracts';
import { strings } from '@/strings.ts';

const t = strings.artifactAccess;

/** The groups and people `of` lists and `others` does not; undefined when there are none. */
function without(of: AccessInput, others: AccessInput): AccessInput | undefined {
  if (of.kind === 'all' || others.kind === 'all') return undefined;
  const groups = of.groups.filter((g) => !others.groups.includes(g));
  const users = (of.users ?? []).filter((u) => !(others.users ?? []).includes(u));
  return groups.length + users.length === 0 ? undefined : { kind: 'groups', groups, users };
}

/** The groups and people `after` lists and `now` does not; undefined when there are none. */
export const addedTo = (now: AccessInput, after: AccessInput): AccessInput | undefined =>
  without(after, now);

/** Whom `after` loses of `now`: 'others' when that was everyone; undefined when nobody. */
export function lostBy(now: AccessInput, after: AccessInput): AccessInput | 'others' | undefined {
  if (after.kind === 'all') return undefined;
  return now.kind === 'all' ? 'others' : without(now, after);
}

/** Whether both let in the same groups and people, in any order. */
export const sameAccess = (a: AccessInput, b: AccessInput): boolean =>
  a.kind === b.kind && without(a, b) === undefined && without(b, a) === undefined;

/** The reasons the server gave as a sentence, the groups together; empty without any. */
export function reasonsText(
  reasons: AccessReason[],
  texts: Record<'admin' | 'everyone' | 'named', string>,
): string {
  const groups = reasons.flatMap((r) => (r.kind === 'group' ? [r.group ?? ''] : []));
  const text = [
    ...reasons.flatMap((r) => (r.kind === 'group' ? [] : [texts[r.kind]])),
    // Last: after their names nothing else may look like one more.
    ...(groups.length > 0 ? [t.reasons.groups(groups)] : []),
  ].join(', ');
  return text === '' ? '' : `${text.charAt(0).toUpperCase()}${text.slice(1)}.`;
}

type Kept = Pick<ArtifactAccess, 'status' | 'published'> & {
  folder: Pick<ArtifactAccess['folder'], 'status'>;
};

/** What keeps a skill from everybody's agents, the folder first; undefined when nothing does. */
export function keptFromAll(
  access: Kept,
): 'folderArchived' | 'archived' | 'unpublished' | undefined {
  if (access.folder.status === 'archived') return 'folderArchived';
  if (access.status === 'archived') return 'archived';
  return access.published ? undefined : 'unpublished';
}
