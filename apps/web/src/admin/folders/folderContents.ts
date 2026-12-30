import type { FolderView } from '@mcp/contracts';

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
