import type { FolderView } from '@mcp/contracts';
import { strings } from '@/strings.ts';

const t = strings.folderRules;

type Counts = FolderView['counts'];

/** The active skills, the active subagents, and what is archived of both. Drafts are not counted. */
export const contentsOf = ({
  skill,
  subagent,
}: Counts): [skills: number, subagents: number, archived: number] => [
  skill.active,
  subagent.active,
  skill.archived + subagent.archived,
];

export const isEmpty = (counts: Counts): boolean => contentsOf(counts).every((n) => n === 0);

/** Whether both are the same numbers: that is all that is said of what is in a folder. */
export function sameContents(a: Counts, b: Counts): boolean {
  const others = contentsOf(b);
  return contentsOf(a).every((n, i) => n === others[i]);
}

/** Whether something in the folder is known to be archived: what waits is counted without it. */
export const hasArchived = ({ status, counts }: Pick<FolderView, 'status' | 'counts'>): boolean =>
  status === 'archived' || contentsOf(counts)[2] > 0;

/**
 * What taking the review off means for the versions that wait. The server does not list those of what
 * is archived, so none of the others is not none. `n` is undefined while it is not known.
 */
export function waitingText(
  folder: Pick<FolderView, 'status' | 'counts'>,
  n: number | undefined,
): string | undefined {
  const more = hasArchived(folder);
  if (n === 0) return more ? t.waiting(undefined) : undefined;
  return n !== undefined && more ? `${t.waiting(n)} ${t.waitingArchived}` : t.waiting(n);
}
