import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

/** At the end of a row. */
export function RevokeButton({
  label,
  heir,
  onClick,
}: {
  label: string;
  /** Takes the focus (`tabIndex={-1}`) when the row goes. */
  heir: RefObject<HTMLElement | null>;
  onClick: () => void;
}) {
  return (
    <HandOverButton
      heir={heir}
      variant="ghost"
      // Alone under the text of a card its word, not its invisible edge, stands in line with that. The
      // card would cut the focus ring there.
      className="text-destructive focus-visible:-outline-offset-2 @max-[760px]:only:-ml-3.75"
      aria-label={visibleText(label)}
      onClick={onClick}
    >
      {strings.tokens.revoke}
    </HandOverButton>
  );
}
