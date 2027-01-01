import { useLayoutEffect, useRef, type RefObject } from 'react';

/**
 * When `node` leaves the page with the focus in it, `heir` (`tabIndex={-1}`) takes the focus, which
 * would otherwise fall to the body.
 */
export function useHandOverFocus(
  node: RefObject<HTMLElement | null>,
  heir: RefObject<HTMLElement | null>,
): void {
  useLayoutEffect(() => {
    const element = node.current;
    // Runs while the element is still on the page.
    return () => {
      if (element?.contains(document.activeElement)) heir.current?.focus({ preventScroll: true });
    };
  }, [node, heir]);
}

/** False for what is on the page but not drawn: it cannot take the focus. */
const isDrawn = (element: Element) => !('checkVisibility' in element) || element.checkVisibility();

/**
 * What a dialog's `finalFocus` answers at its closing: `from` when it is still to be seen, else
 * the focus goes to `heir` (`tabIndex={-1}`). An element that goes later hands the focus over itself
 * (`useHandOverFocus`).
 */
export function focusAfterDialog(
  from: Element | null,
  heir?: RefObject<HTMLElement | null>,
): HTMLElement | boolean {
  if (from instanceof HTMLElement && from.isConnected && from !== document.body && isDrawn(from))
    return from;
  const next = heir?.current;
  if (!next) return true;
  // Not returned: Base UI would go on to the first control in it.
  queueMicrotask(() => next.focus({ preventScroll: true }));
  return false;
}

/**
 * The `finalFocus` of a dialog that is opened by code: back to the element that had the focus when
 * `open` became true (`focusAfterDialog`).
 */
export function useReturnFocus(
  open: boolean,
  fallback?: RefObject<HTMLElement | null>,
): () => HTMLElement | boolean {
  const opener = useRef<Element | null>(null);
  // Before the dialog takes the focus.
  useLayoutEffect(() => {
    if (open) opener.current = document.activeElement;
  }, [open]);
  return () => focusAfterDialog(opener.current, fallback);
}
