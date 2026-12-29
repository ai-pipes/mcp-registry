import type { VersionView } from '@mcp/contracts';
import { strings } from '@/strings.ts';

/** Who wrote a version, as every page names them. */
export const authorOf = ({ authorName }: Pick<VersionView, 'authorName'>): string =>
  authorName ?? strings.artifacts.unknownAuthor;

/** The same where a sentence begins: a name stays as it is written. */
export const authorFirst = ({ authorName }: Pick<VersionView, 'authorName'>): string => {
  const unknown = strings.artifacts.unknownAuthor;
  return authorName ?? unknown.charAt(0).toUpperCase() + unknown.slice(1);
};
