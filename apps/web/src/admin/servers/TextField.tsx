import type { ComponentProps } from 'react';
import { Field } from '@/components/Field.tsx';
import { Input } from '@/components/ui/input';

/** A labelled line of text with its hint and its error. */
export function TextField({
  label,
  labelNote,
  hint,
  error,
  onChange,
  ...input
}: Pick<ComponentProps<typeof Field>, 'label' | 'labelNote' | 'hint' | 'error'> & {
  value: string;
  onChange: (value: string) => void;
} & Pick<
    ComponentProps<typeof Input>,
    'type' | 'maxLength' | 'inputMode' | 'autoComplete' | 'placeholder'
  >) {
  return (
    <Field label={label} labelNote={labelNote} hint={hint} error={error}>
      {({ id, invalid, describedBy }) => (
        <Input
          type="text"
          autoComplete="off"
          maxLength={2048}
          {...input}
          id={id}
          aria-invalid={invalid}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  );
}
