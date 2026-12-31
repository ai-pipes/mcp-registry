import { useAllActiveArtifacts } from '@/api/artifacts.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  useComboboxAnchor,
} from '@/components/ui/combobox';
import { Label } from '@/components/ui/label';
import { keptOnEscape } from '@/lib/keptOnEscape.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { MAX_SUBAGENT_SKILLS } from './subagentMd.ts';

const t = strings.subagentEditor;

interface SkillsFieldProps {
  value: string[];
  onChange: (skills: string[]) => void;
  /** Nothing can be edited. */
  locked: boolean;
}

/**
 * The skills a subagent loads, as chips, picked from the active skills (`GET
 * /api/artifacts/skill?status=active`, every page of it); at most 20. A chosen skill that is no longer listed (archived
 * meanwhile) stays as a chip until removed: the server decides whether it may stay.
 */
export function SkillsField({ value, onChange, locked }: SkillsFieldProps) {
  const active = useLoaded(useAllActiveArtifacts('skill'));
  const anchor = useComboboxAnchor();
  const full = value.length >= MAX_SUBAGENT_SKILLS;
  const listed = (active.data ?? []).map((s) => s.slug);
  // When full, only the chosen ones are offered (to unpick); nothing more can be added.
  let none: string = active.known ? t.skillsNone : strings.common.loading;
  if (active.failure) none = artifactErrorText(active.failure);
  const items = full ? value : [...new Set([...listed, ...value])];

  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor="subagent-skills">{t.skills}</Label>
      <Combobox
        multiple
        readOnly={locked}
        items={items}
        value={value}
        onValueChange={(next: string[], details) => {
          if (keptOnEscape(details)) return;
          if (next.length <= MAX_SUBAGENT_SKILLS) onChange(next);
        }}
      >
        <ComboboxChips ref={anchor}>
          <ComboboxValue>
            {(picked: string[]) => (
              <>
                {picked.map((slug) => (
                  <ComboboxChip key={slug} removeLabel={t.removeSkill(slug)}>
                    {slug}
                  </ComboboxChip>
                ))}
                <ComboboxChipsInput
                  id="subagent-skills"
                  placeholder={picked.length === 0 ? t.skillsPlaceholder : ''}
                  maxLength={64}
                  aria-describedby="subagent-skills-hint"
                />
              </>
            )}
          </ComboboxValue>
        </ComboboxChips>
        <ComboboxContent anchor={anchor}>
          <ComboboxEmpty>{full ? t.skillsFull(MAX_SUBAGENT_SKILLS) : none}</ComboboxEmpty>
          <ComboboxList>
            {(slug: string) => (
              <ComboboxItem key={slug} value={slug}>
                {slug}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
      <p id="subagent-skills-hint" className="text-sm text-muted-foreground">
        {full ? t.skillsFull(MAX_SUBAGENT_SKILLS) : t.skillsHint(MAX_SUBAGENT_SKILLS)}
      </p>
    </div>
  );
}
