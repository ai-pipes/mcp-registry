import { CopyIcon } from 'lucide-react';
import { useEffect, useId, useRef, type ReactNode, type Ref, type RefObject } from 'react';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { notify } from '@/lib/notify.ts';
import { useCopy } from '@/lib/useCopy.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.skillFiles;

function select(field: HTMLTextAreaElement | null) {
  field?.focus();
  field?.select();
}

/** The source where the clipboard cannot be used: selected, to be copied by hand. */
function SourceField({
  source,
  ref,
}: {
  source: string;
  ref: RefObject<HTMLTextAreaElement | null>;
}) {
  const hint = useId();
  useEffect(() => select(ref.current), [ref]);
  return (
    <div className="flex min-w-0 basis-full flex-col gap-1.5 pr-1.5 md:pr-3.5">
      <Textarea
        ref={ref}
        readOnly
        value={source}
        aria-label={t.source}
        aria-describedby={hint}
        className="max-h-60 font-mono md:text-xs"
        onFocus={(e) => e.currentTarget.select()}
      />
      <p id={hint} className="text-[0.8125rem] text-muted-foreground">
        {strings.copy.failed}
      </p>
    </div>
  );
}

interface HeadProps {
  /** Names the card. */
  id: string;
  path: string;
  /** Where the file is downloaded from. */
  href: string;
  /** The text of the file as it is stored; undefined for what cannot be copied, or not yet. */
  source: string | undefined;
}

function Head({ id, path, href, source }: HeadProps) {
  const field = useRef<HTMLTextAreaElement>(null);
  // The first time the field is not there yet: it takes the focus as it comes.
  const { copy, failed } = useCopy(source ?? '', () => select(field.current));
  const action = { variant: 'ghost', size: 'sm' } as const;

  async function onCopy() {
    if (await copy()) notify.success(strings.copy.copied);
  }

  return (
    <header className="flex flex-wrap items-center gap-x-1 gap-y-2 border-b py-2.5 pr-2.5 pl-4 md:pl-6">
      <h2
        id={id}
        className="min-w-0 flex-1 font-mono text-[0.8125rem] font-semibold break-all max-md:basis-full"
      >
        <VisibleText text={path} />
      </h2>
      {source !== undefined && (
        <Button type="button" {...action} onClick={() => void onCopy()}>
          <CopyIcon aria-hidden />
          {t.copy}
        </Button>
      )}
      <a
        href={href}
        download={path.slice(path.lastIndexOf('/') + 1)}
        className={buttonVariants(action)}
      >
        {t.download}
      </a>
      {source !== undefined && failed && <SourceField source={source} ref={field} />}
    </header>
  );
}

/** One file of a version: its name, what can be done with it, and what is in it. */
export function FileCard({
  ref,
  children,
  ...file
}: Omit<HeadProps, 'id'> & {
  /** Takes the focus of a button that goes from the content. */
  ref?: Ref<HTMLElement>;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section ref={ref} tabIndex={-1} aria-labelledby={id} className={cn(CARD, 'outline-none')}>
      {/* Of one file only: what a copy of another one said goes with it. */}
      <Head key={file.href} id={id} {...file} />
      <div className="px-4 py-5 md:px-6">{children}</div>
    </section>
  );
}
