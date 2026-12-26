import { XIcon } from 'lucide-react';
import { useRef } from 'react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { strings } from '@/strings.ts';

export interface ListFiltersProps {
  search: { label: string; value: string; onChange: (v: string) => void };
  filters: {
    name: string;
    label: string;
    /** The first choice, "any": its value is an empty string. */
    any: string;
    value: string;
    options: { value: string; label: string }[];
    onChange: (v: string) => void;
  }[];
  active: boolean;
  onClear: () => void;
}

/** The search and the filters above a list. The values come from `useListState`. */
export function ListFilters({ search, filters, active, onClear }: ListFiltersProps) {
  const group = useRef<HTMLDivElement>(null);
  return (
    <div
      ref={group}
      role="group"
      aria-label={strings.list.filters}
      tabIndex={-1}
      className="flex flex-wrap items-center gap-2.5"
    >
      <Input
        type="search"
        aria-label={search.label}
        placeholder={search.label}
        value={search.value}
        onChange={(e) => search.onChange(e.target.value)}
        className="basis-full md:max-w-[420px] md:flex-[1_1_240px]"
      />
      {filters.map(({ name, label, any, value, options, onChange }) => {
        const items = [{ value: '', label: any }, ...options];
        return (
          <Select key={name} items={items} value={value} onValueChange={(v) => onChange(v ?? '')}>
            {/* "Any" is a choice here, not a missing value: no placeholder colour. */}
            <SelectTrigger
              aria-label={label}
              className="max-w-full data-placeholder:text-foreground"
            >
              <SelectValue>
                {(v: string) => (
                  <span className="truncate">{items.find((item) => item.value === v)?.label}</span>
                )}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {items.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        );
      })}
      {active && (
        <Button
          variant="ghost"
          onClick={() => {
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
