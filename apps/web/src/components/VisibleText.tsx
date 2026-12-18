import { memo } from 'react';
import { splitHidden } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

export const HIDDEN_MARK_CLASS = 'hidden-char';

/**
 * Untrusted text with its hidden characters (zero-width, bidirectional controls, tag characters…)
 * shown as code points. Everything is a text node: a mark holds the name, never the character.
 */
export const VisibleText = memo(function VisibleText({ text }: { text: string }) {
  return splitHidden(text).map((part, i) =>
    typeof part === 'string' ? (
      part
    ) : (
      <mark key={i} className={HIDDEN_MARK_CLASS} title={strings.checks.hiddenCharacter}>
        {part.hidden}
      </mark>
    ),
  );
});
