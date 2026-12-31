import { FileIcon, TriangleAlertIcon, type LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { cn } from '@/lib/utils.ts';

const TONES = {
  warning: { icon: TriangleAlertIcon, ground: 'bg-warning-muted', color: 'text-warning' },
  destructive: {
    icon: TriangleAlertIcon,
    ground: 'bg-destructive-muted',
    color: 'text-destructive',
  },
  info: { icon: FileIcon, ground: 'bg-brand-muted', color: 'text-brand-text' },
};

/** Across the page, under its title: what to know about it, and what can be done about that. */
export function Bar({
  tone = 'warning',
  icon,
  title,
  children,
  actions,
}: {
  tone?: keyof typeof TONES;
  /** In place of the one of the tone. */
  icon?: LucideIcon;
  title?: string;
  children: ReactNode;
  /** At the end; on a phone under the text. */
  actions?: ReactNode;
}) {
  const { icon: usual, ground, color } = TONES[tone];
  const Icon = icon ?? usual;
  return (
    <div className={cn('flex gap-2.5 rounded-xl px-4.5 py-3.5', ground)}>
      <Icon aria-hidden className={cn('mt-0.5 size-4.5 shrink-0', color)} />
      <div className="flex min-w-0 flex-1 flex-col gap-2.5 md:flex-row md:items-start md:justify-between">
        <div className="min-w-0 wrap-anywhere">
          {title && <p className="font-semibold">{title}</p>}
          <p>{children}</p>
        </div>
        {actions && <div className="flex shrink-0 flex-wrap items-center gap-2.5">{actions}</div>}
      </div>
    </div>
  );
}
