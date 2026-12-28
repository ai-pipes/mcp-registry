import type { RefObject } from 'react';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';
import { useFollow } from './useMySkill.ts';

const t = strings.skillSet.follow;

/** Follow or Unfollow: one button for both, so that it keeps the focus when it changes. */
export function FollowButton({
  slug,
  name,
  following,
  heir,
}: {
  slug: string;
  name: string;
  following: boolean;
  /** Takes the focus when the button goes with its row. */
  heir: RefObject<HTMLElement | null>;
}) {
  const { change, busy } = useFollow();
  const shown = visibleText(name);
  return (
    <HandOverButton
      heir={heir}
      variant={following ? 'ghost' : 'outline'}
      aria-label={following ? t.unfollowAria(shown) : t.followAria(shown)}
      disabled={busy}
      focusableWhenDisabled
      onClick={() => void change({ slug, name, follow: !following })}
    >
      {following ? t.unfollow : t.follow}
    </HandOverButton>
  );
}
