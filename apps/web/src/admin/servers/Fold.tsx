import { ChevronRightIcon } from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';
import { cn } from '@/lib/utils.ts';
import type { FieldErrors, FieldName } from './formModel.ts';

/**
 * Settings few need, under a button. It opens by itself when one of them is not the usual one, and
 * once for each refusal of one; only the person closes it.
 */
export function Fold({
  title,
  unusual,
  errors,
  refusal,
  fields,
  children,
}: {
  title: string;
  unusual: boolean;
  errors: FieldErrors;
  /** Another one with each refusal: `errors` also changes when one of them is dealt with. */
  refusal: unknown;
  /** The ones inside. */
  fields: readonly FieldName[];
  children: ReactNode;
}) {
  const id = useId();
  const refused = fields.some((name) => errors[name] !== undefined);
  const [open, setOpen] = useState(unusual || refused);
  const [seen, setSeen] = useState({ unusual, refusal });
  if (seen.unusual !== unusual || seen.refusal !== refusal) {
    setSeen({ unusual, refusal });
    if ((unusual && !seen.unusual) || (refused && seen.refusal !== refusal)) setOpen(true);
  }
  return (
    <div className="flex flex-col gap-4">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className="flex min-h-6 cursor-pointer items-center gap-1.5 self-start rounded-sm text-left text-brand-text hover:underline"
      >
        <ChevronRightIcon
          aria-hidden
          className={cn('size-4 shrink-0 transition-transform', open && 'rotate-90')}
        />
        {title}
      </button>
      <div id={id} hidden={!open} className="flex flex-col gap-4">
        {open && children}
      </div>
    </div>
  );
}
