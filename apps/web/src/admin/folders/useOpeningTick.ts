import type { FolderView } from '@mcp/contracts';
import { useState } from 'react';
import { sameContents } from './folderContents.ts';

/**
 * The tick without which a closed folder is not opened to everyone. It is given for what is in the
 * folder at that moment and nothing more: with other contents, or without the opening (`opens`), it
 * is another question.
 */
export function useOpeningTick(opens: boolean, counts: FolderView['counts']) {
  const [tickedFor, setTickedFor] = useState<FolderView['counts'] | null>(null);
  const [gone, setGone] = useState(false);
  if (tickedFor && (!opens || !sameContents(tickedFor, counts))) {
    setTickedFor(null);
    setGone(opens);
  }
  if (gone && !opens) setGone(false);
  return {
    ticked: tickedFor !== null,
    /** The contents have changed since it was given, and it has not been given again. */
    gone,
    tick: (on: boolean) => {
      setTickedFor(on ? counts : null);
      setGone(false);
    },
  };
}
