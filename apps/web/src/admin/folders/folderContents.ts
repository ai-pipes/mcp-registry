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
