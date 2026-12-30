import type { LocalGroupMember } from '@mcp/contracts';
import { useMemo, useState } from 'react';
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
import { visibleText } from '@/lib/hiddenText.ts';
import { keptOnEscape } from '@/lib/keptOnEscape.ts';
import { strings } from '@/strings.ts';

const t = strings.people;

interface Person {
  id: string;
  name: string;
  /** The email, or the sub without one, and whether it is a service account or disabled. */
  detail: string;
  /** Found by it, too. */
  sub: string;
}

export interface PeoplePickerProps {
  /** The id of the input, for its `<Label htmlFor>`. */
  id: string;
  /** The user ids picked, in order. */
  value: string[];
  onChange: (ids: string[]) => void;
  invalid?: true | undefined;
  describedBy?: string | undefined;
  /** Names those picked whom the list does not have. */
  members?: Pick<LocalGroupMember, 'id' | 'name'>[];
  /** Shows the hidden characters of the names. */
  showHidden?: boolean;
  /** Says that nobody was found, when the list may lack somebody. */
  noMatch?: string | undefined;
  placeholder?: string | undefined;
  /** One person at a time: another one takes the place of the first, and the list closes. */
  single?: boolean;
}

const matches = (p: Person, query: string) =>
  `${p.name} ${p.detail} ${p.sub}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase());

/**
 * A multi-select of people and service accounts (`GET /api/users`, admin), as chips. A picked id
 * that neither the list nor `members` knows (yet) shows as the id itself.
 */
export function PeoplePicker({
  id,
  value,
  onChange,
  invalid,
  describedBy,
  members = [],
  showHidden = false,
  noMatch = t.empty,
  placeholder = t.placeholder,
  single = false,
}: PeoplePickerProps) {
  const users = useUsers();
  const anchor = useComboboxAnchor();
  const [open, setOpen] = useState(false);
  const options = useMemo<Person[]>(
    () =>
      (users.data ?? []).map((u) => ({
        id: u.id,
        name: u.name,
        detail: [
          u.email ?? u.sub,
          u.kind === 'service' ? t.serviceAccount : '',
          u.disabled ? t.disabled : '',
        ]
          .filter((s) => s !== '')
          .join(' · '),
        sub: u.sub,
      })),
    [users.data],
  );
  const selected = value.map(
    (uid) =>
      options.find((o) => o.id === uid) ?? {
        id: uid,
        name: members.find((m) => m.id === uid)?.name ?? uid,
        detail: '',
        sub: '',
      },
  );
  const shown = (text: string) => (showHidden ? visibleText(text) : text);
  return (
    <Combobox
      multiple
      open={open}
      onOpenChange={setOpen}
      items={options}
      value={selected}
      onValueChange={(next: Person[], details) => {
        if (keptOnEscape(details)) return;
        const ids = next.map((p) => p.id);
        if (!single) return onChange(ids);
        const picked = details.reason === 'item-press';
        if (picked) setOpen(false);
        // Picked once more, the person stays: the button of the chip takes them away.
        if (!picked || ids.length > 0) onChange(ids.slice(-1));
      }}
      itemToStringLabel={(p: Person) => p.name}
      isItemEqualToValue={(a: Person, b: Person) => a.id === b.id}
      filter={matches}
    >
      <ComboboxChips ref={anchor}>
        <ComboboxValue>
          {(picked: Person[]) => (
            <>
              {picked.map((p) => (
                <ComboboxChip key={p.id} removeLabel={shown(t.remove(p.name))}>
                  {shown(p.name)}
                </ComboboxChip>
              ))}
              <ComboboxChipsInput
                id={id}
                placeholder={picked.length === 0 ? placeholder : ''}
                aria-invalid={invalid}
                aria-describedby={describedBy}
              />
            </>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor}>
        <ComboboxEmpty>{noMatch}</ComboboxEmpty>
        <ComboboxList>
          {(p: Person) => (
            <ComboboxItem key={p.id} value={p}>
              <span>{shown(p.name)}</span>
              <span className="text-xs text-muted-foreground">{shown(p.detail)}</span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
