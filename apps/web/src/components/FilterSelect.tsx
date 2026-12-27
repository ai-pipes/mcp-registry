import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { VisibleText } from '@/components/VisibleText.tsx';

export interface FilterSelectProps {
  label: string;
  /** The first choice, "any": its value is an empty string. */
  any: string;
  value: string;
  options: { value: string; label: string }[];
  onChange: (v: string) => void;
}

/** One filter above a list: a choice from a few values. */
export function FilterSelect({ label, any, value, options, onChange }: FilterSelectProps) {
  const items = [{ value: '', label: any }, ...options];
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(v) => {
        // Base UI also tells of the choice that is already made.
        if ((v ?? '') !== value) onChange(v ?? '');
      }}
    >
      {/* "Any" is a choice here, not a missing value: no placeholder colour. */}
      <SelectTrigger aria-label={label} className="max-w-full data-placeholder:text-foreground">
        <SelectValue>
          {(v: string) => (
            <span className="truncate">
              <VisibleText text={items.find((item) => item.value === v)?.label ?? ''} />
            </span>
          )}
        </SelectValue>
      </SelectTrigger>
      <SelectContent>
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            <span>
              <VisibleText text={item.label} />
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
