import type { ArtifactKind, SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { useChoices, useSkillSet } from '@/api/artifacts.ts';
import { together, useLoaded, type Loaded } from '@/lib/useLoaded.ts';

/** What the person's agents get by themselves, as far as the page has it. */
export interface MySet {
  set: SkillSetEntry[];
  choices: SkillSetChoices;
  /** Of the latest answers: only then it says what they do not get. */
  known: boolean;
}

/** The skills that the person's agents get. Nothing is asked for about subagents. */
export function useMySet(kind: ArtifactKind): {
  mine: MySet | undefined;
  /** The person's own choices when they are the latest, also without the set. */
  choices: SkillSetChoices | undefined;
  failure: Error | null;
  retry: Loaded<unknown>['retry'];
} {
  const enabled = kind === 'skill';
  const set = useLoaded(useSkillSet({ enabled }));
  const choices = useLoaded(useChoices({ enabled }));
  const mine: MySet | undefined =
    enabled && set.data && choices.data
      ? {
          set: set.data,
          choices: choices.data,
          known: set.known !== undefined && choices.known !== undefined,
        }
      : undefined;
  const { failure, retry } = together(enabled ? [set, choices] : []);
  return { mine, choices: enabled ? choices.known : undefined, failure, retry };
}
