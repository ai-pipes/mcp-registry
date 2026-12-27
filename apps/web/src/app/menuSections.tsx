import { SECTIONS, type Mode, type Section } from '@/app/sections.ts';
import type { MenuCounts } from '@/app/useMenuCounts.ts';
import { strings } from '@/strings.ts';

/** The sections of a mode that the person has. */
export function sectionsOf(mode: Mode, { showReviews }: MenuCounts): Section[] {
  return SECTIONS.filter((s) => s.mode === mode && (s.id !== 'reviews' || showReviews));
}

/** The number beside a section: what is seen, and the name of the link that says it. */
export function sectionCount(
  { id, label }: Section,
  counts: MenuCounts,
): { text: string; name: string } | undefined {
  const [count, named] =
    id === 'tools'
      ? [counts.tools, strings.nav.toSignInAgain]
      : id === 'reviews'
        ? [counts.reviews, strings.nav.waiting]
        : [0, undefined];
  if (!named || count === 0) return undefined;
  const text = count > 99 ? '99+' : String(count);
  return { text, name: named(label, text) };
}

/** Not read aloud by itself: the link's name has it. */
export function CountBadge({ text }: { text: string }) {
  return (
    <span
      aria-hidden
      className="min-w-5.25 rounded-full bg-primary px-1.5 text-center text-[0.8125rem] leading-5.25 font-semibold text-primary-foreground tabular-nums"
    >
      {text}
    </span>
  );
}
