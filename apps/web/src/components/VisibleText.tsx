import { Fragment, memo } from 'react';
import { splitHidden, type TextPart } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

export const HIDDEN_MARK_CLASS = 'hidden-char';

const Mark = ({ part }: { part: Exclude<TextPart, string> }) => (
  <mark className={HIDDEN_MARK_CLASS} title={strings.checks.hiddenCharacter}>
    {part.hidden}
  </mark>
);

/**
 * Untrusted text with its hidden characters (zero-width, bidirectional controls, tag characters…)
 * shown as code points. Everything is a text node: a mark holds the name, never the character.
 */
export const VisibleText = memo(function VisibleText({ text }: { text: string }) {
  return splitHidden(text).map((part, i) =>
    typeof part === 'string' ? part : <Mark key={i} part={part} />,
  );
});

/** A path as `VisibleText` shows it; a new line begins after a folder, if it can. */
export function VisiblePath({ path }: { path: string }) {
  // What is hidden depends on what stands before it: the whole path is looked through first.
  return splitHidden(path).map((part, i) => (
    <Fragment key={i}>
      {typeof part === 'string' ? (
        part.split(/(?<=\/)/).map((piece, j) => (
          <Fragment key={j}>
            {piece}
            {piece.endsWith('/') && <wbr />}
          </Fragment>
        ))
      ) : (
        <Mark part={part} />
      )}
    </Fragment>
  ));
}
