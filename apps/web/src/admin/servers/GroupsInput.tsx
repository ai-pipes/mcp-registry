import { useRef, type KeyboardEvent } from 'react';
import { useKnownGroups } from '@/api/queries.ts';
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  useComboboxAnchor,
} from '@/components/ui/combobox';
import { VisibleText } from '@/components/VisibleText.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { keptOnEscape } from '@/lib/keptOnEscape.ts';
import { strings } from '@/strings.ts';

const t = strings.form;

export interface GroupsInputProps {
  /** The id of the input, for its `<Label htmlFor>`. */
  id: string;
  /** The groups picked, in order. */
  value: string[];
  onChange: (groups: string[]) => void;
  /** The text typed in the input (a group not added yet). */
  draft: string;
  onDraftChange: (draft: string) => void;
  invalid?: true | undefined;
  describedBy?: string | undefined;
  /** Which of the known groups are worth suggesting; all of them without it. */
  suggest?: (group: string) => boolean;
}

/**
 * The groups of an access, as chips: suggestions from `GET /api/groups/known` (local
 * groups and the groups people have), and any other name typed and added with Enter or by picking
 * "Add …", since an IdP group may have no member the gateway knows yet.
 */
export function GroupsInput({
  id,
  value,
  onChange,
  draft,
  onDraftChange,
  invalid,
  describedBy,
  suggest = () => true,
}: GroupsInputProps) {
  const known = useKnownGroups();
  const anchor = useComboboxAnchor();
  const highlighted = useRef<string | undefined>(undefined);
  const typed = draft.trim();
  const listed = [...new Set([...(known.data ?? []).filter(suggest), ...value])];
  const items = typed === '' || listed.includes(typed) ? listed : [...listed, typed];

  function addTyped() {
    if (!value.includes(typed)) onChange([...value, typed]);
    onDraftChange('');
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    // Enter with nothing highlighted adds what was typed (and never submits the form).
    if (e.key !== 'Enter' || highlighted.current !== undefined || typed === '') return;
    e.preventDefault();
    addTyped();
  }

  return (
    <Combobox
      multiple
      items={items}
      value={value}
      onValueChange={(next: string[], details) => {
        if (keptOnEscape(details)) return;
        onChange(next);
        onDraftChange('');
      }}
      inputValue={draft}
      onInputValueChange={(next, details) => {
        // The combobox clears the input when the list closes (a click elsewhere, Tab, Escape):
        // what was typed is kept as a group rather than lost. Picking an item closes it as well, but
        // then the text was only the search; and typing it away is just typing.
        const cleared = details.reason !== 'input-change' && !details.isItemPress;
        if (next === '' && typed !== '' && cleared) addTyped();
        else onDraftChange(next);
      }}
      onItemHighlighted={(item: string | undefined) => {
        highlighted.current = item;
      }}
    >
      <ComboboxChips ref={anchor}>
        <ComboboxValue>
          {(picked: string[]) => (
            <>
              {picked.map((g) => (
                <ComboboxChip
                  key={g}
                  className="h-auto min-h-6 max-w-full wrap-anywhere whitespace-normal"
                  removeLabel={visibleText(t.removeGroup(g))}
                >
                  <span className="min-w-0">
                    <VisibleText text={g} />
                  </span>
                </ComboboxChip>
              ))}
              <ComboboxChipsInput
                id={id}
                placeholder={picked.length === 0 ? t.groupsPlaceholder : ''}
                maxLength={200}
                aria-invalid={invalid}
                aria-describedby={describedBy}
                onKeyDown={onKeyDown}
              />
            </>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor}>
        <ComboboxList>
          {(g: string) => (
            <ComboboxItem key={g} value={g}>
              {/* One element: the parts of the text would stand apart. */}
              <span>
                <VisibleText text={listed.includes(g) ? g : t.useGroup(g)} />
              </span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
