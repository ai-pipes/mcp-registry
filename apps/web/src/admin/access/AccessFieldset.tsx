import { useRef, type ReactNode } from 'react';
import { Field } from '@/components/Field.tsx';
import { RadioChoice } from '@/components/RadioChoice.tsx';
import { RadioGroup } from '@/components/ui/radio-group';
import { GroupsInput } from '@/admin/servers/GroupsInput.tsx';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { strings } from '@/strings.ts';
import type { AccessValue } from './accessModel.ts';

const t = strings.accessField;

export interface AccessFieldsetProps {
  legend: string;
  /** For a screen reader only: a heading over the choices says it already. */
  legendHidden?: boolean;
  /** The label of the first choice, kind `all`; "Everyone" unless given. */
  allLabel?: string | undefined;
  /** Under the first choice. */
  allHint?: string | undefined;
  /** The label of the choice of groups and people, and what is said under it. */
  groupsLabel?: string | undefined;
  groupsHint?: string | undefined;
  /** A choice before the others, such as nobody at all. While it is selected, `value` does not count. */
  first?:
    | { label: string; hint?: string | undefined; selected: boolean; onSelect: () => void }
    | undefined;
  /** Prefix of the ids of the groups and people inputs, unique on the page. */
  idPrefix: string;
  value: AccessValue;
  onChange: (v: AccessValue) => void;
  errors?: { groups?: string | undefined; users?: string | undefined } | undefined;
  /** Under the groups: what to know about those picked. */
  groupsNote?: ReactNode;
}

/** Who an access lets in: everyone, or the groups (`GroupsInput`) and people (`PeoplePicker`) named. */
export function AccessFieldset({
  legend,
  legendHidden = false,
  allLabel = t.all,
  allHint,
  groupsLabel = t.groupsOnly,
  groupsHint,
  first,
  idPrefix,
  value,
  onChange,
  errors,
  groupsNote,
}: AccessFieldsetProps) {
  // `GroupsInput` changes the groups and the draft in one event: each change builds on the last.
  const latest = useRef(value);
  latest.current = value;
  const change = (patch: Partial<AccessValue>) => {
    latest.current = { ...latest.current, ...patch };
    onChange(latest.current);
  };
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className={legendHidden ? 'sr-only' : 'mb-1 text-sm font-medium'}>{legend}</legend>
      <RadioGroup
        value={first?.selected ? 'first' : value.kind}
        onValueChange={(v) => {
          if (v === 'first') first?.onSelect();
          else if (v === 'all' || v === 'groups') change({ kind: v });
        }}
      >
        {first && <RadioChoice value="first" label={first.label} hint={first.hint} />}
        <RadioChoice value="all" label={allLabel} hint={allHint} />
        <RadioChoice value="groups" label={groupsLabel} hint={groupsHint} />
      </RadioGroup>
      {value.kind === 'groups' && !first?.selected && (
        <>
          <Field
            label={t.groups}
            id={`${idPrefix}-groups`}
            hint={t.groupsHint}
            error={errors?.groups}
          >
            {({ id, invalid, describedBy }) => (
              <GroupsInput
                id={id}
                value={value.groups}
                onChange={(groups) => change({ groups })}
                draft={value.groupsDraft}
                onDraftChange={(groupsDraft) => change({ groupsDraft })}
                invalid={invalid}
                describedBy={describedBy}
              />
            )}
          </Field>
          {groupsNote}
          <Field
            label={t.people}
            id={`${idPrefix}-people`}
            hint={t.peopleHint}
            error={errors?.users}
          >
            {({ id, invalid, describedBy }) => (
              <PeoplePicker
                id={id}
                value={value.users}
                onChange={(users) => change({ users })}
                showHidden
                invalid={invalid}
                describedBy={describedBy}
              />
            )}
          </Field>
        </>
      )}
    </fieldset>
  );
}
