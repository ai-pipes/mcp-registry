import { Fragment, useState } from 'react';
import {
  Combobox,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  ComboboxLabel,
  ComboboxList,
  ComboboxTrigger,
} from '@/components/ui/combobox';
import { VisibleText } from '@/components/VisibleText.tsx';
import { strings } from '@/strings.ts';

const t = strings.log;

interface Option {
  value: string;
  label: string;
  /** The choices of one group stand together, in the order the groups first come. */
  group?: string | undefined;
  /** More text to find it by, not shown. */
  keywords?: string | undefined;
}

export interface FilterComboboxProps {
  label: string;
  /** The first choice, "any": its value is an empty string. */
  any: string;
  value: string;
  options: Option[];
  onChange: (v: string) => void;
  /** A choice made of what is typed, for a value the options do not have; null for none. */
  custom?: ((typed: string) => { value: string; label: string } | null) | undefined;
}

/** `name` is empty for the choices outside the groups. */
interface Group {
  name: string;
  items: Option[];
}

function inGroups(options: Option[]): Group[] {
  const groups = new Map<string, Option[]>([['', []]]);
  for (const option of options) {
    const name = option.group ?? '';
    groups.set(name, [...(groups.get(name) ?? []), option]);
  }
  return Array.from(groups, ([name, items]) => ({ name, items }));
}

function item(option: Option) {
  return (
    <ComboboxItem key={option.value} value={option}>
      <span className="min-w-0 wrap-anywhere">
        <VisibleText text={option.label} />
      </span>
    </ComboboxItem>
  );
}

/** One filter above a list, as `FilterSelect`, with a search: for more values than one can scan. */
export function FilterCombobox({
  label,
  any,
  value,
  options,
  onChange,
  custom,
}: FilterComboboxProps) {
  const [query, setQuery] = useState('');
  const first: Option = { value: '', label: any };
  const known = [first, ...options].find((option) => option.value === value);
  const own = known ? null : custom?.(value);
  // The address may name what the options do not have (any more): it stays in view and in the list.
  const chosen: Option = known ?? (own?.value === value ? own : { value, label: value });
  const all = known ? [first, ...options] : [first, chosen, ...options];

  const typed = query.trim();
  const made = typed === '' ? null : custom?.(typed);
  const offered = made && !all.some((option) => option.value === made.value) ? made : null;
  const groups = inGroups(all);
  if (offered) groups.push({ name: '', items: [offered] });

  return (
    <Combobox
      items={groups}
      value={chosen}
      onValueChange={(option: Option | null) => {
        if (option && option.value !== value) onChange(option.value);
      }}
      isItemEqualToValue={(a: Option, b: Option) => a.value === b.value}
      filter={(option: Option, text) =>
        option === offered ||
        `${option.label} ${option.keywords ?? ''}`
          .toLocaleLowerCase()
          .includes(text.trim().toLocaleLowerCase())
      }
      inputValue={query}
      onInputValueChange={setQuery}
      autoHighlight
    >
      {/* The look of select.tsx: it stands in one row with the selects. */}
      <ComboboxTrigger
        aria-label={label}
        className="flex h-(--control-height) w-fit max-w-full items-center justify-between gap-2.5 rounded-md border border-input bg-card py-2 pr-2.5 pl-3 text-base whitespace-nowrap transition-colors [--control-height:--spacing(11)] md:[--control-height:--spacing(10.5)] md:text-[0.9375rem] [&_svg]:shrink-0"
      >
        <span className="truncate">
          <VisibleText text={chosen.label} />
        </span>
      </ComboboxTrigger>
      <ComboboxContent aria-label={label} className="w-80">
        <ComboboxInput aria-label={t.search} placeholder={t.search} showTrigger={false} />
        <ComboboxEmpty>{t.nothingFound}</ComboboxEmpty>
        <ComboboxList>
          {(group: Group, i: number) =>
            group.name === '' ? (
              <Fragment key={i}>{group.items.map(item)}</Fragment>
            ) : (
              <ComboboxGroup key={i} items={group.items}>
                <ComboboxLabel>{group.name}</ComboboxLabel>
                <ComboboxCollection>{item}</ComboboxCollection>
              </ComboboxGroup>
            )
          }
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
