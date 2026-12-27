import type { MouseEvent } from 'react';

/** A plain click on the row itself: not on a control in it, and not the end of selecting text. */
export function isRowClick(e: MouseEvent<HTMLElement>): boolean {
  return (
    e.button === 0 &&
    !(e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) &&
    !(e.target instanceof Element && e.target.closest('a, button')) &&
    window.getSelection()?.isCollapsed !== false
  );
}
