import { CopyIcon } from 'lucide-react';
import { useId, useRef } from 'react';
import { notify } from '@/lib/notify.ts';
import { useCopy } from '@/lib/useCopy.ts';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { strings } from '@/strings.ts';

export interface CopyFieldProps {
  label: string;
  value: string;
  /** The value is in the clipboard. */
  onCopied?: () => void;
}

/**
 * Read-only value with a copy button. Where the clipboard cannot be used, the text is selected and
 * a hint says to copy it.
 */
export function CopyField({ label, value, onCopied }: CopyFieldProps) {
  const id = useId();
  const hintId = `${id}-hint`;
  const input = useRef<HTMLInputElement>(null);
  const { copy, failed } = useCopy(value, () => {
    input.current?.focus();
    input.current?.select();
  });

  async function onCopy() {
    if (!(await copy())) return;
    notify.success(strings.copy.copied);
    onCopied?.();
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={id}
          ref={input}
          readOnly
          value={value}
          className="font-mono text-xs"
          aria-describedby={failed ? hintId : undefined}
          onFocus={(e) => e.currentTarget.select()}
        />
        <Button
          type="button"
          variant="outline"
          size="icon"
          aria-label={`${strings.copy.copy}: ${label}`}
          title={strings.copy.copy}
          onClick={() => void onCopy()}
        >
          <CopyIcon aria-hidden />
        </Button>
      </div>
      {failed && (
        <p id={hintId} className="text-sm text-muted-foreground">
          {strings.copy.failed}
        </p>
      )}
    </div>
  );
}
