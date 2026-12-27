import { CopyIcon } from 'lucide-react';
import { createContext, use, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import type { CopyFieldProps } from '@/components/CopyField.tsx';
import { Button } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { WholeWords } from '@/components/WholeWords.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.copy;

const Last = createContext<{ copied: string | null; setCopied: (id: string) => void } | null>(null);

/** Only one text is in the clipboard: of the blocks in it, the last one copied says so. */
export function CopyGroup({ children }: { children: ReactNode }) {
  const [copied, setCopied] = useState<string | null>(null);
  const value = useMemo(() => ({ copied, setCopied }), [copied]);
  return <Last value={value}>{children}</Last>;
}

/** A text to copy, in full: a command, or with `note` a sentence and what it is about. */
export function CopyBlock({ label, value, note, onCopied }: CopyFieldProps & { note?: string }) {
  const id = useId();
  const text = useRef<HTMLElement>(null);
  const last = use(Last);
  const copied = last?.copied === id;
  const [failed, setFailed] = useState(false);

  async function copy() {
    try {
      // `clipboard` is undefined outside secure contexts, which the try turns into a failure.
      await navigator.clipboard.writeText(value);
    } catch {
      if (text.current) window.getSelection()?.selectAllChildren(text.current);
      setFailed(true);
      return;
    }
    setFailed(false);
    last?.setCopied(id);
    onCopied?.();
  }

  const word = copied ? t.copied : t.copy;
  return (
    <div className="flex flex-col gap-1.5 self-stretch">
      <div
        className={cn(
          'flex items-center gap-2.5 rounded-md bg-muted p-3 pl-4',
          note === undefined && 'max-md:flex-wrap',
        )}
      >
        {note === undefined ? (
          <code
            ref={text}
            className="min-w-0 flex-1 font-mono text-[0.8125rem] wrap-anywhere max-md:basis-full"
          >
            <WholeWords text={value} />
          </code>
        ) : (
          <div className="min-w-0 flex-1 wrap-anywhere">
            <span ref={text} className="block">
              {value}
            </span>
            <p className="text-[0.8125rem] text-muted-foreground">
              <VisibleText text={note} />
            </p>
          </div>
        )}
        <Button
          type="button"
          size="sm"
          // A command is what the step is about.
          variant={note === undefined && !copied ? 'default' : 'outline'}
          // As wide with either word, or the text beside it would be broken anew.
          className="min-w-25"
          aria-label={`${word}: ${label}`}
          onClick={() => void copy()}
        >
          <CopyIcon aria-hidden />
          {word}
        </Button>
      </div>
      <p role="status" className={failed ? 'text-sm text-muted-foreground' : 'sr-only'}>
        {failed && t.failed}
        {copied && !failed && t.copied}
      </p>
    </div>
  );
}
