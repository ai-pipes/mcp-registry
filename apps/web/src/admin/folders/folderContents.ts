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

/**
 * What taking the review off means for the versions that wait. The server does not count those of what
 * is archived, and a draft that was archived is in no number of the folder either: that nothing waits
 * is never known. `n` is undefined while it is not known.
 */
export const waitingText = (n: number | undefined): string =>
  n ? `${t.waiting(n)} ${t.waitingArchived}` : t.waiting(undefined);
