import { SearchIcon, XIcon } from 'lucide-react';
import { useRef, useState, type ReactNode } from 'react';
import { FilterSelect, type FilterSelectProps } from '@/components/FilterSelect.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

interface ListSearch {
  label: string;
  value: string;
  onChange: (v: string) => void;
  /** The text of a button. With it `onChange` comes by the button and by Enter, not by every letter. */
  submit?: string;
  maxLength?: number;
}

export interface ListFiltersProps {
  search?: ListSearch;
  filters: ({ name: string } & FilterSelectProps)[];
  /** Filters of another kind, after the others. */
  children?: ReactNode;
  active: boolean;
  onClear: () => void;
}

const SEARCH_WIDTH = 'basis-full md:max-w-[420px] md:flex-[1_1_240px]';

/** The search and the filters above a list. The values come from `useListState`. */
export function ListFilters({ search, filters, children, active, onClear }: ListFiltersProps) {
  const group = useRef<HTMLDivElement>(null);
  const value = search?.value ?? '';
  // What is typed and not searched yet, until another search comes: by Back, or from this field.
  const [draft, setDraft] = useState({ of: value, text: value });
  if (draft.of !== value) setDraft({ of: value, text: value });
  const field = search && (
    <Input
      type="search"
      aria-label={search.label}
      placeholder={search.label}
      maxLength={search.maxLength}
      value={search.submit === undefined ? value : draft.text}
      onChange={(e) => {
        if (search.submit === undefined) search.onChange(e.target.value);
        else setDraft({ of: value, text: e.target.value });
      }}
      className={cn(search.submit === undefined && SEARCH_WIDTH)}
    />
  );
  return (
    <div
      ref={group}
      role="group"
      aria-label={strings.list.filters}
      tabIndex={-1}
      className="flex flex-wrap items-start gap-2.5"
    >
      {search?.submit === undefined ? (
        field
      ) : (
        <form
          role="search"
          className={cn('flex gap-2', SEARCH_WIDTH)}
          onSubmit={(e) => {
            e.preventDefault();
            search.onChange(draft.text);
          }}
        >
          {field}
          <Button type="submit" variant="outline" className="md:mt-px">
            <SearchIcon aria-hidden />
            {search.submit}
          </Button>
        </form>
      )}
      {filters.map(({ name, ...filter }) => (
        <FilterSelect key={name} {...filter} />
      ))}
      {children}
      {active && (
        <Button
          variant="ghost"
          // The fields line up by the top, as one may have an error under it; this one is 2px shorter.
          className="md:mt-px"
          onClick={() => {
            setDraft({ of: value, text: '' });
            onClear();
            // This button disappears: the focus stays here. Not in the search field: on a phone that
            // would open the keyboard.
            group.current?.focus();
          }}
        >
          <XIcon aria-hidden />
          {strings.list.clear}
        </Button>
      )}
    </div>
  );
}
