import { Radio } from '@base-ui/react/radio';
import { segment, segmentedList } from '@/app/segmented.ts';
import { RadioGroup } from '@/components/ui/radio-group';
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
    <RadioGroup
      aria-label={t.label}
      value={choice}
      onValueChange={setThemeChoice}
      className={segmentedList}
    >
      {ITEMS.map((item) => (
        // The kit's radio is a circle beside its label; here the label itself is the control.
        <Radio.Root key={item.value} value={item.value} className={segment}>
          {item.label}
        </Radio.Root>
      ))}
    </RadioGroup>
  );
}
