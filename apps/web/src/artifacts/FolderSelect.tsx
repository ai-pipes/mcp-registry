import type { FolderView } from '@mcp/contracts';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

const t = strings.folders;

/** The folder's name with its audience as text; the name alone where the server does not tell it. */
const labelOf = (f: FolderView): string =>
  visibleText(f.audience === undefined ? f.name : `${f.name} — ${t.audience[f.audience]}`);

interface FolderSelectProps {
  folders: FolderView[];
  /** null while none is chosen. */
  value: string | null;
  onChange: (slug: string) => void;
  id?: string | undefined;
  labelledBy?: string | undefined;
  describedBy?: string | undefined;
  invalid?: true | undefined;
  readOnly?: boolean;
}

/** The folder an artifact is put into: every option, and the one chosen, says who will see it. */
export function FolderSelect({
  folders,
  value,
  onChange,
  id,
  labelledBy,
  describedBy,
  invalid,
  readOnly = false,
}: FolderSelectProps) {
  const items = folders.map((f) => ({ value: f.slug, label: labelOf(f) }));
  return (
    <Select
      items={items}
      value={value}
      readOnly={readOnly}
      onValueChange={(v) => {
        if (typeof v === 'string') onChange(v);
      }}
    >
      <SelectTrigger
        id={id}
        aria-labelledby={labelledBy}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        className="w-full"
      >
        <SelectValue placeholder={t.choose} />
      </SelectTrigger>
      <SelectContent>
        {items.map((i) => (
          <SelectItem key={i.value} value={i.value}>
            {i.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
