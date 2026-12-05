import { useMemo } from 'react';
import { useUsers } from '@/api/queries.ts';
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
import { strings } from '@/strings.ts';

const t = strings.people;

interface Person {
  id: string;
  name: string;
  /** The sub, and whether it is a service account or disabled. */
  detail: string;
}

export interface PeoplePickerProps {
  /** The id of the input, for its `<Label htmlFor>`. */
  id: string;
  /** The user ids picked, in order. */
  value: string[];
  onChange: (ids: string[]) => void;
  invalid?: true | undefined;
  describedBy?: string | undefined;
}

const matches = (p: Person, query: string) =>
  `${p.name} ${p.detail}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase());

/**
 * A multi-select of people and service accounts (`GET /api/users`, admin), as chips. A picked id
 * the list does not know (yet) shows as the id itself.
 */
export function PeoplePicker({ id, value, onChange, invalid, describedBy }: PeoplePickerProps) {
  const users = useUsers();
  const anchor = useComboboxAnchor();
  const options = useMemo<Person[]>(
    () =>
      (users.data ?? []).map((u) => ({
        id: u.id,
        name: u.name,
        detail: [u.sub, u.kind === 'service' ? t.serviceAccount : '', u.disabled ? t.disabled : '']
          .filter((s) => s !== '')
          .join(' · '),
      })),
    [users.data],
  );
  const selected = value.map(
    (uid) => options.find((o) => o.id === uid) ?? { id: uid, name: uid, detail: '' },
  );
  return (
    <Combobox
      multiple
      items={options}
      value={selected}
      onValueChange={(next: Person[]) => onChange(next.map((p) => p.id))}
      itemToStringLabel={(p: Person) => p.name}
      isItemEqualToValue={(a: Person, b: Person) => a.id === b.id}
      filter={matches}
    >
      <ComboboxChips ref={anchor}>
        <ComboboxValue>
          {(picked: Person[]) => (
            <>
              {picked.map((p) => (
                <ComboboxChip key={p.id} removeLabel={t.remove(p.name)}>
                  {p.name}
                </ComboboxChip>
              ))}
              <ComboboxChipsInput
                id={id}
                placeholder={picked.length === 0 ? t.placeholder : ''}
                aria-invalid={invalid}
                aria-describedby={describedBy}
              />
            </>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor}>
        <ComboboxEmpty>{t.empty}</ComboboxEmpty>
        <ComboboxList>
          {(p: Person) => (
            <ComboboxItem key={p.id} value={p}>
              <span>{p.name}</span>
              <span className="text-xs text-muted-foreground">{p.detail}</span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
