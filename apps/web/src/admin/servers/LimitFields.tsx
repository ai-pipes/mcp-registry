import { useId } from 'react';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { strings } from '@/strings.ts';
import type { FieldErrors, FormState } from './formModel.ts';
import { TextField } from './TextField.tsx';

const t = strings.form;

/** How much a server may be used, and what becomes of the tools it adds. */
export function LimitFields({
  f,
  errors,
  onChange,
  creating,
}: {
  f: FormState;
  errors: FieldErrors;
  onChange: (patch: Partial<FormState>) => void;
  /** The first update brings nothing but new tools. */
  creating: boolean;
}) {
  const id = useId();
  return (
    <>
      <div className="grid items-start gap-4 md:grid-cols-2">
        <TextField
          label={t.dailyLimit}
          hint={t.dailyLimitHint}
          error={errors.dailyLimit}
          inputMode="numeric"
          value={f.dailyLimit}
          onChange={(dailyLimit) => onChange({ dailyLimit })}
        />
        <TextField
          label={t.timeout}
          hint={t.timeoutHint}
          error={errors.timeoutMs}
          inputMode="decimal"
          value={f.timeoutSeconds}
          onChange={(timeoutSeconds) => onChange({ timeoutSeconds })}
        />
      </div>
      <div className="flex items-start gap-3.5">
        <Switch
          id={id}
          aria-labelledby={`${id}-label`}
          aria-describedby={`${id}-hint`}
          checked={f.hideNewTools}
          onCheckedChange={(hideNewTools) => onChange({ hideNewTools })}
        />
        <div className="flex min-w-0 flex-col gap-1">
          <Label id={`${id}-label`} htmlFor={id} className="leading-[22px]">
            {t.newTools}
          </Label>
          <p id={`${id}-hint`} className="text-[0.8125rem] text-muted-foreground">
            {creating ? t.newToolsHintCreate : t.newToolsHint}
          </p>
        </div>
      </div>
    </>
  );
}
