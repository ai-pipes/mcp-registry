import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { setThemeChoice, useTheme, type ThemeChoice } from '@/lib/theme.ts';
import { strings } from '@/strings.ts';

const t = strings.theme;

const ITEMS: { value: ThemeChoice; label: string }[] = [
  { value: 'system', label: t.system },
  { value: 'light', label: t.light },
  { value: 'dark', label: t.dark },
];

export function ThemeSwitch() {
  const { choice } = useTheme();
  return (
    <Select
      value={choice}
      onValueChange={(value) => {
        if (value !== null) setThemeChoice(value);
      }}
      items={ITEMS}
    >
      <SelectTrigger size="sm" aria-label={t.label} className="w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {ITEMS.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
