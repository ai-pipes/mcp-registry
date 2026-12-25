import { CheckIcon, MinusIcon, TriangleAlertIcon, XIcon, type LucideIcon } from 'lucide-react';
import { cn } from '@/lib/utils.ts';

const TONES = {
  success: { icon: CheckIcon, color: 'text-success' },
  warning: { icon: TriangleAlertIcon, color: 'text-warning' },
  destructive: { icon: XIcon, color: 'text-destructive' },
  muted: { icon: MinusIcon, color: 'text-muted-foreground' },
} satisfies Record<string, { icon: LucideIcon; color: string }>;

export interface StatusLabelProps {
  tone: keyof typeof TONES;
  children: string;
}

/** A state as an icon and a word: the colour alone never tells it. */
export function StatusLabel({ tone, children }: StatusLabelProps) {
  const { icon: Icon, color } = TONES[tone];
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1.5 text-[0.8125rem] font-[550] whitespace-nowrap',
        color,
      )}
    >
      <Icon aria-hidden className="size-[15px] shrink-0 stroke-[2.2]" />
      {children}
    </span>
  );
}
