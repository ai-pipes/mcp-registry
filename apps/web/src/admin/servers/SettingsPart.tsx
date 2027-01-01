import { useId, type ReactNode } from 'react';
import { CARD, PANEL_TITLE } from '@/components/Panel.tsx';
import { cn } from '@/lib/utils.ts';

/** A card with settings that belong together. */
export function SettingsPart({
  title,
  hint,
  children,
}: {
  title: string;
  hint?: string;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} className={cn(CARD, 'flex flex-col gap-4 px-4 py-5 md:px-6')}>
      <div>
        <h2 id={id} className={PANEL_TITLE}>
          {title}
        </h2>
        {hint !== undefined && <p className="mt-1 text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </section>
  );
}
