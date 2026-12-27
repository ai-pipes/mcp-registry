import { XIcon } from 'lucide-react';
import { useRef, type ReactNode } from 'react';
import { FilterSelect, type FilterSelectProps } from '@/components/FilterSelect.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { strings } from '@/strings.ts';

export interface ListFiltersProps {
  search?: { label: string; value: string; onChange: (v: string) => void };
  filters: ({ name: string } & FilterSelectProps)[];
  /** Filters of another kind, after the others. */
  children?: ReactNode;
  active: boolean;
  onClear: () => void;
}

/** The search and the filters above a list. The values come from `useListState`. */
export function ListFilters({ search, filters, children, active, onClear }: ListFiltersProps) {
  const group = useRef<HTMLDivElement>(null);
  return (
    <div
      ref={group}
      role="group"
      aria-label={strings.list.filters}
      tabIndex={-1}
      // Not a control: it only holds the place of Clear.
      className="flex flex-wrap items-start gap-2.5 outline-none"
    >
      {search && (
        <Input
          type="search"
          aria-label={search.label}
          placeholder={search.label}
          value={search.value}
          onChange={(e) => search.onChange(e.target.value)}
          className="basis-full md:max-w-[420px] md:flex-[1_1_240px]"
        />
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
          // The field with the focus keeps it until the click: one that is left may show an error,
          // which would move this button from under the pointer.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            // This button disappears: the focus stays here. Not in the search field: on a phone that
            // would open the keyboard. First, as a field that is left may still change its filter.
            group.current?.focus();
            onClear();
          }}
        >
          <XIcon aria-hidden />
          {strings.list.clear}
        </Button>
      )}
    </div>
  );
}
