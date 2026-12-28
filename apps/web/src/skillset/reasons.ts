import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';

export type Reason = 'required' | 'given' | 'added' | 'folder';

/**
 * Why an entry is in the person's set, the strongest reason first. The server does not say that an
 * administrator gives a skill that may be removed: that is what is left when nothing else explains
 * it, so `given` always stands alone.
 */
export function reasonsOf(entry: SkillSetEntry, choices: SkillSetChoices): Reason[] {
  const reasons: Reason[] = [];
  if (entry.required) reasons.push('required');
  if (choices.folders.includes(entry.folder.slug)) reasons.push('folder');
  if (choices.skills.includes(entry.slug)) reasons.push('added');
  return reasons.length > 0 ? reasons : ['given'];
}

/** Whether Remove can take the skill out: hiding stops neither a required one nor a folder's. */
export function removable(reasons: Reason[]): boolean {
  return !reasons.includes('required') && !reasons.includes('folder');
}

/** The skills the person removed, without those that are in the set all the same. */
export function removedByMe(set: SkillSetEntry[], choices: SkillSetChoices): string[] {
  const present = new Set(set.map((entry) => entry.slug));
  return choices.hidden.filter((slug) => !present.has(slug));
}
