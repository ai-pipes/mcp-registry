import { useId } from 'react';
import { Label } from '@/components/ui/label';
import { RadioGroupItem } from '@/components/ui/radio-group';

/** One choice of a `RadioGroup`, with what it means under it. */
export function RadioChoice({
  value,
  label,
  hint,
}: {
  value: string;
  label: string;
  hint?: string | undefined;
}) {
  const id = useId();
  return (
    <div className="flex flex-col gap-0.5">
      <Label className="font-normal">
        <RadioGroupItem value={value} aria-describedby={hint === undefined ? undefined : id} />
        {label}
      </Label>
      {hint !== undefined && (
        <p id={id} className="pl-[25px] text-[0.8125rem] text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}
