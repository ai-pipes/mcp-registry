import type { FolderView } from '@mcp/contracts';
import { reachOf } from '@/admin/teamSkills/teamSkills.ts';
import { useAllActiveArtifacts, useBaselines, useReviews } from '@/api/artifacts.ts';
import { useLoaded, type Loaded } from '@/lib/useLoaded.ts';

/** The same request, of which only a number matters. */
function counted<T>(part: Loaded<T[]>, isOf: (row: T) => boolean): Loaded<number> {
  const count = (rows: T[] | undefined) => rows?.filter(isOf).length;
  return { ...part, data: count(part.data), known: count(part.known) };
}

export interface FolderUse {
  /** The skills an administrator gives out, also those that nobody gets now. */
  given: Loaded<number>;
  /** Those of them that agents can get; undefined when that is not known. */
  reaching: number | undefined;
  /** The versions that somebody can approve or reject now: the server leaves out what is archived. */
  waiting: Loaded<number>;
}

/** What of a folder is given out and what waits for review (admins only). */
export function useFolderUse({ slug }: FolderView): FolderUse {
  const baselines = useLoaded(useBaselines());
  const reviews = useLoaded(useReviews());
  const rows = baselines.known?.filter((b) => b.folder === slug);
  const asks = rows !== undefined && rows.length > 0;
  const active = useLoaded(useAllActiveArtifacts('skill', { enabled: asks }));
  let reaching: number | undefined;
  if (rows?.length === 0) reaching = 0;
  else if (active.known)
    reaching = rows?.filter((b) => reachOf(b, active.known) === 'reaches').length;
  return {
    given: counted(baselines, (b) => b.folder === slug),
    reaching,
    waiting: counted(reviews, ({ artifact }) => artifact.folder.slug === slug),
  };
}
