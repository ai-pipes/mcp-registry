import type { AuditEntry } from '@mcp/contracts';
import { useRef, type ReactNode } from 'react';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatExactDateTime } from '@/lib/format.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.audit.record;

const none = <span className="text-muted-foreground">{t.none}</span>;

function Code({ text }: { text: string }) {
  return (
    <span className="font-mono text-[0.8125rem]">
      <VisibleText text={text} />
    </span>
  );
}

/** A name, and under it the id or the code it stands for when that says something else. */
function Named({ name, code }: { name: string | null; code: string | null | undefined }) {
  if (name === null && !code) return none;
  return (
    <>
      {name !== null && <VisibleText text={name} />}
      {code && code !== name && (
        <>
          {name !== null && ' '}
          <span className={cn(name !== null && 'block')}>
            <Code text={code} />
          </span>
        </>
      )}
    </>
  );
}

function Field({
  term,
  wide = false,
  children,
}: {
  term: string;
  /** Under its name on a phone. */
  wide?: boolean;
  children: ReactNode;
}) {
  return (
    <>
      <dt className={cn('text-muted-foreground', wide && 'max-sm:col-span-2')}>{term}</dt>
      <dd className={cn('min-w-0 wrap-anywhere', wide && 'max-sm:col-span-2')}>{children}</dd>
    </>
  );
}

/** A record in words, with the names the page knows. */
export interface Told {
  what: string;
  target: string | null;
  /** With the id of a person who has no name (any more). */
  who: { name: string | null; person: boolean; id: string | undefined };
}

interface RecordDialogProps {
  entry: AuditEntry;
  told: Told;
  open: boolean;
  onClose: () => void;
  finalFocus: () => HTMLElement | boolean;
}

/** A record of the audit log as a whole, as it was written. */
export function RecordDialog({ entry, told, open, onClose, finalFocus }: RecordDialogProps) {
  const close = useRef<HTMLButtonElement>(null);
  const { at, action, meta, ip, requestId, via } = entry;
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      {/* The details come first in the order of Tab, but there is nothing to do with them. */}
      <DialogContent initialFocus={close} finalFocus={finalFocus}>
        <DialogHeader className="pr-10">
          <DialogTitle className="wrap-anywhere">
            <VisibleText text={told.what} />
          </DialogTitle>
        </DialogHeader>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
          <Field term={t.when}>
            <time dateTime={at}>{formatExactDateTime(at)}</time>
          </Field>
          <Field term={t.who}>
            <Named name={told.who.name} code={told.who.id} />
          </Field>
          <Field term={t.about}>
            <Named name={told.target} code={entry.target} />
          </Field>
          <Field term={t.through}>{via === null ? none : strings.audit.via[via]}</Field>
          <Field term={t.ip}>{ip === null ? none : <Code text={ip} />}</Field>
          <Field term={t.requestId}>{requestId === null ? none : <Code text={requestId} />}</Field>
          <Field term={t.action}>
            <Code text={action} />
          </Field>
          <Field term={t.details} wide>
            {Object.keys(meta).length === 0 ? (
              none
            ) : (
              <pre
                // Scrolls inside, by the keyboard too.
                tabIndex={0}
                role="group"
                aria-label={t.details}
                className="max-h-60 overflow-auto rounded-md border bg-muted px-3 py-2 font-mono text-[0.8125rem] whitespace-pre-wrap"
              >
                <VisibleText text={JSON.stringify(meta, null, 2)} />
              </pre>
            )}
          </Field>
        </dl>
        <DialogFooter>
          <DialogClose ref={close} render={<Button variant="outline" />}>
            {strings.common.close}
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
