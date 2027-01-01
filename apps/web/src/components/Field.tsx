import { useId, type ReactNode } from 'react';
import { Label } from '@/components/ui/label';

interface FieldProps {
  label: string;
  /** Beside the label, and no part of the name of the control. */
  labelNote?: ReactNode;
  /** The control's id; a generated one when omitted. */
  id?: string | undefined;
  hint?: string | undefined;
  error?: string | undefined;
  children: (a: {
    id: string;
    invalid: true | undefined;
    describedBy: string | undefined;
  }) => ReactNode;
}

/** Label, control, hint and the error under it (wired with aria-invalid / aria-describedby). */
export function Field({ label, labelNote, id: givenId, hint, error, children }: FieldProps) {
  const generated = useId();
  const id = givenId ?? generated;
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = [error ? errorId : null, hint ? hintId : null].filter(Boolean).join(' ');
  return (
    <div className="flex flex-col gap-1.5">
      {labelNote ? (
        <div className="flex h-4 items-center gap-2">
          <Label htmlFor={id}>{label}</Label>
          {labelNote}
        </div>
      ) : (
        <Label htmlFor={id}>{label}</Label>
      )}
      {children({
        id,
        invalid: error ? true : undefined,
        describedBy: describedBy || undefined,
      })}
      {error && (
        <p id={errorId} className="text-sm text-destructive">
          {error}
        </p>
      )}
      {hint && (
        <p id={hintId} className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}
