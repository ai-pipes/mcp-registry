import type { ArtifactSummary, Baseline } from '@mcp/contracts';
import { isForAudience, serverAudience } from '@/admin/servers/serverList.ts';
import { strings } from '@/strings.ts';

/** `unknown`: the active skills are not loaded, or may be out of date. */
export type Reach = 'reaches' | 'archived' | 'unpublished' | 'unknown';

/** Whether a skill that is given out gets to anybody at all. `active`: every active skill. */
export function reachOf(b: Baseline, active: ArtifactSummary[] | undefined): Reach {
  if (active === undefined) return 'unknown';
  const skill = active.find(({ slug }) => slug === b.skill);
  if (skill === undefined) return 'archived';
  return skill.version === null ? 'unpublished' : 'reaches';
}

/** Whom a skill is for, in the middle of a sentence. */
export function givenTo({ access }: Baseline): string {
  return access.kind === 'all' ? strings.teamSkills.everyone : serverAudience(access).join(' ');
}

/** The rows that match the search and every filter, in their order; an empty filter is any. */
export function filterGiven(
  rows: Baseline[],
  f: {
    q: string;
    folder: string;
    /** A value of `audienceOptions`. */
    who: string;
    remove: '' | 'may' | 'cannot';
  },
): Baseline[] {
  const q = f.q.trim().toLowerCase();
  return rows.filter(
    (b) =>
      b.skill.toLowerCase().includes(q) &&
      (f.folder === '' || b.folder === f.folder) &&
      (f.who === '' || isForAudience(b.access, f.who)) &&
      (f.remove === '' || (b.mode === 'required') === (f.remove === 'cannot')),
  );
}
