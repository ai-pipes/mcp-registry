import type { VersionView } from '@mcp/contracts';
import { strings } from '@/strings.ts';
import { versionMessage } from './versionMessage.ts';

export type Numbered = VersionView & { number: number };
export const hasNumber = (v: VersionView): v is Numbered => v.number !== null;

/** As the page shows it. */
export const authorOf = ({ authorName }: VersionView): string =>
  authorName ?? strings.history.unknownAuthor;

/**
 * The versions that match a search. "21" and "version 21" take that number, not 121, and also an
 * author or a message with these digits.
 */
export function filterVersions(versions: Numbered[], q: string): Numbered[] {
  const query = q.trim().toLowerCase();
  const digits = /^(?:version\s+)?(\d+)$/.exec(query)?.[1];
  const words = digits ?? query;
  return versions.filter(
    (v) =>
      String(v.number) === digits ||
      [authorOf(v), versionMessage(v) ?? ''].some((text) => text.toLowerCase().includes(words)),
  );
}
