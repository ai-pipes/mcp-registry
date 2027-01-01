import type { TokenSummary } from '@mcp/contracts';
import type { ReactNode, RefObject } from 'react';
import { Bar } from '@/components/Bar.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { formatDay, unbroken } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { toRenew } from './lifetime.ts';

const t = strings.tokens;

/** The tokens that stop working soon: the only one by its name, several by their number. */
export function ExpiringBar({
  tokens,
  now,
  onRenew,
  heir,
}: {
  tokens: TokenSummary[];
  now: Date;
  /** Opens a dialog outside of the bar, which goes when the token is renewed. */
  onRenew: (token: TokenSummary) => void;
  /** Takes the focus (`tabIndex={-1}`) when the bar goes. */
  heir: RefObject<HTMLElement | null>;
}): ReactNode {
  const soon = toRenew(tokens, now);
  const [first] = soon;
  let bar;
  if (first && soon.length === 1) {
    bar = (
      <Bar
        title={visibleText(t.expiresOn(first.name, unbroken(formatDay(first.expiresAt))))}
        actions={
          <HandOverButton
            // The button of another token is another one: the focus does not go over to it unseen.
            key={first.id}
            heir={heir}
            variant="outline"
            aria-label={visibleText(t.rotateAria(first.name))}
            onClick={() => onRenew(first)}
          >
            {t.rotate}
          </HandOverButton>
        }
      >
        {t.renewIt}
      </Bar>
    );
  } else if (first) bar = <Bar title={t.expireSoon(soon.length)}>{t.renewThem}</Bar>;
  // There before its text, or a screen reader may not tell it. Empty, it takes no room.
  return (
    <div role="status" className="empty:absolute">
      {bar}
    </div>
  );
}
