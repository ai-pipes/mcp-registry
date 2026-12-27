import { CheckIcon } from 'lucide-react';
import type { ReactNode, RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { IDLE_MINUTES } from '@/lib/useIdleStop.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.home.guide;

/** One step of the guide: its heading opens and closes it. */
export function GuideStep({
  id,
  number,
  title,
  summary,
  open,
  status,
  header,
  body,
  onToggle,
  children,
}: {
  id: string;
  number: number;
  title: string;
  /** What is known of the step while it is closed. */
  summary: string;
  open: boolean;
  status: 'done' | 'skipped' | null;
  header: RefObject<HTMLButtonElement | null>;
  body: RefObject<HTMLDivElement | null>;
  onToggle: () => void;
  /** Hidden, not removed, while the step is closed. */
  children: ReactNode;
}) {
  const done = status === 'done';
  return (
    <li className="border-t first:border-t-0">
      <h2>
        <button
          ref={header}
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={onToggle}
          className="flex w-full cursor-pointer items-center gap-3.5 px-4 py-4 text-left hover:not-aria-expanded:bg-muted focus-visible:-outline-offset-2 md:px-6 md:py-5"
        >
          <span
            aria-hidden
            className={cn(
              'grid size-6.5 shrink-0 place-items-center rounded-full border-2 border-input text-[0.8125rem] font-semibold',
              open && 'border-primary bg-primary text-primary-foreground',
              done && 'border-transparent bg-success-muted text-success',
            )}
          >
            {done ? <CheckIcon className="size-[15px]" /> : number}
          </span>
          <span className="flex min-w-0 flex-1 flex-col wrap-anywhere">
            <span
              className={cn('font-semibold', open && 'text-lg leading-[1.3] tracking-[-0.02em]')}
            >
              {title}
            </span>
            {!open && summary !== '' && (
              <span className="text-[0.8125rem] font-normal text-muted-foreground">
                <VisibleText text={summary} />
              </span>
            )}
          </span>
          {done && <span className="text-[0.8125rem] text-success">{t.done}</span>}
          {status === 'skipped' && (
            <span className="text-[0.8125rem] text-muted-foreground">{t.skipped}</span>
          )}
        </button>
      </h2>
      <div
        ref={body}
        id={id}
        hidden={!open}
        role="group"
        aria-label={title}
        tabIndex={-1}
        // Not a control: it only takes the focus of what goes from the step.
        className="flex flex-col items-start gap-4 px-4 pb-5 outline-none md:pr-6 md:pb-6.5 md:pl-16 [&>p]:max-w-[64ch]"
      >
        {children}
      </div>
    </li>
  );
}

/** The page has stopped looking, or null while it looks. */
export type Stopped = { onCheck: () => void } | null;

/** The page is waiting for something the agent does, or has given up for now. */
export function Waiting({
  text,
  stopped,
  heir,
}: {
  text: string;
  stopped: Stopped;
  /** Takes the focus of the button when it goes. */
  heir: RefObject<HTMLElement | null>;
}) {
  // Not a status: the guide tells it, whatever the step shows.
  if (stopped) {
    return (
      <div className="flex flex-wrap items-center gap-x-3.5 gap-y-2">
        <p className="text-muted-foreground">{t.stopped(IDLE_MINUTES)}</p>
        <HandOverButton heir={heir} variant="outline" onClick={stopped.onCheck}>
          {t.checkNow}
        </HandOverButton>
      </div>
    );
  }
  return (
    <p role="status" className="flex items-baseline gap-2.5 text-muted-foreground">
      <span
        aria-hidden
        className="size-2.25 shrink-0 rounded-full bg-brand-text motion-safe:animate-pulse"
      />
      <span className="min-w-0 wrap-anywhere">
        <VisibleText text={text} />
      </span>
    </p>
  );
}
