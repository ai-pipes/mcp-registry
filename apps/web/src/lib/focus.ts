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

/**
 * The `finalFocus` of a dialog that is opened by code: the element that had the focus when `open`
 * became true, or `fallback` (`tabIndex={-1}`) when that element is gone. It decides at closing; an
 * element that goes later hands the focus over itself (`useHandOverFocus`).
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
  return () => {
    const from = opener.current;
    if (from instanceof HTMLElement && from.isConnected && from !== document.body) return from;
    const heir = fallback?.current;
    if (!heir) return true;
    // Not returned: Base UI would go on to the first button in it, which is another row's.
    queueMicrotask(() => heir.focus({ preventScroll: true }));
    return false;
  };
}
